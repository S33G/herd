package core

import (
	"context"
	"slices"

	"herd/internal/churn"
	"herd/internal/contract"
	"herd/internal/drift"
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
	from, to := c.week(r.Back)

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
	for _, w := range churn.Attribute(work) {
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
	rep := recap.Build(in, by)
	if r.Back == 0 && c.mesh != nil {
		// Drift is how things stand now, so only this week's recap shows it.
		ws, _ := c.Drift(ctx)
		for _, w := range ws {
			if w.State != drift.Level {
				rep.AcrossMachines = append(rep.AcrossMachines, w.Name+": "+w.Summary)
			}
		}
	}
	return rep, nil
}

// inSpace says whether a repo belongs to a space; every repo is in All.
func (c *Core) inSpace(repo, space string) bool {
	return space == "" || slices.Contains(c.spaces(repo), space)
}
