package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"herd/internal/api"
	"herd/internal/git"
)

func cmdResume(e env, args []string) error {
	ctx := context.Background()
	ref := ""
	switch len(args) {
	case 0:
		var err error
		if ref, err = resumeHere(ctx, e); ref == "" || err != nil {
			return err
		}
	case 1:
		ref = args[0]
	default:
		return errUsage
	}
	res, err := client(e).Resume(ctx, ref)
	if err != nil {
		return err
	}
	printResume(e.stdout, res)
	return nil
}

// resumeHere picks the task to resume from the folder herd runs in: the
// open task linked to this repo and branch, or else the repo's one task in
// Doing. When it can't pick one it says why, lists what there is, and
// returns "".
func resumeHere(ctx context.Context, e env) (string, error) {
	repo := git.Root(e.cwd)
	if repo == "" {
		return "", errUsage // not in a repo, so a task must be named
	}
	branch := git.HeadBranch(repo)
	c := client(e)
	tasks, err := c.List(ctx, api.ListOptions{Type: "task"})
	if err != nil {
		return "", err
	}
	var here, onBranch, doing []api.Item
	for _, t := range tasks {
		if t.Column == "done" || !inRepo(t, repo) {
			continue
		}
		here = append(here, t)
		tb := t.Links["branch"]
		if branch != "" && tb == branch {
			onBranch = append(onBranch, t)
		}
		if t.Column == "doing" && (tb == "" || tb == branch) {
			doing = append(doing, t)
		}
	}
	pick := onBranch
	if len(pick) == 0 {
		pick = doing
	}
	switch {
	case len(pick) == 1:
		return pick[0].ShortID, nil
	case len(pick) > 1:
		fmt.Fprintln(e.stdout, "A few tasks could be the one here:")
		printRows(e.stdout, pick)
		fmt.Fprintln(e.stdout, "Pick one with: herd resume <ref>")
		return "", nil
	}
	where := repo
	if branch != "" {
		where += " on " + branch
	}
	fmt.Fprintf(e.stdout, "Nothing open is linked to %s.\n", where)
	if len(here) > 0 {
		fmt.Fprintln(e.stdout, "Open tasks in this repo:")
		printRows(e.stdout, here)
	}
	les, err := c.LooseEnds(ctx)
	if err != nil {
		return "", err
	}
	n := 0
	for _, le := range les {
		if samePlace(le.Repo, repo) {
			n++
		}
	}
	switch n {
	case 0:
		fmt.Fprintln(e.stdout, "No loose ends here.")
	case 1:
		fmt.Fprintln(e.stdout, "1 loose end here (herd loose).")
	default:
		fmt.Fprintf(e.stdout, "%d loose ends here (herd loose).\n", n)
	}
	return "", nil
}

// inRepo says whether a task belongs to repo: it links to it, or its file
// lives in the repo's .herd folder.
func inRepo(t api.Item, repo string) bool {
	if samePlace(t.Links["repo"], repo) {
		return true
	}
	if t.FilePath == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Join(repo, ".herd"), t.FilePath)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// samePlace compares two folder paths, following symlinks where it can.
func samePlace(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

func printResume(w io.Writer, r api.Resume) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	p("%s  %s  (%s)\n", r.Task.ShortID, r.Task.Title, r.Task.State)
	if r.Breadcrumb != "" {
		p("  Where you got to: %s\n", r.Breadcrumb)
	}
	if r.Branch != "" {
		where := ""
		if r.Worktree != "" {
			where = " in " + r.Worktree
		}
		p("  Branch: %s%s\n", r.Branch, where)
	}
	if len(r.Commits) > 0 {
		p("  Last commits:\n")
		for _, c := range r.Commits {
			p("    %.7s %s\n", c.Hash, c.Subject)
		}
	}
	if len(r.Changes) > 0 {
		p("  Uncommitted:\n")
		for _, c := range r.Changes {
			p("    %s %s\n", c.Code, c.Path)
		}
	}
	if r.LastNote != nil {
		p("  Last note: %s\n", r.LastNote.Title)
	}
	if r.RepoError != "" {
		p("  (couldn't read the repo: %s)\n", r.RepoError)
	}
}
