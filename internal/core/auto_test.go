package core_test

import (
	"errors"
	"testing"
	"time"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

func autoRig(t *testing.T) rig {
	t.Helper()
	return newRigWith(t, func(o *core.Options) { o.AutoRecord = true })
}

func branchOn(repo, branch string) contract.Event {
	return contract.Event{Kind: contract.EventBranchCreated, Source: "git", Repo: repo, Branch: branch}
}

func TestANewBranchWithNoTaskIsRecordedOnce(t *testing.T) {
	r := autoRig(t)
	ctx := t.Context()
	got, err := r.core.Record(ctx, branchOn("/code/r", "feat/ops-api"))
	if err != nil || got.Item == nil || !got.Auto || got.LooseEnd != "" {
		t.Fatalf("recorded = %+v, %v", got, err)
	}
	it := *got.Item
	if it.Title != "Ops api" || it.Origin != item.Auto || it.State != lifecycle.Moving ||
		it.Links["repo"] != "/code/r" || it.Links["branch"] != "feat/ops-api" || it.Author != "tool:herd" {
		t.Fatalf("auto task = %+v", it)
	}
	// Commits on the branch now go to it, and the same branch is never
	// recorded twice.
	if c, _ := r.core.Record(ctx, commitOn("/code/r", "feat/ops-api", r.clock.Now())); c.Item == nil || c.Item.ID != it.ID {
		t.Fatalf("commit = %+v", c)
	}
	if again, _ := r.core.Record(ctx, branchOn("/code/r", "feat/ops-api")); again.Auto && again.Item != nil && again.Item.ID != it.ID {
		t.Fatalf("recorded twice: %+v", again)
	}
	pending, _ := r.core.AutoTasks(ctx)
	if len(pending) != 1 || pending[0].ID != it.ID {
		t.Fatalf("pending = %v", pending)
	}
}

func TestWithTheModuleOffUnlinkedWorkStaysALooseEnd(t *testing.T) {
	r := newRig(t)
	got, _ := r.core.Record(t.Context(), branchOn("/code/r", "feat/ops-api"))
	if got.Item != nil || got.LooseEnd == "" {
		t.Fatalf("recorded = %+v", got)
	}
}

func TestASimilarTaskIsLinkedInsteadOfDuplicated(t *testing.T) {
	r := autoRig(t)
	ctx := t.Context()
	mine, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API"})
	got, _ := r.core.Record(ctx, branchOn("/code/r", "feat/ops-api"))
	if got.Item == nil || got.Item.ID != mine.ID || got.Item.Origin != item.Manual {
		t.Fatalf("recorded = %+v", got)
	}
	if got.Item.Links["branch"] != "feat/ops-api" {
		t.Fatalf("links = %v", got.Item.Links)
	}
	if pending, _ := r.core.AutoTasks(ctx); len(pending) != 0 {
		t.Fatalf("made a duplicate: %v", pending)
	}
}

func TestAPushWithNoTaskIsAWin(t *testing.T) {
	r := autoRig(t)
	ctx := t.Context()
	ev := contract.Event{Kind: contract.EventPush, Repo: "/code/r", Branch: "main", Commit: "c1", Subject: "Fix the login loop", Time: r.clock.Now()}
	got, _ := r.core.Record(ctx, ev)
	if got.Item == nil || got.Item.State != lifecycle.Done || got.Item.Title != "Fix the login loop" {
		t.Fatalf("recorded = %+v", got)
	}
	if d, _ := r.core.Digest(ctx, ""); d.Win != "Win: Fix the login loop is done." {
		t.Fatalf("digest win = %q", d.Win)
	}
}

func TestDiscoveryDoesNotCreateSetupTasks(t *testing.T) {
	found := []string{"/code/a"}
	r := newRigWith(t, func(o *core.Options) {
		o.AutoRecord = true
		o.FindRepos = func() ([]string, error) { return found, nil }
	})
	ctx := t.Context()
	if _, err := r.core.DiscoverRepos(ctx); err != nil {
		t.Fatal(err)
	}
	if pending, _ := r.core.AutoTasks(ctx); len(pending) != 0 {
		t.Fatalf("the first scan recorded %v", pending)
	}
	found = append(found, "/code/gantry-ops")
	scan, err := r.core.DiscoverRepos(ctx)
	if err != nil || len(scan.Added) != 1 || scan.Added[0] != "/code/gantry-ops" {
		t.Fatalf("rescan = %+v, %v", scan, err)
	}
	if pending, err := r.core.AutoTasks(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("rescan recorded %v, %v", pending, err)
	}
	if ends, err := r.core.LooseEnds(ctx); err != nil || len(ends) != 0 {
		t.Fatalf("discovery left loose ends: %v, %v", ends, err)
	}
}

func TestKeepAndDismiss(t *testing.T) {
	r := autoRig(t)
	ctx := t.Context()
	a, _ := r.core.Record(ctx, branchOn("/code/r", "feat/keep-me"))
	b, _ := r.core.Record(ctx, branchOn("/code/r", "feat/not-this"))

	kept, err := r.core.KeepAuto(ctx, a.Item.ShortID())
	if err != nil || kept.Origin != item.Manual {
		t.Fatalf("keep = %+v, %v", kept, err)
	}
	if err := r.core.DismissAuto(ctx, b.Item.ShortID()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.core.Get(ctx, b.Item.ShortID()); err == nil {
		t.Fatal("dismissed task still there")
	}
	// Dismissed means gone: the same branch is never recorded again.
	again, _ := r.core.Record(ctx, branchOn("/code/r", "feat/not-this"))
	if again.Item != nil || again.LooseEnd != "" {
		t.Fatalf("dismissed branch came back: %+v", again)
	}
	if pending, _ := r.core.AutoTasks(ctx); len(pending) != 0 {
		t.Fatalf("pending = %v", pending)
	}
	// Only auto-recorded tasks can be dismissed or kept.
	if err := r.core.DismissAuto(ctx, kept.ShortID()); !errors.Is(err, core.ErrNotAuto) {
		t.Fatalf("dismiss a kept task = %v", err)
	}
	if _, err := r.core.KeepAuto(ctx, kept.ShortID()); !errors.Is(err, core.ErrNotAuto) {
		t.Fatalf("keep twice = %v", err)
	}
}

func TestDismissAutoPublishesRemovedEvent(t *testing.T) {
	r := autoRig(t)
	ctx := t.Context()
	rec, _ := r.core.Record(ctx, branchOn("/code/r", "feat/dismiss-event"))
	events := r.core.Subscribe(ctx)
	if err := r.core.DismissAuto(ctx, rec.Item.ShortID()); err != nil {
		t.Fatal(err)
	}
	// The store's change feed announces the removal; earlier changes may
	// still be on their way, so skip them.
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Kind != core.ItemRemoved {
				continue
			}
			if ev.ID != rec.Item.ID {
				t.Fatalf("got %+v, want item.removed for %s", ev, rec.Item.ID)
			}
			return
		case <-deadline:
			t.Fatal("no item.removed event after DismissAuto")
		}
	}
}
