// Command herd is the single Herd binary: daemon, TUI and quick commands.
//
// Only "version" and "states" exist so far. Everything else is planned;
// see HERD-PLAN.md.
package main

import (
	"fmt"
	"io"
	"os"

	"herd/internal/lifecycle"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		args = []string{"help"}
	}
	switch args[0] {
	case "version", "--version":
		fmt.Fprintf(stdout, "herd %s\n", version)
	case "states":
		for _, s := range lifecycle.All() {
			fmt.Fprintf(stdout, "%-11s %s\n", s, s.Column())
		}
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprintf(stderr, "herd: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	return 0
}

const usage = `Herd your projects before they scatter.

Usage:
  herd version   print the version
  herd states    list lifecycle states and their board column
  herd help      show this help

Herd is at the design stage. The daemon, TUI and the rest are planned.
`
