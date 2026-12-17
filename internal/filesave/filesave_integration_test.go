//go:build integration

package filesave_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/filesave"
)

// TestRealSavesAreSeen watches a real folder: a file saved in it, and one
// saved in a folder made after watching began, each count as a save, and
// Herd's own .herd files don't.
func TestRealSavesAreSeen(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(t0)
	saves := make(chan contract.Event, 16)
	w := filesave.New(filesave.Options{Clock: clk, Debounce: time.Second, Roots: func() []string { return []string{root} }})
	go func() { _ = w.Start(t.Context(), func(ev contract.Event) { saves <- ev }) }()
	for clk.Waiters() == 0 { // parked on the roots refresh, so watching
		runtime.Gosched()
	}

	// expect waits for a save of path, writing it again on each tick until
	// one comes, since a folder made a moment ago may not be watched yet.
	// A retry can leave a second notification for the previous file queued.
	expect := func(path, previous string) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case ev := <-saves:
				if ev.Path == path {
					return
				}
				if previous == "" || ev.Path != previous {
					t.Fatalf("save of %s, want %s", ev.Path, path)
				}
			case <-deadline:
				t.Fatalf("no save of %s", path)
			case <-time.After(20 * time.Millisecond):
				_ = os.WriteFile(path, []byte("package x"), 0o600)
				clk.Advance(time.Second)
			}
		}
	}

	_ = os.MkdirAll(filepath.Join(root, ".herd"), 0o700)
	_ = os.WriteFile(filepath.Join(root, ".herd", "plan.md"), []byte("x"), 0o600)
	a := filepath.Join(root, "a.go")
	if err := os.WriteFile(a, []byte("package a"), 0o600); err != nil {
		t.Fatal(err)
	}
	expect(a, "")

	sub := filepath.Join(root, "pkg")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	b := filepath.Join(sub, "b.go")
	if err := os.WriteFile(b, []byte("package pkg"), 0o600); err != nil {
		t.Fatal(err)
	}
	expect(b, a)
}
