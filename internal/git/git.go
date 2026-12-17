// Package git reads repositories without changing them. It runs the git
// binary with optional locks off, only ever with read-only subcommands, and
// never fetches: Herd never changes the user's work.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ErrNotRepo is returned by Open for a folder that isn't in a git repo.
var ErrNotRepo = errors.New("git: not a repository")

// Repo is one repository on disk.
type Repo struct {
	Path string // the top of the working tree
	bin  string
}

// Branch is a local branch and how it stands against its upstream.
type Branch struct {
	Name         string
	Head         string
	Upstream     string // e.g. origin/main; empty when none is set
	UpstreamHead string // where the remote-tracking ref points, as last fetched or pushed
	UpstreamGone bool
	Ahead        int
	Behind       int
}

// Worktree is one checkout of the repo.
type Worktree struct {
	Path     string
	Head     string
	Branch   string
	Detached bool
	Locked   bool
	Prunable bool
}

// Stash is one stash entry.
type Stash struct {
	Ref     string
	Message string
	Time    time.Time
}

// Snapshot is what a repo looks like at one moment.
type Snapshot struct {
	Path      string
	Remote    string // origin's URL, used to match the repo across machines
	Branch    string // checked out in the main worktree; empty when detached
	Head      string // empty in a repo with no commits
	Dirty     bool
	Branches  []Branch
	Worktrees []Worktree
	Stashes   []Stash
}

// Commit is one commit with its trailers and line counts.
type Commit struct {
	Hash     string
	Time     time.Time
	Author   string
	Subject  string
	Trailers map[string]string
	Added    int
	Removed  int
}

// Open finds the repo that holds dir. bin is the git binary; empty means
// "git" on the PATH.
func Open(ctx context.Context, dir, bin string) (*Repo, error) {
	if bin == "" {
		bin = "git"
	}
	r := &Repo{Path: dir, bin: bin}
	top, err := r.run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotRepo, dir)
	}
	r.Path = filepath.FromSlash(strings.TrimSpace(top))
	return r, nil
}

// CommonDir returns the absolute path to the Git directory that holds
// the shared refs, including when Path is a linked worktree.
func (r *Repo) CommonDir(ctx context.Context) (string, error) {
	out, err := r.run(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.FromSlash(strings.TrimRight(out, "\r\n")), nil
}

// Snapshot reads the repo's branches, worktrees, stashes and status.
func (r *Repo) Snapshot(ctx context.Context) (Snapshot, error) {
	s := Snapshot{Path: r.Path}
	if out, err := r.run(ctx, "config", "--get", "remote.origin.url"); err == nil {
		s.Remote = strings.TrimSpace(out)
	}
	if out, err := r.run(ctx, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		s.Branch = strings.TrimSpace(out)
	}
	if out, err := r.run(ctx, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		s.Head = strings.TrimSpace(out)
	}
	out, err := r.run(ctx, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(upstream)%00%(upstream:track,nobracket)", "refs/heads", "refs/remotes")
	if err != nil {
		return s, err
	}
	s.Branches = parseRefs(out)
	if out, err = r.run(ctx, "worktree", "list", "--porcelain"); err != nil {
		return s, err
	}
	s.Worktrees = parseWorktrees(out)
	if out, err = r.run(ctx, "stash", "list", "--format=%gd%x00%ct%x00%gs"); err != nil {
		return s, err
	}
	s.Stashes = parseStashes(out)
	if out, err = r.run(ctx, "status", "--porcelain=v1", "--untracked-files=normal"); err != nil {
		return s, err
	}
	s.Dirty = strings.TrimSpace(out) != ""
	return s, nil
}

// Commits lists commits reachable from tips but not from any of exclude,
// newest first, at most limit of them.
func (r *Repo) Commits(ctx context.Context, tips, exclude []string, limit int) ([]Commit, error) {
	if len(tips) == 0 {
		return nil, nil
	}
	args := []string{
		"log", "--no-color", "--numstat", fmt.Sprintf("--max-count=%d", limit),
		"--format=%x1e%H%x00%ct%x00%an%x00%s%x00%(trailers:only,unfold)%x00",
	}
	args = append(args, tips...)
	if len(exclude) > 0 {
		args = append(args, "--not")
		args = append(args, exclude...)
	}
	args = append(args, "--")
	out, err := r.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	return parseLog(out), nil
}

// Change is one uncommitted file: Code is M (modified), A (added),
// D (deleted), R (renamed), ? (untracked) and so on. Only names are read,
// never contents.
type Change struct {
	Code string
	Path string
}

// Changes lists the uncommitted files in the working tree.
func (r *Repo) Changes(ctx context.Context) ([]Change, error) {
	out, err := r.run(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if err != nil {
		return nil, err
	}
	return parseStatus(out), nil
}

// Merged lists the local branches whose heads are already contained in
// into, which is a branch name or commit. into itself is listed too.
func (r *Repo) Merged(ctx context.Context, into string) ([]string, error) {
	out, err := r.run(ctx, "for-each-ref", "--merged="+into, "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// OnFirstParent reports whether commit is on tip's first-parent history:
// tip itself, its first parent, that commit's first parent and so on. A
// branch merged into tip with a merge commit is reachable from tip but not
// on this line; a branch made from tip that never had commits of its own
// is. It walks tip's first parents until it meets an ancestor of commit,
// then checks that the commit it stopped at is commit itself.
func (r *Repo) OnFirstParent(ctx context.Context, tip, commit string) (bool, error) {
	want, err := r.run(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return false, err
	}
	out, err := r.run(ctx, "rev-list", "--count", "--first-parent", tip, "^"+strings.TrimSpace(want), "--")
	if err != nil {
		return false, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return false, err
	}
	at, err := r.run(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", fmt.Sprintf("%s~%d^{commit}", tip, n))
	if err != nil {
		return false, nil // tip's first-parent line ended before reaching commit
	}
	return strings.TrimSpace(at) == strings.TrimSpace(want), nil
}

// Recent lists the hashes of up to limit commits reachable from tip,
// newest first.
func (r *Repo) Recent(ctx context.Context, tip string, limit int) ([]string, error) {
	out, err := r.run(ctx, "rev-list", fmt.Sprintf("--max-count=%d", limit), tip, "--")
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// Unpushed counts the commits reachable from tip that are on no remote,
// as last fetched or pushed.
func (r *Repo) Unpushed(ctx context.Context, tip string) (int, error) {
	out, err := r.run(ctx, "rev-list", "--count", tip, "--not", "--remotes", "--")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

// readOnlyCommands is every subcommand this package may run, with the
// argument that must follow it, if any. Anything else is refused before
// git starts.
var readOnlyCommands = map[string]string{
	"rev-parse":    "",
	"symbolic-ref": "--quiet",
	"for-each-ref": "",
	"log":          "",
	"status":       "",
	"worktree":     "list",
	"stash":        "list",
	"config":       "--get",
	"rev-list":     "",
}

func readOnly(args []string) error {
	if len(args) == 0 {
		return errors.New("git: no command")
	}
	want, ok := readOnlyCommands[args[0]]
	if !ok || (want != "" && (len(args) < 2 || args[1] != want)) {
		return fmt.Errorf("git: refusing to run %q: Herd only reads repos", strings.Join(args, " "))
	}
	return nil
}

func (r *Repo) run(ctx context.Context, args ...string) (string, error) {
	if err := readOnly(args); err != nil {
		return "", err
	}
	full := append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-C", r.Path}, args...)
	cmd := exec.CommandContext(ctx, r.bin, full...) //nolint:gosec // the command is checked by readOnly
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}
