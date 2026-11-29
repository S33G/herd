package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureIsOffUntilSwitchedOn(t *testing.T) {
	home := withDaemon(t)
	_, errOut, code := herd(t, home, "capture", "an idea")
	if code != 1 || !strings.Contains(errOut, "modules.quick_capture") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestCapturePromoteFileClear(t *testing.T) {
	home := shortHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("modules:\n  quick_capture: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	home = withDaemonAt(t, home)
	out, errOut, code := herd(t, home, "capture", "Price", "tracker", "spike")
	if code != 0 || !strings.Contains(out, "Price tracker spike") {
		t.Fatalf("capture: %d %q %q", code, out, errOut)
	}
	ref := strings.Fields(out)[0]
	if out, _, code = herd(t, home, "promote", ref); code != 0 || !strings.Contains(out, "captured") {
		t.Fatalf("promote: %d %q", code, out)
	}
	out, _, _ = herd(t, home, "capture", "rate limit is 60/min")
	note := strings.Fields(out)[0]
	if out, errOut, code = herd(t, home, "file", note, ref); code != 0 {
		t.Fatalf("file: %d %q %q", code, out, errOut)
	}
	out, _, _ = herd(t, home, "capture", "asdf")
	junk := strings.Fields(out)[0]
	if out, errOut, code = herd(t, home, "clear", junk); code != 0 || !strings.Contains(out, "Cleared") {
		t.Fatalf("clear: %d %q %q", code, out, errOut)
	}
}
