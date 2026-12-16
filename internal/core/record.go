package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"herd/internal/churn"
	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/linker"
	"herd/internal/state"
)

// Recorded says what Record did with an event.
type Recorded struct {
	Item     *item.Item  `json:"item,omitempty"` // the task the work was linked to
	Rule     linker.Rule `json:"rule,omitempty"`
	LooseEnd string      `json:"loose_end,omitempty"` // the loose end's ID when nothing matched
	Auto     bool        `json:"auto,omitempty"`      // the auto_record module made or matched the task
}

// ErrNoLooseEnd is returned for a loose end ID that doesn't exist.
var ErrNoLooseEnd = errors.New("no such loose end")

// activitySource maps the events Record handles to their activity source.
var activitySource = map[contract.EventKind]string{
	contract.EventCommit:        FromCommits,
	contract.EventBranchCreated: FromCommits,
	contract.EventPush:          FromPushes,
	contract.EventSave:          FromSaves,
	contract.EventSession:       FromSessions,
}

// Record links one piece of outside work to a task by the linking rules,
// counts it as activity, and keeps it for the Friday recap. Work that matches nothing becomes a loose
// end, or an auto-recorded task when that module is on. When a branch name or worktree gave the match, the task gains repo
// and branch links so later work goes straight to it; links someone set by
// hand are never replaced. A commit or push linked by a sure rule (not
// repo focus) starts a Captured, Planned or Going cold task, which Undo
// can take back.
func (c *Core) Record(ctx context.Context, ev contract.Event) (Recorded, error) {
	r, err := c.record(ctx, ev)
	if err != nil || ev.Kind == contract.EventSave || ev.Kind == contract.EventRepoCreated {
		return r, err
	}
	if _, ok := activitySource[ev.Kind]; !ok {
		return r, nil
	}
	w := state.Work{At: c.when(ev), Repo: ev.Repo, Kind: string(ev.Kind), Tool: ev.Tool, Added: ev.Added, Removed: ev.Removed, Tokens: ev.Tokens}
	if ev.Kind == contract.EventCommit && w.Tool == "" {
		w.Tool = churn.ToolFromTrailers(ev.Trailers)
	}
	if r.Item != nil {
		w.Item = r.Item.ID.String()
	}
	return r, c.state.LogWork(ctx, w)
}

func (c *Core) record(ctx context.Context, ev contract.Event) (Recorded, error) {
	switch ev.Kind {
	case contract.EventPlan:
		return c.notice(ctx, ev)
	case contract.EventReview:
		return c.review(ctx, ev)
	}
	if ev.Kind == contract.EventRepoCreated {
		tasks, err := c.store.List(ctx, contract.Filter{Type: item.Task})
		if err != nil {
			return Recorded{}, err
		}
		r, _, err := c.recordAuto(ctx, ev, tasks)
		return r, err
	}
	source, ok := activitySource[ev.Kind]
	if !ok {
		return Recorded{}, nil
	}
	if ev.Kind == contract.EventSave {
		c.lastSave.Store(c.when(ev).UnixNano())
		if c.RuntimeConfig().Timebox {
			c.subs.publish(Event{Kind: NudgeChanged}) // a held time's-up may land now
		}
	}
	tasks, err := c.store.List(ctx, contract.Filter{Type: item.Task})
	if err != nil {
		return Recorded{}, err
	}
	task, rule, ok := linker.LinkWith(ev, tasks, c.repoOf)
	if !ok {
		// A save on its own isn't work worth a loose end; commits will be.
		if ev.Repo == "" || ev.Kind == contract.EventSave {
			return Recorded{}, nil
		}
		if r, done, err := c.recordAuto(ctx, ev, tasks); done || err != nil {
			return r, err
		}
		le := state.LooseEnd{Kind: string(ev.Kind), Repo: ev.Repo, Branch: ev.Branch, Worktree: ev.Worktree, Commit: ev.Commit, Subject: ev.Subject, At: c.when(ev)}
		if err := c.state.AddLooseEnd(ctx, le); err != nil {
			return Recorded{}, err
		}
		id := state.LooseEndID(ev.Repo, ev.Branch)
		c.subs.publish(Event{Kind: LooseEndAdded, LooseEnd: id})
		return Recorded{LooseEnd: id}, nil
	}
	if err := c.Touch(ctx, task.ID, source, c.when(ev)); err != nil {
		return Recorded{}, err
	}
	if (rule == linker.BranchName || rule == linker.Worktree) && ev.Repo != "" && ev.Branch != "" &&
		(task.Links["repo"] == "" || task.Links["branch"] == "") {
		if task, err = c.fillLinks(ctx, task.ID.String(), ev.Repo, ev.Branch); err != nil {
			return Recorded{}, err
		}
	}
	if task, err = c.autoStart(ctx, task, rule, ev); err != nil {
		return Recorded{}, err
	}
	c.subs.publish(Event{Kind: ItemTouched, ID: task.ID, Item: task})
	return Recorded{Item: &task, Rule: rule}, nil
}

