package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"herd/internal/api"
	"herd/internal/drift"
	"herd/internal/transport"
)

func TestMeshInitInviteJoin(t *testing.T) {
	laptop, devbox := t.TempDir(), t.TempDir()

	out, errOut, code := herd(t, laptop, "mesh", "init", "laptop")
	if code != 0 {
		t.Fatalf("init: %d %q", code, errOut)
	}
	if !strings.Contains(out, "herd mesh invite") {
		t.Errorf("init doesn't say what's next:\n%s", out)
	}
	for _, f := range []string{transport.CACertFile, transport.CAKeyFile, transport.CertFile, transport.KeyFile} {
		if _, err := os.Stat(filepath.Join(laptop, "mesh", f)); err != nil {
			t.Fatalf("init made no %s: %v", f, err)
		}
	}
	if _, errOut, code := herd(t, laptop, "mesh", "init", "laptop"); code != 1 || !strings.Contains(errOut, "already") {
		t.Fatalf("second init: %d %q", code, errOut)
	}

	bundle := filepath.Join(t.TempDir(), "for-devbox")
	out, errOut, code = herd(t, laptop, "mesh", "invite", "devbox", bundle)
	if code != 0 {
		t.Fatalf("invite: %d %q", code, errOut)
	}
	if !strings.Contains(out, "herd mesh join") || !strings.Contains(out, "private key") {
		t.Errorf("invite doesn't say how to join, or warn about the key:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(bundle, transport.CAKeyFile)); err == nil {
		t.Fatal("the invite carries the CA key")
	}

	if _, errOut, code := herd(t, devbox, "mesh", "join", bundle); code != 0 {
		t.Fatalf("join: %d %q", code, errOut)
	}
	id, err := transport.LoadIdentity(filepath.Join(devbox, "mesh"))
	if err != nil || id.Name() != "devbox" {
		t.Fatalf("devbox identity: %q %v", id.Name(), err)
	}

	out, _, code = herd(t, devbox, "mesh")
	if code != 0 || !strings.Contains(out, "devbox") || !strings.Contains(out, "off") {
		t.Fatalf("mesh status: %d\n%s", code, out)
	}
}

func TestMeshInviteNeedsTheCA(t *testing.T) {
	_, errOut, code := herd(t, t.TempDir(), "mesh", "invite", "devbox", t.TempDir())
	if code != 1 || !strings.Contains(errOut, "herd mesh init") {
		t.Fatalf("%d %q", code, errOut)
	}
}

func TestMeshJoinWontSwapMachines(t *testing.T) {
	home := t.TempDir()
	herd(t, home, "mesh", "init", "laptop")
	bundle := filepath.Join(t.TempDir(), "b")
	herd(t, home, "mesh", "invite", "devbox", bundle)
	if _, errOut, code := herd(t, home, "mesh", "join", bundle); code != 1 || !strings.Contains(errOut, "laptop") {
		t.Fatalf("join as another machine: %d %q", code, errOut)
	}
	renew := filepath.Join(t.TempDir(), "r")
	herd(t, home, "mesh", "invite", "laptop", renew)
	if _, errOut, code := herd(t, home, "mesh", "join", renew); code != 0 {
		t.Fatalf("renewing the same machine: %d %q", code, errOut)
	}
}

func TestMeshConflictsAndStatusFromTheDaemon(t *testing.T) {
	home := shortHome(t)
	cfg := "mesh:\n  enabled: true\n  name: laptop\n  transport: plain\n  listen: 127.0.0.1:0\n  peers:\n    - {name: devbox, addr: \"127.0.0.1:1\"}\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	withDaemonAt(t, home)

	out, errOut, code := herd(t, home, "mesh")
	if code != 0 || !strings.Contains(out, "laptop") || !strings.Contains(out, "devbox") || !strings.Contains(out, "Conflicts: none") {
		t.Fatalf("status: %d %q\n%s", code, errOut, out)
	}
	if out, _, code := herd(t, home, "mesh", "conflicts"); code != 0 || !strings.Contains(out, "No conflicts") {
		t.Fatalf("conflicts: %d\n%s", code, out)
	}
	ref, _, _ := herd(t, home, "add", "Calm task")
	if _, errOut, code := herd(t, home, "mesh", "resolve", strings.Fields(ref)[0], "keep"); code != 1 || !strings.Contains(errOut, "no conflict") {
		t.Fatalf("resolve a calm task: %d %q", code, errOut)
	}
	if _, _, code := herd(t, home, "mesh", "resolve", "x", "sideways"); code != 2 {
		t.Fatalf("bad choice: %d", code)
	}
}

func TestMeshConflictsWhileOffSaysHowToTurnItOn(t *testing.T) {
	home := withDaemonAt(t, shortHome(t))
	if _, errOut, code := herd(t, home, "mesh", "conflicts"); code != 1 || !strings.Contains(errOut, "mesh.enabled") {
		t.Fatalf("%d %q", code, errOut)
	}
}

func TestDriftCommand(t *testing.T) {
	home := shortHome(t)
	cfg := "modules:\n  duplicate_repos: true\nmesh:\n  enabled: true\n  name: laptop\n  transport: plain\n  listen: 127.0.0.1:0\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	withDaemonAt(t, home)
	if out, errOut, code := herd(t, home, "drift"); code != 0 || !strings.Contains(out, "No repo is on more than one machine") {
		t.Fatalf("%d %q\n%s", code, errOut, out)
	}
	off := withDaemonAt(t, shortHome(t))
	if _, errOut, code := herd(t, off, "drift"); code != 1 || !strings.Contains(errOut, "mesh.enabled") {
		t.Fatalf("off: %d %q", code, errOut)
	}
}

func TestDriftLines(t *testing.T) {
	got := driftLines([]api.DriftWarning{{
		Name: "herd-core", State: "ahead", Summary: "laptop ahead by 3 commits on main, devbox behind",
		Copies: []drift.Copy{{Machine: "devbox", Path: "/srv/herd-core"}, {Machine: "laptop", Path: "/code/herd-core", Unpushed: 2}},
	}})
	want := "herd-core  laptop ahead by 3 commits on main, devbox behind\n  devbox   /srv/herd-core\n  laptop   /code/herd-core  (2 unpushed)\n"
	if got != want {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}
