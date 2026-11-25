package state_test

import (
	"path/filepath"
	"testing"
	"time"

	"herd/internal/lifecycle"
	"herd/internal/state"
)

func open(t *testing.T) *state.DB {
	t.Helper()
	db, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func TestActivityKeepsTheLatestTime(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	if _, ok, _ := db.LastActivity(ctx, "A"); ok {
		t.Fatal("activity before any was recorded")
	}
	_ = db.Touch(ctx, "A", t0.Add(time.Hour), "commit")
	_ = db.Touch(ctx, "A", t0, "save") // older, out of order
	got, ok, err := db.LastActivity(ctx, "A")
	if err != nil || !ok || !got.Equal(t0.Add(time.Hour)) {
		t.Fatalf("got %v %v %v", got, ok, err)
	}
	all, _ := db.AllActivity(ctx)
	if !all["A"].Equal(t0.Add(time.Hour)) || len(all) != 1 {
		t.Fatalf("all = %v", all)
	}
}

func TestSweepsCanBeUndoneOnce(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	_ = db.RecordSweep(ctx, "A", lifecycle.NeedsYou, t0)
	prev, ok, err := db.TakeSweep(ctx, "A")
	if err != nil || !ok || prev != lifecycle.NeedsYou {
		t.Fatalf("got %v %v %v", prev, ok, err)
	}
	if _, ok, _ := db.TakeSweep(ctx, "A"); ok {
		t.Fatal("undo worked twice")
	}
}

func TestStateSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, _ := state.Open(path)
	_ = db.Touch(t.Context(), "A", t0, "commit")
	_ = db.Close()
	db, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck // test
	if _, ok, _ := db.LastActivity(t.Context(), "A"); !ok {
		t.Fatal("activity lost on reopen")
	}
}
