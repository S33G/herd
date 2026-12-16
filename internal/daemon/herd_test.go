package daemon_test

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/daemon"
	"herd/internal/item"
)

// TestRepoHerdFoldersShowUpLive checks that a plan in a watched repo's
// .herd folder appears, and that editing it (as a git pull would) shows
// without a restart.
func TestRepoHerdFoldersShowUpLive(t *testing.T) {
	home := shortHome(t)
	repo := t.TempDir()
	plans := filepath.Join(repo, ".herd", "plans")
	if err := os.MkdirAll(plans, 0o750); err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC))
	plan, _ := item.New(clk, rand.Reader, item.Task, "Plan in the repo")
	file := filepath.Join(plans, plan.FileName()) // a pull edits the file in place
	write := func() {
		data, _ := item.Marshal(plan)
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	cfg := "git:\n  repos: [" + filepath.ToSlash(repo) + "]\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clk, Version: "t"}) }()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)

	waitFor := func(title string) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			if got, err := c.Get(t.Context(), plan.ID.String()); err == nil && got.Title == title {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("never saw %q", title)
			case <-time.After(20 * time.Millisecond):
			}
			if clk.Waiters() > 0 {
				clk.Advance(daemon.ReloadEvery)
			} else {
				runtime.Gosched()
			}
		}
	}
	waitFor("Plan in the repo")
	plan.Title = "Plan in the repo, pulled"
	write()
	waitFor("Plan in the repo, pulled")
	if entries, _ := os.ReadDir(filepath.Join(home, "items")); len(entries) != 0 {
		t.Fatalf("copied into the home folder: %v", entries)
	}
}

func TestRepoConfigOverridesTheMachineTimeout(t *testing.T) {
	home := shortHome(t)
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".herd"), 0o750); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repo, ".herd", "config.yaml"), []byte("doing_timeout: 2h\n"), 0o600)
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clk, Version: "t"}) }()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	it, _ := c.Add(t.Context(), api.AddRequest{Title: "in a quick repo", Links: map[string]string{"repo": repo}})
	_, _ = c.Move(t.Context(), it.ShortID, "moving", "")
	deadline := time.After(10 * time.Second)
	for {
		got, _ := c.Get(t.Context(), it.ShortID)
		if got.State == "going_cold" {
			// The repo's 2h timeout must win over the machine's 72h
			// default. The bound is loose because the sweep reads the
			// repo with real git for its breadcrumb while this loop keeps
			// advancing the fake clock.
			if clk.Now().Sub(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)) > 24*time.Hour {
				t.Fatalf("swept only at %v", clk.Now())
			}
			return
		}
		select {
		case <-deadline:
			t.Fatalf("never swept; now %v", clk.Now())
		default:
		}
		if clk.Waiters() > 0 {
			clk.Advance(time.Minute)
		} else {
			runtime.Gosched()
		}
	}
}

// TestProjectSpacePinAppliesWithoutRestart pins a repo to a space through
// the API; a new item for that repo must land in the space straight away.
func TestProjectSpacePinAppliesWithoutRestart(t *testing.T) {
	home := shortHome(t)
	repo := t.TempDir()
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clk, Version: "t"}) }()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	if _, err := c.SetProjectSpace(t.Context(), repo, "work"); err != nil {
		t.Fatal(err)
	}
	it, err := c.Add(t.Context(), api.AddRequest{Title: "in the pinned repo", Links: map[string]string{"repo": repo}})
	if err != nil {
		t.Fatal(err)
	}
	if len(it.Spaces) != 1 || it.Spaces[0] != "work" {
		t.Fatalf("spaces = %v, want [work]", it.Spaces)
	}
	if _, err := c.SetProjectSpace(t.Context(), repo, ""); err != nil {
		t.Fatal(err)
	}
	it, _ = c.Add(t.Context(), api.AddRequest{Title: "after the pin went", Links: map[string]string{"repo": repo}})
	if len(it.Spaces) != 0 {
		t.Fatalf("spaces after unpinning = %v, want none", it.Spaces)
	}
}
