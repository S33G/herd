package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/nudge"
	"herd/internal/state"
)

// ErrNoTimebox is returned when a task has no time box.
var ErrNoTimebox = errors.New("no time box on that task")

func (c *Core) needTimebox() error {
	if !c.RuntimeConfig().Timebox {
		return &ModuleOffError{Module: "time-boxing", Key: "timebox"}
	}
	return nil
}

// StartTimebox starts a time box on a task: for d, or for the task's own
// timebox length when d is zero. The task moves to Moving if it isn't
// already in Doing. Only one box runs at a time.
func (c *Core) StartTimebox(ctx context.Context, ref string, d time.Duration) (state.Timebox, error) {
	if err := c.needTimebox(); err != nil {
		return state.Timebox{}, err
	}
	// Hold the box lock from the "is another box running?" check to the
	// save, so two starts at once can't both pass the check.
	c.boxMu.Lock()
	defer c.boxMu.Unlock()
	it, err := c.Get(ctx, ref)
	if err != nil {
		return state.Timebox{}, err
	}
	if it.Type != item.Task {
		return state.Timebox{}, fmt.Errorf("only tasks take a time box; %q is a %s", it.Title, it.Type)
	}
	if d <= 0 {
		d = time.Duration(it.Timebox)
	}
	if d <= 0 {
		return state.Timebox{}, errors.New("how long? give the box a length, such as 25m")
	}
	if err := c.oneAtATime(ctx, it.ID.String()); err != nil {
		return state.Timebox{}, err
	}
	now := c.clock.Now()
	if time.Duration(it.Timebox) != d {
		if it, err = c.Update(ctx, it.ID.String(), func(i *item.Item) error { i.Timebox = item.Duration(d); return nil }); err != nil {
			return state.Timebox{}, err
		}
	}
	if it.State.Column() != lifecycle.Doing && lifecycle.CanTransition(it.State, lifecycle.Moving) {
		if it, err = c.Move(ctx, it.ID.String(), lifecycle.Moving, ""); err != nil {
			return state.Timebox{}, err
		}
	}
	box := state.Timebox{ID: it.ID.String(), Budget: d, Started: now}
	return box, c.putBox(ctx, box)
}

func (c *Core) putBox(ctx context.Context, b state.Timebox) error {
	if err := c.state.PutTimebox(ctx, b); err != nil {
		return err
	}
	c.subs.publish(Event{Kind: TimeboxChanged, ID: boxID(b.ID)})
	return nil
}

// boxID is the task id a time box is keyed by, or zero if it won't parse.
func boxID(id string) ulid.ULID {
	u, _ := ulid.ParseStrict(id)
	return u
}

// box finds a task's time box.
func (c *Core) box(ctx context.Context, ref string) (item.Item, state.Timebox, error) {
	if err := c.needTimebox(); err != nil {
		return item.Item{}, state.Timebox{}, err
	}
	it, err := c.Get(ctx, ref)
	if err != nil {
		return item.Item{}, state.Timebox{}, err
	}
	boxes, err := c.state.Timeboxes(ctx)
	if err != nil {
		return item.Item{}, state.Timebox{}, err
	}
	for _, b := range boxes {
		if b.ID == it.ID.String() {
			return it, b, nil
		}
	}
	return it, state.Timebox{}, fmt.Errorf("%w: %s", ErrNoTimebox, it.Title)
}

// PauseTimebox stops a box's clock.
func (c *Core) PauseTimebox(ctx context.Context, ref string) (state.Timebox, error) {
	c.boxMu.Lock()
	defer c.boxMu.Unlock()
	_, b, err := c.box(ctx, ref)
	if err != nil {
		return b, err
	}
	b = b.Pause(c.clock.Now())
	return b, c.putBox(ctx, b)
}

// ResumeTimebox starts a paused box's clock again.
func (c *Core) ResumeTimebox(ctx context.Context, ref string) (state.Timebox, error) {
	c.boxMu.Lock()
	defer c.boxMu.Unlock()
	it, b, err := c.box(ctx, ref)
	if err != nil {
		return b, err
	}
	if err := c.oneAtATime(ctx, it.ID.String()); err != nil {
		return b, err
	}
	b = b.Resume(c.clock.Now())
	return b, c.putBox(ctx, b)
}

