package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"herd/internal/api"
	"herd/internal/lifecycle"
)

func cmdGraph(e env, args []string) error {
	fs := flag.NewFlagSet("graph", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var o api.GraphOptions
	fs.StringVar(&o.By, "by", "", "plans made by people or tools; both when empty")
	fs.StringVar(&o.Space, "space", "", "only this space")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return errUsage
	}
	g, err := client(e).Graph(context.Background(), o)
	if err != nil {
		return err
	}
	if len(g.Repos) == 0 {
		_, err := fmt.Fprintln(e.stdout, "No open plans here.")
		return err
	}
	plans := map[string]int{}
	for i, n := range g.Plans {
		plans[n.ID] = i
	}
	var b strings.Builder
	for _, r := range g.Repos {
		fmt.Fprintln(&b, r.Name)
		for _, id := range r.Plans {
			n := g.Plans[plans[id]]
			parts := []string{"by " + n.CreatedBy}
			if len(n.WorkedOn) > 0 {
				parts = append(parts, "also "+strings.Join(n.WorkedOn, ", "))
			}
			if n.Commits > 0 {
				parts = append(parts, fmt.Sprintf("%d commits", n.Commits))
			}
			if n.Sessions > 0 {
				parts = append(parts, fmt.Sprintf("%d sessions", n.Sessions))
			}
			glyph := lifecycle.State(n.State).Glyph()
			fmt.Fprintf(&b, "  %s %s  %s  · %s\n", glyph, n.ShortID, n.Title, strings.Join(parts, " · "))
			for _, nt := range g.Notes {
				if nt.Parent == id {
					fmt.Fprintf(&b, "      note: %s\n", nt.Title)
				}
			}
		}
	}
	_, err = io.WriteString(e.stdout, b.String())
	return err
}
