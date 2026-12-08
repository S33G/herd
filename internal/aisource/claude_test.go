package aisource_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"herd/internal/aisource"
	"herd/internal/clock"
	"herd/internal/contract"
)

func claudeUsage(session, cwd, branch string, at time.Time, out int) string {
	b, _ := json.Marshal(map[string]any{
		"type": "assistant", "sessionId": session, "cwd": cwd, "gitBranch": branch, "timestamp": at.Format(time.RFC3339Nano),
		"message": map[string]any{
			"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "secret words"}},
			"usage": map[string]any{"input_tokens": 3, "cache_creation_input_tokens": 100, "cache_read_input_tokens": 90000, "output_tokens": out},
		},
	})
	return string(b)
}

func claudePlan(session, cwd string, at time.Time, plan string) string {
	b, _ := json.Marshal(map[string]any{
		"type": "assistant", "sessionId": session, "cwd": cwd, "gitBranch": "feat/ops", "timestamp": at.Format(time.RFC3339Nano),
		"message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_1", "name": "ExitPlanMode", "input": map[string]any{"plan": plan, "planFilePath": "/p.md"}},
		}},
	})
	return string(b)
}

func TestClaudeCodeSessionsAndPlans(t *testing.T) {
	root, sub := repo(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "-code-r", "s1.jsonl")
	write(t, file,
		`{"type":"user","sessionId":"s1","cwd":"`+sub+`","message":{"role":"user","content":"a prompt Herd must never keep"}}`,
		claudeUsage("s1", sub, "feat/ops", t0, 50),
		claudeUsage("s1", sub, "feat/ops", t0.Add(time.Minute), 20),
		claudePlan("s1", sub, t0.Add(2*time.Minute), "# Ops API\n\n- [ ] routes"),
		`not json`,
		`{"type":"assistant","sessionId":"s1","timestamp":"`+t0.Format(time.RFC3339)+`","message":{"content":"a string, not blocks"}}`,
	)
	clk := clock.NewFake(t0.Add(time.Hour))
	b := &marks{}
	src := &aisource.ClaudeCode{Dir: dir, Clock: clk, Marks: b}
	got := collect(t, src, 2)

	plan, session := got[0], got[1]
	if plan.Kind != contract.EventPlan || plan.Tool != "claude-code" || plan.Session != "s1" || plan.Title != "Ops API" ||
		plan.Text != "# Ops API\n\n- [ ] routes" || plan.Repo != root || plan.Branch != "feat/ops" || !plan.Time.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("plan = %+v", plan)
	}
	if session.Kind != contract.EventSession || session.Tool != "claude-code" || session.Session != "s1" || session.Repo != root ||
		session.Branch != "feat/ops" || session.Tokens != 2*103+70 || !session.Time.Equal(t0.Add(2*time.Minute)) || session.Text != "" {
		t.Fatalf("session = %+v", session)
	}

	// A restart carries on from the bookmark: only new lines count.
	write(t, file, claudeUsage("s1", sub, "feat/ops", t0.Add(3*time.Minute), 7))
	got = collect(t, &aisource.ClaudeCode{Dir: dir, Clock: clk, Marks: b}, 1)
	if got[0].Tokens != 110 {
		t.Fatalf("after restart = %+v", got[0])
	}
}

func TestClaudeCodePollsForNewWork(t *testing.T) {
	_, sub := repo(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "p", "s2.jsonl")
	write(t, file, claudeUsage("s2", sub, "", t0, 1))
	clk := clock.NewFake(t0)
	src := &aisource.ClaudeCode{Dir: dir, Clock: clk, Marks: &marks{}}
	ctx := t.Context()
	ch := make(chan contract.Event, 8)
	go func() { _ = src.Start(ctx, func(e contract.Event) { ch <- e }) }()
	if e := <-ch; e.Tokens != 104 {
		t.Fatalf("first = %+v", e)
	}
	waitForWaiter(t, clk)
	write(t, file, claudeUsage("s2", sub, "", t0.Add(time.Minute), 2), `{"type":"assistant","sessionId":"s2"`) // the last line isn't finished
	clk.Advance(aisource.Poll)
	if e := <-ch; e.Tokens != 105 {
		t.Fatalf("polled = %+v", e)
	}
}

func TestOldHistoryIsSkippedOnFirstSight(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "p", "old.jsonl"), claudeUsage("old", "/x", "", t0, 5))
	write(t, filepath.Join(dir, "p", "new.jsonl"), claudeUsage("new", "/x", "", t0, 5))
	// Files keep the time they were written; Since is after that, so both
	// are old unless the new one is touched again after Since.
	src := &aisource.ClaudeCode{Dir: dir, Clock: clock.NewFake(t0), Marks: &marks{}, Since: t0.AddDate(1, 0, 0)}
	ctx, cancel := contextWithEvents(t, src)
	defer cancel()
	if got := ctx(); len(got) != 0 {
		t.Fatalf("history older than Since was counted: %+v", got)
	}
}
