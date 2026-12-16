//go:build integration

package core_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"herd/internal/core"
	"herd/internal/git"
	"herd/internal/lifecycle"
)

// gitSh runs a real git command to set a repo up. Only the test writes.
func gitSh(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[commit]\n\tgpgsign = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+cfg, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Sam", "GIT_AUTHOR_EMAIL=sam@example.com",
		"GIT_COMMITTER_NAME=Sam", "GIT_COMMITTER_EMAIL=sam@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestAMergedBranchInARealRepoFinishesItsTask merges a feature branch into
// main with a merge commit: its task goes to Done, Undo puts it back and
// the next sweep leaves it alone. Branches with no commits of their own,
// one behind main and one at main's head, never finish their tasks. The
// repo is only read.
func TestAMergedBranchInARealRepoFinishesItsTask(t *testing.T) {
	repo := t.TempDir()
	gitSh(t, repo, "init", "-q", "-b", "main")
	gitSh(t, repo, "commit", "-q", "--allow-empty", "-m", "start")
	gitSh(t, repo, "branch", "behind")
	gitSh(t, repo, "switch", "-q", "-c", "feat/ops")
	gitSh(t, repo, "commit", "-q", "--allow-empty", "-m", "add health check")
	gitSh(t, repo, "switch", "-q", "main")
	gitSh(t, repo, "commit", "-q", "--allow-empty", "-m", "main moves on")
	gitSh(t, repo, "merge", "-q", "--no-ff", "feat/ops", "-m", "merge feat/ops")
	gitSh(t, repo, "branch", "fresh")
	refs := gitSh(t, repo, "for-each-ref")

	r := newRigWith(t, func(o *core.Options) {
		o.OpenRepo = func(ctx context.Context, path string) (core.RepoReader, error) {
			return git.Open(ctx, path, "")
		}
	})
	ctx := t.Context()
	ops := movingTask(t, r, "Ops API", map[string]string{"repo": repo, "branch": "feat/ops"})
	behind := movingTask(t, r, "Behind", map[string]string{"repo": repo, "branch": "behind"})
	fresh := movingTask(t, r, "Fresh", map[string]string{"repo": repo, "branch": "fresh"})

	if _, err := r.core.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := r.core.Get(ctx, ops)
	if got.State != lifecycle.Done || got.Breadcrumb != "merged into main" {
		t.Fatalf("merged task: %s %q", got.State, got.Breadcrumb)
	}
	for _, ref := range []string{behind, fresh} {
		if s := stateOf(t, r, ref); s != lifecycle.Moving {
			t.Fatalf("a branch with no work of its own finished %s: %s", ref, s)
		}
	}

	if back, err := r.core.Undo(ctx, ops); err != nil || back.State != lifecycle.Moving {
		t.Fatalf("undo: %+v, %v", back, err)
	}
	if _, err := r.core.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if s := stateOf(t, r, ops); s != lifecycle.Moving {
		t.Fatalf("the same merge moved it again, to %s", s)
	}
	if after := gitSh(t, repo, "for-each-ref"); after != refs {
		t.Fatalf("refs changed:\n%s\nwant\n%s", after, refs)
	}
}
