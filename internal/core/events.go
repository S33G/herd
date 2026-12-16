package core

import (
	"context"
	"sync"

	"github.com/oklog/ulid/v2"

	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/nudge"
)

// EventKind names what changed.
type EventKind string

// Event kinds.
const (
	ItemChanged EventKind = "item.changed"
	ItemRemoved EventKind = "item.removed"
	// ItemSwept is a quiet Doing task moved to Going cold; it can be undone.
	ItemSwept EventKind = "item.swept"
	// ItemStarted is a task Herd moved to Moving because a commit or push
	// landed on its branch; From holds where it was, and Undo puts it back.
	ItemStarted EventKind = "item.started"
	// ItemFinished is a task Herd moved to Done because its branch was
	// merged into the repo's main line; From holds where it was, Cause is
	// "merged", and Undo puts it back.
	ItemFinished EventKind = "item.finished"
	// ItemReturned is a parked task back in Moving on its return date.
	ItemReturned EventKind = "item.returned"
	// ItemTouched is outside work, such as a commit, linked to an item.
	ItemTouched EventKind = "item.touched"
	// DigestReady is the daily digest, in Digest.
	DigestReady EventKind = "digest.ready"
	// TimeboxChanged is a time box started, paused, extended or ended.
	TimeboxChanged EventKind = "timebox.changed"
	// NudgeChanged is a nudge answered; the next one may differ.
	NudgeChanged EventKind = "nudge.changed"
	// AutoRecorded is a task Herd recorded for work nobody wrote down.
	AutoRecorded EventKind = "item.auto_recorded"
	// LooseEndAdded is work that matched no task; LooseEnd holds its ID.
	LooseEndAdded EventKind = "loose_end.added"
	// LooseEndRemoved is one or more loose ends dismissed or linked.
	LooseEndRemoved EventKind = "loose_end.removed"
	// RepoAdded and RepoRemoved come from discovery; Repo holds the path.
	RepoAdded   EventKind = "repo.added"
	RepoRemoved EventKind = "repo.removed"
	// ConfigChanged is a live configuration update applied to Core.
	ConfigChanged EventKind = "config.changed"
)

// Event is one change, sent to subscribers such as the web UI's live feed.
type Event struct {
	Kind     EventKind          `json:"kind"`
	ID       ulid.ULID          `json:"id"`
	Item     item.Item          `json:"-"`
	LooseEnd string             `json:"loose_end,omitempty"`
	Repo     string             `json:"repo,omitempty"`
	Digest   *nudge.DigestLines `json:"digest,omitempty"`
	// From is the state Herd moved the item out of, for item.started,
	// item.finished and item.returned.
	From lifecycle.State `json:"from,omitempty"`
	// Cause is the kind of work that started the item ("commit", "push"),
	// and Branch the branch it landed on, for item.started; for
	// item.finished Cause is "merged" and Branch the merged branch.
	Cause  string `json:"cause,omitempty"`
	Branch string `json:"branch,omitempty"`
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
