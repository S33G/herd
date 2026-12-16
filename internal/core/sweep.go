package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/board"
	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

// Activity sources, matching the keys of board.activity in config.
const (
	FromCommits  = "commits"
	FromPushes   = "pushes"
	FromSaves    = "saves"
	FromEdits    = "edits"
	FromSessions = "sessions"
)

// Touch records activity on an item from a source such as FromCommits.
// Sources switched off in config are ignored. Herd's own writes never
// call this.
func (c *Core) Touch(ctx context.Context, id ulid.ULID, source string, at time.Time) error {
	if !c.counts(source) {
		return nil
	}
	return c.state.Touch(ctx, id.String(), at, source)
}

// Entries returns every item with its last activity, for the board.
func (c *Core) Entries(ctx context.Context) ([]board.Entry, error) {
	items, err := c.store.List(ctx, contract.Filter{})
	if err != nil {
		return nil, err
	}
	act, err := c.state.AllActivity(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]board.Entry, len(items))
	for i, it := range items {
		out[i] = board.Entry{Item: it, LastActivity: lastActivity(it, act)}
	}
	return out, nil
}

// lastActivity falls back to when the item was last changed, for tasks
// moved by hand in their files.
func lastActivity(it item.Item, act map[string]time.Time) time.Time {
	if t, ok := act[it.ID.String()]; ok {
		return t
	}
	if !it.Updated.IsZero() {
		return it.Updated
	}
	return it.Created
}

// Sweep moves Doing tasks that have been quiet for their timeout (the
// task's own, else its repo's, else the default) to Going
// cold, with a breadcrumb of where they got to, and returns them. Each can
// be undone once. A breadcrumb a person wrote is never replaced; one Herd
// wrote is refreshed. Parked tasks whose return date has come go back to
// Moving first, and tasks whose branch is merged go to Done (see
// finishMerged) rather than cold.
func (c *Core) Sweep(ctx context.Context) ([]item.Item, error) {
	entries, err := c.Entries(ctx)
	if err != nil {
		return nil, err
	}
	now := c.clock.Now()
	if err := c.returnParked(ctx, entries, now); err != nil {
		return nil, err
	}
	finished, err := c.finishMerged(ctx, entries)
	if err != nil {
		return nil, err
	}
	var moved []item.Item
	for _, e := range entries {
		it := e.Item
		if it.Type != item.Task || it.State.Column() != lifecycle.Doing || finished[it.ID] {
			continue
		}
		timeout := c.RuntimeConfig().DoingTimeout
		if repo := c.repoOf(it); repo != "" {
			if t := c.timeoutFor(repo); t > 0 {
				timeout = t
			}
		}
		if it.DoingTimeout > 0 {
			timeout = time.Duration(it.DoingTimeout)
		}
		if now.Sub(e.LastActivity) < timeout {
			continue
		}
		prev := it.State
		crumb := c.breadcrumb(ctx, it, e.LastActivity)
		ours, err := c.ownBreadcrumb(ctx, it.ID.String())
		if err != nil {
			return moved, err
		}
		wrote := false
		swept, err := c.Update(ctx, it.ID.String(), func(i *item.Item) error {
			i.State = lifecycle.GoingCold
			if ours(i.Breadcrumb) {
				i.Breadcrumb, wrote = crumb, true
			}
			return nil
		})
		if err != nil {
			return moved, err
		}
		if wrote {
			if err := c.state.SetAutoBreadcrumb(ctx, it.ID.String(), crumb, now); err != nil {
				return moved, err
			}
		}
		if err := c.state.RecordSweep(ctx, it.ID.String(), prev, now); err != nil {
			return moved, err
		}
		c.subs.publish(Event{Kind: ItemSwept, ID: swept.ID, Item: swept, From: prev})
		moved = append(moved, swept)
	}
	return moved, nil
}

// Undo puts a task Herd moved by itself back where it was: a swept task
// back in Doing with its timeout restarted, a task a commit started back
// where it waited, or a task a merge finished back in Doing.
func (c *Core) Undo(ctx context.Context, ref string) (item.Item, error) {
	it, err := c.Get(ctx, ref)
	if err != nil {
		return item.Item{}, err
	}
	m, ok, err := c.state.TakeAutoMove(ctx, it.ID.String())
	if err != nil {
		return item.Item{}, err
	}
	if !ok || it.State != m.To {
		return item.Item{}, fmt.Errorf("%q wasn't moved by Herd, so there's nothing to undo", it.Title)
	}
	back, err := c.Update(ctx, it.ID.String(), func(i *item.Item) error {
		i.State = m.From
		return nil
	})
	if err != nil {
		return item.Item{}, errors.Join(err, c.state.RecordAutoMove(ctx, it.ID.String(), m.From, m.To, c.clock.Now()))
	}
	return back, c.state.Touch(ctx, it.ID.String(), c.clock.Now(), "undo")
}

// returnParked brings parked tasks back to Moving on their return date,
// with a breadcrumb saying so unless a person wrote one, and tells
// subscribers with item.returned. A task parked with no date stays until
// a person moves it.
func (c *Core) returnParked(ctx context.Context, entries []board.Entry, now time.Time) error {
	today := now.In(c.loc).Format(time.DateOnly)
	for _, e := range entries {
		it := e.Item
		if it.Type != item.Task || it.State != lifecycle.Parked || it.ParkUntil.IsZero() ||
			today < it.ParkUntil.Format(time.DateOnly) {
			continue
		}
		crumb := "back from parking (parked until " + it.ParkUntil.Format("2 Jan") + ")"
		ours, err := c.ownBreadcrumb(ctx, it.ID.String())
		if err != nil {
			return err
		}
		wrote := false
		back, err := c.Update(ctx, it.ID.String(), func(i *item.Item) error {
			if i.State != lifecycle.Parked {
				return errStayPut
			}
			i.State, i.ParkUntil = lifecycle.Moving, time.Time{}
			if ours(i.Breadcrumb) {
				i.Breadcrumb, wrote = crumb, true
			}
			return nil
		})
		if errors.Is(err, errStayPut) {
			continue
		}
		if err != nil {
			return err
		}
		if wrote {
			if err := c.state.SetAutoBreadcrumb(ctx, back.ID.String(), crumb, now); err != nil {
				return err
			}
		}
		// Its Doing timeout starts now, not from before it was parked.
		if err := c.state.Touch(ctx, back.ID.String(), now, "parking"); err != nil {
			return err
		}
		c.subs.publish(Event{Kind: ItemReturned, ID: back.ID, Item: back, From: lifecycle.Parked})
	}
	return nil
}
