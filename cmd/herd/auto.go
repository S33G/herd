package main

import (
	"context"
	"fmt"
	"io"

	"herd/internal/api"
)

func cmdAuto(e env, args []string) error {
	ctx := context.Background()
	c := client(e)
	switch {
	case len(args) == 0:
		card, err := c.Auto(ctx)
		if err != nil {
			return err
		}
		printAuto(e.stdout, card)
		return nil
	case len(args) == 2 && args[0] == "keep":
		it, err := c.Keep(ctx, args[1])
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(e.stdout, "Kept %s  %s\n", it.ShortID, it.Title)
		return err
	case len(args) == 2 && args[0] == "dismiss":
		if err := c.DismissAuto(ctx, args[1]); err != nil {
			return err
		}
		_, err := fmt.Fprintf(e.stdout, "Dismissed %s; Herd won't record it again.\n", args[1])
		return err
	}
	return errUsage
}

func printAuto(w io.Writer, card api.AutoCard) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	if len(card.Items) == 0 {
		p("Herd hasn't noticed anything new.\n")
		return
	}
	p("%s\n", card.Summary)
	for _, it := range card.Items {
		where := it.Links["repo"]
		if b := it.Links["branch"]; b != "" {
			where += " " + b
		}
		p("  %s  %s  (%s)  %s\n", it.ShortID, it.Title, it.State, where)
	}
	p("Keep one with `herd auto keep <ref>`, or `herd auto dismiss <ref>` and Herd won't record it again.\n")
}
