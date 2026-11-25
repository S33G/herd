//go:build integration

package gitwatch_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/gitwatch"
)

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+cfg, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Sam", "GIT_AUTHOR_EMAIL=sam@example.com",
		"GIT_COMMITTER_NAME=Sam", "GIT_COMMITTER_EMAIL=sam@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestWatchingARealRepo(t *testing.T) {
	remote := t.TempDir()
	run(t, remote, "init", "-q", "--bare", "-b", "main")
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	write := func(body string) {
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		run(t, dir, "add", "a.txt")
	}
	write("one\n")
	run(t, dir, "commit", "-q", "-m", "first")
	run(t, dir, "remote", "add", "origin", remote)
	run(t, dir, "push", "-q", "-u", "origin", "main")

	w := gitwatch.New(gitwatch.Options{
		Clock: clock.NewFake(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)),
		Repos: func() []string { return []string{dir} },
	})
	var got []contract.Event
	emit := func(e contract.Event) { got = append(got, e) }
	w.Poll(t.Context(), emit)

	run(t, dir, "switch", "-q", "-c", "feat/api")
	write("one\ntwo\n")
	run(t, dir, "commit", "-q", "-m", "add the api", "-m", "Herd: 01ABCD")
	w.Poll(t.Context(), emit)
	run(t, dir, "push", "-q", "-u", "origin", "feat/api")
	w.Poll(t.Context(), emit)

	kinds := []contract.EventKind{}
	for _, e := range got {
		kinds = append(kinds, e.Kind)
	}
	want := []contract.EventKind{contract.EventBranchCreated, contract.EventCommit, contract.EventPush}
	if len(kinds) != len(want) {
		t.Fatalf("got %v, want %v (%+v)", kinds, want, got)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("got %v, want %v", kinds, want)
		}
	}
	if c := got[1]; c.Subject != "add the api" || c.Trailers["Herd"] != "01ABCD" || c.Branch != "feat/api" || c.Added != 1 {
		t.Fatalf("commit = %+v", c)
	}
}
