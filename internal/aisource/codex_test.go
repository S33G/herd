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

func codexLine(at time.Time, typ string, payload map[string]any) string {
	b, _ := json.Marshal(map[string]any{"timestamp": at.Format(time.RFC3339Nano), "type": typ, "payload": payload})
	return string(b)
}

func codexTokens(at time.Time, in, cached, out int) string {
	return codexLine(at, "event_msg", map[string]any{"type": "token_count", "info": map[string]any{
		"last_token_usage":  map[string]any{"input_tokens": in, "cached_input_tokens": cached, "output_tokens": out, "total_tokens": in + out},
		"total_token_usage": map[string]any{"input_tokens": 999999},
	}})
}

func TestCodexSessionsAndPlans(t *testing.T) {
	root, sub := repo(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "2026", "12", "01", "rollout-2026-12-01T09-00-00-abc.jsonl")
	steps, _ := json.Marshal(map[string]any{"explanation": "Cache layer", "plan": []any{
		map[string]any{"step": "Add the cache", "status": "completed"},
		map[string]any{"step": "Wire it in", "status": "in_progress"},
	}})
	write(t, file,
		codexLine(t0, "session_meta", map[string]any{"id": "abc", "cwd": sub, "git": map[string]any{"branch": "feat/cache", "repository_url": "x"}}),
		codexLine(t0, "response_item", map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "never kept"}}}),
		codexTokens(t0.Add(time.Minute), 1000, 800, 50),
		codexLine(t0.Add(2*time.Minute), "event_msg", map[string]any{"type": "item_completed", "item": map[string]any{"type": "Plan", "id": "p1", "text": "# Ops API\n\n- [ ] routes"}}),
		codexLine(t0.Add(3*time.Minute), "response_item", map[string]any{"type": "function_call", "name": "update_plan", "arguments": string(steps)}),
		codexTokens(t0.Add(4*time.Minute), 10, 0, 5),
	)
	b := &marks{}
	got := collect(t, &aisource.Codex{Dir: dir, Clock: clock.NewFake(t0), Marks: b}, 3)
	first, second, session := got[0], got[1], got[2]
	if first.Kind != contract.EventPlan || first.Tool != "codex" || first.Session != "abc" || first.Title != "Ops API" || first.Repo != root || first.Branch != "feat/cache" {
		t.Fatalf("first plan = %+v", first)
	}
	if second.Title != "Cache layer" || second.Text != "- [x] Add the cache\n- [ ] Wire it in" {
		t.Fatalf("checklist plan = %+v", second)
	}
	if session.Kind != contract.EventSession || session.Tokens != 200+50+10+5 || session.Repo != root || !session.Time.Equal(t0.Add(4*time.Minute)) {
		t.Fatalf("session = %+v", session)
	}

	// The session's folder and branch are remembered past the bookmark.
	write(t, file, codexTokens(t0.Add(5*time.Minute), 4, 0, 1))
	got = collect(t, &aisource.Codex{Dir: dir, Clock: clock.NewFake(t0), Marks: b}, 1)
	if got[0].Tokens != 5 || got[0].Session != "abc" || got[0].Repo != root || got[0].Branch != "feat/cache" {
		t.Fatalf("after restart = %+v", got[0])
	}
}
