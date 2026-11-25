package core_test

import (
	"testing"
	"time"

	"herd/internal/core"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

func TestQuietDoingTasksGoColdWithABreadcrumbAndCanBeUndone(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "quiet one"})
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Moving, "")

	r.clock.Advance(71 * time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 0 {
		t.Fatalf("swept early: %v", moved)
	}
	r.clock.Advance(2 * time.Hour)
	moved, err := r.core.Sweep(ctx)
	if err != nil || len(moved) != 1 {
		t.Fatalf("sweep: %v, %v", moved, err)
	}
	got, _ := r.core.Get(ctx, it.ShortID())
	if got.State != lifecycle.GoingCold || got.Breadcrumb == "" {
		t.Fatalf("after sweep: %+v", got)
	}

	back, err := r.core.Undo(ctx, it.ShortID())
	if err != nil || back.State != lifecycle.Moving {
		t.Fatalf("undo: %+v, %v", back, err)
	}
	r.clock.Advance(time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 0 {
		t.Fatal("undo didn't reset the timer")
	}
	if _, err := r.core.Undo(ctx, it.ShortID()); err == nil {
		t.Fatal("undid twice")
	}
}

func TestActivityKeepsATaskInDoing(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "busy one"})
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(70 * time.Hour)
	if err := r.core.Touch(ctx, it.ID, "commits", r.clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(70 * time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 0 {
		t.Fatal("swept despite recent activity")
	}
}

func TestHerdsOwnWritesAreNotActivity(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "edited by herd"})
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(70 * time.Hour)
	_, _ = r.core.Update(ctx, it.ShortID(), func(i *item.Item) error { i.Tags = []string{"x"}; return nil })
	r.clock.Advance(3 * time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 1 {
		t.Fatal("an edit through Herd kept the task in Doing")
	}
}

func TestPerTaskTimeoutWins(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "short fuse"})
	_, _ = r.core.Update(ctx, it.ShortID(), func(i *item.Item) error { i.DoingTimeout = item.Duration(4 * time.Hour); return nil })
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(5 * time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 1 {
		t.Fatal("per-task timeout ignored")
	}
}

func TestSwitchedOffActivitySourcesAreIgnored(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.ActivityOn = func(s string) bool { return s != "saves" } })
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "saves don't count"})
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(70 * time.Hour)
	_ = r.core.Touch(ctx, it.ID, "saves", r.clock.Now())
	r.clock.Advance(3 * time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 1 {
		t.Fatal("a switched-off source counted as activity")
	}
}

func TestBacklogIsNeverSwept(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	_, _ = r.core.Add(ctx, core.AddRequest{Title: "someday"})
	r.clock.Advance(365 * 24 * time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 0 {
		t.Fatal("a captured task was swept")
	}
}

func TestEntriesCarryLastActivity(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "x"})
	r.clock.Advance(time.Hour)
	_ = r.core.Touch(ctx, it.ID, "commits", r.clock.Now())
	es, err := r.core.Entries(ctx)
	if err != nil || len(es) != 1 || !es[0].LastActivity.Equal(r.clock.Now()) {
		t.Fatalf("entries %+v, %v", es, err)
	}
}
