package filesave_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/filesave"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func TestSettlerWaitsForQuiet(t *testing.T) {
	s := filesave.NewSettler(time.Second)
	if s.Busy() {
		t.Fatal("busy with nothing pending")
	}
	s.Touch("/r/a.go", t0)
	s.Touch("/r/a.go", t0.Add(600*time.Millisecond)) // still typing
	s.Touch("/r/b.go", t0.Add(700*time.Millisecond))
	if !s.Busy() {
		t.Fatal("not busy with writes pending")
	}
	if got := s.Due(t0.Add(1200 * time.Millisecond)); len(got) != 0 {
		t.Fatalf("settled too soon: %v", got)
	}
	if next, ok := s.Next(); !ok || !next.Equal(t0.Add(1600*time.Millisecond)) {
		t.Fatalf("next = %v %v", next, ok)
	}
	got := s.Due(t0.Add(1700 * time.Millisecond))
	if len(got) != 2 || got[0] != "/r/a.go" || got[1] != "/r/b.go" || s.Busy() {
		t.Fatalf("due = %v busy %v", got, s.Busy())
	}
	if _, ok := s.Next(); ok {
		t.Fatal("next with nothing pending")
	}
}

// rig drives a watcher with made-up file events, so no real file system
// watching is needed.
type rig struct {
	t      *testing.T
	clk    *clock.Fake
	events chan fsnotify.Event
	saves  chan contract.Event
	busy   chan bool
	root   string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	root := t.TempDir()
	r := &rig{
		t: t, clk: clock.NewFake(t0), root: root,
		events: make(chan fsnotify.Event), saves: make(chan contract.Event, 16), busy: make(chan bool, 16),
	}
	w := filesave.New(filesave.Options{
		Clock: r.clk, Debounce: time.Second, Ignore: []string{"node_modules"},
		Roots:  func() []string { return []string{root} },
		OnBusy: func(b bool) { r.busy <- b },
	})
	ctx := t.Context()
	go w.Run(ctx, r.events, nil, nil, func(ev contract.Event) { r.saves <- ev })
	return r
}

func (r *rig) write(rel string) string {
	r.t.Helper()
	p := filepath.Join(r.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		r.t.Fatal(err)
	}
	return p
}

