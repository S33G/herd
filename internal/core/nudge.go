package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"herd/internal/board"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/nudge"
)

// ErrBadAnswer is returned for an answer a nudge doesn't take.
var ErrBadAnswer = errors.New("that isn't an answer to this nudge")

// Answer is a reply to a nudge.
type Answer struct {
	Answer string    `json:"answer"`           // keep, park, drop, snooze or later
	Until  time.Time `json:"until,omitzero"`   // for snooze
	Reason string    `json:"reason,omitempty"` // for drop
}

func (c *Core) now() time.Time { return c.clock.Now().In(c.loc) }

// SetEditing tells the core whether file writes are still settling into
// a save. Nudges wait while they are, and land just after the save.
func (c *Core) SetEditing(busy bool) {
	if c.editing.Swap(busy) && !busy {
		c.subs.publish(Event{Kind: NudgeChanged})
	}
}

// Nudge returns the one nudge to show now in a space ("" for all). There
// is none while a save is settling.
func (c *Core) Nudge(ctx context.Context, space string) (nudge.Nudge, bool, error) {
	if c.editing.Load() {
		return nudge.Nudge{}, false, nil
	}
	entries, err := c.Entries(ctx)
	if err != nil {
		return nudge.Nudge{}, false, err
	}
	return c.NudgeIn(ctx, entries, space)
}

// NudgeIn is Nudge over board entries the caller already has, so a
// snapshot can read the store once.
func (c *Core) NudgeIn(ctx context.Context, entries []board.Entry, space string) (nudge.Nudge, bool, error) {
	if c.editing.Load() {
		return nudge.Nudge{}, false, nil
	}
	marks, err := c.state.NudgeMarks(ctx)
	if err != nil {
		return nudge.Nudge{}, false, err
	}
	nm := make(map[string]nudge.Mark, len(marks))
	for id, m := range marks {
		nm[id] = nudge.Mark{SnoozedUntil: m.SnoozedUntil, DismissedAt: m.DismissedAt}
	}
	live, err := c.live(ctx)
	if err != nil {
		return nudge.Nudge{}, false, err
	}
	n, ok := nudge.NextWith(entries, space, c.now(), c.RuntimeConfig().Nudges, nm, live)
	return n, ok, nil
}

// AnswerNudge answers the nudge about a task. Keep moves it back to
// Moving, park parks it, drop drops it with a reason, snooze holds its
// nudges until a time and later holds them until something happens on it.
func (c *Core) AnswerNudge(ctx context.Context, ref string, a Answer) (item.Item, error) {
	it, err := c.Get(ctx, ref)
	if err != nil {
		return item.Item{}, err
	}
	if c.RuntimeConfig().Timebox {
		if _, b, err := c.box(ctx, it.ID.String()); err == nil && b.Running() && b.Remaining(c.clock.Now()) <= 0 {
			return c.answerTimesUp(ctx, it, b, a.Answer)
		}
	}
	var kind nudge.Kind
	var answers []string
	switch it.State {
	case lifecycle.NeedsYou:
		kind, answers = nudge.NeedsYou, []string{nudge.Keep, nudge.Snooze, nudge.Later}
	case lifecycle.GoingCold:
		kind, answers = nudge.GoingCold, []string{nudge.Keep, nudge.Park, nudge.Drop, nudge.Snooze, nudge.Later}
	default:
		return item.Item{}, fmt.Errorf("%w: %s is %s, which never nudges", ErrBadAnswer, it.Title, it.State)
	}
	if !slices.Contains(answers, a.Answer) {
		return item.Item{}, fmt.Errorf("%w: %q (try %v)", ErrBadAnswer, a.Answer, answers)
	}
	now := c.clock.Now()
	id := it.ID.String()
	switch a.Answer {
	case nudge.Keep:
		it, err = c.Move(ctx, id, lifecycle.Moving, "")
	case nudge.Park:
		it, err = c.Move(ctx, id, lifecycle.Parked, "")
	case nudge.Drop:
		it, err = c.Move(ctx, id, lifecycle.Dropped, a.Reason)
	case nudge.Snooze:
		if !a.Until.After(now) {
			return item.Item{}, fmt.Errorf("%w: snooze needs a time in the future", ErrBadAnswer)
		}
		err = c.state.SnoozeNudge(ctx, id, a.Until)
	case nudge.Later:
		err = c.state.DismissNudge(ctx, id, now)
	}
	if err != nil {
		return item.Item{}, err
	}
	if err := c.state.LogNudge(ctx, id, string(kind), a.Answer, now); err != nil {
		return item.Item{}, err
	}
	c.subs.publish(Event{Kind: NudgeChanged, ID: it.ID, Item: it})
	return it, nil
}

// NudgeCounts counts answered nudges by "kind/answer".
func (c *Core) NudgeCounts(ctx context.Context) (map[string]int, error) {
	return c.state.NudgeCounts(ctx)
}

// Digest writes the daily digest for a space ("" for all).
func (c *Core) Digest(ctx context.Context, space string) (nudge.DigestLines, error) {
	entries, err := c.Entries(ctx)
	if err != nil {
		return nudge.DigestLines{}, err
	}
	return nudge.Digest(entries, space, c.now()), nil
}

// AnnounceDigest writes the digest for all spaces and sends it to
// subscribers, for the daemon to call at the digest time.
func (c *Core) AnnounceDigest(ctx context.Context) error {
	d, err := c.Digest(ctx, "")
	if err != nil {
		return err
	}
	c.subs.publish(Event{Kind: DigestReady, Digest: &d})
	return nil
}
