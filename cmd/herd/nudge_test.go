package main

import (
	"strings"
	"testing"
	"time"
)

func TestNudgeCommands(t *testing.T) {
	home := withDaemon(t)
	out, _, code := herd(t, home, "nudge")
	if code != 0 || !strings.Contains(out, "Nothing to ask") {
		t.Fatalf("empty nudge: %d %q", code, out)
	}
	out, _, _ = herd(t, home, "add", "Review Ana's MR")
	ref := strings.Fields(out)[0]
	herd(t, home, "move", ref, "moving")
	herd(t, home, "move", ref, "needs_you")

	out, _, code = herd(t, home, "nudge")
	if code != 0 || !strings.Contains(out, "Review Ana's MR is waiting on you") || !strings.Contains(out, "keep, snooze, later") {
		t.Fatalf("nudge: %d %q", code, out)
	}
	out, _, code = herd(t, home, "digest")
	if code != 0 || len(strings.Split(strings.TrimSpace(out), "\n")) != 3 || !strings.Contains(out, "Waiting on you: Review Ana's MR") {
		t.Fatalf("digest: %d %q", code, out)
	}
	if _, errOut, code := herd(t, home, "nudge", "snooze", ref, "soon"); code != 1 || !strings.Contains(errOut, "soon") {
		t.Fatalf("bad snooze: %d %q", code, errOut)
	}
	if out, errOut, code := herd(t, home, "nudge", "snooze", ref, "1w"); code != 0 || !strings.Contains(out, "Snoozed") {
		t.Fatalf("snooze: %d %q %q", code, out, errOut)
	}
	if out, _, _ := herd(t, home, "nudge"); !strings.Contains(out, "Nothing to ask") {
		t.Fatalf("snoozed nudge still shown: %q", out)
	}
	if _, _, code := herd(t, home, "nudge", "drop", ref); code != 2 {
		t.Fatalf("drop with no reason: code %d", code)
	}
}

func TestSnoozeUntil(t *testing.T) {
	now := time.Date(2026, 12, 8, 15, 4, 0, 0, time.UTC)
	cases := map[string]time.Time{
		"1d":         now.Add(24 * time.Hour),
		"1w":         now.Add(7 * 24 * time.Hour),
		"2026-12-20": time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
	}
	for in, want := range cases {
		got, err := snoozeUntil(in, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("%s = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := snoozeUntil("tomorrowish", now); err == nil {
		t.Error("accepted nonsense")
	}
}
