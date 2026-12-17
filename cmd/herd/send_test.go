package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRun stands in for running the clipboard or editor.
type fakeRun struct {
	argv  []string
	stdin string
}

func swapRun(t *testing.T) *fakeRun {
	t.Helper()
	f := &fakeRun{}
	old := runCmd
	runCmd = func(argv []string, stdin io.Reader, _, _ io.Writer) error {
		f.argv = argv
		if stdin != nil {
			b, _ := io.ReadAll(stdin)
			f.stdin = string(b)
		}
		return nil
	}
	t.Cleanup(func() { runCmd = old })
	return f
}

func TestSendCommand(t *testing.T) {
	// The runner is fake, but clipboard discovery still checks PATH.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "wl-copy"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	home := shortHome(t)
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("modules:\n  handoff: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	withDaemonAt(t, home)
	added, _, _ := herd(t, home, "add", "Ops API plan")
	ref := strings.Fields(added)[0]

	got, errOut, code := herd(t, home, "send", ref)
	if code != 0 || !strings.Contains(got, "clipboard, editor, file") {
		t.Fatalf("targets: %d %q %q", code, got, errOut)
	}
	run := swapRun(t)
	got, errOut, code = herd(t, home, "send", ref, "clipboard")
	if code != 0 || !strings.Contains(got, "Copied") || !strings.Contains(run.stdin, "title: Ops API plan") {
		t.Fatalf("clipboard: %d %q %q %+v", code, got, errOut, run)
	}
	t.Setenv("VISUAL", "myedit --wait")
	got, errOut, code = herd(t, home, "send", ref, "editor")
	if code != 0 || len(run.argv) != 3 || run.argv[0] != "myedit" || run.argv[1] != "--wait" {
		t.Fatalf("editor: %d %q %q %v", code, got, errOut, run.argv)
	}
	if b, err := os.ReadFile(run.argv[2]); err != nil || !strings.Contains(string(b), "title: Ops API plan") {
		t.Fatalf("the editor got %q, %v", b, err)
	}
	got, errOut, code = herd(t, home, "send", ref, "file", out)
	if code != 0 || !strings.Contains(got, out) {
		t.Fatalf("file: %d %q %q", code, got, errOut)
	}
	if _, errOut, code = herd(t, home, "send", ref, "fax"); code != 1 || !strings.Contains(errOut, "no such hand-off target") {
		t.Fatalf("unknown: %d %q", code, errOut)
	}
	if _, _, code = herd(t, home, "send"); code != 2 {
		t.Fatalf("no ref: %d", code)
	}
}

func TestSendIsOffByDefault(t *testing.T) {
	home := withDaemon(t)
	added, _, _ := herd(t, home, "add", "x")
	swapRun(t)
	if _, errOut, code := herd(t, home, "send", strings.Fields(added)[0], "clipboard"); code != 1 || !strings.Contains(errOut, "handoff") {
		t.Fatalf("%d %q", code, errOut)
	}
}
