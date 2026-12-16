package core_test

import (
	"context"
	"crypto/rand"
	"path/filepath"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/index"
	"herd/internal/item"
	"herd/internal/state"
	"herd/internal/store/fsstore"
)

// lossyStore is a store whose change feed the test drives, so it can lose
// changes on purpose.
type lossyStore struct {
	*fsstore.Dir
	feed chan contract.Change
}

func (s *lossyStore) Watch(context.Context) (<-chan contract.Change, error) { return s.feed, nil }

func TestResyncPicksUpLostChanges(t *testing.T) {
	dir := t.TempDir()
	st, err := fsstore.Open(filepath.Join(dir, "items"))
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.Open(filepath.Join(dir, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	sdb, err := state.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sdb.Close() })
	clk := clock.NewFake(time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC))
	lossy := &lossyStore{Dir: st, feed: make(chan contract.Change, 1)}
	c, err := core.New(t.Context(), core.Options{Clock: clk, Store: lossy, Index: ix, State: sdb})
	if err != nil {
		t.Fatal(err)
	}
	events := c.Subscribe(t.Context())

	// Written behind core's back, and its change lost.
	it, _ := item.New(clk, rand.Reader, item.Task, "Quokka migration")
	if err := st.Put(t.Context(), it); err != nil {
		t.Fatal(err)
	}
	lossy.feed <- contract.Change{Op: contract.ChangeResync}

	deadline := time.After(3 * time.Second)
	for {
		select {
		case <-events:
		case <-deadline:
			t.Fatal("search never found the item after a resync")
		}
		found, err := c.Search(t.Context(), index.Query{Text: "quokka"})
		if err != nil {
			t.Fatal(err)
		}
		if len(found) == 1 && found[0].ID == it.ID {
			return
		}
	}
}
