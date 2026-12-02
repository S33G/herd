package main

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"

	"herd/internal/api"
)

func cmdTimebox(e env, args []string) error {
	ctx := context.Background()
	c := client(e)
	if len(args) == 0 {
		boxes, err := c.Timeboxes(ctx)
		if err != nil {
			return err
		}
		printBoxes(e.stdout, boxes)
		return nil
	}
	if len(args) < 2 {
		return errUsage
	}
	req := api.TimeboxRequest{Action: args[0]}
	ref := args[1]
	switch {
	case req.Action == "start" && len(args) <= 3:
		if len(args) == 3 {
			req.For = args[2]
		}
	case req.Action == "extend" && len(args) == 3:
		req.For = args[2]
	case (req.Action == "pause" || req.Action == "resume" || req.Action == "cancel") && len(args) == 2:
	default:
		return errUsage
	}
	box, err := c.Timebox(ctx, ref, req)
	if err != nil {
		return err
	}
	if req.Action == "cancel" {
		_, _ = fmt.Fprintln(e.stdout, "Cancelled the time box.")
		return nil
	}
	printBoxes(e.stdout, []api.Timebox{box})
	return nil
}

func printBoxes(w io.Writer, boxes []api.Timebox) {
	if len(boxes) == 0 {
		_, _ = fmt.Fprintln(w, "No time boxes.")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, b := range boxes {
		state := clockFace(b.RemainingSeconds) + " left"
		switch {
		case b.RemainingSeconds <= 0:
			state = "time's up"
		case !b.Running:
			state += ", paused"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s of %s\n", b.Item.ShortID, b.Item.Title, state, clockFace(b.BudgetSeconds))
	}
	_ = tw.Flush()
}

// clockFace writes seconds as m:ss, or h:mm:ss from an hour up.
func clockFace(secs int) string {
	sign := ""
	if secs < 0 {
		sign, secs = "-", -secs
	}
	h, m, s := secs/3600, secs/60%60, secs%60
	if h > 0 {
		return fmt.Sprintf("%s%d:%02d:%02d", sign, h, m, s)
	}
	return fmt.Sprintf("%s%d:%02d", sign, m, s)
}
