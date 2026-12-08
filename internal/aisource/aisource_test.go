package aisource_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"herd/internal/aisource"
	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/contract/contracttest"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// marks is an in-memory Bookmarks.
type marks struct {
	mu sync.Mutex
	m  map[string]string
}

func (b *marks) Bookmark(_ context.Context, k string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.m[k], nil
}

func (b *marks) SetBookmark(_ context.Context, k, v string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil {
		b.m = map[string]string{}
	}
	b.m[k] = v
	return nil
}

// collect runs src until want events arrive, or fails.
func collect(t *testing.T, src contract.Source, want int) []contract.Event {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ch := make(chan contract.Event, 64)
	done := make(chan error, 1)
	go func() { done <- src.Start(ctx, func(e contract.Event) { ch <- e }) }()
	var got []contract.Event
	timeout := time.After(5 * time.Second)
	for len(got) < want {
		select {
		case e := <-ch:
			got = append(got, e)
		case <-timeout:
			t.Fatalf("got %d events, want %d: %+v", len(got), want, got)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-ch:
		t.Fatalf("an extra event: %+v", e)
	default:
	}
	return got
}

func write(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// repo makes a folder that looks like a Git repo, with a subfolder.
func repo(t *testing.T) (root, sub string) {
	t.Helper()
	root = t.TempDir()
	sub = filepath.Join(root, "cmd")
	for _, d := range []string{filepath.Join(root, ".git"), sub} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root, sub
}

func waitForWaiter(t *testing.T, clk *clock.Fake) {
	t.Helper()
	for clk.Waiters() == 0 {
		runtime.Gosched()
	}
}

func TestTitleOf(t *testing.T) {
	for in, want := range map[string]string{
		"# Ops API\n\n- [ ] routes":     "Ops API",
		"\n\nAdd the cache layer\nthen": "Add the cache layer",
		"## Plan: tidy up":              "Plan: tidy up",
		strings.Repeat("a", 100):        strings.Repeat("a", 79) + "…",
	} {
		if got := aisource.TitleOf(in); got != want {
			t.Errorf("TitleOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRepoOf(t *testing.T) {
	root, sub := repo(t)
	if got := aisource.RepoOf(sub); got != root {
		t.Fatalf("RepoOf = %q", got)
	}
	if got := aisource.RepoOf(t.TempDir()); got != "" {
		t.Fatalf("outside a repo = %q", got)
	}
	if got := aisource.RepoOf(""); got != "" {
		t.Fatalf("empty = %q", got)
	}
}

func TestSourcesPassTheSourceKit(t *testing.T) {
	contracttest.Source(t, func(t *testing.T) contract.Source {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "p", "s.jsonl"), claudeUsage("s1", "/x", "", t0, 10))
		return &aisource.ClaudeCode{Dir: dir, Clock: clock.NewFake(t0), Marks: &marks{}}
	})
}

// contextWithEvents runs src through one scan and returns what it emitted.
func contextWithEvents(t *testing.T, src contract.Source) (func() []contract.Event, context.CancelFunc) {
	t.Helper()
	clk, ok := clockOf(src)
	if !ok {
		t.Fatal("no fake clock")
	}
	ctx, cancel := context.WithCancel(t.Context())
	var mu sync.Mutex
	var got []contract.Event
	go func() {
		_ = src.Start(ctx, func(e contract.Event) { mu.Lock(); got = append(got, e); mu.Unlock() })
	}()
	return func() []contract.Event {
		waitForWaiter(t, clk)
		mu.Lock()
		defer mu.Unlock()
		return got
	}, cancel
}

func clockOf(src contract.Source) (*clock.Fake, bool) {
	switch s := src.(type) {
	case *aisource.ClaudeCode:
		c, ok := s.Clock.(*clock.Fake)
		return c, ok
	case *aisource.Codex:
		c, ok := s.Clock.(*clock.Fake)
		return c, ok
	case *aisource.Cursor:
		c, ok := s.Clock.(*clock.Fake)
		return c, ok
	}
	return nil, false
}

func TestDefaultDirs(t *testing.T) {
	home := "/home/me"
	for _, c := range []struct{ tool, goos, want string }{
		{"claude_code", "linux", "/home/me/.claude/projects"},
		{"codex", "darwin", "/home/me/.codex/sessions"},
		{"cursor", "darwin", "/home/me/Library/Application Support/Cursor/User/globalStorage"},
		{"cursor", "linux", "/home/me/.config/Cursor/User/globalStorage"},
		{"cursor", "windows", filepath.Join("C:/Users/me/AppData/Roaming", "Cursor", "User", "globalStorage")},
	} {
		if got := aisource.DefaultDir(c.tool, c.goos, home, "C:/Users/me/AppData/Roaming"); got != filepath.FromSlash(c.want) && got != c.want {
			t.Errorf("%s on %s = %q, want %q", c.tool, c.goos, got, c.want)
		}
	}
	if got := aisource.DefaultDir("vim", "linux", home, ""); got != "" {
		t.Errorf("unknown tool = %q", got)
	}
}
