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

func TestAutoMovesRememberWhereTheyWentAndUndoOnce(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	_ = db.RecordSweep(ctx, "A", lifecycle.Moving, t0)
	_ = db.RecordAutoMove(ctx, "B", lifecycle.Captured, lifecycle.Moving, t0)
	a, ok, err := db.TakeAutoMove(ctx, "A")
	if err != nil || !ok || a.From != lifecycle.Moving || a.To != lifecycle.GoingCold {
		t.Fatalf("sweep: %+v %v %v", a, ok, err)
	}
	b, ok, err := db.TakeAutoMove(ctx, "B")
	if err != nil || !ok || b.From != lifecycle.Captured || b.To != lifecycle.Moving {
		t.Fatalf("start: %+v %v %v", b, ok, err)
	}
	if _, ok, _ := db.TakeAutoMove(ctx, "B"); ok {
		t.Fatal("undo worked twice")
	}
}

func TestAutoBreadcrumbsAreRemembered(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	if _, ok, _ := db.AutoBreadcrumb(ctx, "A"); ok {
		t.Fatal("found one before writing")
	}
	_ = db.SetAutoBreadcrumb(ctx, "A", "on feat/x", t0)
	_ = db.SetAutoBreadcrumb(ctx, "A", "on feat/y", t0.Add(time.Hour))
	got, ok, err := db.AutoBreadcrumb(ctx, "A")
	if err != nil || !ok || got != "on feat/y" {
		t.Fatalf("got %q %v %v", got, ok, err)
	}
}

func TestMergeFinishesAreRememberedPerBranchHead(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	if done, err := db.FinishedByMerge(ctx, "A", "feat/x", "h1"); err != nil || done {
		t.Fatalf("before: %v %v", done, err)
	}
	if err := db.RecordMergeFinish(ctx, "A", "feat/x", "h1", t0); err != nil {
		t.Fatal(err)
	}
	if done, _ := db.FinishedByMerge(ctx, "A", "feat/x", "h1"); !done {
		t.Fatal("forgot the finish")
	}
	for _, tc := range [][3]string{{"B", "feat/x", "h1"}, {"A", "feat/y", "h1"}, {"A", "feat/x", "h2"}} {
		if done, _ := db.FinishedByMerge(ctx, tc[0], tc[1], tc[2]); done {
			t.Fatalf("%v counted as finished", tc)
		}
	}
	_ = db.RecordMergeFinish(ctx, "A", "feat/x", "h2", t0.Add(time.Hour))
	if done, _ := db.FinishedByMerge(ctx, "A", "feat/x", "h2"); !done {
		t.Fatal("a later merge wasn't remembered")
	}
}
