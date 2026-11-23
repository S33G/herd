// Package daemon runs Herd's background process: it opens the item store
// and index under $HERD_HOME, starts the core and serves the local API
// until it is told to stop.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/core"
	"herd/internal/index"
	"herd/internal/store/fsstore"
)

// Options configures a daemon run.
type Options struct {
	Home    string
	Clock   clock.Clock
	Version string
	// Logf receives one line per notable event. Nil discards them.
	Logf func(format string, args ...any)
}

// SocketPath is where the API socket lives for a Herd home.
func SocketPath(home string) string { return filepath.Join(home, "herd.sock") }

// Run serves until ctx ends. It returns nil after a clean stop.
func Run(ctx context.Context, o Options) error {
	logf := o.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if _, err := config.Load(o.Home); err != nil {
		return err
	}
	for _, d := range []string{"items", "state"} {
		if err := os.MkdirAll(filepath.Join(o.Home, d), 0o700); err != nil {
			return fmt.Errorf("create %s: %w", d, err)
		}
	}
	// Claim the socket first, so a second daemon stops before touching
	// anything.
	l, err := api.Listen(SocketPath(o.Home))
	if err != nil {
		return err
	}
	defer os.Remove(SocketPath(o.Home)) //nolint:errcheck // best effort on the way out

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	store, err := fsstore.Open(filepath.Join(o.Home, "items"))
	if err != nil {
		_ = l.Close()
		return err
	}
	for path, perr := range store.Problems() {
		logf("skipping %s: %v", path, perr)
	}
	ix, err := index.Open(filepath.Join(o.Home, "state", "index.db"))
	if err != nil {
		_ = l.Close()
		return err
	}
	defer ix.Close() //nolint:errcheck // closing on the way out
	c, err := core.New(ctx, core.Options{Clock: o.Clock, Store: store, Index: ix})
	if err != nil {
		_ = l.Close()
		return err
	}

	srv := &http.Server{
		Handler:           api.NewServer(c, o.Clock, o.Version),
		ReadHeaderTimeout: 5 * time.Second,
		// Requests end with the daemon, so open event streams don't hold
		// up a stop.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(l) }()
	logf("herd %s listening on %s", o.Version, SocketPath(o.Home))

	select {
	case <-ctx.Done():
	case err := <-errc:
		return err
	}
	logf("stopping")
	shutdown, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
