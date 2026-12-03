package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResumeCommand(t *testing.T) {
	home := shortHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("modules:\n  session_resume: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	home = withDaemonAt(t, home)
	out, _, _ := herd(t, home, "add", "Ops API")
	ref := strings.Fields(out)[0]
	herd(t, home, "add", "--note", "--parent", ref, "use chi, not gin")
	out, errOut, code := herd(t, home, "resume", ref)
	if code != 0 || !strings.Contains(out, "Ops API") || !strings.Contains(out, "use chi, not gin") {
		t.Fatalf("resume: %d %q %q", code, out, errOut)
	}
	if _, _, code := herd(t, home, "resume"); code != 2 {
		t.Fatalf("no ref: code %d", code)
	}
}
