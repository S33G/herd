// Package feed is a store's change feed: it fans changes out to watchers
// without ever blocking the writer. A watcher that falls too far behind is
// not silently skipped: its backlog is dropped and replaced by one
// contract.ChangeResync, telling it to re-read everything.
package feed

import (
	"context"
	"sync"

	"herd/internal/contract"
)

// Feed sends each published change to every watcher.
type Feed struct {
	limit int

	mu       sync.Mutex
	watchers map[*watcher]struct{}
}

// New returns a feed that holds up to limit unread changes per watcher
// before asking that watcher to resync.
func New(limit int) *Feed {
	return &Feed{limit: max(limit, 1), watchers: map[*watcher]struct{}{}}
}

type watcher struct {
	mu     sync.Mutex
	queue  []contract.Change
	resync bool          // the backlog overflowed; send a resync first
	wake   chan struct{} // has room for one pending wake-up
	limit  int
}

// Watch returns a channel of changes, closed once ctx ends.
func (f *Feed) Watch(ctx context.Context) <-chan contract.Change {
	w := &watcher{wake: make(chan struct{}, 1), limit: f.limit}
	out := make(chan contract.Change)
	f.mu.Lock()
	f.watchers[w] = struct{}{}
	f.mu.Unlock()
	go func() {
		defer close(out)
		defer func() {
			f.mu.Lock()
			delete(f.watchers, w)
			f.mu.Unlock()
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			}
			for _, c := range w.take() {
				select {
				case out <- c:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}

// take empties the backlog, a resync first if it overflowed.
func (w *watcher) take() []contract.Change {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.queue
	if w.resync {
		out = append([]contract.Change{{Op: contract.ChangeResync}}, out...)
		w.resync = false
	}
	w.queue = nil
	return out
}

func (w *watcher) add(c contract.Change) {
	w.mu.Lock()
	if len(w.queue) >= w.limit {
		w.queue, w.resync = nil, true
	}
	w.queue = append(w.queue, c)
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default: // a wake-up is already pending
	}
}

// Publish sends c to every watcher. It never blocks.
func (f *Feed) Publish(c contract.Change) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for w := range f.watchers {
		w.add(c)
	}
}
