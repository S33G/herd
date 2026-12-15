package daemon_test

import (
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/daemon"
)

func TestLogBufferKeepsRecentLines(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC))
	buf := daemon.NewLogBuffer(clk, 3)
	buf.Append("one")
	clk.Advance(time.Second)
	buf.Append("two")
	clk.Advance(time.Second)
	buf.Append("three")
	clk.Advance(time.Second)
	buf.Append("four")

	got := buf.Lines()
	if len(got) != 3 || got[0].Message != "two" || got[2].Message != "four" {
		t.Fatalf("got %+v", got)
	}
}
