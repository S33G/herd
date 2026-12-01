// Package filesave notices when you finish saving a file. Raw writes are
// collected until the file has been quiet for a short while, so an editor
// writing in bursts, or saving through a temp file renamed over the
// original, counts as one save. It watches folders through fsnotify,
// never reads file contents, and ignores .git and Herd's own .herd
// folders, so Herd can't nudge itself.
package filesave

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"

	"herd/internal/clock"
	"herd/internal/contract"
)

// DefaultDebounce is how long a file must be quiet before a write counts
// as a save, when no debounce is set.
const DefaultDebounce = 500 * time.Millisecond

// RootsEvery is how often the watcher looks for new folders to watch.
const RootsEvery = time.Minute

// Settler collects raw writes and says which files have gone quiet.
type Settler struct {
	quiet   time.Duration
	pending map[string]time.Time
}

// NewSettler returns a Settler that waits for quiet before a save.
func NewSettler(quiet time.Duration) *Settler {
	return &Settler{quiet: quiet, pending: map[string]time.Time{}}
}

// Touch records a raw write to path.
func (s *Settler) Touch(path string, at time.Time) { s.pending[path] = at }

// Busy says whether any writes are still settling.
func (s *Settler) Busy() bool { return len(s.pending) > 0 }

// Next is when the next pending file will have been quiet long enough.
func (s *Settler) Next() (time.Time, bool) {
	var next time.Time
	for _, at := range s.pending {
		if due := at.Add(s.quiet); next.IsZero() || due.Before(next) {
			next = due
		}
	}
	return next, !next.IsZero()
}

// Due returns, sorted, the files quiet since before now minus the quiet
// time, and forgets them.
func (s *Settler) Due(now time.Time) []string {
	var out []string
	for p, at := range s.pending {
		if now.Sub(at) >= s.quiet {
			out = append(out, p)
			delete(s.pending, p)
		}
	}
	sort.Strings(out)
	return out
}

// Options configure a Watcher.
type Options struct {
	Clock clock.Clock
	// Roots are the folders to watch, with everything under them. Asked
	// again every RootsEvery.
	Roots func() []string
	// Ignore lists folder or file names (or globs) to skip anywhere.
	Ignore   []string
	Debounce time.Duration
	// OnBusy is told when writes start settling and when they stop, so
	// nudges can wait while you're mid-save.
	OnBusy func(busy bool)
	// Logf reports folders that can't be watched. Nil means quiet.
	Logf func(format string, args ...any)
}

// Watcher is a contract.Source of file saves.
type Watcher struct {
	opts    Options
	settler *Settler
	watched map[string]bool
}

// New returns a Watcher.
func New(o Options) *Watcher {
	if o.Debounce <= 0 {
		o.Debounce = DefaultDebounce
	}
	if o.Roots == nil {
		o.Roots = func() []string { return nil }
	}
	if o.OnBusy == nil {
		o.OnBusy = func(bool) {}
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	return &Watcher{opts: o, settler: NewSettler(o.Debounce), watched: map[string]bool{}}
}

// Describe implements contract.Source.
func (w *Watcher) Describe() contract.Info {
	return contract.Info{
		Name: "file_save", Kind: contract.KindSource, Versions: []int{1},
		Capabilities: []string{contract.CapLive},
		Description:  "Notices finished file saves, without reading the files",
	}
}

// Start implements contract.Source: it watches the roots until ctx ends.
func (w *Watcher) Start(ctx context.Context, emit func(contract.Event)) error {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fw.Close() //nolint:errcheck // closing on the way out
	add := func(dir string) error { return fw.Add(dir) }
	w.Run(ctx, fw.Events, fw.Errors, add, emit)
	return nil
}

// Run handles file events until ctx ends. Start feeds it from fsnotify;
// tests feed it made-up events. add watches one more folder; nil means
// folders are not watched (and roots never re-read).
func (w *Watcher) Run(ctx context.Context, events <-chan fsnotify.Event, errs <-chan error, add func(string) error, emit func(contract.Event)) {
	clk := w.opts.Clock
	if add != nil {
		w.addRoots(add)
	}
	for {
		var settled <-chan time.Time
		if next, ok := w.settler.Next(); ok {
			settled = clk.After(next.Sub(clk.Now()))
		}
		var refresh <-chan time.Time
		if add != nil {
			refresh = clk.After(RootsEvery)
		}
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			w.handle(ev, add)
		case err, ok := <-errs:
			if ok {
				w.opts.Logf("file watching: %v", err)
			}
		case <-settled:
			w.flush(emit)
		case <-refresh:
			w.addRoots(add)
		}
	}
}

func (w *Watcher) handle(ev fsnotify.Event, add func(string) error) {
	if w.skipped(ev.Name) {
		return
	}
	if ev.Has(fsnotify.Create) && add != nil {
		if fi, err := os.Lstat(ev.Name); err == nil && fi.IsDir() {
			w.addTree(ev.Name, add)
			return
		}
	}
	if !ev.Has(fsnotify.Write) && !ev.Has(fsnotify.Create) {
		return
	}
	was := w.settler.Busy()
	w.settler.Touch(ev.Name, w.opts.Clock.Now())
	if !was {
		w.opts.OnBusy(true)
	}
}

func (w *Watcher) flush(emit func(contract.Event)) {
	now := w.opts.Clock.Now()
	for _, p := range w.settler.Due(now) {
		// Only files still there count: an editor's temp file renamed
		// over the real one is gone by now. Stat reads no contents.
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		emit(contract.Event{Kind: contract.EventSave, Time: now, Source: "file_save", Path: p, Repo: w.rootOf(p)})
	}
	if !w.settler.Busy() {
		w.opts.OnBusy(false)
	}
}

// skipped says whether a path is in .git, .herd or an ignored folder.
func (w *Watcher) skipped(path string) bool {
	root := w.rootOf(path)
	rel, err := filepath.Rel(root, path)
	if root == "" || err != nil {
		rel = path
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == ".git" || part == ".herd" || w.ignored(part) {
			return true
		}
	}
	return false
}

func (w *Watcher) ignored(name string) bool {
	for _, pat := range w.opts.Ignore {
		if ok, _ := filepath.Match(pat, name); ok {
			return true
		}
	}
	return false
}

// rootOf is the deepest root holding path, or "".
func (w *Watcher) rootOf(path string) string {
	best := ""
	for _, r := range w.opts.Roots() {
		r = filepath.Clean(r)
		if (path == r || strings.HasPrefix(path, r+string(filepath.Separator))) && len(r) > len(best) {
			best = r
		}
	}
	return best
}

func (w *Watcher) addRoots(add func(string) error) {
	for _, r := range w.opts.Roots() {
		w.addTree(filepath.Clean(r), add)
	}
}

// addTree watches dir and every folder under it that isn't skipped.
func (w *Watcher) addTree(dir string, add func(string) error) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable folder is skipped, not fatal
		}
		if !d.IsDir() {
			return nil
		}
		if p != dir && w.skipped(p) {
			return filepath.SkipDir
		}
		if w.watched[p] {
			return nil
		}
		if err := add(p); err != nil {
			w.opts.Logf("can't watch %s: %v", p, err)
			return filepath.SkipDir
		}
		w.watched[p] = true
		return nil
	})
}
