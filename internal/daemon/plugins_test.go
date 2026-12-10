package daemon_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/contract/fake"
	"herd/internal/daemon"
	"herd/internal/metrics"
	"herd/internal/plugin"
)

// TestMain lets this test binary act as a hand-off plugin or as the
// Prometheus exporter.
func TestMain(m *testing.M) {
	if os.Getenv("HERD_TEST_HANDOFF") != "" {
		if err := plugin.Serve(&fake.Importer{}); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if os.Getenv("HERD_TEST_SINK") != "" {
		if err := metrics.Main(os.Getenv(metrics.AddrEnv)); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// installSelf copies this test binary into dir as a plugin and returns its
// sha256.
func installSelf(t *testing.T, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(self) //nolint:gosec // our own test binary
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close() //nolint:errcheck // test
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY, 0o700) //nolint:gosec // must be executable
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestHandoffPluginsAreLoadedWhenEnabled(t *testing.T) {
	t.Setenv("HERD_TEST_HANDOFF", "1")
	home := shortHome(t)
	sum := installSelf(t, filepath.Join(home, "plugins"), "importer")
	installSelf(t, filepath.Join(home, "plugins"), "unpinned")
	out := t.TempDir()
	cfg := "modules:\n  handoff: true\nhandoff:\n  dir: " + out + "\nplugins:\n  enabled:\n    importer: sha256:" + sum + "\n"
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

	targets, err := c.HandoffTargets(t.Context())
	if err != nil || strings.Join(targets, ",") != "clipboard,editor,file,importer" {
		t.Fatalf("targets = %v, %v", targets, err)
	}
	it, _ := c.Add(t.Context(), api.AddRequest{Title: "Ops API plan"})
	got, err := c.Send(t.Context(), it.ShortID, api.SendRequest{Target: "importer"})
	if err != nil || got.Result != "imported Ops API plan" {
		t.Fatalf("send to the plugin = %+v, %v", got, err)
	}
	got, err = c.Send(t.Context(), it.ShortID, api.SendRequest{Target: "file"})
	if err != nil || filepath.Dir(got.Result) != out {
		t.Fatalf("send to handoff.dir = %+v, %v", got, err)
	}
}