// ExtendTimebox adds time to a box.
func (c *Core) ExtendTimebox(ctx context.Context, ref string, d time.Duration) (state.Timebox, error) {
	if d <= 0 {
		return state.Timebox{}, errors.New("extend by how long? such as 10m")
	}
	c.boxMu.Lock()
	defer c.boxMu.Unlock()
	_, b, err := c.box(ctx, ref)
	if err != nil {
		return b, err
	}
	b.Budget += d
	return b, c.putBox(ctx, b)
}

// CancelTimebox ends a box early.
func (c *Core) CancelTimebox(ctx context.Context, ref string) error {
	c.boxMu.Lock()
	defer c.boxMu.Unlock()
	_, b, err := c.box(ctx, ref)
	if err != nil {
		return err
	}
	if err := c.state.DeleteTimebox(ctx, b.ID); err != nil {
		return err
	}
	c.subs.publish(Event{Kind: TimeboxChanged, ID: boxID(b.ID)})
	return nil
}

// Timeboxes lists every time box.
func (c *Core) Timeboxes(ctx context.Context) ([]state.Timebox, error) {
	return c.state.Timeboxes(ctx)
}

// live gathers time boxes and saves for the nudge engine.
func (c *Core) live(ctx context.Context) (nudge.Live, error) {
	live := nudge.Live{SavesOn: c.RuntimeConfig().FileSave}
	if at := c.lastSave.Load(); at != 0 {
		live.LastSave = time.Unix(0, at)
	}
	boxes, err := c.state.Timeboxes(ctx)
	if err != nil {
		return live, err
	}
	for _, b := range boxes {
		it, err := c.Get(ctx, b.ID)
		if err != nil {
			continue // the task has gone; its box no longer matters
		}
		live.Boxes = append(live.Boxes, nudge.Box{Item: it, EndsAt: b.EndsAt(), Paused: !b.Running()})
	}
	return live, nil
}

// answerTimesUp answers "time's up": keep runs another box of the same
// length, park parks the task and stop just ends the box.
func (c *Core) answerTimesUp(ctx context.Context, it item.Item, b state.Timebox, answer string) (item.Item, error) {
	now := c.clock.Now()
	var err error
	switch answer {
	case nudge.Keep:
		c.boxMu.Lock()
		err = c.putBox(ctx, state.Timebox{ID: b.ID, Budget: b.Budget, Started: now})
		c.boxMu.Unlock()
	case nudge.Park:
		if it.State.Column() == lifecycle.Doing && it.State != lifecycle.GoingCold {
			if it, err = c.Move(ctx, b.ID, lifecycle.GoingCold, ""); err != nil {
				return it, err
			}
		}
		if it, err = c.Move(ctx, b.ID, lifecycle.Parked, ""); err == nil {
			err = c.CancelTimebox(ctx, b.ID)
		}
	case nudge.Stop:
		err = c.CancelTimebox(ctx, b.ID)
	default:
		return it, fmt.Errorf("%w: %q (try keep, park or stop)", ErrBadAnswer, answer)
	}
	if err != nil {
		return it, err
	}
	if err := c.state.LogNudge(ctx, b.ID, string(nudge.TimesUp), answer, now); err != nil {
		return it, err
	}
	c.subs.publish(Event{Kind: NudgeChanged, ID: it.ID, Item: it})
	return it, nil
}

// Now is the core's time, so clients count time boxes down on the same clock.
func (c *Core) Now() time.Time { return c.clock.Now() }

// oneAtATime refuses a box for id while another task's box is running.
// Callers hold boxMu.
func (c *Core) oneAtATime(ctx context.Context, id string) error {
	boxes, err := c.state.Timeboxes(ctx)
	if err != nil {
		return err
	}
	now := c.clock.Now()
	for _, b := range boxes {
		if b.ID != id && b.Running() && b.Remaining(now) > 0 {
			other, _ := c.Get(ctx, b.ID)
			return fmt.Errorf("%q already has a time box running; pause or cancel it first", other.Title)
		}
	}
	return nil
}
