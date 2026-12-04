package core_test

import (
	"testing"
	"time"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/lifecycle"
	"herd/internal/recap"
)

func TestTheRecapIsBuiltFromWhatHappened(t *testing.T) {
	r := newRig(t) // Tuesday 24 Nov 2026
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API", Links: map[string]string{"repo": "/code/gantry"}, Spaces: []string{"work"}})
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Moving, "")
	r.clock.Advance(time.Hour)
	ev := commitOn("/code/gantry", "main", r.clock.Now())
	ev.Added, ev.Removed = 30, 4
	if got, _ := r.core.Record(ctx, ev); got.Item == nil {
		t.Fatalf("commit didn't link: %+v", got)
	}
	_, _ = r.core.Record(ctx, contract.Event{Kind: contract.EventSession, Repo: "/code/gantry", Branch: "main", Tool: "claude-code", Tokens: 2000})
	_, _ = r.core.Record(ctx, commitOn("/code/elsewhere", "spike", r.clock.Now())) // a loose end
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Done, "")
	other, _ := r.core.Add(ctx, core.AddRequest{Title: "Home thing", Spaces: []string{"home"}})
	_, _ = r.core.Move(ctx, other.ShortID(), lifecycle.Parked, "")

	rep, err := r.core.Recap(ctx, core.RecapRequest{By: recap.ByProject})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.From.Equal(time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("week from %v", rep.From)
	}
	if len(rep.Wins) != 1 || rep.Wins[0] != "Ops API" || len(rep.LetGo) != 1 || rep.LooseEnds != 1 {
		t.Fatalf("recap = %+v", rep)
	}
	var gantry recap.Row
	for _, row := range rep.Rows {
		if row.Name == "gantry" {
			gantry = row
		}
	}
	if gantry != (recap.Row{Name: "gantry", Moved: 1, Done: 1, Tokens: 2000, Added: 30, Removed: 4}) {
		t.Fatalf("rows = %+v", rep.Rows)
	}

	// In the home space only the parked task shows.
	rep, _ = r.core.Recap(ctx, core.RecapRequest{Space: "home"})
	if len(rep.Wins) != 0 || len(rep.LetGo) != 1 || rep.Total.Added != 0 || rep.LooseEnds != 0 {
		t.Fatalf("home recap = %+v", rep)
	}

	// Last week was quiet.
	rep, _ = r.core.Recap(ctx, core.RecapRequest{Back: 1})
	if len(rep.Rows) != 0 || !rep.From.Equal(time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("last week = %+v", rep)
	}
}
