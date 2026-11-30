package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/item"
)

func cmdNudge(e env, args []string) error {
	fs := flag.NewFlagSet("nudge", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	space := fs.String("space", "", "only nudge about this space")
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	args = fs.Args()
	ctx := context.Background()
	c := client(e)
	if len(args) == 0 {
		n, err := c.Nudge(ctx, *space)
		if err != nil {
			return err
		}
		if n == nil {
			_, _ = fmt.Fprintln(e.stdout, "Nothing to ask. Enjoy the quiet.")
			return nil
		}
		_, _ = fmt.Fprintf(e.stdout, "%s\n  %s  (%s)\n", n.Question, n.Item.ShortID, strings.Join(n.Answers, ", "))
		return nil
	}
	if len(args) < 2 {
		return errUsage
	}
	answer, ref, rest := args[0], args[1], args[2:]
	req := api.AnswerRequest{Answer: answer}
	switch answer {
	case "snooze":
		if len(rest) != 1 {
			return errUsage
		}
		until, err := snoozeUntil(rest[0], clock.Real{}.Now())
		if err != nil {
			return err
		}
		req.Until = until
	case "drop":
		if len(rest) == 0 {
			return errUsage
		}
		req.Reason = strings.Join(rest, " ")
	default:
		if len(rest) != 0 {
			return errUsage
		}
	}
	it, err := c.AnswerNudge(ctx, ref, req)
	if err != nil {
		return err
	}
	switch answer {
	case "snooze":
		_, _ = fmt.Fprintf(e.stdout, "Snoozed %s until %s.\n", it.Title, req.Until.Local().Format("Mon 2 Jan 15:04"))
	case "later":
		_, _ = fmt.Fprintf(e.stdout, "Fine. Herd won't ask about %s until something happens on it.\n", it.Title)
	default:
		_, _ = fmt.Fprintf(e.stdout, "%s is %s.\n", it.Title, it.State)
	}
	return nil
}

// snoozeUntil reads "1d", "1w", "3d12h" or a date such as 2026-12-20.
func snoozeUntil(s string, now time.Time) (time.Time, error) {
	if d, err := item.ParseDuration(s); err == nil {
		return now.Add(time.Duration(d)), nil
	}
	if t, err := time.ParseInLocation(time.DateOnly, s, now.Location()); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("snooze for %q? Try 1d, 1w or a date like 2026-12-20", s)
}

func cmdDigest(e env, args []string) error {
	fs := flag.NewFlagSet("digest", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	space := fs.String("space", "", "only this space")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return errUsage
	}
	d, err := client(e).Digest(context.Background(), *space)
	if err != nil {
		return err
	}
	for _, l := range d.Lines() {
		_, _ = fmt.Fprintln(e.stdout, l)
	}
	return nil
}
