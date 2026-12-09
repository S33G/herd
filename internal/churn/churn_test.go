package churn_test

import (
	"testing"
	"time"

	"herd/internal/churn"
	"herd/internal/state"
)

var mon = time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC) // a Monday

func at(day int, hour int) time.Time {
	return mon.AddDate(0, 0, day).Add(time.Duration(hour) * time.Hour)
}

func TestToolFromTrailers(t *testing.T) {
	for want, trailers := range map[string]map[string]string{
		"claude-code": {"Co-Authored-By": "Claude Opus 5.5 <noreply@anthropic.com>"},
		"codex":       {"co-authored-by": "Codex <codex@openai.com>"},
		"cursor":      {"Co-authored-by": "Cursor Agent <cursoragent@cursor.com>"},
		"copilot":     {"Co-authored-by": "Copilot <175728472+Copilot@users.noreply.github.com>"},
		"":            {"Co-authored-by": "Sam Lee <sam@example.com>", "Refs": "claude"},
	} {
		if got := churn.ToolFromTrailers(trailers); got != want {
			t.Errorf("ToolFromTrailers(%v) = %q, want %q", trailers, got, want)
		}
	}
	if got := churn.ToolFromTrailers(nil); got != "" {
		t.Errorf("no trailers = %q", got)
	}
}

func TestCommitsAreCreditedToANearbySessionOfTheSameWork(t *testing.T) {
	work := []state.Work{
		{At: at(0, 10), Kind: "session", Tool: "codex", Repo: "/r", Tokens: 100},
		{At: at(0, 10).Add(20 * time.Minute), Kind: "commit", Repo: "/r", Added: 30}, // near codex's session
		{At: at(0, 13), Kind: "commit", Repo: "/r", Added: 5},                        // nobody nearby
		{At: at(1, 9), Kind: "session", Tool: "claude-code", Item: "T1", Repo: "/other", Tokens: 50},
		{At: at(1, 9).Add(10 * time.Minute), Kind: "commit", Item: "T1", Repo: "/r", Added: 7}, // same task
		{At: at(1, 9).Add(5 * time.Minute), Kind: "commit", Repo: "/elsewhere", Added: 1},      // other repo, other task
		{At: at(2, 9), Kind: "commit", Repo: "/r", Tool: "cursor", Added: 2},                   // trailer already said
		{At: at(2, 9).Add(time.Minute), Kind: "session", Tool: "codex", Repo: "/r"},            // doesn't override it
		{At: at(3, 9), Kind: "session", Tool: "codex", Repo: "/r"},
		{At: at(3, 9).Add(5 * time.Minute), Kind: "session", Tool: "claude-code", Repo: "/r"},
		{At: at(3, 9).Add(6 * time.Minute), Kind: "commit", Repo: "/r", Added: 4}, // the nearer session wins
	}
	got := churn.Attribute(work)
	want := map[int]string{1: "codex", 2: "", 4: "claude-code", 5: "", 6: "cursor", 10: "claude-code"}
	for i, tool := range want {
		if got[i].Tool != tool {
			t.Errorf("work[%d] credited to %q, want %q", i, got[i].Tool, tool)
		}
	}
	if work[1].Tool != "" {
		t.Error("Attribute changed its input")
	}
}

func TestBuildAWeek(t *testing.T) {
	work := []state.Work{
		{At: at(0, 10), Kind: "session", Tool: "codex", Repo: "/r", Tokens: 640_000},
		{At: at(0, 10).Add(5 * time.Minute), Kind: "commit", Repo: "/r", Added: 300, Removed: 80},
		{At: at(1, 11), Kind: "commit", Repo: "/r", Added: 150, Removed: 40},
		{At: at(1, 12), Kind: "session", Tool: "claude-code", Repo: "/q", Tokens: 590_000, Added: 999}, // session lines aren't commits
		{At: at(4, 16), Kind: "commit", Repo: "/r", Tool: "claude-code", Added: 10, Removed: 5},
		{At: at(4, 17), Kind: "push", Repo: "/r"},
		{At: at(7, 1), Kind: "commit", Repo: "/r", Added: 1000}, // next week
	}
	w := churn.Build(mon, time.UTC, work, true)
	if !w.From.Equal(mon) || len(w.Days) != 7 || w.Added != 460 || w.Removed != 125 || w.Tokens != 1_230_000 || !w.Approximate {
		t.Fatalf("week = %+v", w)
	}
	if d := w.Days[1]; !d.Day.Equal(at(1, 0)) || d.Added != 150 || d.Removed != 40 {
		t.Fatalf("Tuesday = %+v", d)
	}
	wantTools := []churn.Tool{
		{Name: "codex", Added: 300, Removed: 80, Tokens: 640_000},
		{Name: "claude-code", Added: 10, Removed: 5, Tokens: 590_000},
		{Name: "you", Added: 150, Removed: 40},
	}
	if len(w.Tools) != len(wantTools) {
		t.Fatalf("tools = %+v", w.Tools)
	}
	for i, tl := range wantTools {
		if w.Tools[i] != tl {
			t.Errorf("tool %d = %+v, want %+v", i, w.Tools[i], tl)
		}
	}

	off := churn.Build(mon, time.UTC, work, false)
	if off.Tokens != 0 || off.Added != 460 {
		t.Fatalf("without token spend = %+v", off)
	}
	for _, tl := range off.Tools {
		if tl.Tokens != 0 {
			t.Fatalf("token spend shown while off: %+v", off.Tools)
		}
	}
}

func TestDaysFollowTheTimeZone(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no time zone data")
	}
	from := time.Date(2026, 11, 30, 0, 0, 0, 0, ny)
	late := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC) // Monday evening in New York
	w := churn.Build(from, ny, []state.Work{{At: late, Kind: "commit", Added: 9}}, false)
	if w.Days[0].Added != 9 {
		t.Fatalf("days = %+v", w.Days)
	}
}
