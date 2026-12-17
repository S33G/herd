//go:build integration

package daemon_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/daemon"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	_ = os.WriteFile(cfg, nil, 0o600)
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+cfg, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Sam", "GIT_AUTHOR_EMAIL=sam@example.com",
		"GIT_COMMITTER_NAME=Sam", "GIT_COMMITTER_EMAIL=sam@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// TestCommitsInAWatchedRepoReachTheBoard runs the daemon on a real repo:
// a commit on a branch named after a task links to it, and a commit on
// an unrelated branch becomes a loose end.
func TestCommitsInAWatchedRepoReachTheBoard(t *testing.T) {
	home := shortHome(t)
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "start")
	cfg := "git:\n  repos: [" + filepath.ToSlash(repo) + "]\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clk, Version: "t"}) }()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	task, _ := c.Add(t.Context(), api.AddRequest{Title: "Ops API skeleton"})

	// Wait for the first poll (the baseline) before changing the repo.
	for clk.Waiters() < 3 { // sweep, git and .herd reload loops all parked
		runtime.Gosched()
	}
	gitIn(t, repo, "switch", "-q", "-c", "feat/ops-api-skeleton")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "routes")
	gitIn(t, repo, "switch", "-q", "-c", "try-something")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "unrelated")

	deadline := time.After(10 * time.Second)
	for {
		got, _ := c.Get(t.Context(), task.ShortID)
		les, _ := c.LooseEnds(t.Context())
		if got.Links["branch"] == "feat/ops-api-skeleton" && len(les) == 1 && les[0].Branch == "try-something" {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("links %v, loose ends %+v", got.Links, les)
		case <-time.After(20 * time.Millisecond):
		}
		if clk.Waiters() >= 3 {
			clk.Advance(30 * time.Second)
		}
	}
}

// TestLeftoversShowAsLooseEnds runs the daemon with the worktrees and
// stashes module on: a branch with old commits that were never pushed
// shows as a loose end.
func TestLeftoversShowAsLooseEnds(t *testing.T) {
	home := shortHome(t)
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "start")
	gitIn(t, repo, "switch", "-q", "-c", "old-spike")
	t.Setenv("GIT_AUTHOR_DATE", "2026-11-01T10:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-11-01T10:00:00Z")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "spike")
	gitIn(t, repo, "switch", "-q", "main")
	cfg := "modules:\n  worktrees_and_stashes: true\ngit:\n  repos: [" + filepath.ToSlash(repo) + "]\n  loose_ends:\n    unpushed_after: 3d\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clk, Version: "t"}) }()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)

	deadline := time.After(10 * time.Second)
	for {
		les, _ := c.LooseEnds(t.Context())
		if len(les) == 1 && les[0].Kind == "unpushed" && les[0].Branch == "old-spike" && les[0].Subject == "never pushed" {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("loose ends %+v", les)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// TestFileSavesCountAsActivity runs the daemon with file-save detection
// on: saving a file in a repo touches the one task moving there.
func TestFileSavesCountAsActivity(t *testing.T) {
	home := shortHome(t)
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := "modules:\n  file_save: true\nfile_save:\n  debounce: 1s\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clk, Version: "t"}) }()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	task, _ := c.Add(t.Context(), api.AddRequest{Title: "Ops API", Links: map[string]string{"repo": repo}})
	_, _ = c.Move(t.Context(), task.ShortID, "moving", "")
	events, err := c.Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.After(15 * time.Second)
	file := filepath.Join(repo, "main.go")
	for {
		select {
		case ev := <-events:
			if ev.Kind == "item.touched" && ev.ID == task.ID {
				return
			}
		case <-deadline:
			t.Fatal("the save never touched the task")
		case <-time.After(50 * time.Millisecond):
			// Keep saving until the watcher has picked the repo up, and
			// step the clock so the save settles.
			_ = os.WriteFile(file, []byte("package main"), 0o600)
			clk.Advance(time.Second)
		}
	}
}

// TestNewBranchesAreAutoRecordedBeforePolling checks that creating a
// branch without switching to it or committing is enough, and that
// existing branches don't get recorded.
func TestNewBranchesAreAutoRecordedBeforePolling(t *testing.T) {
	home := shortHome(t)
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "start")
	gitIn(t, repo, "branch", "already-here")
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, repo, "worktree", "add", "-q", linked, "already-here")
	cfg := "modules:\n  auto_record: true\ngit:\n  repos: [" + filepath.ToSlash(linked) + "]\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clk, Version: "t"}) }()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	for clk.Waiters() < 3 {
		runtime.Gosched()
	}
	gitIn(t, repo, "branch", "feat/rate-limits")

	beforePoll := clk.Now().Add(time.Second)
	deadline := time.After(10 * time.Second)
	for {
		card, _ := c.Auto(t.Context())
		if len(card.Items) == 1 && card.Items[0].Title == "Rate limits" && card.Items[0].Links["branch"] == "feat/rate-limits" {
			les, _ := c.LooseEnds(t.Context())
			if len(les) != 0 {
				t.Fatalf("loose ends as well: %+v", les)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatalf("branch did not reach the auto-record card before polling: %+v", card)
		case <-time.After(20 * time.Millisecond):
		}
		if clk.Waiters() >= 4 && clk.Now().Before(beforePoll) {
			clk.Advance(250 * time.Millisecond)
		}
	}
}
