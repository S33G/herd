package gitwatch

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"

	"herd/internal/contract"
)

// Give Git time to finish updating refs and coalesce related filesystem events.
const refBatchWindow = 100 * time.Millisecond

// Start implements contract.Source. It checks repos when their branch refs
// change, and polls periodically for missed events and new repos to watch.
func (w *Watcher) Start(ctx context.Context, emit func(contract.Event)) error {
	notify, err := fsnotify.NewWatcher()
	var events <-chan fsnotify.Event
	var failures <-chan error
	if err != nil {
		w.opts.Logf("git: watching refs unavailable, polling only: %v", err)
	} else {
		defer func() { _ = notify.Close() }()
		events, failures = notify.Events, notify.Errors
	}

	roots := w.pollRefs(ctx, emit, notify)
	poll := w.opts.Clock.After(w.opts.Interval)
	pending := map[string]bool{}
	var batch <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-poll:
			roots = w.pollRefs(ctx, emit, notify)
			clear(pending)
			poll = w.opts.Clock.After(w.opts.Interval)
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			for root, paths := range roots {
				if !branchRefChanged(root, ev) {
					continue
				}
				if ev.Has(fsnotify.Create) {
					// A branch like feat/api may introduce a new directory.
					if ev.Name == filepath.Join(root, "refs") {
						_ = notify.Add(ev.Name)
						watchRefDirs(filepath.Join(ev.Name, "heads"), func(p string) { _ = notify.Add(p) })
					} else if ev.Name != filepath.Join(root, "packed-refs") {
						watchRefDirs(ev.Name, func(p string) { _ = notify.Add(p) })
					}
				}
				for _, path := range paths {
					pending[path] = true
				}
				if batch == nil {
					batch = w.opts.Clock.After(refBatchWindow)
				}
			}
		case err, ok := <-failures:
			if !ok {
				failures = nil
				continue
			}
			w.opts.Logf("git: watching refs: %v", err)
		case <-batch:
			batch = nil
			for path := range pending {
				if ctx.Err() != nil {
					return nil
				}
				w.pollRepo(ctx, path, emit, nil)
			}
			clear(pending)
		}
	}
}

func (w *Watcher) pollRefs(ctx context.Context, emit func(contract.Event), notify *fsnotify.Watcher) map[string][]string {
	if notify == nil {
		w.Poll(ctx, emit)
		return nil
	}
	roots := map[string][]string{}
	keep := map[string]bool{}
	add := func(p string) {
		keep[p] = true
		_ = notify.Add(p) // watch failures are covered by the periodic poll
	}
	w.poll(ctx, emit, func(path string, reader Reader) {
		r, ok := reader.(interface {
			CommonDir(context.Context) (string, error)
		})
		if !ok {
			return
		}
		root, err := r.CommonDir(ctx)
		if err != nil || !filepath.IsAbs(root) {
			return
		}
		root = filepath.Clean(root)
		if len(roots[root]) == 0 {
			// Register before the snapshot so a ref update during the read
			// will cause another check. Watch parents for atomic renames.
			add(root)
			add(filepath.Join(root, "refs"))
			watchRefDirs(filepath.Join(root, "refs", "heads"), add)
		}
		roots[root] = append(roots[root], path)
	})
	for _, p := range notify.WatchList() {
		if !keep[p] {
			_ = notify.Remove(p)
		}
	}
	return roots
}

func watchRefDirs(root string, add func(string)) {
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			add(path)
		}
		return nil
	})
}

func branchRefChanged(root string, ev fsnotify.Event) bool {
	if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
		return false
	}
	path, err := filepath.Rel(root, ev.Name)
	if err != nil || strings.HasSuffix(path, ".lock") {
		return false
	}
	path = filepath.ToSlash(path)
	return path == "packed-refs" || path == "refs" || path == "refs/heads" || strings.HasPrefix(path, "refs/heads/")
}
