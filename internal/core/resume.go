package core

import (
	"context"
	"fmt"

	"herd/internal/contract"
	"herd/internal/git"
	"herd/internal/item"
)

// RepoReader is what Herd reads from a repo for resume, breadcrumbs and
// finishing merged work. Every method only reads. *git.Repo is one.
type RepoReader interface {
	Snapshot(ctx context.Context) (git.Snapshot, error)
	Commits(ctx context.Context, tips, exclude []string, limit int) ([]git.Commit, error)
	Changes(ctx context.Context) ([]git.Change, error)
	// Merged lists the local branches contained in into.
	Merged(ctx context.Context, into string) ([]string, error)
	// OnFirstParent says whether commit is on tip's first-parent line.
	OnFirstParent(ctx context.Context, tip, commit string) (bool, error)
}

// resumeCommits is how many recent commits the resume view shows.
const resumeCommits = 5

// Resume is the "pick up where I left off" view of a task.
type Resume struct {
	Task       item.Item    `json:"-"`
	Breadcrumb string       `json:"breadcrumb,omitempty"`
	Repo       string       `json:"repo,omitempty"`
	Branch     string       `json:"branch,omitempty"`
	Worktree   string       `json:"worktree,omitempty"` // where the branch is checked out
	Commits    []git.Commit `json:"commits,omitempty"`
	Changes    []git.Change `json:"changes,omitempty"` // uncommitted, in that worktree
	LastNote   *item.Item   `json:"-"`
	// RepoError says why the repo couldn't be read, if it couldn't.
	RepoError string `json:"repo_error,omitempty"`
}

func (c *Core) needResume() error {
	if !c.RuntimeConfig().SessionResume {
		return &ModuleOffError{Module: "pick up where you left off", Key: "session_resume"}
	}
	return nil
}

// Resume gathers where a task was left: its breadcrumb, its branch and
// last commits, uncommitted files where that branch is checked out, and
// its latest note. It works with no repo at all.
func (c *Core) Resume(ctx context.Context, ref string) (Resume, error) {
	if err := c.needResume(); err != nil {
		return Resume{}, err
	}
	it, err := c.Get(ctx, ref)
	if err != nil {
		return Resume{}, err
	}
	if it.Type != item.Task {
		return Resume{}, fmt.Errorf("%q is a %s; only tasks are resumed", it.Title, it.Type)
	}
	return c.gather(ctx, it)
}

// gather reads where a task was left, for Resume and for breadcrumbs. It
// only reads: the item store, and the repo through read-only git.
func (c *Core) gather(ctx context.Context, it item.Item) (Resume, error) {
	res := Resume{Task: it, Breadcrumb: it.Breadcrumb, Repo: c.repoOf(it), Branch: it.Links["branch"], Worktree: it.Links["worktree"]}
	if n, ok, err := c.lastNote(ctx, it); err != nil {
		return res, err
	} else if ok {
		res.LastNote = &n
	}
	if res.Repo != "" && c.openRepo != nil {
		if err := c.readRepo(ctx, &res); err != nil {
			res.RepoError = err.Error()
		}
	}
	return res, nil
}

func (c *Core) readRepo(ctx context.Context, res *Resume) error {
	r, err := c.openRepo(ctx, res.Repo)
	if err != nil {
		return err
	}
	snap, err := r.Snapshot(ctx)
	if err != nil {
		return err
	}
	if res.Branch == "" {
		res.Branch = snap.Branch
	}
	if res.Worktree == "" {
		for _, wt := range snap.Worktrees {
			if wt.Branch == res.Branch {
				res.Worktree = wt.Path
				break
			}
		}
	}
	if res.Branch != "" {
		if res.Commits, err = r.Commits(ctx, []string{res.Branch}, nil, resumeCommits); err != nil {
			return err
		}
	}
	if res.Worktree == "" {
		return nil // the branch isn't checked out anywhere, so nothing is uncommitted
	}
	if res.Worktree != snap.Path {
		if r, err = c.openRepo(ctx, res.Worktree); err != nil {
			return err
		}
	}
	res.Changes, err = r.Changes(ctx)
	return err
}

// lastNote is the task's most recently changed note.
func (c *Core) lastNote(ctx context.Context, task item.Item) (item.Item, bool, error) {
	notes, err := c.store.List(ctx, contract.Filter{Type: item.Note})
	if err != nil {
		return item.Item{}, false, err
	}
	var last item.Item
	found := false
	for _, n := range notes {
		if n.Parent != task.ID.String() {
			continue
		}
		if !found || n.Updated.After(last.Updated) || (n.Updated.Equal(last.Updated) && n.ID.Compare(last.ID) > 0) {
			last, found = n, true
		}
	}
	return last, found, nil
}
