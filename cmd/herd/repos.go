package main

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"

	"herd/internal/api"
)

func cmdRepos(e env, args []string) error {
	ctx := context.Background()
	c := client(e)
	switch {
	case len(args) == 0:
		repos, err := c.Repos(ctx)
		if err != nil {
			return err
		}
		if len(repos) == 0 {
			_, _ = fmt.Fprintln(e.stdout, "No repos found. Either discovery is off (modules.discovery) or scan.paths holds none.")
			return nil
		}
		printRepos(e.stdout, repos)
		return nil
	case len(args) == 1 && args[0] == "review":
		if err := c.ReviewRepos(ctx); err != nil {
			return err
		}
		_, _ = fmt.Fprintln(e.stdout, "Marked the found repos as reviewed.")
		return nil
	}
	return errUsage
}

func printRepos(w io.Writer, repos []api.Repo) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	toReview := false
	for _, r := range repos {
		how := "found " + r.FirstSeen.Local().Format("2 Jan")
		if r.Baseline {
			how = "first scan"
			toReview = toReview || !r.Reviewed
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\n", r.Path, how)
	}
	_ = tw.Flush()
	if toReview {
		_, _ = fmt.Fprintln(w, "\nThe first scan recorded these and made no tasks. Add ignore patterns for any you don't want, then run `herd repos review`.")
	}
}
