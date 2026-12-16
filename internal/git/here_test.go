package git_test

import (
	"os"
	"path/filepath"
	"testing"

	"herd/internal/git"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRootFindsTheNearestRepoAbove(t *testing.T) {
	repo := t.TempDir()
	write(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/feat/ops\n")
	deep := filepath.Join(repo, "cmd", "app")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := git.Root(deep); got != repo {
		t.Fatalf("Root = %q, want %q", got, repo)
	}
	if got := git.Root(t.TempDir()); got != "" {
		t.Fatalf("Root outside a repo = %q", got)
	}
}

func TestHeadBranchReadsHEADWithoutRunningGit(t *testing.T) {
	repo := t.TempDir()
	write(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/feat/ops\n")
	if got := git.HeadBranch(repo); got != "feat/ops" {
		t.Fatalf("branch = %q", got)
	}
	write(t, filepath.Join(repo, ".git", "HEAD"), "4b825dc642cb6eb9a060e54bf8d69288fbee4904\n")
	if got := git.HeadBranch(repo); got != "" {
		t.Fatalf("detached = %q", got)
	}
}

func TestHeadBranchFollowsAWorktreesGitFile(t *testing.T) {
	main := t.TempDir()
	write(t, filepath.Join(main, ".git", "worktrees", "wt", "HEAD"), "ref: refs/heads/spike\n")
	wt := t.TempDir()
	write(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.Join(main, ".git", "worktrees", "wt")+"\n")
	if got := git.Root(wt); got != wt {
		t.Fatalf("Root = %q", got)
	}
	if got := git.HeadBranch(wt); got != "spike" {
		t.Fatalf("branch = %q", got)
	}
}
