// Package filesave notices when you finish saving a file. Raw writes are
// collected until the file has been quiet for a short while, so an editor
// writing in bursts, or saving through a temp file renamed over the
// original, counts as one save. It watches folders through fsnotify,
// never reads file contents, skips hidden dot-directories (.git, .herd,
// .local, .cache, …) and ignored folders, and enforces a watch budget so
// file watching can never exhaust the process file-descriptor limit.
package filesave

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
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

// DefaultMaxWatches caps the estimated watch descriptors consumed by a
// Watcher when Options.MaxWatches is zero. On kqueue platforms (macOS/BSD),
// fsnotify opens one file descriptor per watched directory plus one per entry
// inside it, so capping keeps the daemon well below the OS open-file limit.
func DefaultMaxWatches() int {
	if isKqueuePlatform() {
		return 4096
	}
	return 16384
}

func isKqueuePlatform() bool {
	switch runtime.GOOS {
	case "darwin", "freebsd", "openbsd", "netbsd", "dragonfly":
		return true
	default:
		return false
	}
}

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
	// MaxWatches caps the estimated watch descriptors (on macOS/BSD: open
	// FDs across directories and their entries; elsewhere: watched dirs).
	// Zero uses DefaultMaxWatches().
	MaxWatches int
	// OnBusy is told when writes start settling and when they stop, so
	// nudges can wait while you're mid-save.
	OnBusy func(busy bool)
	// Logf reports folders that can't be watched. Nil means quiet.
	Logf func(format string, args ...any)
}

// Watcher is a contract.Source of file saves.
type Watcher struct {
	opts       Options
	settler    *Settler
	watched    map[string]bool
	maxWatches int
	budgetUsed int
	capLogged  bool
	fdLimited  bool
}

// New returns a Watcher.
func New(o Options) *Watcher {
	if o.Debounce <= 0 {
		o.Debounce = DefaultDebounce
	}
	if o.MaxWatches <= 0 {
		o.MaxWatches = DefaultMaxWatches()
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
	return &Watcher{
		opts:       o,
		settler:    NewSettler(o.Debounce),
		watched:    map[string]bool{},
		maxWatches: o.MaxWatches,
	}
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
	if w.skipped(ev.Name, false) {
		return
	}
	if ev.Has(fsnotify.Create) && add != nil {
		if fi, err := os.Lstat(ev.Name); err == nil && fi.IsDir() {
			if !w.skipped(ev.Name, true) {
				w.addTree(ev.Name, add)
			}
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

// skipped says whether path is inside a hidden dot-directory (.git, .herd,
// .local, .cache, …) or matches an ignored pattern. When isDir is true, the
// final path segment is treated as a directory as well; when false, dotfiles
// directly in a watched directory (such as .golangci.yml) are still allowed.
func (w *Watcher) skipped(path string, isDir bool) bool {
	root := w.rootOf(path)
	rel, err := filepath.Rel(root, path)
	if root == "" || err != nil {
		rel = path
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			continue
		}
		if part == ".git" || part == ".herd" || w.ignored(part) {
			return true
		}
		dirSegment := isDir || i < len(parts)-1
		if dirSegment && strings.HasPrefix(part, ".") {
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

// Keep looking when the budget fills exactly, until an eligible directory
// is actually skipped and the limit warning has been logged.
func (w *Watcher) addRoots(add func(string) error) {
	for _, r := range w.opts.Roots() {
		if w.fdLimited || (w.capLogged && w.budgetUsed >= w.maxWatches) {
			return
		}
		w.addTree(filepath.Clean(r), add)
	}
}

// dirCost estimates the watch descriptors required by fsnotify.Add(dir).
// On kqueue platforms (macOS/BSD), fsnotify opens an FD for dir plus one for
// each direct entry inside it.
func dirCost(dir string) int {
	if !isKqueuePlatform() {
		return 1
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 1
	}
	return 1 + len(entries)
}

func isFDLimit(err error) bool {
	return errors.Is(err, syscall.EMFILE) ||
		errors.Is(err, syscall.ENFILE) ||
		strings.Contains(strings.ToLower(err.Error()), "too many open files")
}

// addTree watches dir and every folder under it that isn't skipped, staying
// strictly within the watch budget.
func (w *Watcher) addTree(dir string, add func(string) error) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable folder is skipped, not fatal
		}
		if w.fdLimited || (w.capLogged && w.budgetUsed >= w.maxWatches) {
			return filepath.SkipAll
		}
		if !d.IsDir() {
			return nil
		}
		if p != dir && w.skipped(p, true) {
			return filepath.SkipDir
		}
		if w.watched[p] {
			return nil
		}
		cost := dirCost(p)
		if w.budgetUsed+cost > w.maxWatches {
			if !w.capLogged {
				w.capLogged = true
				w.opts.Logf("file watching reached its %d-watch limit; hide unused projects or add large folders to file_save.ignore", w.maxWatches)
			}
			if w.budgetUsed >= w.maxWatches {
				return filepath.SkipAll
			}
			return filepath.SkipDir
		}
		if err := add(p); err != nil {
			if isFDLimit(err) {
				if !w.fdLimited {
					w.fdLimited = true
					w.opts.Logf("file watching paused: %v (too many open files)", err)
				}
				return filepath.SkipAll
			}
			w.opts.Logf("can't watch %s: %v", p, err)
			return filepath.SkipDir
		}
		w.watched[p] = true
		w.budgetUsed += cost
		return nil
	})
}
