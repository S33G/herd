package filesave_test

import (
	"os"
	"path/filepath"
	"runtime"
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
	for _, rel := range []string{".herd/plans/x.md", ".git/index", "node_modules/a/b.js"} {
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
