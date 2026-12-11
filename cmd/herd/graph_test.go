package main

import (
	"strings"
	"testing"
)

func TestGraphCommand(t *testing.T) {
	home := withDaemonAt(t, shortHome(t))
	out, _, _ := herd(t, home, "add", "Ops API")
	ref := strings.Fields(out)[0]
	herd(t, home, "add", "--note", "--parent", ref, "Rate limit is 60/min")

	out, errOut, code := herd(t, home, "graph")
	if code != 0 {
		t.Fatalf("graph: %d %q", code, errOut)
	}
	for _, want := range []string{"No project", "Ops API", "by you", "Rate limit is 60/min"} {
		if !strings.Contains(out, want) {
			t.Errorf("graph lacks %q:\n%s", want, out)
		}
	}
	if out, _, _ := herd(t, home, "graph", "--by", "tools"); !strings.Contains(out, "No open plans") {
		t.Fatalf("tools only:\n%s", out)
	}
	if _, errOut, code := herd(t, home, "graph", "--by", "robots"); code != 1 || !strings.Contains(errOut, "people, tools or both") {
		t.Fatalf("bad filter: %d %q", code, errOut)
	}
}
