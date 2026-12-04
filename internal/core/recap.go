package core

import (
	"context"
	"slices"
	"time"

	"herd/internal/contract"
	"herd/internal/recap"
)

// RecapRequest asks for a Friday recap.
type RecapRequest struct {
	Space string   // only this space; empty means all
	By    recap.By // empty means by project
	Back  int      // weeks back: 0 is this week so far, 1 last week
}

// Recap builds the recap of a week, Monday to Sunday in Herd's time zone.
func (c *Core) Recap(ctx context.Context, r RecapRequest) (recap.Report, error) {
	by, err := recap.ParseBy(string(r.By))
	if err != nil {
		return recap.Report{}, err
	}
	now := c.now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, c.loc)
	from := day.AddDate(0, 0, -((int(day.Weekday())+6)%7)-7*r.Back)
	to := from.AddDate(0, 0, 7)

	all, err := c.store.List(ctx, contract.Filter{})
	if err != nil {
		return recap.Report{}, err
	}
	in := recap.Input{From: from, To: to, Location: c.loc}
	keep := map[string]bool{}
	for _, it := range all {
		if r.Space == "" || slices.Contains(it.Spaces, r.Space) {
			in.Items = append(in.Items, it)
			keep[it.ID.String()] = true
		}
	}
	moves, err := c.state.Moves(ctx, from, to)
	if err != nil {
		return recap.Report{}, err
	}
	for _, m := range moves {
		if keep[m.Item] {
			in.Moves = append(in.Moves, m)
		}
	}
	work, err := c.state.Work(ctx, from, to)
	if err != nil {
		return recap.Report{}, err
	}
	for _, w := range work {
		if (w.Item != "" && keep[w.Item]) || (w.Item == "" && c.inSpace(w.Repo, r.Space)) {
			in.Work = append(in.Work, w)
		}
	}
	les, err := c.state.LooseEnds(ctx)
	if err != nil {
		return recap.Report{}, err
	}
	for _, le := range les {
		if !le.At.Before(from) && le.At.Before(to) && c.inSpace(le.Repo, r.Space) {
			in.LooseEnds++
		}
	}
	return recap.Build(in, by), nil
}

// inSpace says whether a repo belongs to a space; every repo is in All.
func (c *Core) inSpace(repo, space string) bool {
	return space == "" || slices.Contains(c.spaces(repo), space)
}
