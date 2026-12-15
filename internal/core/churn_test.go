package core_test

import (
	"errors"
	"testing"
	"time"

	"herd/internal/churn"
	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/recap"
)

func TestChurnIsOffUntilSwitchedOn(t *testing.T) {
	r := newRig(t)
	var off *core.ModuleOffError
	if _, err := r.core.Churn(t.Context(), 0); !errors.As(err, &off) || off.Key != "churn" ||
		err.Error() != "code churn is off: set modules.churn: true in config.yaml" {
		t.Fatalf("Churn with the module off = %v", err)
	}
}

func TestChurnCountsTheWeeksLinesAndTokens(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.Churn, o.TokenSpend = true, true })
	ctx := t.Context()
	now := r.clock.Now() // Tuesday 24 Nov 2026, 09:00
	for _, ev := range []contract.Event{
		{Kind: contract.EventSession, Tool: "codex", Repo: "/r", Session: "s", Tokens: 1200, Time: now.Add(-2 * time.Hour)},
		{Kind: contract.EventCommit, Repo: "/r", Commit: "a1", Subject: "x", Added: 40, Removed: 4, Time: now.Add(-110 * time.Minute)},
		{
			Kind: contract.EventCommit, Repo: "/r", Commit: "b2", Subject: "y", Added: 3, Time: now.Add(-time.Minute),
			Trailers: map[string]string{"Co-Authored-By": "Claude <noreply@anthropic.com>"},
		},
		{Kind: contract.EventCommit, Repo: "/r", Commit: "c3", Subject: "z", Added: 9, Removed: 1, Time: now.AddDate(0, 0, -7)}, // last week
	} {
		if _, err := r.core.Record(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	w, err := r.core.Churn(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if w.From.Weekday() != time.Monday || w.Added != 43 || w.Removed != 4 || w.Tokens != 1200 {
		t.Fatalf("week = %+v", w)
	}
	want := []churn.Tool{{Name: "codex", Added: 40, Removed: 4, Tokens: 1200}, {Name: "claude-code", Added: 3}}
	if len(w.Tools) != 2 || w.Tools[0] != want[0] || w.Tools[1] != want[1] {
		t.Fatalf("tools = %+v", w.Tools)
	}
	last, _ := r.core.Churn(ctx, 1)
	if last.Added != 9 || last.Tools[0].Name != churn.You {
		t.Fatalf("last week = %+v", last)
	}

	r2 := newRigWith(t, func(o *core.Options) { o.Churn = true })
	_, _ = r2.core.Record(ctx, contract.Event{Kind: contract.EventSession, Tool: "codex", Repo: "/r", Session: "s", Tokens: 50, Time: now})
	if w, _ := r2.core.Churn(ctx, 0); w.Tokens != 0 {
		t.Fatalf("token spend shown with token_spend off: %+v", w)
	}
}

func TestTheRecapCreditsCommitsLikeTheStrip(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	now := r.clock.Now()
	_, _ = r.core.Record(ctx, contract.Event{Kind: contract.EventSession, Tool: "codex", Repo: "/r", Session: "s", Tokens: 10, Time: now.Add(-time.Hour)})
	_, _ = r.core.Record(ctx, contract.Event{Kind: contract.EventCommit, Repo: "/r", Commit: "a", Subject: "x", Added: 5, Time: now.Add(-50 * time.Minute)})
	rep, err := r.core.Recap(ctx, core.RecapRequest{By: recap.ByTool})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 1 || rep.Rows[0].Name != "codex" || rep.Rows[0].Added != 5 {
		t.Fatalf("rows = %+v", rep.Rows)
	}
}
