//go:build e2e

// Package e2e runs end-to-end tests against the Docker test mesh in
// test/mesh. Run them with `task test:e2e`, which starts and stops the mesh.
package e2e

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

const (
	network   = "herd-mesh_mesh"
	remoteURL = "git://git-remote/gantry-ops.git"
)

var nodes = []string{"laptop", "devbox", "homelab"}

// composeFiles are the Compose files the mesh was started with:
// $HERD_E2E_COMPOSE, comma-separated, or the mTLS mesh.
func composeFiles() []string {
	if v := os.Getenv("HERD_E2E_COMPOSE"); v != "" {
		return strings.Split(v, ",")
	}
	return []string{"../mesh/compose.yaml"}
}

func compose(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var full []string
	for _, f := range composeFiles() {
		full = append(full, "-f", f)
	}
	out, err := exec.Command("docker", append(append([]string{"compose"}, full...), args...)...).CombinedOutput()
	return string(out), err
}

func onNode(t *testing.T, node string, args ...string) (string, error) {
	t.Helper()
	return compose(t, append([]string{"exec", "-T", node}, args...)...)
}

// netContainer is the container holding a node's network: the node
// itself, or with $HERD_E2E_NET_SUFFIX set, a sidecar such as its
// WireGuard container.
func netContainer(node string) string {
	return "herd-mesh-" + node + os.Getenv("HERD_E2E_NET_SUFFIX") + "-1"
}

// partition cuts a node off the mesh network and returns a function that
// reconnects it; the reconnect also runs at the end of the test.
func partition(t *testing.T, node string) (heal func()) {
	t.Helper()
	if out, err := exec.Command("docker", "network", "disconnect", network, netContainer(node)).CombinedOutput(); err != nil {
		t.Fatalf("partition %s: %v\n%s", node, err, out)
	}
	healed := false
	heal = func() {
		if healed {
			return
		}
		healed = true
		if out, err := exec.Command("docker", "network", "connect", network, netContainer(node)).CombinedOutput(); err != nil {
			t.Fatalf("heal %s: %v\n%s", node, err, out)
		}
	}
	t.Cleanup(heal)
	return heal
}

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
	heal := partition(t, n)

	if _, err := onNode(t, n, "git", "ls-remote", remoteURL); err == nil {
		t.Fatalf("%s reached the remote while partitioned", n)
	}

	heal()
	if out, err := onNode(t, n, "git", "ls-remote", remoteURL); err != nil {
		t.Fatalf("%s cannot reach the remote after healing: %v\n%s", n, err, out)
	}
}
