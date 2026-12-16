package feed_test

import (
	"context"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/contract"
	"herd/internal/store/feed"
)

func id(n byte) ulid.ULID {
	var u ulid.ULID
	u[15] = n
	return u
}

func next(t *testing.T, ch <-chan contract.Change) contract.Change {
	t.Helper()
	select {
	case c, ok := <-ch:
		if !ok {
			t.Fatal("feed closed")
		}
		return c
	case <-time.After(3 * time.Second):
		t.Fatal("no change")
	}
	return contract.Change{}
}

func TestChangesArriveInOrder(t *testing.T) {
	f := feed.New(8)
	ch := f.Watch(t.Context())
	for i := range byte(5) {
		f.Publish(contract.Change{Op: contract.ChangePut, ID: id(i)})
	}
	for i := range byte(5) {
		if c := next(t, ch); c.Op != contract.ChangePut || c.ID != id(i) {
			t.Fatalf("change %d = %+v", i, c)
		}
	}
}

// TestOverflowAsksForAResync never reads while far more changes than the
// feed holds are published. Publishing must not block, and the reader must
// be told to re-read everything rather than silently miss changes.
func TestOverflowAsksForAResync(t *testing.T) {
	f := feed.New(4)
	ch := f.Watch(t.Context())
	done := make(chan struct{})
	go func() {
		for i := range byte(100) {
			f.Publish(contract.Change{Op: contract.ChangePut, ID: id(i)})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("publishing blocked on a slow reader")
	}
	f.Publish(contract.Change{Op: contract.ChangeRemove, ID: id(200)})
	resynced := false
	for {
		c := next(t, ch)
		if c.Op == contract.ChangeResync {
			resynced = true
		}
		if c.ID == id(200) {
			break
		}
	}
	if !resynced {
		t.Fatal("lost changes without asking for a resync")
	}
}

func TestFeedClosesWhenWatchEnds(t *testing.T) {
	f := feed.New(4)
	ctx, cancel := context.WithCancel(t.Context())
	ch := f.Watch(ctx)
	f.Publish(contract.Change{Op: contract.ChangePut, ID: id(1)})
	cancel()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				f.Publish(contract.Change{Op: contract.ChangePut, ID: id(2)}) // must not panic
				return
			}
		case <-deadline:
			t.Fatal("feed never closed")
		}
	}
}
