//go:build e2e

package e2e

import (
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

// Sync rounds run every 2s on the test mesh. Repo reports are rebuilt at
// most once a minute, so drift steps get longer.
const (
	syncWait  = 45 * time.Second
	driftWait = 3 * time.Minute
)

// eventually retries check until it passes or within runs out, then fails
// with the last thing check said.
func eventually(t *testing.T, within time.Duration, what string, check func() (bool, string)) {
	t.Helper()
	deadline := time.After(within)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := ""
	for {
		ok, said := check()
		if ok {
			return
		}
		last = said
		select {
		case <-deadline:
			t.Fatalf("%s: gave up after %s; last output:\n%s", what, within, last)
		case <-tick.C:
		}
	}
}

// herd runs herd on a node and fails the test if it fails.
func herd(t *testing.T, node string, args ...string) string {
	t.Helper()
	out, err := onNode(t, node, append([]string{"herd"}, args...)...)
	if err != nil {
		t.Fatalf("%s: herd %s: %v\n%s", node, strings.Join(args, " "), err, out)
	}
	return out
}

// add captures a task on a node and returns its short id.
func add(t *testing.T, node, title string) string {
	t.Helper()
	fields := strings.Fields(herd(t, node, "add", title))
	if len(fields) == 0 {
		t.Fatalf("%s: herd add printed nothing", node)
	}
	return fields[0]
}

// word is a made-up word to search for, so runs don't see each other's items.
func word() string { return "w" + strings.ToLower(rand.Text()[:10]) }

func shows(t *testing.T, node string, args []string, want string) func() (bool, string) {
	return func() (bool, string) {
		out, err := onNode(t, node, append([]string{"herd"}, args...)...)
		return err == nil && strings.Contains(out, want), out
	}
}

func lacks(t *testing.T, node string, args []string, unwanted string) func() (bool, string) {
	return func() (bool, string) {
		out, err := onNode(t, node, append([]string{"herd"}, args...)...)
		return err == nil && !strings.Contains(out, unwanted), out
	}
}

func setBody(t *testing.T, node, ref, body string) {
	t.Helper()
	out, err := onNode(t, node, "sh", "-c", `printf '%s\n' "$1" > /tmp/body.md && herd edit "$2" --body-file /tmp/body.md`, "sh", body, ref)
	if err != nil {
		t.Fatalf("%s: edit %s: %v\n%s", node, ref, err, out)
	}
}

func gitOn(t *testing.T, node string, args ...string) {
	t.Helper()
	full := append([]string{"git", "-C", "/home/herd/code/gantry-ops", "-c", "user.name=e2e", "-c", "user.email=e2e@example.com", "-c", "commit.gpgsign=false"}, args...)
	if out, err := onNode(t, node, full...); err != nil {
		t.Fatalf("%s: %s: %v\n%s", node, strings.Join(args, " "), err, out)
	}
}

func TestAnItemAddedOnOneNodeReachesEveryNode(t *testing.T) {
	w := word()
	add(t, "laptop", "Renew the certs "+w)
	for _, n := range []string{"devbox", "homelab"} {
		eventually(t, syncWait, n+" sees the laptop's item", shows(t, n, []string{"search", w}, "Renew the certs "+w))
	}

	ref := add(t, "homelab", "Rotate the backups "+w)
	herd(t, "homelab", "move", ref, "moving")
	eventually(t, syncWait, "laptop sees homelab's move", shows(t, "laptop", []string{"search", "Rotate"}, "moving"))
}

func TestANudgeAnsweredOnOneNodeIsAnsweredOnEvery(t *testing.T) {
	ref := add(t, "laptop", "Review the deploy script "+word())
	herd(t, "laptop", "move", ref, "moving")
	herd(t, "laptop", "move", ref, "needs_you")
	for _, n := range nodes {
		eventually(t, syncWait, n+" asks about it", shows(t, n, []string{"nudge"}, ref))
	}

	herd(t, "devbox", "nudge", "snooze", ref, "1w")
	for _, n := range []string{"laptop", "homelab"} {
		eventually(t, syncWait, n+" stops asking", lacks(t, n, []string{"nudge"}, ref))
	}
}

func TestTheSameRepoOnThreeMachines(t *testing.T) {
	t.Cleanup(func() {
		for _, n := range []string{"laptop", "devbox"} {
			_, _ = onNode(t, n, "git", "-C", "/home/herd/code/gantry-ops", "reset", "-q", "--hard", "origin/main")
		}
	})

	eventually(t, driftWait, "copies match", shows(t, "homelab", []string{"drift"}, "gantry-ops  Duplicate, in sync"))

	gitOn(t, "laptop", "commit", "-q", "--allow-empty", "-m", "laptop work")
	eventually(t, driftWait, "laptop is ahead", shows(t, "homelab", []string{"drift"},
		"gantry-ops  laptop ahead by 1 commit (1 unpushed) on main, devbox and homelab behind"))

	gitOn(t, "devbox", "commit", "-q", "--allow-empty", "-m", "devbox work")
	eventually(t, driftWait, "laptop and devbox diverged", shows(t, "homelab", []string{"drift"}, "diverged on main between"))
	out := herd(t, "laptop", "drift")
	if !strings.Contains(out, "devbox") || !strings.Contains(out, "laptop") {
		t.Fatalf("drift on laptop doesn't name both machines:\n%s", out)
	}
}

func TestEditsOnBothSidesOfAPartitionBecomeAConflict(t *testing.T) {
	w := word()
	ref := add(t, "laptop", "Plan the migration "+w)
	eventually(t, syncWait, "devbox has the item", shows(t, "devbox", []string{"search", w}, ref))

	heal := partition(t, "devbox")
	setBody(t, "laptop", ref, "Move the database first. "+w)
	setBody(t, "devbox", ref, "Move the queue first. "+w)
	heal()

	// Every machine ends up holding both edits: one kept, one set aside.
	for _, n := range nodes {
		eventually(t, syncWait, n+" holds the conflict", func() (bool, string) {
			out, err := onNode(t, n, "herd", "mesh", "conflicts")
			return err == nil && strings.Contains(out, "Plan the migration "+w) &&
				strings.Contains(out, "Move the database first. "+w) && strings.Contains(out, "Move the queue first. "+w), out
		})
	}

	herd(t, "laptop", "mesh", "resolve", ref, "keep")
	for _, n := range nodes {
		eventually(t, syncWait, n+" has no conflict", lacks(t, n, []string{"mesh", "conflicts"}, "Plan the migration "+w))
	}
	want := strings.TrimSpace(herd(t, "laptop", "show", ref))
	for _, n := range []string{"devbox", "homelab"} {
		eventually(t, syncWait, n+" has the settled body", func() (bool, string) {
			out := strings.TrimSpace(herd(t, n, "show", ref))
			return out == want, out
		})
	}
}

func TestARestartedNodeCatchesUp(t *testing.T) {
	w := word()
	before := add(t, "homelab", "Written before the restart "+w)
	eventually(t, syncWait, "laptop has homelab's item", shows(t, "laptop", []string{"search", w}, before))

	if out, err := compose(t, "stop", "homelab"); err != nil {
		t.Fatalf("stop homelab: %v\n%s", err, out)
	}
	t.Cleanup(func() { _, _ = compose(t, "up", "-d", "--wait", "homelab") })
	after := add(t, "laptop", "Written while homelab was down "+w)
	if out, err := compose(t, "up", "-d", "--wait", "homelab"); err != nil {
		t.Fatalf("start homelab: %v\n%s", err, out)
	}

	eventually(t, syncWait, "homelab catches up", shows(t, "homelab", []string{"search", w}, after))
	if out := herd(t, "homelab", "search", w); !strings.Contains(out, before) {
		t.Fatalf("homelab lost its own item over the restart:\n%s", out)
	}
}
