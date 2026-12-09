package daemon_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/daemon"
)

func TestClaudeCodePlansReachTheNoticedCard(t *testing.T) {
	home := shortHome(t)
	sessions := t.TempDir()
	line, _ := json.Marshal(map[string]any{
		"type": "assistant", "sessionId": "s1", "cwd": "/nowhere", "timestamp": "2026-12-02T08:00:00Z",
		"message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "name": "ExitPlanMode", "input": map[string]any{"plan": "# Ops API\n\n- [ ] routes"}}}},
	})
	if err := os.MkdirAll(filepath.Join(sessions, "p"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sessions, "p", "s1.jsonl")
	if err := os.WriteFile(file, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	written := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	if err := os.Chtimes(file, written, written); err != nil {
		t.Fatal(err)
	}
	cfg := "sources:\n  claude_code:\n    enabled: true\n    dir: " + sessions + "\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		// An hour after the file was written: inside the week that's read
		// back on first sight.
		_ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clock.NewFake(written.Add(time.Hour)), Version: "t"})
	}()
	t.Cleanup(func() { cancel(); <-done })
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)

	deadline := time.After(10 * time.Second)
	for {
		card, err := c.Auto(t.Context())
		if err == nil && len(card.Items) == 1 {
			if it := card.Items[0]; it.Title != "Ops API" || it.Author != "tool:claude-code" || !it.Plan {
				t.Fatalf("noticed = %+v", it)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatalf("the plan never reached the noticed card: %+v, %v", card, err)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestReviewsWaitingOnGitHubAreNeedsYou(t *testing.T) {
	home := shortHome(t)
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer from-env" {
			http.Error(w, "Bad credentials", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"total_count": 1, "items": [{"number": 12, "title": "Fix login",
			"html_url": "https://github.com/o/r/pull/12", "repository_url": "https://api.github.com/repos/o/r"}]}`))
	}))
	defer gh.Close()
	t.Setenv("HERD_TEST_GITHUB_TOKEN", "from-env")
	cfg := "sources:\n  github:\n    enabled: true\n    url: " + gh.URL + "\n    token_env: HERD_TEST_GITHUB_TOKEN\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clock.NewFake(time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)), Version: "t"})
	}()
	t.Cleanup(func() { cancel(); <-done })
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)

	deadline := time.After(10 * time.Second)
	for {
		items, err := c.List(t.Context(), api.ListOptions{States: []string{"needs_you"}})
		if err == nil && len(items) == 1 {
			if it := items[0]; it.Title != "Review #12: Fix login (o/r)" || it.Author != "tool:github" || it.Links["url"] != "https://github.com/o/r/pull/12" {
				t.Fatalf("review = %+v", it)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatalf("the review never showed as Needs you: %+v, %v", items, err)
		case <-time.After(20 * time.Millisecond):
		}
	}
}
