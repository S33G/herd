package main

import (
	"context"
	"fmt"
	"io"

	"herd/internal/api"
)

func cmdResume(e env, args []string) error {
	if len(args) != 1 {
		return errUsage
	}
	res, err := client(e).Resume(context.Background(), args[0])
	if err != nil {
		return err
	}
	printResume(e.stdout, res)
	return nil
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
