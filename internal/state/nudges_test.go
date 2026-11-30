package state_test

import (
	"testing"
	"time"
)

func TestNudgeMarksAndLog(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	if err := db.SnoozeNudge(ctx, "a", t0.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.DismissNudge(ctx, "b", t0); err != nil {
		t.Fatal(err)
	}
	// A later snooze replaces the earlier one and keeps the dismissal.
	_ = db.DismissNudge(ctx, "a", t0)
	_ = db.SnoozeNudge(ctx, "a", t0.Add(48*time.Hour))
	marks, err := db.NudgeMarks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a := marks["a"]; !a.SnoozedUntil.Equal(t0.Add(48*time.Hour)) || !a.DismissedAt.Equal(t0) {
		t.Fatalf("a = %+v", a)
	}
	if b := marks["b"]; !b.DismissedAt.Equal(t0) || !b.SnoozedUntil.IsZero() {
		t.Fatalf("b = %+v", b)
	}

	_ = db.LogNudge(ctx, "a", "going_cold", "snooze", t0)
	_ = db.LogNudge(ctx, "b", "needs_you", "keep", t0)
	_ = db.LogNudge(ctx, "c", "going_cold", "keep", t0)
	counts, err := db.NudgeCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counts["going_cold/keep"] != 1 || counts["needs_you/keep"] != 1 || counts["going_cold/snooze"] != 1 || len(counts) != 3 {
		t.Fatalf("counts = %v", counts)
	}
}
