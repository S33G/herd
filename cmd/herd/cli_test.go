package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/daemon"
)

func shortHome(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hc")
	if err != nil {
		t.Fatal(err)
	}
	if len(dir) > 80 {
		_ = os.Remove(dir)
		if dir, err = os.MkdirTemp("/tmp", "hc"); err != nil {
			t.Skip("no short temp dir:", err)
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// withDaemon starts a daemon on a fresh home and returns the home.
func withDaemon(t *testing.T) string {
	t.Helper()
	return withDaemonAt(t, shortHome(t))
}

// withDaemonAt runs a daemon on a home the test has already set up.
func withDaemonAt(t *testing.T, home string) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clock.NewFake(time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)), Version: "t"})
	}()
	t.Cleanup(func() { cancel(); <-done })
	c := api.Dial(daemon.SocketPath(home))
	deadline := time.After(5 * time.Second)
	for {
		if _, err := c.Health(t.Context()); err == nil {
			return home
		}
		select {
		case <-deadline:
			t.Fatal("daemon never came up")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func herd(t *testing.T, home string, args ...string) (string, string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(append([]string{"--home", home}, args...), &out, &errOut)
	return out.String(), errOut.String(), code
}

func TestStatusWithoutADaemonSaysHowToStartOne(t *testing.T) {
	_, errOut, code := herd(t, shortHome(t), "status")
	if code != 1 || !strings.Contains(errOut, "herd daemon") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestAddListShowMoveDropSearch(t *testing.T) {
	home := withDaemon(t)

	out, errOut, code := herd(t, home, "add", "--space", "personal", "--tag", "spike", "Price", "tracker", "spike")
	if code != 0 {
		t.Fatalf("add: %d %s", code, errOut)
	}
	short := strings.Fields(out)[0]
	if len(short) != 4 {
		t.Fatalf("add printed %q, want the short id first", out)
	}
	if _, _, code := herd(t, home, "add", "--note", "ferry idea"); code != 0 {
		t.Fatal("add note failed")
	}

	out, _, _ = herd(t, home, "ls")
	if !strings.Contains(out, "Price tracker spike") || !strings.Contains(out, "captured") || strings.Contains(out, "ferry") {
		t.Fatalf("ls (tasks by default):\n%s", out)
	}
	out, _, _ = herd(t, home, "ls", "--notes")
	if !strings.Contains(out, "ferry idea") {
		t.Fatalf("ls --notes:\n%s", out)
	}

	out, _, code = herd(t, home, "show", short)
	if code != 0 || !strings.Contains(out, "title: Price tracker spike") || !strings.Contains(out, "spaces: personal") {
		t.Fatalf("show:\n%s", out)
	}

	if out, errOut, code = herd(t, home, "move", short, "moving"); code != 0 || !strings.Contains(out, "moving") {
		t.Fatalf("move: %d %s %s", code, out, errOut)
	}
	if _, errOut, code = herd(t, home, "move", short, "captured"); code != 1 || !strings.Contains(errOut, "can't move") {
		t.Fatalf("bad move: %d %s", code, errOut)
	}

	out, _, _ = herd(t, home, "search", "track")
	if !strings.Contains(out, "Price tracker spike") {
		t.Fatalf("search:\n%s", out)
	}

	out, _, code = herd(t, home, "status")
	if code != 0 || !strings.Contains(out, "2 items") {
		t.Fatalf("status: %d %s", code, out)
	}
}

func TestDropNeedsAReason(t *testing.T) {
	home := withDaemon(t)
	out, _, _ := herd(t, home, "add", "maybe")
	short := strings.Fields(out)[0]
	if _, _, code := herd(t, home, "drop", short); code != 2 {
		t.Fatalf("drop without reason: code %d", code)
	}
	if out, errOut, code := herd(t, home, "drop", short, "not", "worth", "it"); code != 0 || !strings.Contains(out, "dropped") {
		t.Fatalf("drop: %d %s %s", code, out, errOut)
	}
}

func TestUsageErrors(t *testing.T) {
	home := shortHome(t)
	for _, args := range [][]string{{"add"}, {"show"}, {"move", "abcd"}, {"ls", "--bogus"}, {"--home"}} {
		var out, errOut bytes.Buffer
		if code := run(append([]string{"--home", home}, args...), &out, &errOut); code != 2 {
			t.Errorf("%v: code %d, stderr %q", args, code, errOut.String())
		}
	}
}

func TestStatusShowsWhereTheWebUIIs(t *testing.T) {
	home := withDaemon(t)
	out, _, _ := herd(t, home, "status")
	if !strings.Contains(out, "web UI: off (set web.enabled: true in config.yaml)") {
		t.Fatalf("status with the web UI off = %q", out)
	}

	home = shortHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("web: {enabled: true, addr: \"127.0.0.1:0\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	withDaemonAt(t, home)
	out, _, _ = herd(t, home, "status")
	if !strings.Contains(out, "web UI: http://127.0.0.1:") {
		t.Fatalf("status with the web UI on = %q", out)
	}
}

func TestServicePrintShowsTheUnitWithoutWritingIt(t *testing.T) {
	home := shortHome(t)
	out, errOut, code := herd(t, home, "service", "print")
	if code != 0 || !strings.Contains(out, "daemon") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

// The unit logs into the Herd home, so on a fresh machine install must
// make that folder: the service manager won't start a job whose log it
// can't open.
func TestServiceInstallMakesTheHerdHome(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	home := filepath.Join(user, ".herd")
	out, errOut, code := herd(t, home, "service", "install")
	if code != 0 {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
	if fi, err := os.Stat(home); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 && runtime.GOOS != "windows" {
		t.Fatalf("herd home after install: %v, %v", fi, err)
	}
}

func TestEditLinkPinBoardAndToday(t *testing.T) {
	home := withDaemon(t)
	out, _, _ := herd(t, home, "add", "--space", "work", "API skeleton")
	short := strings.Fields(out)[0]

	if _, errOut, code := herd(t, home, "edit", short, "--title", "Gantry API skeleton", "--timeout", "4h", "--pin"); code != 0 {
		t.Fatalf("edit: %s", errOut)
	}
	if _, errOut, code := herd(t, home, "link", short, "repo=gantry-ops", "branch=feat/api"); code != 0 {
		t.Fatalf("link: %s", errOut)
	}
	out, _, _ = herd(t, home, "show", short)
	for _, want := range []string{"title: Gantry API skeleton", "repo: gantry-ops", "branch: feat/api"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}
	if _, _, code := herd(t, home, "link", short, "nonsense"); code != 2 {
		t.Error("link without key=value accepted")
	}

	_, _, _ = herd(t, home, "move", short, "moving")
	out, _, _ = herd(t, home, "board")
	if !strings.Contains(out, "DOING") || !strings.Contains(out, "Gantry API skeleton") {
		t.Fatalf("board:\n%s", out)
	}
	out, _, _ = herd(t, home, "today")
	if !strings.Contains(out, "Gantry API skeleton") {
		t.Fatalf("today:\n%s", out)
	}
	if _, errOut, code := herd(t, home, "undo", short); code != 1 || !strings.Contains(errOut, "nothing to undo") {
		t.Fatalf("undo: %d %s", code, errOut)
	}
}

func TestInboxListsFreeFloatingNotes(t *testing.T) {
	home := withDaemon(t)
	out, _, _ := herd(t, home, "add", "a task")
	short := strings.Fields(out)[0]
	_, _, _ = herd(t, home, "add", "--note", "loose thought")
	_, _, _ = herd(t, home, "add", "--note", "--parent", short, "attached thought")
	out, _, _ = herd(t, home, "inbox")
	if !strings.Contains(out, "loose thought") || strings.Contains(out, "attached thought") {
		t.Fatalf("inbox:\n%s", out)
	}
}
