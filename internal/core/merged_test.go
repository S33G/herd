package core_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"herd/internal/core"
	"herd/internal/git"
	"herd/internal/lifecycle"
)

// mergeRepo is a repo whose branches, merges and first-parent line a test
// can change between sweeps.
type mergeRepo struct {
	mu       sync.Mutex
	heads    map[string]string // local branch name to head
	merged   []string          // branches merged into the trunk
	sideline map[string]bool   // heads that reached the trunk through a merge commit
}

func (m *mergeRepo) set(f func(*mergeRepo)) { m.mu.Lock(); defer m.mu.Unlock(); f(m) }

func (m *mergeRepo) Snapshot(context.Context) (git.Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := git.Snapshot{Path: "/code/ops", Branch: "main"}
	for name, head := range m.heads {
		s.Branches = append(s.Branches, git.Branch{Name: name, Head: head})
	}
	return s, nil
}

func (m *mergeRepo) Commits(context.Context, []string, []string, int) ([]git.Commit, error) {
	return nil, nil
}

func (m *mergeRepo) Changes(context.Context) ([]git.Change, error) { return nil, nil }

func (m *mergeRepo) Merged(_ context.Context, into string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string{into}, m.merged...), nil
}

func (m *mergeRepo) OnFirstParent(_ context.Context, _, commit string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.sideline[commit], nil
}

// mergeRig is a rig whose repos are all repo.
func mergeRig(t *testing.T, repo *mergeRepo, tweak func(*core.Options)) rig {
	t.Helper()
	return newRigWith(t, func(o *core.Options) {
		o.OpenRepo = func(context.Context, string) (core.RepoReader, error) { return repo, nil }
		if tweak != nil {
			tweak(o)
		}
	})
}

// merged is a repo where feat/ops was merged into main with a merge commit.
func merged() *mergeRepo {
	return &mergeRepo{
		heads:    map[string]string{"main": "m2", "feat/ops": "f1"},
		merged:   []string{"feat/ops"},
		sideline: map[string]bool{"f1": true},
	}
}

func movingTask(t *testing.T, r rig, title string, links map[string]string) string {
	t.Helper()
	it, err := r.core.Add(t.Context(), core.AddRequest{Title: title, Links: links})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.core.Move(t.Context(), it.ShortID(), lifecycle.Moving, ""); err != nil {
		t.Fatal(err)
	}
	return it.ShortID()
}

