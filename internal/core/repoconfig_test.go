package core_test

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"herd/internal/core"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/store/fsstore"
	"herd/internal/store/multi"
)

func TestARepoTimeoutOverridesTheDefault(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) {
		o.TimeoutFor = func(repo string) time.Duration {
			if repo == "/code/fast" {
				return 4 * time.Hour
			}
			return 0
		}
	})
	ctx := t.Context()
	fast, _ := r.core.Add(ctx, core.AddRequest{Title: "fast repo task", Links: map[string]string{"repo": "/code/fast"}})
	slow, _ := r.core.Add(ctx, core.AddRequest{Title: "other task"})
	_, _ = r.core.Move(ctx, fast.ShortID(), lifecycle.Moving, "")
	_, _ = r.core.Move(ctx, slow.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(5 * time.Hour)
	moved, _ := r.core.Sweep(ctx)
	if len(moved) != 1 || moved[0].ID != fast.ID {
		t.Fatalf("moved = %v", moved)
	}
}

func TestItemsInARepoHerdFolderUseThatRepo(t *testing.T) {
	repo := t.TempDir()
	plans := filepath.Join(repo, ".herd", "plans")
	_ = os.MkdirAll(plans, 0o750)
	var store *multi.Store
	r := newRigWith(t, func(o *core.Options) {
		home, _ := fsstore.Open(filepath.Join(t.TempDir(), "items"))
		store = multi.New(t.Context(), home)
		o.Store = store
		o.TimeoutFor = func(r string) time.Duration {
			if r == repo {
				return time.Hour
			}
			return 0
		}
	})
	ctx := t.Context()
	plan, _ := item.New(r.clock, rand.Reader, item.Task, "repo plan")
	plan.State = lifecycle.Moving
	data, _ := item.Marshal(plan)
	_ = os.WriteFile(filepath.Join(plans, plan.FileName()), data, 0o600)
	if err := store.Sync([]string{repo}); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(2 * time.Hour)
	moved, err := r.core.Sweep(ctx)
	if err != nil || len(moved) != 1 {
		t.Fatalf("moved = %v, %v", moved, err)
	}
	// And the sweep wrote back into the repo's file, not into ~/.herd.
	if p, _ := store.Path(plan.ID); filepath.Dir(p) != plans {
		t.Fatalf("written to %s", p)
	}
}
