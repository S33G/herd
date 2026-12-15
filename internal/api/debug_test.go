package api_test

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
)

func newTestServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts
}

func TestDebugAndRestartEndpoints(t *testing.T) {
	ctx := t.Context()
	cc := newCoreWith(t, nil)
	srv := api.NewServer(cc, clock.NewFake(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)), "vtest")

	var restarted atomic.Bool
	srv.SetDebug(api.DebugHooks{
		Home: "/tmp/herd-test",
		Logs: func() []api.LogEntry {
			return []api.LogEntry{{At: time.Date(2026, 12, 15, 10, 0, 1, 0, time.UTC), Message: "herd started"}}
		},
		Restart: func() { restarted.Store(true) },
	})

	ts := newTestServer(t, srv)
	c := api.NewClient(ts.URL, ts.Client())

	dbg, err := c.Debug(ctx)
	if err != nil {
		t.Fatalf("Debug: %v", err)
	}
	if dbg.Version != "vtest" || dbg.Home != "/tmp/herd-test" || !dbg.CanRestart || len(dbg.Logs) != 1 || dbg.Logs[0].Message != "herd started" {
		t.Fatalf("debug = %+v", dbg)
	}

	if err := c.Restart(ctx); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if !restarted.Load() {
		t.Fatal("restart hook was not called")
	}
}
