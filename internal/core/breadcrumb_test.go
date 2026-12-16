package core_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"herd/internal/core"
	"herd/internal/git"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

func crumbRig(t *testing.T) rig {
	t.Helper()
	return newRigWith(t, func(o *core.Options) {
		o.OpenRepo = func(context.Context, string) (core.RepoReader, error) {
			return fakeRepo{snap: git.Snapshot{Path: "/code/ops", Branch: "main", Worktrees: []git.Worktree{
				{Path: "/code/ops", Branch: "main"}, {Path: "/code/ops-wt", Branch: "feat/ops"},
			}}}, nil
		}
	})
}

func TestASweptTaskGetsABreadcrumbOfWhereItGotTo(t *testing.T) {
	r := crumbRig(t)
	ctx := t.Context()
	task, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API", Links: map[string]string{"repo": "/code/ops", "branch": "feat/ops"}})
	_, _ = r.core.Add(ctx, core.AddRequest{Type: item.Note, Title: "use chi, not gin", Parent: task.ShortID()})
	_, _ = r.core.Move(ctx, task.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(73 * time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 1 {
		t.Fatal("not swept")
	}
	got, _ := r.core.Get(ctx, task.ShortID())
	want := `on feat/ops · last commit "routes" · 1 file uncommitted · note: use chi, not gin`
	if got.Breadcrumb != want {
		t.Fatalf("breadcrumb = %q, want %q", got.Breadcrumb, want)
	}

	// Back to work, a new note, and quiet again: Herd's breadcrumb is refreshed.
	_, _ = r.core.Undo(ctx, task.ShortID())
	r.clock.Advance(time.Hour)
	_, _ = r.core.Add(ctx, core.AddRequest{Type: item.Note, Title: "routes done, tests next", Parent: task.ShortID()})
	r.clock.Advance(73 * time.Hour)
	_, _ = r.core.Sweep(ctx)
	got, _ = r.core.Get(ctx, task.ShortID())
	if !strings.HasSuffix(got.Breadcrumb, "note: routes done, tests next") {
		t.Fatalf("breadcrumb not refreshed: %q", got.Breadcrumb)
	}
}

func TestASweepNeverOverwritesAHumanBreadcrumb(t *testing.T) {
	r := crumbRig(t)
	ctx := t.Context()
	task, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API", Links: map[string]string{"repo": "/code/ops", "branch": "feat/ops"}})
	_, _ = r.core.Move(ctx, task.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(73 * time.Hour)
	_, _ = r.core.Sweep(ctx)
	_, _ = r.core.Edit(ctx, task.ShortID(), core.EditRequest{Breadcrumb: ptr("next: run tests")})
	_, _ = r.core.Move(ctx, task.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(73 * time.Hour)
	_, _ = r.core.Sweep(ctx)
	got, _ := r.core.Get(ctx, task.ShortID())
	if got.State != lifecycle.GoingCold || got.Breadcrumb != "next: run tests" {
		t.Fatalf("got %s %q", got.State, got.Breadcrumb)
	}
}

func TestABreadcrumbWithNothingToGoOnSaysWhenItWentQuiet(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	task, _ := r.core.Add(ctx, core.AddRequest{Title: "Plan the trip"})
	_, _ = r.core.Move(ctx, task.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(73 * time.Hour)
	_, _ = r.core.Sweep(ctx)
	got, _ := r.core.Get(ctx, task.ShortID())
	if got.Breadcrumb != "quiet since 24 Nov 09:00" {
		t.Fatalf("breadcrumb = %q", got.Breadcrumb)
	}
}
