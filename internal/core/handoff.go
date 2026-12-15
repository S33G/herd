package core

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"herd/internal/handoff"
	"herd/internal/item"
	"herd/internal/state"
)

// Hand-off errors.
var (
	// ErrRunsWhereYouAre is returned when the daemon is asked to use the
	// clipboard or editor, which only the CLI and TUI can reach.
	ErrRunsWhereYouAre = errors.New("the clipboard and editor targets run in the CLI or TUI")
	// ErrNoTarget is returned for a hand-off target nobody set up.
	ErrNoTarget = errors.New("no such hand-off target")
)

// localTargets run in the CLI or TUI, not the daemon.
var localTargets = []string{"clipboard", "editor"}

func (c *Core) needHandoff() error {
	if !c.RuntimeConfig().Handoff {
		return &ModuleOffError{Module: "Send to tool", Key: "handoff"}
	}
	return nil
}

// HandoffTargets names every target a plan can be sent to: the built-in
// clipboard, editor and file, then plugins, by name.
func (c *Core) HandoffTargets() []string {
	if !c.RuntimeConfig().Handoff {
		return nil
	}
	plugins := make([]string, 0, len(c.handoffs))
	for name := range c.handoffs {
		plugins = append(plugins, name)
	}
	sort.Strings(plugins)
	return append(append(append([]string{}, localTargets...), "file"), plugins...)
}

// Export returns an item in the shared item format, as it would be sent.
func (c *Core) Export(ctx context.Context, ref string) (item.Item, []byte, error) {
	if err := c.needHandoff(); err != nil {
		return item.Item{}, nil, err
	}
	it, err := c.Get(ctx, ref)
	if err != nil {
		return item.Item{}, nil, err
	}
	data, err := item.Marshal(it)
	return it, data, err
}

// Send hands a plan to a target and says where it went. The file target
// writes into dir, or handoff.dir when dir is empty.
func (c *Core) Send(ctx context.Context, ref, target, dir string) (string, error) {
	it, data, err := c.Export(ctx, ref)
	if err != nil {
		return "", err
	}
	var where string
	switch {
	case target == localTargets[0] || target == localTargets[1]:
		return "", ErrRunsWhereYouAre
	case target == "file":
		if dir == "" {
			dir = c.RuntimeConfig().HandoffDir
		}
		where, err = handoff.File{Repos: c.watched}.Import(ctx, it, data, dir)
	case c.handoffs[target] != nil:
		where, err = c.handoffs[target].Import(ctx, it, data)
	default:
		return "", fmt.Errorf("%w: %q", ErrNoTarget, target)
	}
	if err != nil {
		return "", err
	}
	return where, c.state.LogWork(ctx, state.Work{At: c.clock.Now(), Item: it.ID.String(), Kind: "handoff", Tool: target})
}
