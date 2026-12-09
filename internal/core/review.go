package core

import (
	"context"
	"errors"
	"strings"

	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

// review turns a merge request or review that waits on you into a task in
// Needs you, owned by the Git host's source. When it stops waiting the
// task moves to Done, and back to Needs you if you're asked again. A task
// you moved out of Herd's reach (parked, dropped) is left alone, and one
// dismissed from the Noticed card stays dismissed.
func (c *Core) review(ctx context.Context, ev contract.Event) (Recorded, error) {
	tool := toolName(ev.Source)
	title := strings.TrimSpace(ev.Title)
	switch {
	case tool == "":
		return Recorded{}, errors.New("a review needs the source it came from")
	case ev.Session == "":
		return Recorded{}, errors.New("a review needs a key")
	case title == "":
		return Recorded{}, errors.New("a review needs a title")
	}
	key := "review|" + ev.Session
	if ev.Subject == contract.ReviewDone {
		return c.reviewDone(ctx, tool, key)
	}
	d := draft{
		origin: item.Auto, autoKey: "review|" + tool + "|" + ev.Session, typ: item.Task,
		state: lifecycle.NeedsYou, title: title, body: ev.URL + "\n", url: ev.URL, quiet: true,
	}
	r, err := c.upsert(ctx, tool, key, d)
	if err != nil || r.Item.ID.IsZero() {
		return Recorded{}, err
	}
	it := r.Item
	if !r.Kept && it.State == lifecycle.Done {
		if it, err = c.moveAlong(ctx, it, lifecycle.NeedsYou); err != nil {
			return Recorded{}, err
		}
	}
	return Recorded{Item: &it, Auto: true}, nil
}

func (c *Core) reviewDone(ctx context.Context, tool, key string) (Recorded, error) {
	prev, ok, err := c.state.ToolReport(ctx, tool, key)
	if err != nil || !ok {
		return Recorded{}, err
	}
	it, err := c.Get(ctx, prev.Item)
	if errors.Is(err, contract.ErrNotFound) {
		return Recorded{}, nil
	}
	if err != nil {
		return Recorded{}, err
	}
	if it.Author != "tool:"+tool || (it.State != lifecycle.NeedsYou && it.State != lifecycle.Moving) {
		return Recorded{Item: &it}, nil
	}
	it, err = c.moveAlong(ctx, it, lifecycle.Done)
	return Recorded{Item: &it}, err
}

// moveAlong moves a task to a state by the shortest run of allowed moves.
func (c *Core) moveAlong(ctx context.Context, it item.Item, to lifecycle.State) (item.Item, error) {
	path, ok := lifecycle.Path(it.State, to)
	if !ok {
		return it, nil
	}
	var err error
	for _, s := range path {
		if it, err = c.Move(ctx, it.ID.String(), s, ""); err != nil {
			return it, err
		}
	}
	return it, nil
}
