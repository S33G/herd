package core_test

import (
	"testing"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/lifecycle"
	"herd/internal/metrics"
)

func TestMetricsCountWhatHerdKnows(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.Churn, o.TokenSpend = true, true })
	ctx := t.Context()
	a, _ := r.core.Add(ctx, core.AddRequest{Title: "One"})
	_, _ = r.core.Add(ctx, core.AddRequest{Title: "Two"})
	_, _ = r.core.Move(ctx, a.ShortID(), lifecycle.Moving, "")
	now := r.clock.Now()
	for _, ev := range []contract.Event{
		{Kind: contract.EventCommit, Repo: "/r", Commit: "a", Subject: "x", Added: 12, Removed: 3, Time: now},
		{Kind: contract.EventSession, Tool: "codex", Repo: "/elsewhere", Session: "s", Tokens: 400, Time: now},
		{Kind: contract.EventSession, Tool: "codex", Repo: "/elsewhere", Session: "s", Tokens: 100, Time: now},
	} {
		if _, err := r.core.Record(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	s, err := r.core.Metrics(ctx)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, c := range s.Items {
		counts[c.Type+"/"+c.State] = c.N
	}
	if counts["task/moving"] != 1 || counts["task/captured"] != 1 {
		t.Fatalf("items = %+v", s.Items)
	}
	if s.LooseEnds == 0 {
		t.Fatalf("loose ends = %d; the unlinked work should have left some", s.LooseEnds)
	}
	if s.Lines == nil || *s.Lines != (metrics.Lines{Added: 12, Removed: 3}) || s.Tokens["codex"] != 500 || s.Sessions["codex"] != 2 {
		t.Fatalf("snapshot = %+v, lines %+v", s, s.Lines)
	}

	off := newRig(t)
	s, err = off.core.Metrics(ctx)
	if err != nil || s.Lines != nil || s.Tokens != nil || s.Sessions != nil {
		t.Fatalf("with churn and token spend off = %+v, %v", s, err)
	}
}
