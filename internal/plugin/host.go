package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/rpc"
	"net/rpc/jsonrpc"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/contract"
	"herd/internal/item"
)

// Plugin is a connected plugin.
type Plugin struct {
	info    contract.Info
	version int
	client  *rpc.Client
	stop    func() error

	closeOnce sync.Once
	closeErr  error
}

const describeTimeout = 10 * time.Second

// Connect speaks to a plugin already being served on conn, checks it is a
// want plugin (any kind when want is empty), and agrees a contract version.
func Connect(ctx context.Context, conn io.ReadWriteCloser, want contract.Kind) (*Plugin, error) {
	p := &Plugin{client: rpc.NewClientWithCodec(jsonrpc.NewClientCodec(conn))}
	p.stop = p.client.Close
	ctx, cancel := context.WithTimeout(ctx, describeTimeout)
	defer cancel()
	if err := p.call(ctx, "Describe", Empty{}, &p.info); err != nil {
		_ = p.client.Close()
		return nil, fmt.Errorf("plugin didn't describe itself: %w", err)
	}
	if err := p.info.Validate(); err != nil {
		_ = p.client.Close()
		return nil, err
	}
	if want != "" && p.info.Kind != want {
		_ = p.client.Close()
		return nil, fmt.Errorf("plugin %s is a %s, not a %s", p.info.Name, p.info.Kind, want)
	}
	v, err := contract.Negotiate(contract.CoreVersions[p.info.Kind], p.info.Versions)
	if err != nil {
		_ = p.client.Close()
		return nil, fmt.Errorf("plugin %s: %w", p.info.Name, err)
	}
	p.version = v
	return p, nil
}

// Load starts the plugin binary at path and connects to it, as Connect
// does. The plugin's standard error goes to stderr, and env ("KEY=value")
// is added to its environment.
func Load(ctx context.Context, path string, want contract.Kind, stderr io.Writer, env ...string) (*Plugin, error) {
	cmd := exec.Command(path) //nolint:gosec // only enabled, checksum-pinned binaries are loaded
	cmd.Env = append(append(os.Environ(), env...), cookieEnv+"="+cookieValue)
	cmd.Stderr = stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start plugin %s: %w", path, err)
	}
	conn := pipeConn{ReadCloser: out, WriteCloser: in}
	p, err := Connect(ctx, conn, want)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	p.stop = func() error {
		_ = p.client.Close()
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		return nil
	}
	return p, nil
}

type pipeConn struct {
	io.ReadCloser
	io.WriteCloser
}

func (c pipeConn) Close() error {
	return errors.Join(c.WriteCloser.Close(), c.ReadCloser.Close())
}

// Info is what the plugin said about itself.
func (p *Plugin) Info() contract.Info { return p.info }

// Version is the contract version agreed with the plugin.
func (p *Plugin) Version() int { return p.version }

// Close stops the plugin.
func (p *Plugin) Close() error {
	p.closeOnce.Do(func() { p.closeErr = p.stop() })
	return p.closeErr
}

// Describe implements every contract's Describe.
func (p *Plugin) Describe() contract.Info { return p.info }

