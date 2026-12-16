package core_test

import (
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/lifecycle"
	"herd/internal/linker"
	"herd/internal/store/fsstore"
)

func commitOn(repo, branch string, at time.Time) contract.Event {
	return contract.Event{Kind: contract.EventCommit, Source: "git", Repo: repo, Branch: branch, Commit: "a1", Subject: "work", Time: at}
}

func TestACommitOnANamedBranchTouchesAndLinksTheTask(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API skeleton"})
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(70 * time.Hour)
	got, err := r.core.Record(ctx, commitOn("/code/gantry", "feat/ops-api-skeleton", r.clock.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if got.Item == nil || got.Item.ID != it.ID || got.Rule != linker.BranchName || got.LooseEnd != "" {
		t.Fatalf("recorded = %+v", got)
	}
	linked, _ := r.core.Get(ctx, it.ShortID())
	if linked.Links["branch"] != "feat/ops-api-skeleton" || linked.Links["repo"] != "/code/gantry" {
		t.Fatalf("links = %v", linked.Links)
	}
	// The commit counts as activity, so the sweep leaves it alone.
	r.clock.Advance(3 * time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 0 {
		t.Fatal("a commit didn't keep the task in Doing")
	}
}

func TestAutomaticLinksNeverReplaceHandMadeOnes(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API skeleton", Links: map[string]string{"repo": "/code/gantry", "branch": "mine"}})
	_, _ = r.core.Record(ctx, commitOn("/code/gantry", "spike-ops-api-skeleton", r.clock.Now()))
	got, _ := r.core.Get(ctx, it.ShortID())
	if got.Links["branch"] != "mine" {
		t.Fatalf("hand-made branch link replaced: %v", got.Links)
	}
}

func TestRepoFocusTouchesWithoutLinkingTheBranch(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Benchmark", Links: map[string]string{"repo": "/code/lab"}})
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Moving, "")
	got, _ := r.core.Record(ctx, commitOn("/code/lab", "main", r.clock.Now()))
	if got.Rule != linker.RepoFocus {
		t.Fatalf("recorded = %+v", got)
	}
	after, _ := r.core.Get(ctx, it.ShortID())
	if after.Links["branch"] != "" {
		t.Fatalf("repo focus linked a branch: %v", after.Links)
	}
}

func TestUnlinkedWorkBecomesALooseEndUntilItIsLinked(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	got, err := r.core.Record(ctx, commitOn("/code/x", "try-thing", r.clock.Now()))
	if err != nil || got.Item != nil || got.LooseEnd == "" {
		t.Fatalf("recorded = %+v, %v", got, err)
	}
	les, _ := r.core.LooseEnds(ctx)
	if len(les) != 1 || les[0].Branch != "try-thing" || les[0].Subject != "work" {
		t.Fatalf("loose ends = %+v", les)
	}
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Try the thing"})
	linked, err := r.core.LinkLooseEnd(ctx, les[0].ID, it.ShortID())
	if err != nil {
		t.Fatal(err)
	}
	if linked.Links["repo"] != "/code/x" || linked.Links["branch"] != "try-thing" {
		t.Fatalf("links = %v", linked.Links)
	}
	if les, _ := r.core.LooseEnds(ctx); len(les) != 0 {
		t.Fatalf("linked loose end still listed: %+v", les)
	}
	// Later work on that branch now goes straight to the task.
	if got, _ := r.core.Record(ctx, commitOn("/code/x", "try-thing", r.clock.Now())); got.Item == nil || got.Item.ID != it.ID {
		t.Fatalf("later commit = %+v", got)
	}
}

func TestDismissALooseEnd(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	got, _ := r.core.Record(ctx, commitOn("/code/x", "junk", r.clock.Now()))
	if err := r.core.DismissLooseEnd(ctx, got.LooseEnd); err != nil {
		t.Fatal(err)
	}
	if err := r.core.DismissLooseEnd(ctx, got.LooseEnd+"0"); err == nil {
		t.Fatal("dismissed an unknown loose end")
	}
	if les, _ := r.core.LooseEnds(ctx); len(les) != 0 {
		t.Fatalf("got %+v", les)
	}
}

func TestEventsHerdDoesntTrackAreIgnored(t *testing.T) {
	r := newRig(t)
	got, err := r.core.Record(t.Context(), contract.Event{Kind: contract.EventKind("weather"), Title: "x"})
	if err != nil || got.Item != nil || got.LooseEnd != "" {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestUnlinkedSavesAreNotLooseEnds(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	got, err := r.core.Record(ctx, contract.Event{Kind: contract.EventSave, Repo: "/code/x", Path: "/code/x/a.go", Time: r.clock.Now()})
	if err != nil || got.LooseEnd != "" || got.Item != nil {
		t.Fatalf("recorded = %+v %v", got, err)
	}
	if les, _ := r.core.LooseEnds(ctx); len(les) != 0 {
		t.Fatalf("a save became a loose end: %+v", les)
	}
}

// repoStore is a store whose items all live in one repo's .herd folder.
type repoStore struct {
	*fsstore.Dir
	repo string
}

func (s repoStore) RepoOf(ulid.ULID) string { return s.repo }

func TestATaskInARepoFolderGetsThatRepoBranchWork(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.Store = repoStore{Dir: o.Store.(*fsstore.Dir), repo: "/code/gantry"} })
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops", Links: map[string]string{"branch": "feat/ops"}})
	got, err := r.core.Record(ctx, commitOn("/code/gantry", "feat/ops", r.clock.Now()))
	if err != nil || got.Item == nil || got.Item.ID != it.ID || got.Rule != linker.BranchLink {
		t.Fatalf("recorded = %+v, %v", got, err)
	}
}