func stateOf(t *testing.T, r rig, ref string) lifecycle.State {
	t.Helper()
	got, err := r.core.Get(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	return got.State
}

func TestAMergedBranchFinishesItsTaskOnceAndCanBeUndone(t *testing.T) {
	repo := merged()
	r := mergeRig(t, repo, nil)
	ctx := t.Context()
	ref := movingTask(t, r, "Ops API", map[string]string{"repo": "/code/ops", "branch": "feat/ops"})
	events := r.core.Subscribe(ctx)
	r.clock.Advance(73 * time.Hour) // quiet too: finishing wins over going cold

	moved, err := r.core.Sweep(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) != 0 {
		t.Fatalf("a finished task went cold too: %+v", moved)
	}
	got, _ := r.core.Get(ctx, ref)
	if got.State != lifecycle.Done || got.Breadcrumb != "merged into main" {
		t.Fatalf("got %s %q, want done with a breadcrumb", got.State, got.Breadcrumb)
	}
	ev := nextEvent(t, events, core.ItemFinished)
	if ev.ID != got.ID || ev.From != lifecycle.Moving || ev.Item.State != lifecycle.Done ||
		ev.Cause != "merged" || ev.Branch != "feat/ops" || ev.Repo != "/code/ops" {
		t.Fatalf("finished event = %+v", ev)
	}

	back, err := r.core.Undo(ctx, ref)
	if err != nil || back.State != lifecycle.Moving {
		t.Fatalf("undo: %+v, %v", back, err)
	}
	// The same merge never finishes it again: the person said no.
	for range 3 {
		r.clock.Advance(time.Minute)
		if _, err := r.core.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if s := stateOf(t, r, ref); s != lifecycle.Moving {
			t.Fatalf("the same merge moved it again, to %s", s)
		}
	}

	// More work on the branch, merged again, is a new merge.
	repo.set(func(m *mergeRepo) { m.heads["feat/ops"], m.heads["main"], m.sideline["f2"] = "f2", "m3", true })
	if _, err := r.core.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if s := stateOf(t, r, ref); s != lifecycle.Done {
		t.Fatalf("a new merge left it %s", s)
	}
}

func TestABranchThatNeverLeftMainIsNotMerged(t *testing.T) {
	repo := &mergeRepo{
		// fresh was just made from main; behind was made from main and
		// main has moved on. Both are "merged" to git, but have no work.
		heads:  map[string]string{"main": "m2", "fresh": "m2", "behind": "m1"},
		merged: []string{"fresh", "behind"},
	}
	r := mergeRig(t, repo, nil)
	ctx := t.Context()
	fresh := movingTask(t, r, "Fresh", map[string]string{"repo": "/code/ops", "branch": "fresh"})
	behind := movingTask(t, r, "Behind", map[string]string{"repo": "/code/ops", "branch": "behind"})
	if _, err := r.core.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{fresh, behind} {
		if s := stateOf(t, r, ref); s != lifecycle.Moving {
			t.Fatalf("%s finished with no work of its own: %s", ref, s)
		}
	}
}

func TestMergesLeaveOtherTasksAlone(t *testing.T) {
	repo := merged()
	repo.heads["develop"] = "d1"
	repo.merged = append(repo.merged, "develop")
	repo.sideline["d1"] = true
	r := mergeRig(t, repo, nil)
	ctx := t.Context()
	links := func(branch string) map[string]string {
		return map[string]string{"repo": "/code/ops", "branch": branch}
	}
	captured, _ := r.core.Add(ctx, core.AddRequest{Title: "Captured", Links: links("feat/ops")})
	p, _ := r.core.Add(ctx, core.AddRequest{Title: "Parked", Links: links("feat/ops")})
	parked := p.ShortID()
	if _, err := r.core.Move(ctx, parked, lifecycle.Parked, ""); err != nil {
		t.Fatal(err)
	}
	needs := movingTask(t, r, "Needs you", links("feat/ops"))
	if _, err := r.core.Move(ctx, needs, lifecycle.NeedsYou, ""); err != nil {
		t.Fatal(err)
	}
	long := movingTask(t, r, "Long-lived", links("develop"))
	onMain := movingTask(t, r, "On main", links("main"))
	deleted := movingTask(t, r, "Deleted", links("feat/deleted"))
	noRepo := movingTask(t, r, "No repo", map[string]string{"branch": "feat/ops"})
	if _, err := r.core.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[string]lifecycle.State{
		captured.ShortID(): lifecycle.Captured, parked: lifecycle.Parked, needs: lifecycle.NeedsYou,
		long: lifecycle.Moving, onMain: lifecycle.Moving, deleted: lifecycle.Moving, noRepo: lifecycle.Moving,
	}
	for ref, s := range want {
		if got := stateOf(t, r, ref); got != s {
			t.Errorf("%s is %s, want %s", ref, got, s)
		}
	}
}

func TestMergesNeedATrunkAndCommitsSwitchedOn(t *testing.T) {
	noTrunk := merged()
	noTrunk.heads = map[string]string{"develop": "m2", "feat/ops": "f1"}
	for name, rg := range map[string]rig{
		"no trunk":     mergeRig(t, noTrunk, nil),
		"commits off":  mergeRig(t, merged(), func(o *core.Options) { o.ActivityOn = func(s string) bool { return s != core.FromCommits } }),
		"repos unread": newRig(t),
	} {
		ref := movingTask(t, rg, "Ops API", map[string]string{"repo": "/code/ops", "branch": "feat/ops"})
		if _, err := rg.core.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		if s := stateOf(t, rg, ref); s != lifecycle.Moving {
			t.Errorf("%s: finished (%s)", name, s)
		}
	}
}

func TestFinishingNeverOverwritesAHumanBreadcrumb(t *testing.T) {
	r := mergeRig(t, merged(), nil)
	ctx := t.Context()
	ref := movingTask(t, r, "Ops API", map[string]string{"repo": "/code/ops", "branch": "feat/ops"})
	_, _ = r.core.Edit(ctx, ref, core.EditRequest{Breadcrumb: ptr("ship notes to Sam")})
	_, _ = r.core.Sweep(ctx)
	got, _ := r.core.Get(ctx, ref)
	if got.State != lifecycle.Done || got.Breadcrumb != "ship notes to Sam" {
		t.Fatalf("got %s %q", got.State, got.Breadcrumb)
	}
}

func TestFinishingReplacesHerdsOwnBreadcrumb(t *testing.T) {
	r := mergeRig(t, merged(), nil)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API", Links: map[string]string{"repo": "/code/ops", "branch": "feat/ops"}})
	// A commit starts it, and Herd writes a breadcrumb saying so.
	if _, err := r.core.Record(ctx, commitOn("/code/ops", "feat/ops", r.clock.Now())); err != nil {
		t.Fatal(err)
	}
	_, _ = r.core.Sweep(ctx)
	got, _ := r.core.Get(ctx, it.ShortID())
	if got.State != lifecycle.Done || got.Breadcrumb != "merged into main" {
		t.Fatalf("got %s %q", got.State, got.Breadcrumb)
	}
}
