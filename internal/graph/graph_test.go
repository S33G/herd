package graph_test

import (
	"slices"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/graph"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/state"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func mk(n int, typ item.Type, title, author, parent, repo string, st lifecycle.State) item.Item {
	it := item.Item{
		ID: ulid.MustNew(ulid.Timestamp(t0)+uint64(n), nil), Type: typ, Title: title,
		Author: author, Parent: parent, Created: t0.Add(time.Duration(n) * time.Minute),
	}
	if typ == item.Task {
		it.State = st
	}
	if repo != "" {
		it.Links = map[string]string{"repo": repo}
	}
	return it
}

func TestEachTaskIsOneNodeWithItsWorkFoldedIn(t *testing.T) {
	ops := mk(1, item.Task, "Gantry ops API", "", "", "/code/gantry", lifecycle.Moving)
	bench := mk(2, item.Task, "LLM benchmark plan", "tool:claude-code", "", "/code/lab", lifecycle.Planned)
	spike := mk(3, item.Task, "Price tracker spike", "you", "", "", lifecycle.Captured)
	old := mk(4, item.Task, "Shipped", "", "", "/code/gantry", lifecycle.Done)
	note := mk(5, item.Note, "Rate limit is 60/min", "tool:codex", ops.ID.String(), "", "")
	mine := mk(6, item.Note, "Ask about auth", "", ops.ID.String(), "", "")
	loose := mk(7, item.Note, "Free-floating", "", "", "", "")
	items := []item.Item{ops, bench, spike, old, note, mine, loose}
	work := []state.Work{
		{At: t0, Item: ops.ID.String(), Kind: "commit", Added: 10},
		{At: t0, Item: ops.ID.String(), Kind: "commit", Tool: "codex", Added: 4},
		{At: t0, Item: ops.ID.String(), Kind: "session", Tool: "codex", Tokens: 900},
		{At: t0, Item: ops.ID.String(), Kind: "handoff", Tool: "clipboard"},
		{At: t0, Item: bench.ID.String(), Kind: "task", Tool: "claude-code"},
		{At: t0, Item: bench.ID.String(), Kind: "commit", Added: 2},
	}

	g := graph.Build(items, work, graph.Everyone)
	if len(g.Plans) != 3 {
		t.Fatalf("plans = %+v", g.Plans)
	}
	byTitle := map[string]graph.Node{}
	for _, n := range g.Plans {
		byTitle[n.Title] = n
	}
	n := byTitle["Gantry ops API"]
	if n.CreatedBy != graph.You || !slices.Equal(n.WorkedOn, []string{"codex"}) ||
		n.Commits != 2 || n.Sessions != 1 || n.Handoffs != 1 || n.Notes != 2 || n.Tokens != 900 || n.Repo != "/code/gantry" {
		t.Fatalf("ops node = %+v", n)
	}
	if b := byTitle["LLM benchmark plan"]; b.CreatedBy != "claude-code" || !slices.Equal(b.WorkedOn, []string{graph.You}) {
		t.Fatalf("bench node = %+v", b)
	}
	if s := byTitle["Price tracker spike"]; s.CreatedBy != graph.You || len(s.WorkedOn) != 0 {
		t.Fatalf("spike node = %+v", s)
	}

	wantRepos := []string{"/code/gantry", "/code/lab", ""}
	if len(g.Repos) != len(wantRepos) {
		t.Fatalf("repos = %+v", g.Repos)
	}
	for i, r := range g.Repos {
		if r.Path != wantRepos[i] {
			t.Errorf("repo %d = %q, want %q", i, r.Path, wantRepos[i])
		}
	}
	if g.Repos[0].Name != "gantry" || g.Repos[2].Name != "No project" || len(g.Repos[0].Plans) != 1 {
		t.Fatalf("repos = %+v", g.Repos)
	}
	if len(g.Notes) != 2 || g.Notes[0].Parent != ops.ID.String() {
		t.Fatalf("notes = %+v", g.Notes)
	}
}

func TestTheCreatorFilter(t *testing.T) {
	a := mk(1, item.Task, "Mine", "", "", "", lifecycle.Planned)
	b := mk(2, item.Task, "Codex's", "tool:codex", "", "", lifecycle.Planned)
	items := []item.Item{a, b}
	for f, want := range map[graph.Filter]string{graph.People: "Mine", graph.Tools: "Codex's"} {
		g := graph.Build(items, nil, f)
		if len(g.Plans) != 1 || g.Plans[0].Title != want {
			t.Errorf("filter %q = %+v", f, g.Plans)
		}
	}
	if _, err := graph.ParseFilter("robots"); err == nil {
		t.Error("ParseFilter took a filter that doesn't exist")
	}
	if f, err := graph.ParseFilter(""); err != nil || f != graph.Everyone {
		t.Errorf("empty filter = %q, %v", f, err)
	}
}
