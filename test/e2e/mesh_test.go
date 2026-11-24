//go:build e2e

// Package e2e runs end-to-end tests against the Docker test mesh in
// test/mesh. Run them with `task test:e2e`, which starts and stops the mesh.
package e2e

import (
	"os/exec"
	"strings"
	"testing"
)

const (
	composeFile = "../mesh/compose.yaml"
	network     = "herd-mesh_mesh"
	remoteURL   = "git://git-remote/gantry-ops.git"
)

var nodes = []string{"laptop", "devbox", "homelab"}

func compose(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, err := exec.Command("docker", append([]string{"compose", "-f", composeFile}, args...)...).CombinedOutput()
	return string(out), err
}

func onNode(t *testing.T, node string, args ...string) (string, error) {
	t.Helper()
	return compose(t, append([]string{"exec", "-T", node}, args...)...)
}

func container(node string) string { return "herd-mesh-" + node + "-1" }

func TestEveryNodeRunsHerd(t *testing.T) {
	for _, n := range nodes {
		out, err := onNode(t, n, "herd", "version")
		if err != nil || !strings.HasPrefix(out, "herd ") {
			t.Errorf("%s: herd version = %q, %v", n, out, err)
		}
	}
}

func TestEveryNodeRunsADaemonThatTakesItems(t *testing.T) {
	for _, n := range nodes {
		if out, err := onNode(t, n, "herd", "status"); err != nil || !strings.Contains(out, "running") {
			t.Errorf("%s: herd status = %q, %v", n, out, err)
			continue
		}
		if out, err := onNode(t, n, "herd", "add", "e2e check on "+n); err != nil {
			t.Errorf("%s: herd add: %v\n%s", n, err, out)
			continue
		}
		if out, err := onNode(t, n, "herd", "search", "e2e"); err != nil || !strings.Contains(out, "e2e check on "+n) {
			t.Errorf("%s: herd search = %q, %v", n, out, err)
		}
	}
}

func TestEveryNodeReachesTheGitRemote(t *testing.T) {
	for _, n := range nodes {
		if out, err := onNode(t, n, "git", "ls-remote", remoteURL); err != nil {
			t.Errorf("%s cannot reach the remote: %v\n%s", n, err, out)
		}
	}
}

func TestPartitionCutsANodeOffAndHealRestoresIt(t *testing.T) {
	const n = "devbox"

	if out, err := exec.Command("docker", "network", "disconnect", network, container(n)).CombinedOutput(); err != nil {
		t.Fatalf("partition: %v\n%s", err, out)
	}
	healed := false
	heal := func() {
		if healed {
			return
		}
		healed = true
		if out, err := exec.Command("docker", "network", "connect", network, container(n)).CombinedOutput(); err != nil {
			t.Fatalf("heal: %v\n%s", err, out)
		}
	}
	t.Cleanup(heal)

	if _, err := onNode(t, n, "git", "ls-remote", remoteURL); err == nil {
		t.Fatalf("%s reached the remote while partitioned", n)
	}

	heal()
	if out, err := onNode(t, n, "git", "ls-remote", remoteURL); err != nil {
		t.Fatalf("%s cannot reach the remote after healing: %v\n%s", n, err, out)
	}
}
