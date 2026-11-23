package clock_test

import (
	"testing"
	"time"

	"herd/internal/clock"
)

func TestFakeStartsAtGivenTime(t *testing.T) {
	start := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	c := clock.NewFake(start)

	if got := c.Now(); !got.Equal(start) {
		t.Fatalf("Now() = %v, want %v", got, start)
	}
}

func TestFakeAdvanceMovesTimeForward(t *testing.T) {
	start := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	c := clock.NewFake(start)

	c.Advance(72 * time.Hour)

	want := start.Add(72 * time.Hour)
	if got := c.Now(); !got.Equal(want) {
		t.Fatalf("Now() after Advance = %v, want %v", got, want)
	}
}

func TestRealIsCloseToWallClock(t *testing.T) {
	var c clock.Clock = clock.Real{}

	if d := time.Since(c.Now()); d < 0 || d > time.Second {
		t.Fatalf("Real.Now() is %v away from time.Now()", d)
	}
}
