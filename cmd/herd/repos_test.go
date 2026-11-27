package main

import (
	"strings"
	"testing"
	"time"

	"herd/internal/api"
)

func TestReposCommandWithDiscoveryOff(t *testing.T) {
	home := withDaemon(t)
	out, errOut, code := herd(t, home, "repos")
	if code != 0 || !strings.Contains(out, "discovery is off") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
	if _, _, code := herd(t, home, "repos", "bogus"); code != 2 {
		t.Fatalf("bad subcommand: code %d", code)
	}
}

func TestPrintReposMarksTheBaselineForReview(t *testing.T) {
	var b strings.Builder
	at := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	printRepos(&b, []api.Repo{
		{Path: "/c/a", FirstSeen: at, Baseline: true},
		{Path: "/c/new", FirstSeen: at.Add(48 * time.Hour)},
	})
	got := b.String()
	for _, want := range []string{"/c/a", "/c/new", "first scan", "found 29 Nov", "herd repos review"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}
