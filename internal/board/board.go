// Package board holds the Todo, Doing and Done board logic: the columns,
// the Today strip and how notes are grouped.
package board

import (
	"slices"
	"sort"
	"time"

	"herd/internal/item"
	"herd/internal/lifecycle"
)

// Entry is an item with the last time something happened on it. Herd's
// own writes don't count as activity.
type Entry struct {
	Item         item.Item
	LastActivity time.Time
}

// View is what the person has chosen to see.
type View struct {
	Space      string // empty for All
	ShowParked bool
}

func inSpace(it item.Item, space string) bool {
	return space == "" || slices.Contains(it.Spaces, space)
}

func recentFirst(es []Entry) {
	sort.SliceStable(es, func(i, j int) bool { return es[i].LastActivity.After(es[j].LastActivity) })
}

// Columns sorts tasks into the three board columns, most recently active
// first. Going cold sits in Todo; Parked does too, but only when asked.
func Columns(entries []Entry, v View) map[lifecycle.Column][]Entry {
	cols := map[lifecycle.Column][]Entry{}
	for _, e := range entries {
		if e.Item.Type != item.Task || !inSpace(e.Item, v.Space) {
			continue
		}
		if e.Item.State == lifecycle.Parked && !v.ShowParked {
			continue
		}
		c := e.Item.State.Column()
		cols[c] = append(cols[c], e)
	}
	for _, es := range cols {
		recentFirst(es)
	}
	return cols
}

// TodayLimit is the most tasks the Today strip shows.
const TodayLimit = 3

// Today picks at most three tasks for the Today strip: pinned ones first,
// then those that need you, then the most recently moving.
func Today(entries []Entry, space string) []Entry {
	var pins, needs, moving []Entry
	for _, e := range entries {
		it := e.Item
		if it.Type != item.Task || !inSpace(it, space) || it.State.Column() == lifecycle.DoneColumn {
			continue
		}
		switch {
		case it.Pinned:
			pins = append(pins, e)
		case it.State == lifecycle.NeedsYou:
			needs = append(needs, e)
		case it.State == lifecycle.Moving:
			moving = append(moving, e)
		}
	}
	recentFirst(pins)
	recentFirst(needs)
	recentFirst(moving)
	out := append(append(pins, needs...), moving...)
	if len(out) > TodayLimit {
		out = out[:TodayLimit]
	}
	return out
}
