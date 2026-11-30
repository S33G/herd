// Package nudge picks the one gentle question Herd asks next, and writes
// the daily digest. It is pure: it reads entries, marks and the time, and
// changes nothing.
package nudge

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"herd/internal/board"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

// Kind is what a nudge is about.
type Kind string

// Nudge kinds, in the order they are asked.
const (
	NeedsYou  Kind = "needs_you"
	GoingCold Kind = "going_cold"
)

// Answers a nudge can take.
const (
	Keep   = "keep"   // carry on: the task moves back to Moving
	Park   = "park"   // park it on purpose
	Drop   = "drop"   // let it go
	Snooze = "snooze" // ask again later, at a chosen time
	Later  = "later"  // not now: ask again only once something happens on it
)

// Nudge is one question about one item.
type Nudge struct {
	Kind     Kind          `json:"kind"`
	Item     item.Item     `json:"-"`
	Question string        `json:"question"`
	Answers  []string      `json:"answers"`
	Quiet    time.Duration `json:"quiet"` // how long the item has been quiet
}

// Mark is what the person last did about an item's nudges.
type Mark struct {
	SnoozedUntil time.Time
	DismissedAt  time.Time // answered "later"
}

// Rules shape when nudges are asked.
type Rules struct {
	// ColdAfter is how long a Going cold task stays quiet before it is
	// asked about; zero means 14 days.
	ColdAfter time.Duration
	// QuietHours is "HH:MM-HH:MM" (it may wrap past midnight) or
	// "weekends"; no nudges then.
	QuietHours string
	// SpaceQuietHours does the same for items in a space.
	SpaceQuietHours map[string]string
}

// DefaultColdAfter is used when Rules.ColdAfter is zero.
const DefaultColdAfter = 14 * 24 * time.Hour

// Next returns the one nudge to show now in a space ("" for all), if any.
// Needs you comes first, oldest first; then Going cold, quiet longest
// first. Parked, done and dropped items never nudge.
func Next(entries []board.Entry, space string, now time.Time, r Rules, marks map[string]Mark) (Nudge, bool) {
	if quiet(r.QuietHours, now) {
		return Nudge{}, false
	}
	coldAfter := r.ColdAfter
	if coldAfter <= 0 {
		coldAfter = DefaultColdAfter
	}
	var waiting, cold []board.Entry
	for _, e := range entries {
		it := e.Item
		if space != "" && !slices.Contains(it.Spaces, space) {
			continue
		}
		if spaceQuiet(r.SpaceQuietHours, it.Spaces, now) || held(marks[it.ID.String()], e, now) {
			continue
		}
		switch {
		case it.State == lifecycle.NeedsYou:
			waiting = append(waiting, e)
		case it.State == lifecycle.GoingCold && now.Sub(e.LastActivity) >= coldAfter:
			cold = append(cold, e)
		}
	}
	oldestFirst := func(es []board.Entry) {
		sort.SliceStable(es, func(i, j int) bool { return es[i].LastActivity.Before(es[j].LastActivity) })
	}
	oldestFirst(waiting)
	oldestFirst(cold)
	switch {
	case len(waiting) > 0:
		e := waiting[0]
		return Nudge{
			Kind: NeedsYou, Item: e.Item, Quiet: now.Sub(e.LastActivity),
			Question: fmt.Sprintf("%s is waiting on you. Pick it up?", e.Item.Title),
			Answers:  []string{Keep, Snooze, Later},
		}, true
	case len(cold) > 0:
		e := cold[0]
		return Nudge{
			Kind: GoingCold, Item: e.Item, Quiet: now.Sub(e.LastActivity),
			Question: fmt.Sprintf("%s has gone cold, quiet for %s. Keep going, park it, or let it go?", e.Item.Title, Days(now.Sub(e.LastActivity))),
			Answers:  []string{Keep, Park, Drop, Snooze, Later},
		}, true
	}
	return Nudge{}, false
}

// held says whether a mark keeps an item quiet: a snooze still running, or
// a "later" with nothing new on the item since.
func held(m Mark, e board.Entry, now time.Time) bool {
	if now.Before(m.SnoozedUntil) {
		return true
	}
	if m.DismissedAt.IsZero() {
		return false
	}
	return !e.LastActivity.After(m.DismissedAt) && !e.Item.Updated.After(m.DismissedAt)
}

func spaceQuiet(rules map[string]string, spaces []string, now time.Time) bool {
	for _, s := range spaces {
		if quiet(rules[s], now) {
			return true
		}
	}
	return false
}

// CheckQuiet reports whether a quiet-hours setting can be read.
func CheckQuiet(s string) error {
	_, _, err := parseQuiet(s)
	return err
}

// quiet says whether now falls in a quiet-hours setting. Settings that
// can't be read are ignored; CheckQuiet reports them at start-up.
func quiet(s string, now time.Time) bool {
	if s == "" {
		return false
	}
	if s == "weekends" {
		d := now.Weekday()
		return d == time.Saturday || d == time.Sunday
	}
	from, to, err := parseQuiet(s)
	if err != nil {
		return false
	}
	m := now.Hour()*60 + now.Minute()
	if from <= to {
		return m >= from && m < to
	}
	return m >= from || m < to // wraps past midnight
}

func parseQuiet(s string) (from, to int, err error) {
	if s == "" || s == "weekends" {
		return 0, 0, nil
	}
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		return 0, 0, fmt.Errorf("quiet hours %q: want HH:MM-HH:MM or weekends", s)
	}
	if from, err = clockMinutes(a); err != nil {
		return 0, 0, fmt.Errorf("quiet hours %q: %w", s, err)
	}
	if to, err = clockMinutes(b); err != nil {
		return 0, 0, fmt.Errorf("quiet hours %q: %w", s, err)
	}
	return from, to, nil
}

func clockMinutes(s string) (int, error) {
	h, m, ok := strings.Cut(s, ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, fmt.Errorf("%q is not HH:MM", s)
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh > 23 || mm > 59 || hh < 0 || mm < 0 {
		return 0, fmt.Errorf("%q is not HH:MM", s)
	}
	return hh*60 + mm, nil
}

// Days writes a duration as a whole number of days, at least one.
func Days(d time.Duration) string {
	n := int(d.Hours() / 24)
	if n <= 1 {
		return "1 day"
	}
	return strconv.Itoa(n) + " days"
}
