package daemon_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/daemon"
)

// shortHome is a $HERD_HOME short enough for the Unix socket path limit.
func shortHome(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hd")
	if err != nil {
		t.Fatal(err)
	}
	if len(dir) > 80 {
		_ = os.Remove(dir)
		if dir, err = os.MkdirTemp("/tmp", "hd"); err != nil {
			t.Skip("no short temp dir:", err)
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func waitUp(t *testing.T, c *api.Client) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if _, err := c.Health(t.Context()); err == nil {
			return
		}
		select {
		case <-deadline:
			t.Fatal("daemon never came up")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestDaemonServesTheHomeAndStopsCleanly(t *testing.T) {
	home := shortHome(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, daemon.Options{Home: home, Clock: clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)), Version: "t"})
	}()

	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	it, err := c.Add(t.Context(), api.AddRequest{Title: "from the daemon"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "items", "from-the-daemon--"+it.ShortID+".md")); err != nil {
		t.Fatal("item file missing:", err)
	}
	if _, err := os.Stat(filepath.Join(home, "state", "index.db")); err != nil {
		t.Fatal("index missing:", err)
	}

	if _, err := c.Events(t.Context()); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("daemon didn't stop promptly with an event stream open")
	}
	if _, err := os.Stat(daemon.SocketPath(home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket left behind: %v", err)
	}
}

func TestBadConfigStopsTheDaemonWithAClearError(t *testing.T) {
	home := shortHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("nonsense_key: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := daemon.Run(t.Context(), daemon.Options{Home: home, Clock: clock.NewFake(time.Time{})})
	if err == nil {
		t.Fatal("bad config accepted")
	}
}

func TestSecondDaemonRefusesToStart(t *testing.T) {
	home := shortHome(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clock.NewFake(time.Time{})}) }()
	waitUp(t, api.Dial(daemon.SocketPath(home)))

	err := daemon.Run(t.Context(), daemon.Options{Home: home, Clock: clock.NewFake(time.Time{})})
	if !errors.Is(err, api.ErrAlreadyRunning) {
		t.Fatalf("got %v", err)
	}
}

func TestDaemonSweepsQuietDoingTasks(t *testing.T) {
	home := shortHome(t)
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clk, Version: "t"}) }()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)

	it, _ := c.Add(t.Context(), api.AddRequest{Title: "goes quiet"})
	if _, err := c.Move(t.Context(), it.ShortID, "moving", ""); err != nil {
		t.Fatal(err)
	}
	// Step past the default 72h timeout one sweep interval at a time.
	deadline := time.After(10 * time.Second)
	for {
		got, _ := c.Get(t.Context(), it.ShortID)
		if got.State == "going_cold" {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("never swept; state %s at %v", got.State, clk.Now())
		default:
		}
		if clk.Waiters() > 0 {
			clk.Advance(time.Hour)
		} else {
			runtime.Gosched() // let the sweep loop park on the fake clock
		}
	}
}

func TestDiscoveryFindsReposWhenSwitchedOn(t *testing.T) {
	home := shortHome(t)
	code := t.TempDir()
	if err := os.MkdirAll(filepath.Join(code, "gantry-ops", ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	cfg := "modules:\n  discovery: true\nscan:\n  paths: [" + filepath.ToSlash(code) + "]\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)), Version: "t"})
	}()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	deadline := time.After(5 * time.Second)
	for {
		repos, _ := c.Repos(t.Context())
		if len(repos) == 1 && repos[0].Path == filepath.Join(code, "gantry-ops") && repos[0].Baseline {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("repos = %+v", repos)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestDiscoveryIsOffByDefault(t *testing.T) {
	home := shortHome(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)), Version: "t"})
	}()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	_ = c.Rescan(t.Context())
	if repos, _ := c.Repos(t.Context()); len(repos) != 0 {
		t.Fatalf("repos = %+v", repos)
	}
}

func TestDaemonSendsTheDigestAtItsTime(t *testing.T) {
	home := shortHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("nudges:\n  digest_time: \"09:30\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clk, Version: "t", Location: time.UTC})
	}()
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	events, err := c.Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for clk.Waiters() < 4 { // sweep, git, reload and digest loops
		runtime.Gosched()
	}
	clk.Advance(30 * time.Minute)
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Kind == "digest.ready" {
				if ev.Digest == nil || len(ev.Digest.Lines()) != 3 {
					t.Fatalf("digest = %+v", ev.Digest)
				}
				return
			}
		case <-deadline:
			t.Fatal("no digest")
		}
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("can't listen on loopback:", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func TestWebUIIsServedWhenSwitchedOn(t *testing.T) {
	home := shortHome(t)
	addr := freeAddr(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("web:\n  enabled: true\n  addr: "+addr+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clock.NewFake(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)), Version: "t"})
	}()
	waitUp(t, api.Dial(daemon.SocketPath(home)))
	if h, err := api.Dial(daemon.SocketPath(home)).Health(t.Context()); err != nil || h.Web != "http://"+addr {
		t.Fatalf("health = %+v, %v; want the web UI's address", h, err)
	}

	web := api.NewClient("http://"+addr, http.DefaultClient)
	if _, err := web.Board(t.Context(), "", false); err != nil {
		t.Fatalf("board over the web UI: %v", err)
	}
	res, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("page: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
}

func TestStartUpSaysHowToReachTheWebUI(t *testing.T) {
	home := shortHome(t)
	var mu sync.Mutex
	var lines []string
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_ = daemon.Run(ctx, daemon.Options{
			Home: home, Clock: clock.NewFake(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)), Version: "t",
			Logf: func(f string, a ...any) { mu.Lock(); lines = append(lines, fmt.Sprintf(f, a...)); mu.Unlock() },
		})
	}()
	waitUp(t, api.Dial(daemon.SocketPath(home)))
	if h, _ := api.Dial(daemon.SocketPath(home)).Health(t.Context()); h.Web != "" {
		t.Fatalf("health says the web UI is at %q while it's off", h.Web)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(strings.Join(lines, "\n"), "web UI is off: set web.enabled: true in config.yaml") {
		t.Fatalf("start-up said:\n%s", strings.Join(lines, "\n"))
	}
}
