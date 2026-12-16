package core

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/linker"
)

// errStayPut stops an automatic move when the task changed underneath it.
var errStayPut = errors.New("task moved meanwhile")

// startsWork says whether a link is sure enough for its work to start the
// task. Repo focus is a guess, so it only counts as activity.
func startsWork(rule linker.Rule) bool {
	switch rule {
	case linker.Trailer, linker.BranchLink, linker.BranchName, linker.Worktree:
		return true
	}
	return false
}

// startable are the states a commit or push may move to Moving. Parked
// tasks wait for their date or a person; Needs you is already in Doing.
func startable(s lifecycle.State) bool {
	switch s {
	case lifecycle.Captured, lifecycle.Planned, lifecycle.GoingCold:
		return lifecycle.CanTransition(s, lifecycle.Moving)
	}
	return false
}

// autoStart moves a task to Moving when a commit or push lands on it by a
// sure link, remembers where it was so Undo can put it back, and tells
// subscribers once with item.started.
func (c *Core) autoStart(ctx context.Context, task item.Item, rule linker.Rule, ev contract.Event) (item.Item, error) {
	if (ev.Kind != contract.EventCommit && ev.Kind != contract.EventPush) || !startsWork(rule) ||
		!startable(task.State) || !c.counts(activitySource[ev.Kind]) {
		return task, nil
	}
	from := task.State
	crumb := startCrumb(ev)
	ours, err := c.ownBreadcrumb(ctx, task.ID.String())
	if err != nil {
		return task, err
	}
	wrote := false
	started, err := c.Update(ctx, task.ID.String(), func(i *item.Item) error {
		if i.State != from {
			return errStayPut
		}
		i.State = lifecycle.Moving
		if crumb != "" && ours(i.Breadcrumb) {
			i.Breadcrumb, wrote = crumb, true
		}
		return nil
	})
	if errors.Is(err, errStayPut) {
		return task, nil
	}
	if err != nil {
		return task, err
	}
	now := c.clock.Now()
	if wrote {
		if err := c.state.SetAutoBreadcrumb(ctx, started.ID.String(), crumb, now); err != nil {
			return started, err
		}
	}
	if err := c.state.RecordAutoMove(ctx, started.ID.String(), from, lifecycle.Moving, now); err != nil {
		return started, err
	}
	c.subs.publish(Event{Kind: ItemStarted, ID: started.ID, Item: started, From: from, Cause: string(ev.Kind), Repo: ev.Repo, Branch: ev.Branch})
	return started, nil
}

// startCrumb says what started a task, such as
// `started by commit "add health check" on feat/ops`.
func startCrumb(ev contract.Event) string {
	var b strings.Builder
	b.WriteString("started by " + string(ev.Kind))
	if s := firstLine(ev.Subject); s != "" {
		fmt.Fprintf(&b, " %q", s)
	}
	if ev.Branch != "" {
		b.WriteString(" on " + ev.Branch)
	}
	return b.String()
}

// legacyCrumb is how sweeps wrote breadcrumbs before Herd kept track of
// its own; such a breadcrumb is still Herd's.
const legacyCrumb = "quiet since "

// ownBreadcrumb returns a test for whether a breadcrumb may be replaced:
// it is empty, or it is still the one Herd last wrote. Anything else was
// written by a person and stays.
func (c *Core) ownBreadcrumb(ctx context.Context, id string) (func(string) bool, error) {
	last, ok, err := c.state.AutoBreadcrumb(ctx, id)
	if err != nil {
		return nil, err
	}
	return func(current string) bool {
		current = strings.TrimSpace(current)
		return current == "" || (ok && current == strings.TrimSpace(last)) || strings.HasPrefix(current, legacyCrumb)
	}, nil
}

// firstLine is the first non-blank line of s, trimmed.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}
