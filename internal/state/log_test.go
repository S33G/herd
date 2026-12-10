package state_test

import (
	"testing"
	"time"

	"herd/internal/state"
)

func TestWorkAndStateLogsAreReadByWindow(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	day := 24 * time.Hour
	work := []state.Work{
		{At: t0, Item: "a", Repo: "/code/gantry", Kind: "commit", Added: 10, Removed: 2},
		{At: t0.Add(day), Item: "", Repo: "/code/x", Kind: "commit", Added: 1},
		{At: t0.Add(2 * day), Item: "a", Kind: "session", Tool: "claude-code", Tokens: 5000},
	}
	for _, w := range work {
		if err := db.LogWork(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.Work(ctx, t0.Add(time.Hour), t0.Add(3*day))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != work[1] || got[1] != work[2] {
		t.Fatalf("work = %+v", got)
	}

	moves := []state.Move{
		{At: t0, Item: "a", From: "captured", To: "moving"},
		{At: t0.Add(day), Item: "a", From: "moving", To: "done"},
	}
	for _, m := range moves {
		if err := db.LogMove(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	ch, err := db.Moves(ctx, t0, t0.Add(day))
	if err != nil {
		t.Fatal(err)
	}
	if len(ch) != 1 || ch[0] != moves[0] {
		t.Fatalf("changes = %+v", ch)
	}
}

func TestWorkTotalsSumEverything(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	t0 := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)
	for _, w := range []state.Work{
		{At: t0, Kind: "commit", Added: 10, Removed: 2},
		{At: t0.AddDate(0, 3, 0), Kind: "commit", Tool: "codex", Added: 5},
		{At: t0, Kind: "session", Tool: "codex", Tokens: 100},
		{At: t0.AddDate(1, 0, 0), Kind: "session", Tool: "codex", Tokens: 50},
		{At: t0, Kind: "session", Tool: "claude-code", Tokens: 7},
	} {
		if err := db.LogWork(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.WorkTotals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []state.Total{
		{Kind: "commit", Count: 1, Added: 10, Removed: 2},
		{Kind: "commit", Tool: "codex", Count: 1, Added: 5},
		{Kind: "session", Tool: "claude-code", Count: 1, Tokens: 7},
		{Kind: "session", Tool: "codex", Count: 2, Tokens: 150},
	}
	if len(got) != len(want) {
		t.Fatalf("totals = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("total %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
