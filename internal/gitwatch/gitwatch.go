// Package gitwatch turns changes in watched repos into events. It compares
// snapshots on local ref changes and periodic polls, and emits commits,
// new branches and pushes. The first look at a repo is a baseline and
// emits nothing, so old history never floods the board.
package gitwatch

import (
	"context"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/git"
)

// DefaultInterval is how often repos are polled when no interval is set.
const DefaultInterval = 30 * time.Second

// maxCommits caps how many commits one poll reads from one repo, so a
// rebase or a pull of a big branch can't stall the daemon.
const maxCommits = 200

// Reader is what the watcher needs from a repo. *git.Repo is one.
type Reader interface {
	Snapshot(ctx context.Context) (git.Snapshot, error)
	Commits(ctx context.Context, tips, exclude []string, limit int) ([]git.Commit, error)
}

// Options configure a Watcher.
type Options struct {
	Clock    clock.Clock
	Interval time.Duration
	// Repos lists the repos to watch; it is asked again on every poll, so
	// the list can change while the watcher runs.
	Repos func() []string
	// Open opens a repo; nil means git.Open with the git on the PATH.
	Open func(ctx context.Context, path string) (Reader, error)
	// Logf reports repos that can't be read. Nil means quiet.
	Logf func(format string, args ...any)
}

// Watcher is a contract.Source fed by local git repos.
type Watcher struct {
	opts  Options
	snaps map[string]git.Snapshot
}

// New returns a Watcher.
func New(opts Options) *Watcher {
	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}
	if opts.Open == nil {
		opts.Open = func(ctx context.Context, path string) (Reader, error) { return git.Open(ctx, path, "") }
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}
	if opts.Repos == nil {
		opts.Repos = func() []string { return nil }
	}
	return &Watcher{opts: opts, snaps: map[string]git.Snapshot{}}
}

// Describe implements contract.Source.
func (w *Watcher) Describe() contract.Info {
	return contract.Info{
		Name: "git", Kind: contract.KindSource, Versions: []int{1},
		Capabilities: []string{contract.CapLive},
		Description:  "Commits, branches and pushes in your repos, read without changing them",
	}
}

// Poll looks at every repo once. Do not call it concurrently with Start
// or another Poll.
func (w *Watcher) Poll(ctx context.Context, emit func(contract.Event)) {
	w.poll(ctx, emit, nil)
}

func (w *Watcher) poll(ctx context.Context, emit func(contract.Event), prepare func(string, Reader)) {
	seen := map[string]bool{}
	for _, path := range w.opts.Repos() {
		if ctx.Err() != nil {
			return
		}
		seen[path] = true
		w.pollRepo(ctx, path, emit, prepare)
	}
	for path := range w.snaps {
		if !seen[path] {
			delete(w.snaps, path)
		}
	}
}

func (w *Watcher) pollRepo(ctx context.Context, path string, emit func(contract.Event), prepare func(string, Reader)) {
	r, err := w.opts.Open(ctx, path)
	if err != nil {
		w.opts.Logf("git: %s: %v", path, err)
		delete(w.snaps, path)
		return
	}
	if prepare != nil {
		prepare(path, r)
	}
	snap, err := r.Snapshot(ctx)
	if err != nil {
		w.opts.Logf("git: %s: %v", path, err)
		return
	}
	old, known := w.snaps[path]
	w.snaps[path] = snap
	if !known {
		return
	}
	for _, e := range w.diff(ctx, r, old, snap) {
		e.Source = "git"
		e.Repo = path
		e.Remote = snap.Remote
		emit(e)
	}
}

func (w *Watcher) diff(ctx context.Context, r Reader, old, cur git.Snapshot) []contract.Event {
	now := w.opts.Clock.Now()
	before := map[string]git.Branch{}
	var exclude []string
	for _, b := range old.Branches {
		before[b.Name] = b
		exclude = append(exclude, b.Head)
		if b.UpstreamHead != "" {
			exclude = append(exclude, b.UpstreamHead)
		}
	}
	worktree := map[string]string{} // branch -> linked worktree path
	for i, wt := range cur.Worktrees {
		if i > 0 && wt.Branch != "" { // the first entry is the main worktree
			worktree[wt.Branch] = wt.Path
		}
	}

	var events []contract.Event
	seen := map[string]bool{}
	for _, b := range cur.Branches {
		prev, existed := before[b.Name]
		if !existed {
			events = append(events, contract.Event{Kind: contract.EventBranchCreated, Time: now, Branch: b.Name, Worktree: worktree[b.Name]})
		}
		if b.Head != prev.Head {
			cs, err := r.Commits(ctx, []string{b.Head}, exclude, maxCommits)
			if err != nil {
				w.opts.Logf("git: %s: %v", cur.Path, err)
			}
			for _, c := range cs {
				if seen[c.Hash] {
					continue
				}
				seen[c.Hash] = true
				events = append(events, contract.Event{
					Kind: contract.EventCommit, Time: c.Time, Branch: b.Name, Worktree: worktree[b.Name],
					Commit: c.Hash, Subject: c.Subject, Trailers: c.Trailers, Added: c.Added, Removed: c.Removed,
				})
			}
		}
		if pushed(prev, existed, b) {
			events = append(events, contract.Event{Kind: contract.EventPush, Time: now, Branch: b.Name, Worktree: worktree[b.Name], Commit: b.UpstreamHead})
		}
	}
	return events
}

// pushed tells a push from a fetch: after a push the upstream has moved
// and isn't behind; after a fetch it usually is. Only a push or a fetch
// moves a remote-tracking ref, and Herd never fetches unless asked.
func pushed(prev git.Branch, existed bool, cur git.Branch) bool {
	if cur.UpstreamHead == "" || cur.Behind > 0 {
		return false
	}
	if !existed || prev.UpstreamHead == "" {
		return cur.UpstreamHead == cur.Head // first push of the branch
	}
	return cur.UpstreamHead != prev.UpstreamHead && prev.Ahead > 0
}
