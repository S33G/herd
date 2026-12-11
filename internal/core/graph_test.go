package core_test

import (
	"testing"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/graph"
)

func TestTheGraphFollowsTheSpaceAndFilter(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.MCP = true })
	ctx := t.Context()
	home, _ := r.core.Add(ctx, core.AddRequest{Title: "Home lab", Spaces: []string{"home"}})
	_, _ = r.core.Add(ctx, core.AddRequest{Title: "Work thing", Spaces: []string{"work"}})
	rep, err := r.core.Report(ctx, contract.Event{Kind: contract.EventPlan, Tool: "codex", Title: "Codex plan", Text: "- [ ] a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.core.Report(ctx, contract.Event{Kind: contract.EventItem, Tool: "claude-code", Text: "a note", ItemID: home.ShortID()}); err != nil {
		t.Fatal(err)
	}

	g, err := r.core.Graph(ctx, "home", graph.Everyone)
	if err != nil || len(g.Plans) != 1 || g.Plans[0].Title != "Home lab" || g.Plans[0].Notes != 1 {
		t.Fatalf("home graph = %+v, %v", g, err)
	}
	if got := g.Plans[0].WorkedOn; len(got) != 1 || got[0] != "claude-code" {
		t.Fatalf("worked on = %v", got)
	}
	tools, _ := r.core.Graph(ctx, "", graph.Tools)
	if len(tools.Plans) != 1 || tools.Plans[0].ID != rep.Item.ID.String() || tools.Plans[0].CreatedBy != "codex" {
		t.Fatalf("tools graph = %+v", tools.Plans)
	}
}