// nextSave steps the fake clock until the watcher reports a save. Events
// sent just before may still be in flight, so one step isn't always enough.
func (r *rig) nextSave() contract.Event {
	r.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if r.clk.Waiters() > 0 {
			r.clk.Advance(time.Second)
		} else {
			runtime.Gosched()
		}
		select {
		case ev := <-r.saves:
			return ev
		case <-deadline:
			r.t.Fatal("no save")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (r *rig) noSave() {
	r.t.Helper()
	select {
	case ev := <-r.saves:
		r.t.Fatalf("unexpected save %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestASettledWriteIsOneSave(t *testing.T) {
	r := newRig(t)
	p := r.write("cmd/main.go")
	r.events <- fsnotify.Event{Name: p, Op: fsnotify.Write}
	r.events <- fsnotify.Event{Name: p, Op: fsnotify.Write}
	if b := <-r.busy; !b {
		t.Fatal("not busy while writing")
	}
	r.noSave() // raw writes alone aren't saves
	ev := r.nextSave()
	if ev.Kind != contract.EventSave || ev.Path != p || ev.Repo != r.root || ev.Source != "file_save" || !ev.Time.After(t0) {
		t.Fatalf("save = %+v", ev)
	}
	if b := <-r.busy; b {
		t.Fatal("still busy after the save")
	}
	r.noSave()
}

func TestAtomicRenameOverIsASave(t *testing.T) {
	r := newRig(t)
	target := r.write("notes.md")
	tmp := filepath.Join(r.root, ".notes.md.swp")
	// The editor writes a temp file, then renames it over the target.
	r.events <- fsnotify.Event{Name: tmp, Op: fsnotify.Create}
	r.events <- fsnotify.Event{Name: tmp, Op: fsnotify.Write}
	r.events <- fsnotify.Event{Name: tmp, Op: fsnotify.Rename}
	r.events <- fsnotify.Event{Name: target, Op: fsnotify.Create}
	<-r.busy
	if ev := r.nextSave(); ev.Path != target {
		t.Fatalf("save = %+v", ev)
	}
	r.noSave() // the temp file is gone, so it isn't a save
}

func TestHerdAndGitFilesAndIgnoredFoldersAreNotSaves(t *testing.T) {
	r := newRig(t)
	for _, rel := range []string{".herd/plans/x.md", ".git/index", ".local/share/big.dat", ".cache/x", "node_modules/a/b.js"} {
		p := r.write(rel)
		r.events <- fsnotify.Event{Name: p, Op: fsnotify.Write}
	}
	r.noSave()
	select {
	case b := <-r.busy:
		t.Fatalf("busy = %v for ignored writes", b)
	default:
	}
}

func TestHiddenDirectoriesAreNotWatched(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"src/main.go",
		".local/share/a/b.txt",
		".npm/cache/x.tgz",
		".cache/foo/bar",
		".build/debug/app",
		".git/objects/00",
		".herd/plans/p.md",
	} {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var watched []string
	done := make(chan struct{})
	clk := clock.NewFake(t0)
	w := filesave.New(filesave.Options{
		Clock: clk,
		Roots: func() []string { return []string{root} },
	})
	events := make(chan fsnotify.Event)
	ctx := t.Context()
	go func() {
		w.Run(ctx, events, nil, func(dir string) error {
			mu.Lock()
			watched = append(watched, dir)
			mu.Unlock()
			return nil
		}, func(contract.Event) {})
		close(done)
	}()

	// Wait for initial addRoots pass to finish by waiting for the refresh timer.
	deadline := time.After(2 * time.Second)
	for clk.Waiters() == 0 {
		select {
		case <-deadline:
			t.Fatal("watcher never entered select loop")
		case <-time.After(5 * time.Millisecond):
		}
	}

	mu.Lock()
	got := append([]string(nil), watched...)
	mu.Unlock()

	want := map[string]bool{root: true, filepath.Join(root, "src"): true}
	if len(got) != len(want) {
		t.Fatalf("watched = %v, want only %v", got, want)
	}
	for _, d := range got {
		if !want[d] {
			t.Fatalf("unexpected watched dir %s (all: %v)", d, got)
		}
	}
}

func TestMaxWatchesCapsWatchedDescriptors(t *testing.T) {
	root := t.TempDir()
	for i := range 10 {
		dir := filepath.Join(root, fmt.Sprintf("pkg%02d", i))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for j := range 3 {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d.go", j)), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	var mu sync.Mutex
	var watched []string
	var logs []string
	clk := clock.NewFake(t0)
	w := filesave.New(filesave.Options{
		Clock:      clk,
		Roots:      func() []string { return []string{root} },
		MaxWatches: 5,
		Logf: func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		},
	})
	events := make(chan fsnotify.Event)
	go w.Run(t.Context(), events, nil, func(dir string) error {
		mu.Lock()
		watched = append(watched, dir)
		mu.Unlock()
		return nil
	}, func(contract.Event) {})

	deadline := time.After(2 * time.Second)
	for clk.Waiters() == 0 {
		select {
		case <-deadline:
			t.Fatal("watcher never entered select loop")
		case <-time.After(5 * time.Millisecond):
		}
	}

	mu.Lock()
	gotCount := len(watched)
	gotLogs := append([]string(nil), logs...)
	mu.Unlock()

	if gotCount > 5 {
		t.Fatalf("watched %d dirs, exceeded MaxWatches=5", gotCount)
	}
	if len(gotLogs) != 1 {
		t.Fatalf("expected 1 budget warning log, got %d: %v", len(gotLogs), gotLogs)
	}
}

func TestEMFILEStopsWatchingWithoutLogSpam(t *testing.T) {
	root := t.TempDir()
	for i := range 6 {
		if err := os.MkdirAll(filepath.Join(root, fmt.Sprintf("d%d", i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var calls int
	var logs []string
	clk := clock.NewFake(t0)
	w := filesave.New(filesave.Options{
		Clock: clk,
		Roots: func() []string { return []string{root} },
		Logf: func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		},
	})
	events := make(chan fsnotify.Event)
	go w.Run(t.Context(), events, nil, func(string) error {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n >= 2 {
			return fmt.Errorf("open: %w", syscall.EMFILE)
		}
		return nil
	}, func(contract.Event) {})

	deadline := time.After(2 * time.Second)
	for clk.Waiters() == 0 {
		select {
		case <-deadline:
			t.Fatal("watcher never entered select loop")
		case <-time.After(5 * time.Millisecond):
		}
	}

	mu.Lock()
	gotCalls := calls
	gotLogs := append([]string(nil), logs...)
	mu.Unlock()

	if gotCalls != 2 {
		t.Fatalf("add called %d times after EMFILE, want 2 (stop immediately)", gotCalls)
	}
	if len(gotLogs) != 1 || !strings.Contains(gotLogs[0], "too many open files") {
		t.Fatalf("expected 1 EMFILE warning log, got %v", gotLogs)
	}
}
