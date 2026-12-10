package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/rpc"
	"net/rpc/jsonrpc"
	"os"
	"sync"

	"github.com/oklog/ulid/v2"

	"herd/internal/contract"
	"herd/internal/item"
)

// Describer is anything that can say what it is. A plugin's value must
// also implement the contract its Info names.
type Describer interface {
	Describe() contract.Info
}

// ErrNotStartedByHerd is returned by Serve when the binary is run by hand.
var ErrNotStartedByHerd = errors.New("this is a Herd plugin: put it in the plugin folder and enable it in ~/.herd/config.yaml")

// Serve runs impl as a plugin on standard input and output until the
// daemon closes the connection. Call it from main.
func Serve(impl Describer) error {
	if !StartedByHerd() {
		return ErrNotStartedByHerd
	}
	return ServeConn(stdio{}, impl)
}

// StartedByHerd says whether this process was started by Herd as a
// plugin. A plugin that opens anything before Serve should check first.
func StartedByHerd() bool { return os.Getenv(cookieEnv) == cookieValue }

type stdio struct{}

func (stdio) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }
func (stdio) Write(p []byte) (int, error) { return os.Stdout.Write(p) }
func (stdio) Close() error                { return os.Stdin.Close() }

// ServeConn runs impl as a plugin over conn. Tests use it with a pipe.
func ServeConn(conn io.ReadWriteCloser, impl Describer) error {
	info := impl.Describe()
	if err := info.Validate(); err != nil {
		return fmt.Errorf("plugin describes itself badly: %w", err)
	}
	if err := implements(impl, info.Kind); err != nil {
		return err
	}
	srv := rpc.NewServer()
	if err := srv.RegisterName(service, &server{impl: impl}); err != nil {
		return err
	}
	srv.ServeCodec(jsonrpc.NewServerCodec(conn))
	return nil
}

func implements(impl any, k contract.Kind) error {
	var ok bool
	switch k {
	case contract.KindSource:
		_, ok = impl.(contract.Source)
	case contract.KindSink:
		_, ok = impl.(contract.Sink)
	case contract.KindHandoff:
		_, ok = impl.(contract.HandoffTarget)
	case contract.KindNudge:
		_, ok = impl.(contract.NudgeType)
	case contract.KindStorage:
		_, ok = impl.(contract.Store)
	default:
		return fmt.Errorf("%s plugins can't run out of process yet", k)
	}
	if !ok {
		return fmt.Errorf("plugin says it is a %s but doesn't implement that contract", k)
	}
	return nil
}

// server is the RPC receiver. Every exported method is an RPC.
type server struct {
	impl Describer

	mu      sync.Mutex
	cancel  context.CancelFunc
	events  chan NextReply
	changes <-chan contract.Change
}

// Describe returns the plugin's Info.
func (s *server) Describe(_ Empty, out *contract.Info) error {
	*out = s.impl.Describe()
	return nil
}

