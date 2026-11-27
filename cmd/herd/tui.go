package main

import (
	"context"
	"os"
	"os/signal"

	"herd/internal/clock"
	"herd/internal/tui"
)

func cmdTUI(e env, args []string) error {
	fs := flags("tui")
	space := fs.String("space", "", "start in this space")
	if err := parse(fs, args); err != nil {
		return err
	}
	c := client(e)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if _, err := c.Health(ctx); err != nil {
		return err
	}
	return tui.Run(ctx, c, tui.Options{Clock: clock.Real{}, Space: *space})
}
