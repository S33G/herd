package core

import (
	"context"
	"slices"
	"time"

	"herd/internal/contract"
	"herd/internal/graph"
)

// Graph builds the plan graph for a space ("" for all), keeping plans
// made by people, tools or both.
func (c *Core) Graph(ctx context.Context, space string, f graph.Filter) (graph.Graph, error) {
	all, err := c.store.List(ctx, contract.Filter{})
	if err != nil {
		return graph.Graph{}, err
	}
	keep := all[:0:0]
	for _, it := range all {
		if space == "" || slices.Contains(it.Spaces, space) {
			keep = append(keep, it)
		}
	}
	work, err := c.state.Work(ctx, time.Time{}, c.clock.Now().Add(time.Hour))
	if err != nil {
		return graph.Graph{}, err
	}
	return graph.Build(keep, work, f), nil
}
