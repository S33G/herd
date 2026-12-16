package core_test

import (
	"strings"
	"testing"
	"time"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/lifecycle"
)

// nextEvent waits for the first event of kind on ch.
func nextEvent(t *testing.T, ch <-chan core.Event, kind core.EventKind) core.Event {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Kind == kind {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %s event", kind)
			return core.Event{}
		}
	}
}

func TestACommitOnItsBranchStartsACapturedTaskAndCanBeUndone(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API", Links: map[string]string{"repo": "/code/gantry", "branch": "feat/ops"}})
	events := r.core.Subscribe(ctx)
	ev := commitOn("/code/gantry", "feat/ops", r.clock.Now())
	ev.Subject = "add health check"
	if _, err := r.core.Record(ctx, ev); err != nil {
		t.Fatal(err)
	}
	got, _ := r.core.Get(ctx, it.ShortID())
	if got.State != lifecycle.Moving {
		t.Fatalf("state = %s, want moving", got.State)
	}
	if !strings.Contains(got.Breadcrumb, "feat/ops") || !strings.Contains(got.Breadcrumb, "add health check") {
		t.Fatalf("breadcrumb = %q", got.Breadcrumb)
	}
	started := nextEvent(t, events, core.ItemStarted)
	if started.ID != it.ID || started.From != lifecycle.Captured || started.Item.State != lifecycle.Moving ||
		started.Cause != "commit" || started.Branch != "feat/ops" || started.Repo != "/code/gantry" {
		t.Fatalf("started event = %+v", started)
	}

	back, err := r.core.Undo(ctx, it.ShortID())
	if err != nil || back.State != lifecycle.Captured {
		t.Fatalf("undo: %+v, %v", back, err)
	}
	if _, err := r.core.Undo(ctx, it.ShortID()); err == nil {
		t.Fatal("undid twice")
	}
}

func TestAPushRestartsATaskGoingCold(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API", Links: map[string]string{"repo": "/code/gantry", "branch": "feat/ops"}})
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(73 * time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 1 {
		t.Fatal("not swept")
	}
	push := contract.Event{Kind: contract.EventPush, Repo: "/code/gantry", Branch: "feat/ops", Time: r.clock.Now()}
	if _, err := r.core.Record(ctx, push); err != nil {
		t.Fatal(err)
	}
	got, _ := r.core.Get(ctx, it.ShortID())
	if got.State != lifecycle.Moving {
		t.Fatalf("state = %s", got.State)
	}
	back, err := r.core.Undo(ctx, it.ShortID())
	if err != nil || back.State != lifecycle.GoingCold {
		t.Fatalf("undo: %+v, %v", back, err)
	}
}

func TestWeakLinksAndSavesNeverStartATask(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	saved, _ := r.core.Add(ctx, core.AddRequest{Title: "Saved", Links: map[string]string{"worktree": "/code/wt"}})
	if _, err := r.core.Record(ctx, contract.Event{Kind: contract.EventSave, Repo: "/code/r", Path: "/code/wt/a.go", Time: r.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.core.Get(ctx, saved.ShortID()); got.State != lifecycle.Captured {
		t.Fatalf("a save started it: %s", got.State)
	}
	session := contract.Event{Kind: contract.EventSession, Tool: "claude", Repo: "/code/r", Worktree: "/code/wt", Time: r.clock.Now()}
	if _, err := r.core.Record(ctx, session); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.core.Get(ctx, saved.ShortID()); got.State != lifecycle.Captured {
		t.Fatalf("a session started it: %s", got.State)
	}
}

func TestParkedAndFinishedTasksStayPutWhenWorkArrives(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	parked, _ := r.core.Add(ctx, core.AddRequest{Title: "Parked", Links: map[string]string{"repo": "/code/r", "branch": "feat/p"}})
	_, _ = r.core.Move(ctx, parked.ShortID(), lifecycle.Parked, "")
	needs, _ := r.core.Add(ctx, core.AddRequest{Title: "Needs", Links: map[string]string{"repo": "/code/r", "branch": "feat/n"}})
	_, _ = r.core.Move(ctx, needs.ShortID(), lifecycle.Moving, "")
	_, _ = r.core.Move(ctx, needs.ShortID(), lifecycle.NeedsYou, "")
	for _, b := range []string{"feat/p", "feat/n"} {
		if _, err := r.core.Record(ctx, commitOn("/code/r", b, r.clock.Now())); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := r.core.Get(ctx, parked.ShortID()); got.State != lifecycle.Parked {
		t.Fatalf("parked moved to %s", got.State)
	}
	if got, _ := r.core.Get(ctx, needs.ShortID()); got.State != lifecycle.NeedsYou {
		t.Fatalf("needs you moved to %s", got.State)
	}
}

func TestStartingNeverOverwritesAHumanBreadcrumb(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API", Links: map[string]string{"repo": "/code/r", "branch": "feat/ops"}})
	_, _ = r.core.Edit(ctx, it.ShortID(), core.EditRequest{Breadcrumb: ptr("next: wire the routes")})
	_, _ = r.core.Record(ctx, commitOn("/code/r", "feat/ops", r.clock.Now()))
	got, _ := r.core.Get(ctx, it.ShortID())
	if got.State != lifecycle.Moving || got.Breadcrumb != "next: wire the routes" {
		t.Fatalf("got %s %q", got.State, got.Breadcrumb)
	}
}

func TestCommitsSwitchedOffDoNotStartATask(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.ActivityOn = func(s string) bool { return s != core.FromCommits } })
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API", Links: map[string]string{"repo": "/code/r", "branch": "feat/ops"}})
	_, _ = r.core.Record(ctx, commitOn("/code/r", "feat/ops", r.clock.Now()))
	if got, _ := r.core.Get(ctx, it.ShortID()); got.State != lifecycle.Captured {
		t.Fatalf("state = %s", got.State)
	}
}
