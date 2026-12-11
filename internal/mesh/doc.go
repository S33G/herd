// Package mesh syncs your ~/.herd items, nudge and snooze state, and repo
// state reports between your own machines, over a contract.Transport. It
// never syncs a repo's .herd folder (Git does that) or machine config.
// Front matter resolves last-writer-wins by hybrid logical clock; when two
// machines edit the same body while apart, both versions are kept.
package mesh
