package core_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"herd/internal/core"
	"herd/internal/git"
	"herd/internal/item"
)

type fakeRepo struct{ snap git.Snapshot }

func (f fakeRepo) Snapshot(context.Context) (git.Snapshot, error) { return f.snap, nil }
func (f fakeRepo) Commits(_ context.Context, tips, _ []string, limit int) ([]git.Commit, error) {
	if tips[0] != "feat/ops" {
		return nil, errors.New("wrong tip " + tips[0])
	}
	cs := []git.Commit{{Hash: "c3", Subject: "routes"}, {Hash: "c2", Subject: "models"}, {Hash: "c1", Subject: "skeleton"}}
	return cs[:min(limit, len(cs))], nil
}

func (f fakeRepo) Changes(context.Context) ([]git.Change, error) {
	return []git.Change{{Code: "M", Path: "api/routes.go"}}, nil
}

func (f fakeRepo) Merged(context.Context, string) ([]string, error) { return nil, nil }

func (f fakeRepo) OnFirstParent(context.Context, string, string) (bool, error) { return true, nil }

func TestResumeIsOffUntilSwitchedOn(t *testing.T) {
	r := newRig(t)
	it, _ := r.core.Add(t.Context(), core.AddRequest{Title: "x"})
	var off *core.ModuleOffError
	if _, err := r.core.Resume(t.Context(), it.ShortID()); !errors.As(err, &off) || off.Key != "session_resume" {
		t.Fatalf("got %v", err)
	}
}

func TestResumeGathersWhereYouLeftOff(t *testing.T) {
	var opened string
	r := newRigWith(t, func(o *core.Options) {
		o.SessionResume = true
		o.OpenRepo = func(_ context.Context, path string) (core.RepoReader, error) {
			opened = path
			return fakeRepo{snap: git.Snapshot{Path: "/code/ops", Branch: "main", Worktrees: []git.Worktree{
				{Path: "/code/ops", Branch: "main"}, {Path: "/code/ops-wt", Branch: "feat/ops"},
			}}}, nil
		}
	})
	ctx := t.Context()
	task, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API", Links: map[string]string{"repo": "/code/ops", "branch": "feat/ops"}})
	_, _ = r.core.Edit(ctx, task.ShortID(), core.EditRequest{Breadcrumb: ptr("routes half done")})
	_, _ = r.core.Add(ctx, core.AddRequest{Type: item.Note, Title: "older note", Parent: task.ShortID()})
	r.clock.Advance(time.Hour)
	_, _ = r.core.Add(ctx, core.AddRequest{Type: item.Note, Title: "use chi, not gin", Parent: task.ShortID()})

	got, err := r.core.Resume(ctx, task.ShortID())
	if err != nil {
		t.Fatal(err)
	}
	if got.Breadcrumb != "routes half done" || got.Branch != "feat/ops" || got.Worktree != "/code/ops-wt" || opened != "/code/ops-wt" {
		t.Fatalf("resume = %+v (opened %s)", got, opened)
	}
	if len(got.Commits) != 3 || got.Commits[0].Subject != "routes" {
		t.Fatalf("commits = %+v", got.Commits)
	}
	if len(got.Changes) != 1 || got.Changes[0].Path != "api/routes.go" {
		t.Fatalf("changes = %+v", got.Changes)
	}
	if got.LastNote == nil || got.LastNote.Title != "use chi, not gin" {
		t.Fatalf("last note = %+v", got.LastNote)
	}
}

func TestResumeWorksWithNoRepo(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.SessionResume = true })
	task, _ := r.core.Add(t.Context(), core.AddRequest{Title: "Plan the trip"})
	got, err := r.core.Resume(t.Context(), task.ShortID())
	if err != nil || got.Task.ID != task.ID || got.Commits != nil {
		t.Fatalf("resume = %+v %v", got, err)
	}
}
