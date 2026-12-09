package daemon_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/daemon"
)

func TestChurnFollowsItsModule(t *testing.T) {
	home := shortHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("modules:\n  churn: true\n  token_spend: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clock.NewFake(time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)), Version: "t"})
	}()
	t.Cleanup(func() { cancel(); <-done })
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	if w, err := c.Churn(t.Context(), 0); err != nil || len(w.Days) != 7 {
		t.Fatalf("churn = %+v, %v", w, err)
	}
}
