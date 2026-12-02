package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTimeboxCommands(t *testing.T) {
	home := shortHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("modules:\n  timebox: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	home = withDaemonAt(t, home)
	out, _, code := herd(t, home, "timebox")
	if code != 0 || !strings.Contains(out, "No time boxes") {
		t.Fatalf("empty: %d %q", code, out)
	}
	out, _, _ = herd(t, home, "add", "Ops API")
	ref := strings.Fields(out)[0]
	if out, errOut, code := herd(t, home, "timebox", "start", ref, "25m"); code != 0 || !strings.Contains(out, "25:00 left") {
		t.Fatalf("start: %d %q %q", code, out, errOut)
	}
	if out, _, code := herd(t, home, "timebox", "extend", ref, "5m"); code != 0 || !strings.Contains(out, "30:00") {
		t.Fatalf("extend: %d %q", code, out)
	}
	if out, _, code := herd(t, home, "timebox", "pause", ref); code != 0 || !strings.Contains(out, "paused") {
		t.Fatalf("pause: %d %q", code, out)
	}
	if out, _, _ := herd(t, home, "timebox"); !strings.Contains(out, "Ops API") || !strings.Contains(out, "paused") {
		t.Fatalf("list: %q", out)
	}
	if out, _, code := herd(t, home, "timebox", "cancel", ref); code != 0 || !strings.Contains(out, "Cancelled") {
		t.Fatalf("cancel: %d %q", code, out)
	}
	if _, _, code := herd(t, home, "timebox", "extend", ref); code != 2 {
		t.Fatalf("extend with no length: code %d", code)
	}
}

func TestClockFace(t *testing.T) {
	for secs, want := range map[int]string{0: "0:00", 59: "0:59", 25 * 60: "25:00", 3725: "1:02:05", -30: "-0:30"} {
		if got := clockFace(secs); got != want {
			t.Errorf("clockFace(%d) = %q, want %q", secs, got, want)
		}
	}
}
