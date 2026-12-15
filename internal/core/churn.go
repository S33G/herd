package core

import (
	"context"
	"time"

	"herd/internal/churn"
)

// Churn builds the tracking strip for a week, Monday to Sunday in Herd's
// time zone: back is 0 for this week, 1 for last week. Token spend is in
// it only when that part is switched on.
func (c *Core) Churn(ctx context.Context, back int) (churn.Week, error) {
	rc := c.RuntimeConfig()
	if !rc.Churn {
		return churn.Week{}, &ModuleOffError{Module: "code churn", Key: "churn"}
	}
	from, to := c.week(back)
	// Sessions just before Monday can still claim Monday's first commits.
	work, err := c.state.Work(ctx, from.Add(-churn.Window), to.Add(churn.Window))
	if err != nil {
		return churn.Week{}, err
	}
	return churn.Build(from, c.loc, work, rc.TokenSpend), nil
}

// week returns the bounds of a week back weeks ago, Monday to Monday.
func (c *Core) week(back int) (from, to time.Time) {
	now := c.now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, c.loc)
	from = day.AddDate(0, 0, -((int(day.Weekday())+6)%7)-7*back)
	return from, from.AddDate(0, 0, 7)
}
