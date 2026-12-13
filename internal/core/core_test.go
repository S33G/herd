package core_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/index"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/state"
	"herd/internal/store/fsstore"
)

type rig struct {
	core  *core.Core
	clock *clock.Fake
	store *fsstore.Dir
	state *state.DB
}

func newRig(t *testing.T) rig { t.Helper(); return newRigWith(t, nil) }

func newRigWith(t *testing.T, tweak func(*core.Options)) rig {
	t.Helper()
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
	o := core.Options{Clock: clk, Store: st, Index: ix, State: sdb, DoingTimeout: 72 * time.Hour}
	if tweak != nil {
		tweak(&o)
	}
	c, err := core.New(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	return rig{core: c, clock: clk, store: st, state: sdb}
}

func TestAddCreatesACapturedTaskOnDisk(t *testing.T) {
	r := newRig(t)
	it, err := r.core.Add(t.Context(), core.AddRequest{Title: "Price tracker spike", Spaces: []string{"personal"}})
	if err != nil {
		t.Fatal(err)
	}
	if it.Type != item.Task || it.State != lifecycle.Captured || it.Origin != item.Manual {
		t.Fatalf("got %+v", it)
	}
	if _, err := r.store.Get(t.Context(), it.ID); err != nil {
		t.Fatal("not stored:", err)
	}
	if !it.Created.Equal(r.clock.Now()) {
		t.Errorf("created %v, want fake clock time", it.Created)
	}
}

func TestAddRejectsAnEmptyTitle(t *testing.T) {
	r := newRig(t)
	if _, err := r.core.Add(t.Context(), core.AddRequest{Title: "  "}); err == nil {
		t.Fatal("empty title accepted")
	}
}

func TestAddedItemsAreSearchableAtOnce(t *testing.T) {
	r := newRig(t)
	it, _ := r.core.Add(t.Context(), core.AddRequest{Type: item.Note, Title: "ferry timetable idea"})
	got, err := r.core.Search(t.Context(), index.Query{Text: "ferry"})
	if err != nil || len(got) != 1 || got[0].ID != it.ID {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestResolveByFullOrShortID(t *testing.T) {
	r := newRig(t)
	it, _ := r.core.Add(t.Context(), core.AddRequest{Title: "find me"})
	for _, ref := range []string{it.ID.String(), it.ShortID(), strings.ToUpper(it.ShortID())} {
		got, err := r.core.Get(t.Context(), ref)
		if err != nil || got.ID != it.ID {
			t.Errorf("ref %q: got %v, %v", ref, got.ID, err)
		}
	}
	if _, err := r.core.Get(t.Context(), "zzzz"); !errors.Is(err, contract.ErrNotFound) {
		t.Errorf("unknown ref: %v", err)
	}
	if _, err := r.core.Get(t.Context(), ""); err == nil {
		t.Error("empty ref accepted")
	}
}

func TestAmbiguousShortIDsAreRefused(t *testing.T) {
	r := newRig(t)
	var made []item.Item
	for range 40 {
		it, _ := r.core.Add(t.Context(), core.AddRequest{Title: "x"})
		made = append(made, it)
	}
	// One character is shared by many of 40 random IDs.
	last := made[0].ID.String()[25:]
	_, err := r.core.Get(t.Context(), last)
	var amb *core.AmbiguousError
	n := 0
	for _, it := range made {
		if strings.HasSuffix(it.ID.String(), last) {
			n++
		}
	}
	if n > 1 && !errors.As(err, &amb) {
		t.Fatalf("got %v, want ambiguity among %d", err, n)
	}
}

func TestMoveFollowsTheLifecycle(t *testing.T) {
	r := newRig(t)
	it, _ := r.core.Add(t.Context(), core.AddRequest{Title: "ship it"})
	r.clock.Advance(time.Hour)

	moved, err := r.core.Move(t.Context(), it.ShortID(), lifecycle.Moving, "")
	if err != nil {
		t.Fatal(err)
	}
	if moved.State != lifecycle.Moving || !moved.Updated.Equal(r.clock.Now()) {
		t.Fatalf("got %+v", moved)
	}
	if _, err := r.core.Move(t.Context(), it.ShortID(), lifecycle.Captured, ""); err == nil {
		t.Fatal("moving -> captured allowed")
	}
}

func TestDroppingNeedsAReasonAndKeepsIt(t *testing.T) {
	r := newRig(t)
	it, _ := r.core.Add(t.Context(), core.AddRequest{Title: "maybe"})
	if _, err := r.core.Move(t.Context(), it.ShortID(), lifecycle.Dropped, ""); err == nil {
		t.Fatal("drop without a reason allowed")
	}
	got, err := r.core.Move(t.Context(), it.ShortID(), lifecycle.Dropped, "superseded")
	if err != nil || got.DropReason != "superseded" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestNotesHaveNoState(t *testing.T) {
	r := newRig(t)
	n, _ := r.core.Add(t.Context(), core.AddRequest{Type: item.Note, Title: "thought"})
	if _, err := r.core.Move(t.Context(), n.ShortID(), lifecycle.Moving, ""); err == nil {
		t.Fatal("moved a note")
	}
}

func TestEventsReportChanges(t *testing.T) {
	r := newRig(t)
	ch := r.core.Subscribe(t.Context())
	it, _ := r.core.Add(t.Context(), core.AddRequest{Title: "watch me"})
	select {
	case ev := <-ch:
		if ev.Kind != core.ItemChanged || ev.Item.ID != it.ID {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
	}
}

func TestRescanPicksUpOutsideEdits(t *testing.T) {
	r := newRig(t)
	it, _ := r.core.Add(t.Context(), core.AddRequest{Title: "before"})
	path, _ := r.store.Path(it.ID)
	edited := it
	edited.Title = "after hand edit"
	raw, _ := item.Marshal(edited)
	if err := writeFile(path, raw); err != nil {
		t.Fatal(err)
	}
	if err := r.core.Rescan(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, _ := r.core.Search(t.Context(), index.Query{Text: "hand"})
	if len(got) != 1 {
		t.Fatalf("search after rescan: %v", got)
	}
}

func TestParentsAreItemsOrPaths(t *testing.T) {
	r := newRig(t)
	epic, _ := r.core.Add(t.Context(), core.AddRequest{Title: "epic"})
	child, err := r.core.Add(t.Context(), core.AddRequest{Title: "child", Parent: epic.ShortID()})
	if err != nil || child.Parent != epic.ID.String() {
		t.Fatalf("item parent: %q, %v", child.Parent, err)
	}
	inDir, err := r.core.Add(t.Context(), core.AddRequest{Title: "in a folder", Parent: "~/code/gantry-ops"})
	if err != nil || inDir.Parent != "~/code/gantry-ops" {
		t.Fatalf("path parent: %q, %v", inDir.Parent, err)
	}
	if _, err := r.core.Add(t.Context(), core.AddRequest{Title: "orphan", Parent: "zzzz"}); err == nil {
		t.Fatal("unknown parent accepted")
	}
}

func TestSpacesAreInheritedUnlessGiven(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) {
		o.SpacesFor = func(path string) []string {
			if strings.HasPrefix(path, "/code/work") {
				return []string{"work"}
			}
			return nil
		}
	})
	ctx := t.Context()
	epic, _ := r.core.Add(ctx, core.AddRequest{Title: "epic", Spaces: []string{"org-a"}})
	child, _ := r.core.Add(ctx, core.AddRequest{Title: "child", Parent: epic.ShortID()})
	if len(child.Spaces) != 1 || child.Spaces[0] != "org-a" {
		t.Errorf("from parent item: %v", child.Spaces)
	}
	inFolder, _ := r.core.Add(ctx, core.AddRequest{Title: "in folder", Parent: "/code/work/gantry"})
	if len(inFolder.Spaces) != 1 || inFolder.Spaces[0] != "work" {
		t.Errorf("from folder: %v", inFolder.Spaces)
	}
	inRepo, _ := r.core.Add(ctx, core.AddRequest{Title: "in repo", Links: map[string]string{"repo": "/code/work/gantry"}})
	if len(inRepo.Spaces) != 1 || inRepo.Spaces[0] != "work" {
		t.Errorf("from repo link: %v", inRepo.Spaces)
	}
	own, _ := r.core.Add(ctx, core.AddRequest{Title: "own", Parent: epic.ShortID(), Spaces: []string{"personal"}})
	if len(own.Spaces) != 1 || own.Spaces[0] != "personal" {
		t.Errorf("override: %v", own.Spaces)
	}
}
