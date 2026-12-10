package metrics

import (
	"cmp"
	"fmt"
	"net"
	"net/http"
	"time"

	"herd/internal/plugin"
)

// AddrEnv is the environment variable the daemon sets to tell the
// exporter where to listen, from metrics.addr in config.
const AddrEnv = "HERD_METRICS_ADDR"

// Main runs the exporter as a Herd plugin. It listens on addr
// (DefaultAddr when empty) and speaks the plugin protocol on its standard
// input and output until Herd stops it.
func Main(addr string) error {
	if !plugin.StartedByHerd() {
		return plugin.ErrNotStartedByHerd
	}
	e := &Exporter{}
	l, err := net.Listen("tcp", cmp.Or(addr, DefaultAddr))
	if err != nil {
		return fmt.Errorf("prometheus exporter: %w", err)
	}
	srv := &http.Server{Handler: e, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(l) }()
	defer func() { _ = srv.Close() }()
	return plugin.Serve(e)
}