func (p *Plugin) call(ctx context.Context, method string, args, reply any) error {
	c := p.client.Go(service+"."+method, args, reply, make(chan *rpc.Call, 1))
	select {
	case <-c.Done:
		var se rpc.ServerError
		if errors.As(c.Error, &se) && string(se) == contract.ErrNotFound.Error() {
			return contract.ErrNotFound
		}
		return c.Error
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Source returns the plugin as a contract.Source.
func (p *Plugin) Source() (contract.Source, error) {
	return remoteSource{p}, p.is(contract.KindSource)
}

// Sink returns the plugin as a contract.Sink.
func (p *Plugin) Sink() (contract.Sink, error) { return remoteSink{p}, p.is(contract.KindSink) }

// Handoff returns the plugin as a contract.HandoffTarget.
func (p *Plugin) Handoff() (contract.HandoffTarget, error) {
	return remoteHandoff{p}, p.is(contract.KindHandoff)
}

// Nudge returns the plugin as a contract.NudgeType.
func (p *Plugin) Nudge() (contract.NudgeType, error) { return remoteNudge{p}, p.is(contract.KindNudge) }

// Store returns the plugin as a contract.Store.
func (p *Plugin) Store() (contract.Store, error) { return remoteStore{p}, p.is(contract.KindStorage) }

func (p *Plugin) is(k contract.Kind) error {
	if p.info.Kind != k {
		return fmt.Errorf("plugin %s is a %s, not a %s", p.info.Name, p.info.Kind, k)
	}
	return nil
}

type remoteSource struct{ *Plugin }

func (r remoteSource) Start(ctx context.Context, emit func(contract.Event)) error {
	if err := r.call(ctx, "Start", Empty{}, &Empty{}); err != nil {
		return err
	}
	for {
		var next NextReply
		if err := r.call(ctx, "Next", Empty{}, &next); err != nil {
			if ctx.Err() != nil {
				_ = r.call(context.Background(), "Stop", Empty{}, &Empty{})
				return nil
			}
			return err
		}
		if next.Done {
			if next.Err != "" {
				return errors.New(next.Err)
			}
			return nil
		}
		emit(next.Event)
	}
}

type remoteSink struct{ *Plugin }

func (r remoteSink) Deliver(ctx context.Context, n contract.Notice) (contract.Outcome, error) {
	var out contract.Outcome
	err := r.call(ctx, "Deliver", n, &out)
	return out, err
}

type remoteHandoff struct{ *Plugin }

func (r remoteHandoff) Import(ctx context.Context, plan item.Item, file []byte) (string, error) {
	raw, err := item.Marshal(plan)
	if err != nil {
		return "", err
	}
	var where string
	err = r.call(ctx, "Import", ImportArgs{Plan: raw, File: file}, &where)
	return where, err
}

type remoteNudge struct{ *Plugin }

func (r remoteNudge) Check(ctx context.Context, now time.Time, items []item.Item) ([]contract.Notice, error) {
	raws := make([][]byte, 0, len(items))
	for _, it := range items {
		raw, err := item.Marshal(it)
		if err != nil {
			return nil, err
		}
		raws = append(raws, raw)
	}
	var out []contract.Notice
	err := r.call(ctx, "Check", CheckArgs{Now: now, Items: raws}, &out)
	return out, err
}

type remoteStore struct{ *Plugin }

func (r remoteStore) Get(ctx context.Context, id ulid.ULID) (item.Item, error) {
	var raw []byte
	if err := r.call(ctx, "Get", id.String(), &raw); err != nil {
		return item.Item{}, err
	}
	return item.Parse(raw)
}

func (r remoteStore) Put(ctx context.Context, it item.Item) error {
	raw, err := item.Marshal(it)
	if err != nil {
		return err
	}
	return r.call(ctx, "Put", raw, &Empty{})
}

func (r remoteStore) Remove(ctx context.Context, id ulid.ULID) error {
	return r.call(ctx, "Remove", id.String(), &Empty{})
}

func (r remoteStore) List(ctx context.Context, f contract.Filter) ([]item.Item, error) {
	var raws [][]byte
	if err := r.call(ctx, "List", f, &raws); err != nil {
		return nil, err
	}
	return parseAll(raws)
}

func (r remoteStore) Watch(ctx context.Context) (<-chan contract.Change, error) {
	if err := r.call(ctx, "Watch", Empty{}, &Empty{}); err != nil {
		return nil, err
	}
	out := make(chan contract.Change, 64)
	go func() { //nolint:gosec // the feed outlives ctx just long enough to stop the plugin's watch
		defer close(out)
		go func() {
			<-ctx.Done()
			_ = r.call(context.Background(), "Stop", Empty{}, &Empty{})
		}()
		for {
			var c ChangeReply
			if err := r.call(context.Background(), "NextChange", Empty{}, &c); err != nil || c.Done {
				return
			}
			ch := contract.Change{Op: c.Op}
			ch.ID, _ = ulid.Parse(c.ID)
			if c.Op == contract.ChangePut {
				it, err := item.Parse(c.Item)
				if err != nil {
					continue
				}
				ch.Item = it
			}
			select {
			case out <- ch:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}
