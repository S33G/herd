package core

import (
	"context"

	"herd/internal/contract"
	"herd/internal/metrics"
)

// Metrics is what Herd knows, as numbers, for the Prometheus exporter.
// Lines are in it only while code churn is on, and tokens and session
// activity only while token spend is on.
func (c *Core) Metrics(ctx context.Context) (metrics.Snapshot, error) {
	var s metrics.Snapshot
	all, err := c.store.List(ctx, contract.Filter{})
	if err != nil {
		return s, err
	}
	counts := map[metrics.Count]int{}
	for _, it := range all {
		counts[metrics.Count{Type: string(it.Type), State: string(it.State)}]++
	}
	for k, n := range counts {
		k.N = n
		s.Items = append(s.Items, k)
	}
	les, err := c.state.LooseEnds(ctx)
	if err != nil {
		return s, err
	}
	s.LooseEnds = len(les)
	if s.Nudges, err = c.state.NudgeCounts(ctx); err != nil {
		return s, err
	}
	totals, err := c.state.WorkTotals(ctx)
	if err != nil {
		return s, err
	}
	rc := c.RuntimeConfig()
	if rc.Churn {
		s.Lines = &metrics.Lines{}
	}
	if rc.TokenSpend {
		s.Tokens, s.Sessions = map[string]int64{}, map[string]int{}
	}
	for _, t := range totals {
		switch {
		case t.Kind == "commit" && s.Lines != nil:
			s.Lines.Added += t.Added
			s.Lines.Removed += t.Removed
		case t.Kind == "session" && t.Tool != "" && s.Tokens != nil:
			s.Tokens[t.Tool] += t.Tokens
			s.Sessions[t.Tool] += t.Count
		}
	}
	return s, nil
}