// Start begins a source's event stream.
func (s *server) Start(_ Empty, _ *Empty) error {
	src, ok := s.impl.(contract.Source)
	if !ok {
		return errors.New("not a source")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.events != nil {
		return errors.New("already started")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.events = make(chan NextReply, 256)
	events := s.events
	go func() {
		err := src.Start(ctx, func(e contract.Event) {
			select {
			case events <- NextReply{Event: e}:
			case <-ctx.Done():
			}
		})
		r := NextReply{Done: true}
		if err != nil {
			r.Err = err.Error()
		}
		events <- r
		close(events)
	}()
	return nil
}

// Next waits for the source's next event.
func (s *server) Next(_ Empty, out *NextReply) error {
	s.mu.Lock()
	events := s.events
	s.mu.Unlock()
	if events == nil {
		return errors.New("not started")
	}
	r, ok := <-events
	if !ok {
		r = NextReply{Done: true}
	}
	*out = r
	return nil
}

// Stop cancels a running source or watch.
func (s *server) Stop(_ Empty, _ *Empty) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	return nil
}

// Deliver hands a notice to a sink.
func (s *server) Deliver(n contract.Notice, out *contract.Outcome) error {
	sink, ok := s.impl.(contract.Sink)
	if !ok {
		return errors.New("not a sink")
	}
	o, err := sink.Deliver(context.Background(), n)
	*out = o
	return err
}

// Import hands a plan to a hand-off target.
func (s *server) Import(a ImportArgs, out *string) error {
	h, ok := s.impl.(contract.HandoffTarget)
	if !ok {
		return errors.New("not a hand-off target")
	}
	plan, err := item.Parse(a.Plan)
	if err != nil {
		return err
	}
	*out, err = h.Import(context.Background(), plan, a.File)
	return err
}

// Check asks a nudge type what is due.
func (s *server) Check(a CheckArgs, out *[]contract.Notice) error {
	n, ok := s.impl.(contract.NudgeType)
	if !ok {
		return errors.New("not a nudge type")
	}
	items, err := parseAll(a.Items)
	if err != nil {
		return err
	}
	notices, err := n.Check(context.Background(), a.Now, items)
	*out = nonNil(notices)
	return err
}

func (s *server) store() (contract.Store, error) {
	st, ok := s.impl.(contract.Store)
	if !ok {
		return nil, errors.New("not a store")
	}
	return st, nil
}

// Get fetches an item from a store.
func (s *server) Get(id string, out *[]byte) error {
	st, err := s.store()
	if err != nil {
		return err
	}
	u, err := ulid.Parse(id)
	if err != nil {
		return err
	}
	it, err := st.Get(context.Background(), u)
	if errors.Is(err, contract.ErrNotFound) {
		return errNotFoundRPC
	}
	if err != nil {
		return err
	}
	*out, err = item.Marshal(it)
	return err
}

// Put saves an item in a store.
func (s *server) Put(raw []byte, _ *Empty) error {
	st, err := s.store()
	if err != nil {
		return err
	}
	it, err := item.Parse(raw)
	if err != nil {
		return err
	}
	return st.Put(context.Background(), it)
}

// Remove deletes an item from a store.
func (s *server) Remove(id string, _ *Empty) error {
	st, err := s.store()
	if err != nil {
		return err
	}
	u, err := ulid.Parse(id)
	if err != nil {
		return err
	}
	return st.Remove(context.Background(), u)
}

// List lists a store's items.
func (s *server) List(f contract.Filter, out *[][]byte) error {
	st, err := s.store()
	if err != nil {
		return err
	}
	items, err := st.List(context.Background(), f)
	if err != nil {
		return err
	}
	*out = [][]byte{}
	for _, it := range items {
		raw, err := item.Marshal(it)
		if err != nil {
			return err
		}
		*out = append(*out, raw)
	}
	return nil
}

// Watch starts a store's change feed.
func (s *server) Watch(_ Empty, _ *Empty) error {
	st, err := s.store()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changes != nil {
		return errors.New("already watching")
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := st.Watch(ctx)
	if err != nil {
		cancel()
		return err
	}
	s.cancel, s.changes = cancel, ch
	return nil
}

// NextChange waits for the store's next change.
func (s *server) NextChange(_ Empty, out *ChangeReply) error {
	s.mu.Lock()
	ch := s.changes
	s.mu.Unlock()
	if ch == nil {
		return errors.New("not watching")
	}
	c, ok := <-ch
	if !ok {
		*out = ChangeReply{Done: true}
		return nil
	}
	r := ChangeReply{Op: c.Op, ID: c.ID.String()}
	if c.Op == contract.ChangePut {
		raw, err := item.Marshal(c.Item)
		if err != nil {
			return err
		}
		r.Item = raw
	}
	*out = r
	return nil
}

// errNotFoundRPC crosses the wire as text and is turned back into
// contract.ErrNotFound by the host.
var errNotFoundRPC = errors.New(contract.ErrNotFound.Error())

func parseAll(raws [][]byte) ([]item.Item, error) {
	out := make([]item.Item, 0, len(raws))
	for _, raw := range raws {
		it, err := item.Parse(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, nil
}

// nonNil keeps empty replies as [] on the wire: the JSON-RPC client reads
// a null result as an error.
func nonNil[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}
