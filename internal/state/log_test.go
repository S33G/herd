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
