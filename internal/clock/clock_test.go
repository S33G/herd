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

func TestFakeAfterFiresOnlyWhenAdvancedFarEnough(t *testing.T) {
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	f := clock.NewFake(start)
	ch := f.After(time.Hour)
	f.Advance(59 * time.Minute)
	select {
	case <-ch:
		t.Fatal("fired early")
	default:
	}
	f.Advance(time.Minute)
	select {
	case got := <-ch:
		if !got.Equal(start.Add(time.Hour)) {
			t.Fatalf("fired with %v", got)
		}
	default:
		t.Fatal("didn't fire")
	}
}

func TestFakeAfterZeroFiresAtOnce(t *testing.T) {
	f := clock.NewFake(time.Unix(0, 0))
	select {
	case <-f.After(0):
	default:
		t.Fatal("After(0) should fire at once")
	}
}

func TestFakeWaitersCountsPendingTimers(t *testing.T) {
	f := clock.NewFake(time.Unix(0, 0))
	_ = f.After(time.Second)
	_ = f.After(time.Minute)
	if n := f.Waiters(); n != 2 {
		t.Fatalf("waiters = %d", n)
	}
	f.Advance(time.Minute)
	if n := f.Waiters(); n != 0 {
		t.Fatalf("waiters after advance = %d", n)
	}
}

func TestRealAfterFires(t *testing.T) {
	select {
	case <-clock.Real{}.After(time.Millisecond):
	case <-time.After(time.Second):
		t.Fatal("real After never fired")
	}
}
