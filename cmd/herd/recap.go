package main

import (
	"context"
	"flag"
	"io"

	"herd/internal/api"
	"herd/internal/recap"
)

func cmdRecap(e env, args []string) error {
	fs := flag.NewFlagSet("recap", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var o api.RecapOptions
	fs.StringVar(&o.By, "by", "project", "group by project, day or tool")
	fs.StringVar(&o.Space, "space", "", "only this space")
	fs.IntVar(&o.Back, "back", 0, "weeks back; 0 is this week")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return errUsage
	}
	rep, err := client(e).Recap(context.Background(), o)
	if err != nil {
		return err
	}
	_, err = io.WriteString(e.stdout, recap.Markdown(rep))
	return err
}
