package fsstore_test

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/contract/contracttest"
	"herd/internal/item"
	"herd/internal/store/fsstore"
)

func open(t *testing.T, dir string) *fsstore.Dir {
	t.Helper()
	s, err := fsstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDirPassesStoreContract(t *testing.T) {
	contracttest.Store(t, func(t *testing.T) contract.Store { return open(t, t.TempDir()) })
}

var n byte

func newTask(t *testing.T, title string) item.Item {
	t.Helper()
	n++
	it, err := item.New(clock.NewFake(time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)), bytes.NewReader(bytes.Repeat([]byte{n}, 16)), item.Task, title)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestPutWritesOneReadableFileNamedAfterTheTitle(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	it := newTask(t, "Price tracker spike")
	if err := s.Put(t.Context(), it); err != nil {
		t.Fatal(err)
	}
	got := files(t, dir)
	if len(got) != 1 || got[0] != it.FileName() {
		t.Fatalf("files = %v, want [%s]", got, it.FileName())
	}
	data, _ := os.ReadFile(filepath.Join(dir, it.FileName()))
	if !strings.Contains(string(data), "title: Price tracker spike") {
		t.Fatalf("file content:\n%s", data)
	}
}

func TestRenamingAnItemMovesItsFile(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	it := newTask(t, "Old name")
	_ = s.Put(t.Context(), it)
	it.Title = "New name"
	if err := s.Put(t.Context(), it); err != nil {
		t.Fatal(err)
	}
	if got := files(t, dir); len(got) != 1 || !strings.HasPrefix(got[0], "new-name--") {
		t.Fatalf("files = %v", got)
	}
}

func TestReopenReadsExistingFiles(t *testing.T) {
	dir := t.TempDir()
	it := newTask(t, "Persisted")
	_ = open(t, dir).Put(t.Context(), it)

	got, err := open(t, dir).Get(t.Context(), it.ID)
	if err != nil || got.Title != "Persisted" {
		t.Fatalf("got %q, %v", got.Title, err)
	}
}

func TestRescanPicksUpExternalEditsAndReportsThem(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	it := newTask(t, "Edited by hand")
	_ = s.Put(t.Context(), it)
	ch, _ := s.Watch(t.Context())

	path := filepath.Join(dir, it.FileName())
	data, _ := os.ReadFile(path)
	_ = os.WriteFile(path, bytes.Replace(data, []byte("Edited by hand"), []byte("Edited in vim"), 1), 0o644)
	extra := newTask(t, "Dropped in from git pull")
	raw, _ := item.Marshal(extra)
	_ = os.WriteFile(filepath.Join(dir, extra.FileName()), raw, 0o644)

	if err := s.Rescan(); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(t.Context(), it.ID)
	if got.Title != "Edited in vim" {
		t.Errorf("title = %q", got.Title)
	}
	if _, err := s.Get(t.Context(), extra.ID); err != nil {
		t.Errorf("new file not picked up: %v", err)
	}
	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case c := <-ch:
			seen[c.ID.String()] = true
		case <-time.After(time.Second):
			t.Fatalf("saw %d changes, want 2", len(seen))
		}
	}

	_ = os.Remove(filepath.Join(dir, extra.FileName()))
	_ = s.Rescan()
	if _, err := s.Get(t.Context(), extra.ID); err == nil {
		t.Error("deleted file still present after rescan")
	}
}

func TestBrokenFilesAreReportedNotFatal(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "broken.md"), []byte("---\ntitle: [oops\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "README.txt"), []byte("not an item"), 0o644)

	s := open(t, dir)
	if p := s.Problems(); len(p) != 1 || p[filepath.Join(dir, "broken.md")] == nil {
		t.Fatalf("problems = %v", p)
	}
	all, _ := s.List(t.Context(), contract.Filter{})
	if len(all) != 0 {
		t.Fatalf("list = %v", all)
	}
}

func TestDuplicateIDsKeepTheFirstFile(t *testing.T) {
	dir := t.TempDir()
	it := newTask(t, "Twin")
	raw, _ := item.Marshal(it)
	_ = os.WriteFile(filepath.Join(dir, "a.md"), raw, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.md"), raw, 0o644)

	s := open(t, dir)
	if len(s.Problems()) != 1 {
		t.Fatalf("problems = %v, want one duplicate", s.Problems())
	}
}

func TestOwnWritesAreRecognised(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	it := newTask(t, "Mine")
	_ = s.Put(t.Context(), it)
	if !s.IsOwnWrite(filepath.Join(dir, it.FileName())) {
		t.Fatal("Herd's own write not recognised")
	}
	if s.IsOwnWrite(filepath.Join(dir, "someone-else.md")) {
		t.Fatal("a file Herd never wrote was recognised as its own")
	}
}

func TestOpenExistingNeverCreatesTheFolder(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".herd", "plans")
	if _, err := fsstore.OpenExisting(root); err == nil {
		t.Fatal("opened a folder that isn't there")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("folder was created: %v", err)
	}
}

func TestAFolderThatVanishesEmptiesTheStore(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plans")
	s := open(t, root)
	it := newTask(t, "goes away")
	if err := s.Put(t.Context(), it); err != nil {
		t.Fatal(err)
	}
	// A git checkout of a branch without the folder removes it.
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := s.Rescan(); err != nil {
		t.Fatalf("rescan of a missing folder: %v", err)
	}
	if all, _ := s.List(t.Context(), contract.Filter{}); len(all) != 0 {
		t.Fatalf("still listed: %v", all)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("rescan recreated the folder")
	}
}

// TestASlowWatcherIsToldToResync writes far more items than a watcher's
// backlog holds without reading; the watcher must be told to resync rather
// than silently miss changes.
func TestASlowWatcherIsToldToResync(t *testing.T) {
	s := open(t, t.TempDir())
	ch, err := s.Watch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	var last item.Item
	for i := range 1100 {
		it, err := item.New(clk, rand.Reader, item.Task, fmt.Sprintf("task %d", i))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Put(t.Context(), it); err != nil {
			t.Fatal(err)
		}
		last = it
	}
	resynced := false
	deadline := time.After(5 * time.Second)
	for {
		select {
		case c := <-ch:
			if c.Op == contract.ChangeResync {
				resynced = true
			}
			if c.ID == last.ID {
				if !resynced {
					t.Fatal("changes were dropped with no resync")
				}
				return
			}
		case <-deadline:
			t.Fatal("never saw the last change")
		}
	}
}
