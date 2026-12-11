package mesh_test

import (
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/mesh"
)

var start = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)

func TestStampsOnOneMachineAlwaysGoUp(t *testing.T) {
	clk := clock.NewFake(start)
	h := mesh.NewHLC(clk, "laptop")
	a := h.Now()
	b := h.Now() // same wall time
	clk.Advance(time.Millisecond)
	c := h.Now()
	if a >= b || b >= c {
		t.Fatalf("not rising: %s %s %s", a, b, c)
	}
}

func TestAStampFromAFastMachineIsNeverOvertaken(t *testing.T) {
	slow := clock.NewFake(start)
	h := mesh.NewHLC(slow, "laptop")
	fast := mesh.NewHLC(clock.NewFake(start.Add(time.Hour)), "devbox")
	theirs := fast.Now()
	h.Observe(theirs)
	if mine := h.Now(); mine <= theirs {
		t.Fatalf("a stamp after seeing %s came out as %s", theirs, mine)
	}
}

func TestStampsTieBreakOnMachineName(t *testing.T) {
	a := mesh.NewHLC(clock.NewFake(start), "a").Now()
	b := mesh.NewHLC(clock.NewFake(start), "b").Now()
	if a >= b {
		t.Fatalf("%s should sort before %s", a, b)
	}
}

func TestAClockGoingBackDoesNotRewindStamps(t *testing.T) {
	clk := clock.NewFake(start.Add(time.Hour))
	h := mesh.NewHLC(clk, "laptop")
	before := h.Now()
	h2 := mesh.NewHLC(clock.NewFake(start), "laptop")
	h2.Observe(before) // restarted with a clock that went back
	if after := h2.Now(); after <= before {
		t.Fatalf("%s after %s", after, before)
	}
}

func TestStampWall(t *testing.T) {
	s := mesh.NewHLC(clock.NewFake(start), "laptop").Now()
	if !s.Wall().Equal(start) || s.Node() != "laptop" {
		t.Fatalf("Wall %v Node %q", s.Wall(), s.Node())
	}
}
