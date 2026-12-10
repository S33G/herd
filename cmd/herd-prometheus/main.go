// Command herd-prometheus is Herd's Prometheus exporter, a Sink plugin.
// Drop it in the plugin folder, pin it, and switch metrics on:
//
//	task build:plugins
//	cp bin/herd-prometheus ~/.herd/plugins/
//	herd plugins describe herd-prometheus
//
// Then set metrics.enabled: true in config.yaml. It serves /metrics on
// metrics.addr, 127.0.0.1:9477 by default.
package main

import (
	"fmt"
	"os"

	"herd/internal/metrics"
)

func main() {
	if err := metrics.Main(os.Getenv(metrics.AddrEnv)); err != nil {
		fmt.Fprintln(os.Stderr, "herd-prometheus:", err)
		os.Exit(1)
	}
}
