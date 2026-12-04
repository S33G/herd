package main

import (
	"strings"
	"testing"
)

func TestRecapCommand(t *testing.T) {
	home := withDaemonAt(t, shortHome(t))
	out, _, _ := herd(t, home, "add", "Ops API")
	ref := strings.Fields(out)[0]
	herd(t, home, "move", ref, "moving")
	herd(t, home, "move", ref, "done")

	out, errOut, code := herd(t, home, "recap", "--by", "day")
	if code != 0 || !strings.HasPrefix(out, "# Week of ") || !strings.Contains(out, "- Ops API") || !strings.Contains(out, "| Day |") {
		t.Fatalf("recap: %d %q %q", code, out, errOut)
	}
	if _, errOut, code := herd(t, home, "recap", "--by", "colour"); code != 1 || !strings.Contains(errOut, "project, day or tool") {
		t.Fatalf("bad grouping: %d %q", code, errOut)
	}
	if _, _, code := herd(t, home, "recap", "extra"); code != 2 {
		t.Fatalf("extra args: %d", code)
	}
}
