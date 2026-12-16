package core

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/oklog/ulid/v2"

	"herd/internal/autorecord"
	"herd/internal/contract"
	"herd/internal/item"
)

// ErrNotAuto is returned when keeping or dismissing a task Herd didn't
// record, or one already kept.
var ErrNotAuto = errors.New("not an auto-recorded task")

// autoAuthor marks tasks Herd recorded itself.
const autoAuthor = "tool:herd"

// recordAuto turns unlinked work into a task when the auto_record module
// is on. It reports whether it dealt with the event: a known or dismissed
// detection is dealt with by doing nothing, so it doesn't come back as a
// loose end either.
func (c *Core) recordAuto(ctx context.Context, ev contract.Event, tasks []item.Item) (Recorded, bool, error) {
	if !c.RuntimeConfig().AutoRecord {
		return Recorded{}, false, nil
	}
	if ev.Kind == contract.EventPush && ev.Subject == "" {
		ev.Subject = c.subjectOf(ctx, ev)
	}
	d, ok := autorecord.Detect(ev)
	if !ok {
		return Recorded{}, false, nil
	}
	if known, err := c.state.AutoKnown(ctx, d.Key); err != nil || known {
		return Recorded{}, err == nil, err
	}
	at := c.when(ev)
	if t, ok := autorecord.Match(d, tasks); ok {
		task, err := c.fillLinks(ctx, t.ID.String(), d.Repo, d.Branch)
		if err != nil {
			return Recorded{}, true, err
		}
		if err := c.state.AddAutoRecord(ctx, d.Key, task.ID.String(), at); err != nil {
			return Recorded{}, true, err
		}
		if err := c.Touch(ctx, task.ID, activityFor(ev.Kind), at); err != nil {
			return Recorded{}, true, err
		}
		c.subs.publish(Event{Kind: ItemTouched, ID: task.ID, Item: task})
		return Recorded{Item: &task, Auto: true}, true, nil
	}

	links := map[string]string{"repo": d.Repo}
	if d.Trigger != contract.EventRepoCreated && d.Branch != "" {
		links["branch"] = d.Branch
	}
	task, err := c.Add(ctx, AddRequest{Title: d.Title, Links: links, Origin: item.Auto})
	if err != nil {
		return Recorded{}, true, err
	}
	if task, err = c.Update(ctx, task.ID.String(), func(it *item.Item) error {
		it.State, it.Author = d.State, autoAuthor
		return nil
	}); err != nil {
		return Recorded{}, true, err
	}
	if err := c.state.AddAutoRecord(ctx, d.Key, task.ID.String(), at); err != nil {
		return Recorded{}, true, err
	}
	if err := c.Touch(ctx, task.ID, activityFor(ev.Kind), at); err != nil {
		return Recorded{}, true, err
	}
	c.subs.publish(Event{Kind: AutoRecorded, ID: task.ID, Item: task})
	return Recorded{Item: &task, Auto: true}, true, nil
}

func activityFor(kind contract.EventKind) string {
	if s, ok := activitySource[kind]; ok {
		return s
	}
	return FromCommits
}

// subjectOf reads a pushed commit's subject, for the recorded task's title.
func (c *Core) subjectOf(ctx context.Context, ev contract.Event) string {
	if c.openRepo == nil || ev.Commit == "" {
		return ""
	}
	r, err := c.openRepo(ctx, ev.Repo)
	if err != nil {
		return ""
	}
	cs, err := r.Commits(ctx, []string{ev.Commit}, nil, 1)
	if err != nil || len(cs) == 0 {
		return ""
	}
	return cs[0].Subject
}

// AutoTasks lists the auto-recorded tasks not yet kept or dismissed,
// newest first: together they make the one "Herd noticed" card.
func (c *Core) AutoTasks(ctx context.Context) ([]item.Item, error) {
	all, err := c.store.List(ctx, contract.Filter{Type: item.Task})
	if err != nil {
		return nil, err
	}
	return AutoTasksIn(all), nil
}

// AutoTasksIn picks the auto-recorded tasks out of items, newest first.
func AutoTasksIn(items []item.Item) []item.Item {
	var out []item.Item
	for _, it := range items {
		if it.Type == item.Task && it.Origin == item.Auto {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID.Compare(out[j].ID) > 0 })
	return out
}

// KeepAuto keeps an auto-recorded task: it becomes yours, and moves into
// its repo's .herd folder if the repo has one.
func (c *Core) KeepAuto(ctx context.Context, ref string) (item.Item, error) {
	it, err := c.autoTask(ctx, ref)
	if err != nil {
		return item.Item{}, err
	}
	kept, err := c.Update(ctx, it.ID.String(), func(it *item.Item) error {
		it.Origin = item.Manual
		return nil
	})
	if err != nil {
		return item.Item{}, err
	}
	if m, ok := c.store.(interface {
		MoveToRepo(context.Context, ulid.ULID, string) (bool, error)
	}); ok && kept.Links["repo"] != "" {
		if _, err := m.MoveToRepo(ctx, kept.ID, kept.Links["repo"]); err != nil {
			return kept, err
		}
	}
	return kept, nil
}

// DismissAuto deletes an auto-recorded task and remembers the detection,
// so Herd never records it again.
func (c *Core) DismissAuto(ctx context.Context, ref string) error {
	it, err := c.autoTask(ctx, ref)
	if err != nil {
		return err
	}
	if _, err := c.state.DismissAutoRecord(ctx, it.ID.String(), c.clock.Now()); err != nil {
		return err
	}
	c.mu.Lock()
	if err := c.store.Remove(ctx, it.ID); err != nil {
		c.mu.Unlock()
		return err
	}
	// The store's change feed announces the removal.
	err = c.index.Delete(ctx, it.ID)
	c.mu.Unlock()
	return err
}

func (c *Core) autoTask(ctx context.Context, ref string) (item.Item, error) {
	it, err := c.Get(ctx, ref)
	if err != nil {
		return item.Item{}, err
	}
	if it.Origin != item.Auto {
		return item.Item{}, fmt.Errorf("%w: %s", ErrNotAuto, it.ShortID())
	}
	return it, nil
}
