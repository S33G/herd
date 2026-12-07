// Package fake has in-memory implementations of every contract, for tests.
// They pass the same contract suites as real implementations.
package fake

import (
	"context"
	"errors"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

// MemStore is an in-memory Store.
type MemStore struct {
	mu       sync.Mutex
	items    map[ulid.ULID]item.Item
	watchers map[chan contract.Change]struct{}
}

// NewMemStore returns an empty MemStore.
func NewMemStore() *MemStore {
	return &MemStore{items: map[ulid.ULID]item.Item{}, watchers: map[chan contract.Change]struct{}{}}
}

// Describe implements contract.Store.
func (s *MemStore) Describe() contract.Info {
	return contract.Info{Name: "memory", Kind: contract.KindStorage, Versions: []int{1}}
}

// Get implements contract.Store.
func (s *MemStore) Get(_ context.Context, id ulid.ULID) (item.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok {
		return item.Item{}, contract.ErrNotFound
	}
	return it, nil
}

// Put implements contract.Store.
func (s *MemStore) Put(_ context.Context, it item.Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[it.ID] = it
	s.notify(contract.Change{Op: contract.ChangePut, ID: it.ID, Item: it})
	return nil
}

// Remove implements contract.Store.
func (s *MemStore) Remove(_ context.Context, id ulid.ULID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, id)
	s.notify(contract.Change{Op: contract.ChangeRemove, ID: id})
	return nil
}

// List implements contract.Store. Results are in ID order.
func (s *MemStore) List(_ context.Context, f contract.Filter) ([]item.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []item.Item
	for _, it := range s.items {
		if f.Match(it) {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID.Compare(out[j].ID) < 0 })
	return out, nil
}

// Watch implements contract.Store.
func (s *MemStore) Watch(ctx context.Context) (<-chan contract.Change, error) {
	ch := make(chan contract.Change, 64)
	s.mu.Lock()
	s.watchers[ch] = struct{}{}
	s.mu.Unlock()
	go func() {
		<-ctx.Done()
		s.mu.Lock()
		delete(s.watchers, ch)
		close(ch)
		s.mu.Unlock()
	}()
	return ch, nil
}

func (s *MemStore) notify(c contract.Change) {
	for ch := range s.watchers {
		select {
		case ch <- c:
		default: // a slow watcher misses changes rather than blocking writers
		}
	}
}

// ScriptedSource emits a fixed list of events, then waits for cancel.
type ScriptedSource struct {
	name   string
	events []contract.Event
}

// NewScriptedSource returns a source that emits events in order.
func NewScriptedSource(name string, events ...contract.Event) *ScriptedSource {
	return &ScriptedSource{name: name, events: events}
}

// Describe implements contract.Source.
func (s *ScriptedSource) Describe() contract.Info {
	return contract.Info{Name: s.name, Kind: contract.KindSource, Versions: []int{1}, Capabilities: []string{contract.CapLive}}
}

// Start implements contract.Source.
func (s *ScriptedSource) Start(ctx context.Context, emit func(contract.Event)) error {
	for _, e := range s.events {
		if e.Source == "" {
			e.Source = s.name
		}
		emit(e)
	}
	<-ctx.Done()
	return nil
}

// Importer is a HandoffTarget that keeps every file it is sent.
type Importer struct {
	mu    sync.Mutex
	Files [][]byte
}

// Describe implements contract.HandoffTarget.
func (im *Importer) Describe() contract.Info {
	return contract.Info{Name: "importer", Kind: contract.KindHandoff, Versions: []int{1}}
}

// Import implements contract.HandoffTarget.
func (im *Importer) Import(_ context.Context, plan item.Item, file []byte) (string, error) {
	im.mu.Lock()
	defer im.mu.Unlock()
	im.Files = append(im.Files, file)
	return "imported " + plan.Title, nil
}

// Recorder is a Sink that records notices and answers with a fixed outcome.
type Recorder struct {
	mu      sync.Mutex
	outcome contract.Outcome
	Notices []contract.Notice
}

// NewRecorder returns a Recorder answering with outcome.
func NewRecorder(outcome contract.Outcome) *Recorder { return &Recorder{outcome: outcome} }

