// Package plugin runs Herd plugins: Go binaries in the plugin slot folder
// that each implement one contract and talk to the daemon over JSON-RPC on
// their standard input and output.
//
// Plugin authors call Serve from main. The daemon uses Discover to find
// binaries, Check to apply the enable list and checksum pins, and Load to
// start one and get back an ordinary contract implementation.
package plugin

import (
	"time"

	"herd/internal/contract"
)

// cookieEnv is set by the daemon when it starts a plugin. A plugin run by
// hand sees it missing and explains itself instead of waiting on stdin.
const (
	cookieEnv   = "HERD_PLUGIN_COOKIE"
	cookieValue = "a4b1-herd-plugin-v1"
)

// service is the RPC service name every plugin registers.
const service = "Plugin"

// The wire types below are exported only because net/rpc needs them to
// be. Items travel as their Markdown files, which is lossless.

// Empty is an RPC with nothing to say.
type Empty struct{}

// NextReply is a source's next event, or the end of its stream.
type NextReply struct {
	Event contract.Event
	Done  bool
	Err   string
}

// ImportArgs is a plan handed to a hand-off target.
type ImportArgs struct {
	Plan []byte
	File []byte
}

// CheckArgs is what a nudge type checks.
type CheckArgs struct {
	Now   time.Time
	Items [][]byte
}

// ChangeReply is a store's next change, or the end of its feed.
type ChangeReply struct {
	Op   contract.ChangeOp
	ID   string
	Item []byte
	Done bool
}
