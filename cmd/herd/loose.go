package main

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"

	"herd/internal/api"
	"herd/internal/leftover"
)

type looseRow = api.LooseEnd

func cmdLoose(e env, args []string) error {
	ctx := context.Background()
	c := client(e)
	if len(args) == 0 {
		les, err := c.LooseEnds(ctx)
		if err != nil {
			return err
		}
		printLooseEnds(e.stdout, les)
		return nil
	}
	switch {
	case args[0] == "dismiss" && len(args) == 2:
		if err := c.DismissLooseEnd(ctx, args[1]); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(e.stdout, "Dismissed %s.\n", args[1])
		return nil
	case args[0] == "link" && len(args) == 3:
		it, err := c.LinkLooseEnd(ctx, args[1], args[2])
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(e.stdout, "Linked to %s %s.\n", it.ShortID, it.Title)
		return nil
	}
	return errUsage
}

func printLooseEnds(w io.Writer, les []looseRow) {
	if len(les) == 0 {
		_, _ = fmt.Fprintln(w, "No loose ends.")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, le := range les {
		events := "1 event"
		if label, ok := leftover.Label(le.Kind); ok {
			events = label
		} else if le.Count != 1 {
			events = fmt.Sprintf("%d events", le.Count)
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", le.ID, le.Repo, le.Branch, le.Subject, events)
	}
	_ = tw.Flush()
}
