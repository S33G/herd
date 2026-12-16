//go:build integration

package git_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"herd/internal/git"
)

// sh runs a real git command to set a repo up. Only the tests write.
func sh(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Sam", "GIT_AUTHOR_EMAIL=sam@example.com",
		"GIT_COMMITTER_NAME=Sam", "GIT_COMMITTER_EMAIL=sam@example.com",
		"GIT_CONFIG_GLOBAL="+emptyConfig(t), "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func real(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := real(t, t.TempDir())
	sh(t, dir, "init", "-q", "-b", "main")
	sh(t, dir, "config", "commit.gpgsign", "false")
	return dir
}

func commit(t *testing.T, dir, file, body, msg string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	sh(t, dir, "add", file)
	sh(t, dir, "commit", "-q", "-m", msg)
	return sh(t, dir, "rev-parse", "HEAD")
}

func TestEmptyRepoSnapshots(t *testing.T) {
	dir := newRepo(t)
	r, err := git.Open(context.Background(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Head != "" || s.Branch != "main" || len(s.Branches) != 0 || s.Dirty {
		t.Fatalf("empty repo snapshot = %+v", s)
	}
}

func TestOpenRefusesAPlainFolder(t *testing.T) {
	if _, err := git.Open(context.Background(), t.TempDir(), ""); err == nil {
		t.Fatal("opened a folder that isn't a repo")
	}
}

func TestSnapshotReadsBranchesWorktreesStashesAndUpstream(t *testing.T) {
	ctx := context.Background()
	remote := real(t, t.TempDir())
	sh(t, remote, "init", "-q", "--bare", "-b", "main")
	dir := newRepo(t)
	commit(t, dir, "a.txt", "one\n", "first")
	sh(t, dir, "remote", "add", "origin", remote)
	sh(t, dir, "push", "-q", "-u", "origin", "main")
	head := commit(t, dir, "a.txt", "one\ntwo\n", "second")
	sh(t, dir, "branch", "feat/api")
	wt := filepath.Join(real(t, t.TempDir()), "wt")
	sh(t, dir, "worktree", "add", "-q", wt, "feat/api")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("stashed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sh(t, dir, "stash", "push", "-q", "-m", "half done")
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	r, err := git.Open(ctx, filepath.Join(dir), "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Path != dir || s.Branch != "main" || s.Head != head || s.Remote != remote || !s.Dirty {
		t.Fatalf("snapshot = %+v", s)
	}
	var main git.Branch
	for _, b := range s.Branches {
		if b.Name == "main" {
			main = b
		}
	}
	if main.Upstream != "origin/main" || main.Ahead != 1 || main.Behind != 0 || main.UpstreamHead == "" || main.UpstreamHead == head {
		t.Fatalf("main = %+v", main)
	}
	if len(s.Worktrees) != 2 || s.Worktrees[1].Path != wt || s.Worktrees[1].Branch != "feat/api" {
		t.Fatalf("worktrees = %+v", s.Worktrees)
	}
	if len(s.Stashes) != 1 || !strings.Contains(s.Stashes[0].Message, "half done") || s.Stashes[0].Time.IsZero() {
		t.Fatalf("stashes = %+v", s.Stashes)
	}
}

func TestCommitsReadsNewWorkWithTrailersAndLines(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	base := commit(t, dir, "a.txt", "one\n", "first")
	commit(t, dir, "a.txt", "one\ntwo\nthree\n", "more lines\n\nHerd: 01ABCD")
	tip := commit(t, dir, "a.txt", "three\n", "fewer lines")
	r, _ := git.Open(ctx, dir, "")
	cs, err := r.Commits(ctx, []string{tip}, []string{base}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 || cs[0].Subject != "fewer lines" || cs[1].Trailers["Herd"] != "01ABCD" {
		t.Fatalf("commits = %+v", cs)
	}
	if cs[1].Added != 2 || cs[0].Removed != 2 || cs[0].Author != "Sam" {
		t.Fatalf("line counts = %+v", cs)
	}
}

// TestReadingChangesNothing checks the rule that Herd never changes the
// user's work: a snapshot leaves the .git folder byte-for-byte alone.
func TestReadingChangesNothing(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	commit(t, dir, "a.txt", "one\n", "first")
	// Touch the file so a plain `git status` would want to refresh the index.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := tree(t, filepath.Join(dir, ".git"))
	r, _ := git.Open(ctx, dir, "")
	for range 3 {
		if _, err := r.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if after := tree(t, filepath.Join(dir, ".git")); after != before {
		t.Fatalf(".git changed:\nbefore %s\nafter  %s", before, after)
	}
}

func tree(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			fmt.Fprintf(&b, "%s %s %d\n", p, info.ModTime(), info.Size())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func emptyConfig(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMergedListsBranchesContainedInAnother(t *testing.T) {
	dir := newRepo(t)
	commit(t, dir, "a", "1", "first")
	sh(t, dir, "branch", "done-work")
	sh(t, dir, "checkout", "-q", "-b", "open-work")
	commit(t, dir, "b", "2", "second")
	sh(t, dir, "checkout", "-q", "main")
	r, err := git.Open(context.Background(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Merged(context.Background(), "main")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != "[done-work main]" {
		t.Fatalf("merged = %v", got)
	}
}

func TestChangesListsUncommittedFiles(t *testing.T) {
	dir := newRepo(t)
	commit(t, dir, "a.go", "1", "first")
	commit(t, dir, "b.go", "1", "second")
	_ = os.WriteFile(filepath.Join(dir, "a.go"), []byte("2"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "new file.go"), []byte("x"), 0o600)
	_ = os.Remove(filepath.Join(dir, "b.go"))
	r, err := git.Open(context.Background(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Changes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != "[{M a.go} {D b.go} {? new file.go}]" {
		t.Fatalf("changes = %v", got)
	}
}

func TestRecentAndUnpushed(t *testing.T) {
	ctx := context.Background()
	remote := real(t, t.TempDir())
	sh(t, remote, "init", "-q", "--bare", "-b", "main")
	dir := newRepo(t)
	first := commit(t, dir, "a.txt", "1\n", "one")
	sh(t, dir, "remote", "add", "origin", remote)
	sh(t, dir, "push", "-q", "-u", "origin", "main")
	second := commit(t, dir, "a.txt", "2\n", "two")
	third := commit(t, dir, "a.txt", "3\n", "three")

	r, err := git.Open(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Recent(ctx, "main", 2)
	if err != nil || len(got) != 2 || got[0] != third || got[1] != second {
		t.Fatalf("Recent = %v, %v", got, err)
	}
	if all, _ := r.Recent(ctx, "main", 10); len(all) != 3 || all[2] != first {
		t.Fatalf("all = %v", all)
	}
	if n, err := r.Unpushed(ctx, "main"); err != nil || n != 2 {
		t.Fatalf("Unpushed = %d, %v", n, err)
	}
}

func TestHeadBranchMatchesARealRepoAndWorktree(t *testing.T) {
	dir := real(t, t.TempDir())
	repo := filepath.Join(dir, "r")
	sh(t, dir, "init", "-q", "-b", "main", repo)
	sh(t, repo, "commit", "-q", "--allow-empty", "-m", "first")
	sh(t, repo, "switch", "-q", "-c", "feat/ops")
	wt := filepath.Join(dir, "wt")
	sh(t, repo, "worktree", "add", "-q", "-b", "spike", wt)
	if got := git.HeadBranch(repo); got != "feat/ops" {
		t.Fatalf("repo branch = %q", got)
	}
	if got := git.HeadBranch(git.Root(filepath.Join(wt))); got != "spike" {
		t.Fatalf("worktree branch = %q", got)
	}
}

func TestOnFirstParentTellsAMergedBranchFromOneThatNeverLeft(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	commit(t, dir, "a", "1", "first")
	sh(t, dir, "branch", "fresh")
	sh(t, dir, "checkout", "-q", "-b", "feat")
	commit(t, dir, "b", "2", "feature work")
	sh(t, dir, "checkout", "-q", "main")
	commit(t, dir, "c", "3", "main moves on")
	sh(t, dir, "merge", "-q", "--no-ff", "feat", "-m", "merge feat")
	commit(t, dir, "d", "4", "after the merge")
	r, err := git.Open(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		commit string
		want   bool
	}{{"main", true}, {"fresh", true}, {"main~1", true}, {"feat", false}} {
		got, err := r.OnFirstParent(ctx, "main", tc.commit)
		if err != nil || got != tc.want {
			t.Errorf("OnFirstParent(main, %s) = %v, %v; want %v", tc.commit, got, err, tc.want)
		}
	}
	if _, err := r.OnFirstParent(ctx, "main", "no-such-branch"); err == nil {
		t.Error("a missing commit gave no error")
	}
}
