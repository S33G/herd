package core

import (
	"context"
	"sync"

	"github.com/oklog/ulid/v2"

	"herd/internal/item"
)

// EventKind names what changed.
type EventKind string

// Event kinds.
const (
	ItemChanged EventKind = "item.changed"
	ItemRemoved EventKind = "item.removed"
	// ItemSwept is a quiet Doing task moved to Going cold; it can be undone.
	ItemSwept EventKind = "item.swept"
)

// Event is one change, sent to subscribers such as the web UI's live feed.
type Event struct {
	Kind EventKind `json:"kind"`
	ID   ulid.ULID `json:"id"`
	Item item.Item `json:"-"`
}

type subscribers struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
}

func (s *subscribers) publish(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- ev:
		default: // a slow subscriber misses events; it can re-read state
		}
	}
}

// Subscribe returns a channel of changes until ctx ends.
func (c *Core) Subscribe(ctx context.Context) <-chan Event {
	ch := make(chan Event, 64)
	c.subs.mu.Lock()
	if c.subs.subs == nil {
		c.subs.subs = map[chan Event]struct{}{}
	}
	c.subs.subs[ch] = struct{}{}
	c.subs.mu.Unlock()
	go func() {
		<-ctx.Done()
		c.subs.mu.Lock()
		delete(c.subs.subs, ch)
		close(ch)
		c.subs.mu.Unlock()
	}()
	return ch
}
