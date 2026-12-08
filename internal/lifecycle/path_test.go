package lifecycle_test

import (
	"slices"
	"testing"

	"herd/internal/lifecycle"
)

func TestPathTakesOnlyAllowedMoves(t *testing.T) {
	cases := []struct {
		from, to lifecycle.State
		want     []lifecycle.State
	}{
		{lifecycle.NeedsYou, lifecycle.Done, []lifecycle.State{lifecycle.Moving, lifecycle.Done}},
		{lifecycle.Done, lifecycle.NeedsYou, []lifecycle.State{lifecycle.Captured, lifecycle.Moving, lifecycle.NeedsYou}},
		{lifecycle.Moving, lifecycle.Done, []lifecycle.State{lifecycle.Done}},
		{lifecycle.Done, lifecycle.Done, nil},
		{lifecycle.Parked, lifecycle.Done, []lifecycle.State{lifecycle.Moving, lifecycle.Done}},
	}
	for _, c := range cases {
		got, ok := lifecycle.Path(c.from, c.to)
		if !ok || !slices.Equal(got, c.want) {
			t.Errorf("Path(%s, %s) = %v, %v; want %v", c.from, c.to, got, ok, c.want)
		}
		for i, s := range got {
			prev := c.from
			if i > 0 {
				prev = got[i-1]
			}
			if !lifecycle.CanTransition(prev, s) {
				t.Errorf("Path(%s, %s) takes %s to %s, which isn't allowed", c.from, c.to, prev, s)
			}
		}
	}
}

func TestPathNeverGoesThroughParkedOrDropped(t *testing.T) {
	for _, from := range lifecycle.All() {
		for _, to := range lifecycle.All() {
			got, _ := lifecycle.Path(from, to)
			for _, s := range got[:max(len(got)-1, 0)] {
				if s == lifecycle.Parked || s == lifecycle.Dropped {
					t.Errorf("Path(%s, %s) = %v goes through %s", from, to, got, s)
				}
			}
		}
	}
}