// fillLinks sets the repo and branch links that are still empty.
func (c *Core) fillLinks(ctx context.Context, ref, repo, branch string) (item.Item, error) {
	return c.Update(ctx, ref, func(it *item.Item) error {
		if it.Links == nil {
			it.Links = map[string]string{}
		}
		if it.Links["repo"] == "" {
			it.Links["repo"] = repo
		}
		if it.Links["branch"] == "" {
			it.Links["branch"] = branch
		}
		return nil
	})
}

func (c *Core) when(ev contract.Event) time.Time {
	if ev.Time.IsZero() {
		return c.clock.Now()
	}
	return ev.Time
}

// LooseEnds lists work Herd couldn't link to a task, newest first.
func (c *Core) LooseEnds(ctx context.Context) ([]state.LooseEnd, error) {
	return c.state.LooseEnds(ctx)
}

// LinkLooseEnd links a loose end's repo and branch to a task, which then
// gets that work and everything after it. The person chose this link, so
// it replaces any branch link the task had. A leftover (an old stash, an
// unpushed branch) is put away instead of counted as new work.
func (c *Core) LinkLooseEnd(ctx context.Context, id, taskRef string) (item.Item, error) {
	le, ok, err := c.state.LooseEndByID(ctx, id)
	if err != nil {
		return item.Item{}, err
	}
	if !ok {
		return item.Item{}, fmt.Errorf("%w: %s", ErrNoLooseEnd, id)
	}
	task, err := c.Update(ctx, taskRef, func(it *item.Item) error {
		if it.Type != item.Task {
			return fmt.Errorf("%s is a %s; work links to tasks", it.ShortID(), it.Type)
		}
		if it.Links == nil {
			it.Links = map[string]string{}
		}
		it.Links["repo"] = le.Repo
		if le.Branch != "" {
			it.Links["branch"] = le.Branch
		}
		return nil
	})
	if err != nil {
		return item.Item{}, err
	}
	if isLeftover(le.Kind) {
		// The leftover work is still there, so put its loose end away
		// rather than forget it; it would only come back on the next look.
		_, err := c.state.DismissLooseEnd(ctx, le.ID)
		if err == nil {
			c.subs.publish(Event{Kind: LooseEndRemoved, LooseEnd: le.ID})
		}
		return task, err
	}
	if err := c.Touch(ctx, task.ID, FromCommits, le.At); err != nil {
		return item.Item{}, err
	}
	if err := c.state.ClearLooseEnd(ctx, le.Repo, le.Branch); err != nil {
		return task, err
	}
	c.subs.publish(Event{Kind: LooseEndRemoved, LooseEnd: le.ID})
	return task, nil
}

// DismissLooseEnd hides a loose end for good.
func (c *Core) DismissLooseEnd(ctx context.Context, id string) error {
	ok, err := c.state.DismissLooseEnd(ctx, id)
	if err == nil && !ok {
		err = fmt.Errorf("%w: %s", ErrNoLooseEnd, id)
	}
	if err == nil {
		c.subs.publish(Event{Kind: LooseEndRemoved, LooseEnd: id})
	}
	return err
}

// DismissLooseEndsByRepo hides every open loose end belonging to repo.
func (c *Core) DismissLooseEndsByRepo(ctx context.Context, repo string) (int, error) {
	n, err := c.state.DismissLooseEndsByRepo(ctx, repo)
	if err == nil && n > 0 {
		c.subs.publish(Event{Kind: LooseEndRemoved, Repo: repo})
	}
	return n, err
}
