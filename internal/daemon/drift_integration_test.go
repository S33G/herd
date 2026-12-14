//go:build integration

package daemon_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/transport"
)

func TestDriftAcrossTwoDaemons(t *testing.T) {
	remote := filepath.Join(t.TempDir(), "herd-core.git")
	gitIn(t, filepath.Dir(remote), "init", "-q", "--bare", "-b", "main", remote)
	seed := t.TempDir()
	gitIn(t, seed, "init", "-q", "-b", "main")
	gitIn(t, seed, "commit", "-q", "--allow-empty", "-m", "first")
	gitIn(t, seed, "remote", "add", "origin", remote)
	gitIn(t, seed, "push", "-q", "origin", "main")

	clones := map[string]string{}
	for _, name := range []string{"laptop", "devbox"} {
		dir := filepath.Join(t.TempDir(), "herd-core")
		gitIn(t, filepath.Dir(dir), "clone", "-q", remote, dir)
		clones[name] = dir
	}
	for i := range 2 {
		f := filepath.Join(clones["laptop"], "f.txt")
		_ = os.WriteFile(f, []byte{byte('a' + i)}, 0o600)
		gitIn(t, clones["laptop"], "add", "f.txt")
		gitIn(t, clones["laptop"], "-c", "commit.gpgsign=false", "commit", "-q", "-m", "work")
	}

	ca, err := transport.NewCA(clock.NewFake(time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)), "test")
	if err != nil {
		t.Fatal(err)
	}
	aAddr, bAddr := freeAddr(t), freeAddr(t)
	extra := func(repo string) string {
		return "modules:\n  divergence: true\n  duplicate_repos: true\ngit:\n  repos: [" + repo + "]\n"
	}
	a := startMeshNode(t, "laptop", aAddr, map[string]string{"devbox": bAddr}, ca, extra(clones["laptop"]))
	b := startMeshNode(t, "devbox", bAddr, map[string]string{"laptop": aAddr}, ca, extra(clones["devbox"]))

	want := "laptop ahead by 2 commits (2 unpushed) on main, devbox behind"
	for _, n := range []*meshNode{a, b} {
		until(t, func() bool {
			ws, err := n.api.Drift(t.Context())
			return err == nil && len(ws) == 1 && ws[0].Summary == want && ws[0].Leader == "laptop" && ws[0].Name == "herd-core"
		}, a, b)
	}
}
