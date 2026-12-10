package daemon_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/daemon"
)

func TestTheExporterPluginServesHerdsNumbers(t *testing.T) {
	t.Setenv("HERD_TEST_SINK", "1")
	home := shortHome(t)
	sum := installSelf(t, filepath.Join(home, "plugins"), "prometheus")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	cfg := "modules:\n  churn: true\nmetrics:\n  enabled: true\n  addr: " + addr + "\nplugins:\n  enabled:\n    prometheus: sha256:" + sum + "\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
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
	if _, err := c.Add(t.Context(), api.AddRequest{Title: "Counted"}); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(10 * time.Second)
	var body string
	for {
		if res, err := http.Get("http://" + addr + "/metrics"); err == nil { //nolint:noctx // test
			b, _ := io.ReadAll(res.Body)
			_ = res.Body.Close()
			body = string(b)
			if strings.Contains(body, "herd_up 1") && strings.Contains(body, "herd_lines_added_total") {
				return
			}
		}
		select {
		case <-deadline:
			t.Fatalf("the exporter never served a snapshot:\n%s", body)
		case <-time.After(50 * time.Millisecond):
		}
	}
}
