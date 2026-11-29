package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"herd/internal/api"
)

func cmdCapture(e env, args []string) error {
	text := strings.Join(args, " ")
	if text == "" {
		if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice == 0 {
			data, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			text = string(data)
		}
	}
	it, err := client(e).Capture(context.Background(), text)
	if err != nil {
		return err
	}
	printRows(e.stdout, []api.Item{it})
	return nil
}

func cmdPromote(e env, args []string) error {
	if len(args) != 1 {
		return errUsage
	}
	it, err := client(e).Promote(context.Background(), args[0])
	if err != nil {
		return err
	}
	printRows(e.stdout, []api.Item{it})
	return nil
}

func cmdFile(e env, args []string) error {
	if len(args) != 2 {
		return errUsage
	}
	it, err := client(e).File(context.Background(), args[0], args[1])
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(e.stdout, "Filed %s under %s.\n", it.Title, args[1])
	return nil
}

func cmdClear(e env, args []string) error {
	if len(args) != 1 {
		return errUsage
	}
	if err := client(e).Clear(context.Background(), args[0]); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(e.stdout, "Cleared %s.\n", args[0])
	return nil
}
