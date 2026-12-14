package recap_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/recap"
	"herd/internal/state"
)

var (
	from = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC) // a Monday
	to   = from.Add(7 * 24 * time.Hour)
	day  = 24 * time.Hour
)

func task(title, repo, author string, st lifecycle.State) item.Item {
	it := item.Item{ID: ulid.Make(), Type: item.Task, Title: title, State: st, Author: author}
	if repo != "" {
		it.Links = map[string]string{"repo": repo}
	}
	return it
}

func input() recap.Input {
	api := task("Gantry ops API", "/code/gantry", "you", lifecycle.Done)
	cache := task("Cache layer", "/code/gantry", "tool:claude-code", lifecycle.Moving)
	bench := task("LLM benchmark", "/code/lab", "you", lifecycle.GoingCold)
	card := task("Card valuation idea", "", "you", lifecycle.Parked)
	id := func(it item.Item) string { return it.ID.String() }
	return recap.Input{
		From: from, To: to, Location: time.UTC,
		Items: []item.Item{api, cache, bench, card},
		Moves: []state.Move{
			{At: from.Add(1 * time.Hour), Item: id(cache), From: "", To: "captured"}, // made, not moved
			{At: from.Add(2 * time.Hour), Item: id(api), From: "planned", To: "moving"},
			{At: from.Add(day + time.Hour), Item: id(cache), From: "captured", To: "moving"},
			{At: from.Add(3 * day), Item: id(api), From: "moving", To: "done"},
			{At: from.Add(3 * day), Item: id(bench), From: "moving", To: "going_cold"},
			{At: from.Add(4 * day), Item: id(card), From: "captured", To: "parked"},
		},
		Work: []state.Work{
			{At: from.Add(2 * time.Hour), Item: id(api), Repo: "/code/gantry", Kind: "commit", Added: 800, Removed: 200},
			{At: from.Add(day), Item: id(cache), Repo: "/code/gantry", Kind: "session", Tool: "claude-code", Tokens: 1_200_000},
			{At: from.Add(2 * day), Repo: "/code/lab", Kind: "commit", Added: 40, Removed: 15},
		},
		LooseEnds: 2,
	}
}

func TestBuildLeadsWithWinsAndGroupsByProject(t *testing.T) {
	r := recap.Build(input(), recap.ByProject)
	if len(r.Wins) != 1 || r.Wins[0] != "Gantry ops API" {
		t.Fatalf("wins = %v", r.Wins)
	}
	if len(r.LetGo) != 1 || r.LetGo[0] != "Card valuation idea (parked)" {
		t.Fatalf("let go = %v", r.LetGo)
	}
	if len(r.WentCold) != 1 || r.WentCold[0] != "LLM benchmark" {
		t.Fatalf("went cold = %v", r.WentCold)
	}
	want := []recap.Row{
		{Name: "gantry", Moved: 2, Done: 1, Tokens: 1_200_000, Added: 800, Removed: 200},
		{Name: "lab", Moved: 1, Added: 40, Removed: 15},
		{Name: "No project", Moved: 1},
	}
	if len(r.Rows) != len(want) {
		t.Fatalf("rows = %+v", r.Rows)
	}
	for i, w := range want {
		if r.Rows[i] != w {
			t.Errorf("row %d = %+v; want %+v", i, r.Rows[i], w)
		}
	}
	if r.Total != (recap.Row{Name: "Total", Moved: 4, Done: 1, Tokens: 1_200_000, Added: 840, Removed: 215}) {
		t.Fatalf("total = %+v", r.Total)
	}
}

func TestBuildByDayAndByTool(t *testing.T) {
	r := recap.Build(input(), recap.ByDay)
	names := []string{}
	for _, row := range r.Rows {
		names = append(names, row.Name)
	}
	if strings.Join(names, ",") != "Mon 7 Dec,Tue 8 Dec,Wed 9 Dec,Thu 10 Dec,Fri 11 Dec" {
		t.Fatalf("days = %v", names)
	}
	r = recap.Build(input(), recap.ByTool)
	if len(r.Rows) != 2 || r.Rows[0].Name != "claude-code" || r.Rows[0].Tokens != 1_200_000 || r.Rows[0].Moved != 1 ||
		r.Rows[1].Name != "you" || r.Rows[1].Added != 840 || r.Rows[1].Moved != 3 {
		t.Fatalf("tools = %+v", r.Rows)
	}
}

func TestMarkdown(t *testing.T) {
	got := recap.Markdown(recap.Build(input(), recap.ByProject))
	want := `# Week of 7 Dec 2026

## Wins

- Gantry ops API
- Let go on purpose: Card valuation idea (parked)

## By project

| Project | Plans moved | Done | Tokens | Lines +/- |
| --- | --- | --- | --- | --- |
| gantry | 2 | 1 | 1.2M | +800 / -200 |
| lab | 1 | 0 | 0 | +40 / -15 |
| No project | 1 | 0 | 0 | +0 / -0 |
| **Total** | 4 | 1 | 1.2M | +840 / -215 |

Went cold: LLM benchmark
Loose ends found: 2
`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestAQuietWeekIsFine(t *testing.T) {
	got := recap.Markdown(recap.Build(recap.Input{From: from, To: to}, recap.ByDay))
	if !strings.Contains(got, "Nothing finished this week, and that's fine.") || strings.Contains(got, "| Day") {
		t.Fatalf("quiet week:\n%s", got)
	}
}

func TestTokens(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 950: "950", 95_000: "95k", 310_400: "310k", 1_200_000: "1.2M", 12_000_000: "12M"} {
		if got := recap.Tokens(n); got != want {
			t.Errorf("Tokens(%d) = %q; want %q", n, got, want)
		}
	}
}

func TestParseBy(t *testing.T) {
	for in, want := range map[string]recap.By{"": recap.ByProject, "project": recap.ByProject, "day": recap.ByDay, "tool": recap.ByTool} {
		if got, err := recap.ParseBy(in); err != nil || got != want {
			t.Errorf("ParseBy(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := recap.ParseBy("colour"); err == nil {
		t.Fatal("ParseBy accepted colour")
	}
}

func TestAcrossMachinesInTheMarkdown(t *testing.T) {
	r := recap.Build(recap.Input{From: from, To: to}, recap.ByProject)
	r.AcrossMachines = []string{"herd-core: laptop ahead by 3 commits (2 unpushed) on main, devbox behind"}
	got := recap.Markdown(r)
	if !strings.HasSuffix(got, "\n## Across machines\n\n- herd-core: laptop ahead by 3 commits (2 unpushed) on main, devbox behind\n") {
		t.Fatalf("got\n%s", got)
	}
}