// Describe implements contract.Sink.
func (r *Recorder) Describe() contract.Info {
	return contract.Info{Name: "recorder", Kind: contract.KindSink, Versions: []int{1}}
}

// Deliver implements contract.Sink.
func (r *Recorder) Deliver(_ context.Context, n contract.Notice) (contract.Outcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Notices = append(r.Notices, n)
	return r.outcome, nil
}

// All returns a copy of the recorded notices.
func (r *Recorder) All() []contract.Notice {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]contract.Notice(nil), r.Notices...)
}

// PipeNet is an in-memory network of named nodes that can be partitioned.
type PipeNet struct {
	mu        sync.Mutex
	listeners map[string]*pipeListener
	cut       map[string]bool
}

// NewPipeNet returns an empty network.
func NewPipeNet() *PipeNet {
	return &PipeNet{listeners: map[string]*pipeListener{}, cut: map[string]bool{}}
}

// Node returns a transport for the named node.
func (n *PipeNet) Node(name string) *PipeTransport { return &PipeTransport{net: n, name: name} }

// Partition cuts a node off: nothing can dial it or be dialled from it.
func (n *PipeNet) Partition(name string) { n.mu.Lock(); n.cut[name] = true; n.mu.Unlock() }

// Heal reconnects a partitioned node.
func (n *PipeNet) Heal(name string) { n.mu.Lock(); delete(n.cut, name); n.mu.Unlock() }

// PipeTransport is one node on a PipeNet.
type PipeTransport struct {
	net  *PipeNet
	name string
}

// Describe implements contract.Transport.
func (p *PipeTransport) Describe() contract.Info {
	return contract.Info{Name: "pipe", Kind: contract.KindTransport, Versions: []int{1}}
}

// Peers implements contract.Transport.
func (p *PipeTransport) Peers() []contract.Peer {
	p.net.mu.Lock()
	defer p.net.mu.Unlock()
	var out []contract.Peer
	for name := range p.net.listeners {
		if name != p.name {
			out = append(out, contract.Peer{Name: name, Addr: name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Listen implements contract.Transport.
func (p *PipeTransport) Listen(context.Context) (net.Listener, error) {
	l := &pipeListener{net: p.net, name: p.name, conns: make(chan net.Conn), done: make(chan struct{})}
	p.net.mu.Lock()
	p.net.listeners[p.name] = l
	p.net.mu.Unlock()
	return l, nil
}

// ErrUnreachable means the peer is partitioned or not listening.
var ErrUnreachable = errors.New("peer unreachable")

// Dial implements contract.Transport.
func (p *PipeTransport) Dial(ctx context.Context, addr string) (net.Conn, error) {
	p.net.mu.Lock()
	l, ok := p.net.listeners[addr]
	cut := p.net.cut[addr] || p.net.cut[p.name]
	p.net.mu.Unlock()
	if !ok || cut {
		return nil, ErrUnreachable
	}
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.done:
		return nil, ErrUnreachable
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type pipeListener struct {
	net   *PipeNet
	name  string
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() {
		close(l.done)
		l.net.mu.Lock()
		if l.net.listeners[l.name] == l {
			delete(l.net.listeners, l.name)
		}
		l.net.mu.Unlock()
	})
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr(l.name) }

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

// ColdNudge is a NudgeType that nudges every task that is going cold.
type ColdNudge struct{}

// Describe implements contract.NudgeType.
func (ColdNudge) Describe() contract.Info {
	return contract.Info{Name: "fake-cold", Kind: contract.KindNudge, Versions: []int{1}}
}

// Check implements contract.NudgeType.
func (ColdNudge) Check(_ context.Context, now time.Time, items []item.Item) ([]contract.Notice, error) {
	var out []contract.Notice
	for _, it := range items {
		if it.State == lifecycle.GoingCold {
			out = append(out, contract.Notice{Kind: "nudge", ItemID: it.ID.String(), Title: it.Title, Text: "keep, park or drop?", Choices: []string{"keep", "park", "drop"}, Time: now})
		}
	}
	return out, nil
}
