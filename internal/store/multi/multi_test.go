package multi_test

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/contract/contracttest"
	"herd/internal/item"
	"herd/internal/store/fsstore"
	"herd/internal/store/multi"
)

var clk = clock.NewFake(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))

func task(t *testing.T, title string) item.Item {
	t.Helper()
	it, err := item.New(clk, rand.Reader, item.Task, title)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func newStore(t *testing.T) (*multi.Store, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "items")
	p, err := fsstore.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	return multi.New(t.Context(), p), home
}

// repoWith makes a repo folder with a .herd/plans file holding it.
func repoWith(t *testing.T, items ...item.Item) string {
	t.Helper()
	repo := t.TempDir()
	plans := filepath.Join(repo, ".herd", "plans")
	if err := os.MkdirAll(plans, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		data, err := item.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(plans, it.FileName()), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return repo
}

func TestStorePassesTheContract(t *testing.T) {
	contracttest.Store(t, func(t *testing.T) contract.Store { s, _ := newStore(t); return s })
}

func TestItemsInARepoHerdFolderAreListedAndWatched(t *testing.T) {
	s, _ := newStore(t)
	ctx := t.Context()
	changes, _ := s.Watch(ctx)
	plan := task(t, "Ops API plan")
	repo := repoWith(t, plan)
	if err := s.Sync([]string{repo}); err != nil {
		t.Fatal(err)
	}
	select {
	case c := <-changes:
		if c.Op != contract.ChangePut || c.ID != plan.ID {
			t.Fatalf("change = %+v", c)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no change for the mounted item")
	}
	got, err := s.Get(ctx, plan.ID)
	if err != nil || got.Title != "Ops API plan" {
		t.Fatalf("get: %+v, %v", got, err)
	}
	if s.RepoOf(plan.ID) != repo {
		t.Fatalf("RepoOf = %q", s.RepoOf(plan.ID))
	}
	if all, _ := s.List(ctx, contract.Filter{}); len(all) != 1 {
		t.Fatalf("list = %v", all)
	}

	// A git pull that edits the file shows up on the next sync.
	plan.Title = "Ops API plan v2"
	data, _ := item.Marshal(plan)
	path, _ := s.Path(plan.ID)
	_ = os.WriteFile(path, data, 0o600)
	_ = s.Sync([]string{repo})
	if got, _ := s.Get(ctx, plan.ID); got.Title != "Ops API plan v2" {
		t.Fatalf("edit not picked up: %q", got.Title)
	}

	// Dropping the repo from the watch list drops its items.
	_ = s.Sync(nil)
	if _, err := s.Get(ctx, plan.ID); err == nil {
		t.Fatal("item from an unwatched repo still there")
	}
}

func TestReposWithoutAHerdFolderAreLeftAlone(t *testing.T) {
	s, _ := newStore(t)
	repo := t.TempDir()
	if err := s.Sync([]string{repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".herd")); !os.IsNotExist(err) {
		t.Fatal("a .herd folder was created")
	}
}

func TestEditsGoBackToTheFileTheItemCameFrom(t *testing.T) {
	s, home := newStore(t)
	ctx := t.Context()
	plan := task(t, "Repo plan")
	repo := repoWith(t, plan)
	_ = s.Sync([]string{repo})
	plan.Tags = []string{"edited"}
	if err := s.Put(ctx, plan); err != nil {
		t.Fatal(err)
	}
	if path, _ := s.Path(plan.ID); filepath.Dir(path) != filepath.Join(repo, ".herd", "plans") {
		t.Fatalf("written to %s", path)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Fatalf("copied into ~/.herd: %v", entries)
	}
}

func TestNewItemsGoToHerdHome(t *testing.T) {
	s, home := newStore(t)
	_ = s.Sync([]string{repoWith(t)})
	it := task(t, "new")
	if err := s.Put(t.Context(), it); err != nil {
		t.Fatal(err)
	}
	if path, _ := s.Path(it.ID); filepath.Dir(path) != home {
		t.Fatalf("written to %s", path)
	}
}

func TestPrivateAndAutoRecordedItemsNeverLandInARepo(t *testing.T) {
	for name, change := range map[string]func(*item.Item){
		"private": func(i *item.Item) { i.Private = true },
		"auto":    func(i *item.Item) { i.Origin = item.Auto },
	} {
		t.Run(name, func(t *testing.T) {
			s, home := newStore(t)
			ctx := t.Context()
			plan := task(t, "was in the repo")
			repo := repoWith(t, plan)
			_ = s.Sync([]string{repo})
			change(&plan)
			if err := s.Put(ctx, plan); err != nil {
				t.Fatal(err)
			}
			if path, _ := s.Path(plan.ID); filepath.Dir(path) != home {
				t.Fatalf("written to %s", path)
			}
			if entries, _ := os.ReadDir(filepath.Join(repo, ".herd", "plans")); len(entries) != 0 {
				t.Fatalf("left in the repo: %v", entries)
			}
			if all, _ := s.List(ctx, contract.Filter{}); len(all) != 1 {
				t.Fatalf("list = %v", all)
			}
		})
	}
}

func TestNotesFolderIsReadToo(t *testing.T) {
	s, _ := newStore(t)
	repo := t.TempDir()
	notes := filepath.Join(repo, ".herd", "notes")
	_ = os.MkdirAll(notes, 0o750)
	n, _ := item.New(clk, rand.Reader, item.Note, "why the cache exists")
	data, _ := item.Marshal(n)
	_ = os.WriteFile(filepath.Join(notes, n.FileName()), data, 0o600)
	_ = s.Sync([]string{repo})
	if _, err := s.Get(t.Context(), n.ID); err != nil {
		t.Fatal(err)
	}
}

func TestMoveToRepoPutsAKeptItemInItsHerdFolder(t *testing.T) {
	s, home := newStore(t)
	ctx := t.Context()
	repo := repoWith(t)
	if err := s.Sync([]string{repo}); err != nil {
		t.Fatal(err)
	}
	it := task(t, "Kept task")
	if err := s.Put(ctx, it); err != nil {
		t.Fatal(err)
	}
	moved, err := s.MoveToRepo(ctx, it.ID, repo)
	if err != nil || !moved {
		t.Fatalf("move = %v, %v", moved, err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".herd", "plans", it.FileName())); err != nil {
		t.Fatalf("not in the repo: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, it.FileName())); !os.IsNotExist(err) {
		t.Fatalf("still at home: %v", err)
	}
	if s.RepoOf(it.ID) != repo {
		t.Fatalf("repo of = %q", s.RepoOf(it.ID))
	}

	// A repo with no .herd folder: the item stays where it is.
	plain := t.TempDir()
	other := task(t, "Stays home")
	if err := s.Put(ctx, other); err != nil {
		t.Fatal(err)
	}
	if moved, err := s.MoveToRepo(ctx, other.ID, plain); err != nil || moved {
		t.Fatalf("plain repo move = %v, %v", moved, err)
	}

	// Auto-recorded items are never moved into a repo.
	auto := task(t, "Auto")
	auto.Origin = item.Auto
	if err := s.Put(ctx, auto); err != nil {
		t.Fatal(err)
	}
	if moved, _ := s.MoveToRepo(ctx, auto.ID, repo); moved {
		t.Fatal("moved an auto-recorded item into a repo")
	}
}

func TestAMoveIsNeverReportedAsARemove(t *testing.T) {
	s, _ := newStore(t)
	ctx := t.Context()
	repo := repoWith(t)
	if err := s.Sync([]string{repo}); err != nil {
		t.Fatal(err)
	}
	it := task(t, "Moving house")
	if err := s.Put(ctx, it); err != nil {
		t.Fatal(err)
	}
	ch, err := s.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if moved, err := s.MoveToRepo(ctx, it.ID, repo); err != nil || !moved {
		t.Fatalf("move = %v, %v", moved, err)
	}
	for range 2 { // one change from each folder
		if c := <-ch; c.Op != contract.ChangePut || c.ID != it.ID {
			t.Fatalf("change = %+v", c)
		}
	}
}
