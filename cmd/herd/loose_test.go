package main

import (
	"strings"
	"testing"
)

func TestLooseEndsCommand(t *testing.T) {
	home := withDaemon(t)
	out, errOut, code := herd(t, home, "loose")
	if code != 0 || !strings.Contains(out, "No loose ends") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
	_, errOut, code = herd(t, home, "loose", "dismiss", "nope")
	if code != 1 || !strings.Contains(errOut, "no such loose end") {
		t.Fatalf("dismiss unknown: code %d, err %q", code, errOut)
	}
	if _, _, code = herd(t, home, "loose", "link", "only-one-arg"); code != 2 {
		t.Fatalf("link usage: code %d", code)
	}
}

func TestPrintLooseEnds(t *testing.T) {
	var b strings.Builder
	printLooseEnds(&b, []looseRow{
		{ID: "a1b2c3d4e5", Repo: "/code/x", Branch: "try-thing", Subject: "first go", Count: 3},
		{ID: "f6f7f8f9f0", Kind: "old_stash", Repo: "/code/x", Subject: "WIP on main", Count: 1},
	})
	got := b.String()
	for _, want := range []string{"a1b2c3d4e5", "/code/x", "try-thing", "first go", "3 events", "old stash"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
}
