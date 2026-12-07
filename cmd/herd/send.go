package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"herd/internal/api"
	"herd/internal/handoff"
)

// runCmd runs a command; tests swap it.
var runCmd = func(argv []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec // the person's clipboard tool or $EDITOR
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	return cmd.Run()
}

func cmdSend(e env, args []string) error {
	ctx := context.Background()
	c := client(e)
	switch len(args) {
	case 0:
		return errUsage
	case 1:
		names, err := c.HandoffTargets(ctx)
		if err != nil {
			return err
		}
		if len(names) == 0 {
			return fmt.Errorf("send to tool is off; set modules.handoff: true in config.yaml")
		}
		_, err = fmt.Fprintf(e.stdout, "Send it to one of: %s\n", strings.Join(names, ", "))
		return err
	}
	ref, target := args[0], args[1]
	switch target {
	case "clipboard":
		ex, err := c.Export(ctx, ref)
		if err != nil {
			return err
		}
		argv, err := handoff.ClipboardCommand(runtime.GOOS, func(n string) bool { _, err := exec.LookPath(n); return err == nil })
		if err != nil {
			return err
		}
		if err := runCmd(argv, strings.NewReader(ex.Markdown), e.stdout, e.stderr); err != nil {
			return err
		}
		_, err = fmt.Fprintf(e.stdout, "Copied %s to the clipboard.\n", ex.Name)
		return err
	case "editor":
		return sendToEditor(ctx, e, c, ref)
	case "file":
		dir := ""
		if len(args) > 2 {
			abs, err := filepath.Abs(args[2]) // the daemon's folder isn't ours
			if err != nil {
				return err
			}
			dir = abs
		}
		return send(ctx, e, c, ref, api.SendRequest{Target: target, Dir: dir})
	}
	return send(ctx, e, c, ref, api.SendRequest{Target: target})
}

func send(ctx context.Context, e env, c *api.Client, ref string, r api.SendRequest) error {
	got, err := c.Send(ctx, ref, r)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(e.stdout, "Sent: %s\n", got.Result)
	return err
}

// sendToEditor writes the plan to a fresh temporary file and opens it.
// Edits there stay there; Herd's copy doesn't change.
func sendToEditor(ctx context.Context, e env, c *api.Client, ref string) error {
	ex, err := c.Export(ctx, ref)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "herd-send")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, ex.Name)
	if err := os.WriteFile(path, []byte(ex.Markdown), 0o600); err != nil {
		return err
	}
	argv := append(handoff.EditorCommand(os.Getenv), path)
	if err := runCmd(argv, os.Stdin, e.stdout, e.stderr); err != nil {
		return err
	}
	_, err = fmt.Fprintf(e.stdout, "Opened %s in %s.\n", path, argv[0])
	return err
}
