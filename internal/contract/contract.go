// Package contract defines Herd's four plugin contracts: Source, Sink,
// Storage and Transport. Core features use these same interfaces as
// outside plugins, with no private shortcuts.
//
// Every contract has a version. A plugin lists the versions it speaks and
// the core picks the highest both sides support (Negotiate). A plugin also
// lists optional capabilities; the core uses only what was offered and
// ignores capabilities it doesn't know.
//
// Changing a method here is a breaking change: bump the contract version.
package contract

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/item"
	"herd/internal/lifecycle"
)

// Kind names a contract.
type Kind string

// The four contracts, plus hand-off, which is a Sink specialisation.
const (
	KindSource    Kind = "source"
	KindSink      Kind = "sink"
	KindStorage   Kind = "storage"
	KindTransport Kind = "transport"
	KindHandoff   Kind = "handoff"
	KindNudge     Kind = "nudge"
)

// Versions the core speaks, per contract.
var CoreVersions = map[Kind][]int{
	KindSource:    {1},
	KindSink:      {1},
	KindStorage:   {1},
	KindTransport: {1},
	KindHandoff:   {1},
	KindNudge:     {1},
}

// Optional capabilities.
const (
	CapLive     = "live"     // a source streams events as they happen
	CapBackfill = "backfill" // a source can replay history on first start
)

var knownCaps = []string{CapLive, CapBackfill}

// Info describes a plugin or built-in implementation.
type Info struct {
	Name         string   `json:"name"`
	Kind         Kind     `json:"kind"`
	Versions     []int    `json:"versions"`
	Capabilities []string `json:"capabilities,omitempty"`
	Description  string   `json:"description,omitempty"`
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// Validate checks that an Info is usable.
func (i Info) Validate() error {
	var errs []error
	if !nameRE.MatchString(i.Name) {
		errs = append(errs, fmt.Errorf("name %q must be lower case letters, digits, dots, dashes or underscores", i.Name))
	}
	if _, ok := CoreVersions[i.Kind]; !ok {
		errs = append(errs, fmt.Errorf("unknown contract kind %q", i.Kind))
	}
	if len(i.Versions) == 0 {
		errs = append(errs, errors.New("no contract versions listed"))
	}
	return errors.Join(errs...)
}

// Offers reports whether a capability was offered.
func (i Info) Offers(capability string) bool { return slices.Contains(i.Capabilities, capability) }

// Known returns the offered capabilities the core understands.
func (i Info) Known() []string {
	var out []string
	for _, c := range i.Capabilities {
		if slices.Contains(knownCaps, c) {
			out = append(out, c)
		}
	}
	return out
}

// Negotiate picks the highest version both sides support.
func Negotiate(core, offered []int) (int, error) {
	best := 0
	for _, v := range offered {
		if v > best && slices.Contains(core, v) {
			best = v
		}
	}
	if best == 0 {
		return 0, fmt.Errorf("no common contract version: core speaks %v, plugin speaks %v", core, offered)
	}
	return best, nil
}

// EventKind is what happened.
type EventKind string

// Event kinds.
const (
	EventCommit        EventKind = "commit"
	EventPush          EventKind = "push"
	EventBranchCreated EventKind = "branch_created"
	EventRepoCreated   EventKind = "repo_created"
	EventRepoRemoved   EventKind = "repo_removed"
	EventSave          EventKind = "save"
	EventSession       EventKind = "session"
	EventPlan          EventKind = "plan"
	EventReview        EventKind = "review"
	EventItem          EventKind = "item"
)

// A review event's Subject says whether the review still waits on you.
// Session carries the review's stable key and URL its web address.
const (
	ReviewWaiting = "waiting"
	ReviewDone    = "done"
)

// Event is the one shared shape every source emits: something happened,
// when, and where. Fields that don't apply stay empty.
type Event struct {
	Kind     EventKind         `json:"kind"`
	Time     time.Time         `json:"time"`
	Source   string            `json:"source,omitempty"`
	Repo     string            `json:"repo,omitempty"`   // local path
	Remote   string            `json:"remote,omitempty"` // matches repos across machines
	Branch   string            `json:"branch,omitempty"`
	Worktree string            `json:"worktree,omitempty"`
	Commit   string            `json:"commit,omitempty"`
	Subject  string            `json:"subject,omitempty"`
	Trailers map[string]string `json:"trailers,omitempty"`
	Path     string            `json:"path,omitempty"`
	Tool     string            `json:"tool,omitempty"`
	Session  string            `json:"session,omitempty"`
	Tokens   int64             `json:"tokens,omitempty"`
	Added    int               `json:"added,omitempty"`
	Removed  int               `json:"removed,omitempty"`
	ItemID   string            `json:"item_id,omitempty"`
	Title    string            `json:"title,omitempty"`
	Text     string            `json:"text,omitempty"`
	URL      string            `json:"url,omitempty"`
}

// Source feeds context into Herd.
type Source interface {
	Describe() Info
	// Start streams events to emit until ctx is cancelled, then returns
	// nil. It returns early only on a fatal error.
	Start(ctx context.Context, emit func(Event)) error
}

// SourceHook is the plugin-facing name for a Source: a context source
// such as a Git host, an editor or an AI tool.
type SourceHook = Source

// Outcome is what happened to a delivered notice.
type Outcome string

// Outcomes.
const (
	OutcomeDelivered Outcome = "delivered"
	OutcomeActed     Outcome = "acted"
	OutcomeSnoozed   Outcome = "snoozed"
	OutcomeDismissed Outcome = "dismissed"
)

// Notice is something Herd wants to tell a sink about: a nudge, a digest,
// a state change.
type Notice struct {
	Kind    string    `json:"kind"` // nudge, digest, moved, metrics
	ItemID  string    `json:"item_id,omitempty"`
	Title   string    `json:"title,omitempty"`
	Text    string    `json:"text,omitempty"`
	Choices []string  `json:"choices,omitempty"`
	Time    time.Time `json:"time"`
}

// Sink acts on what Herd knows.
type Sink interface {
	Describe() Info
	Deliver(ctx context.Context, n Notice) (Outcome, error)
}

// HandoffTarget imports a plan in the shared item format into another tool.
type HandoffTarget interface {
	Describe() Info
	Import(ctx context.Context, plan item.Item, file []byte) (string, error)
}

// NudgeType decides when one kind of nudge is due. Check sees the items
// and the time and returns the notices to send; the core applies quiet
// hours, snoozes and batching afterwards.
type NudgeType interface {
	Describe() Info
	Check(ctx context.Context, now time.Time, items []item.Item) ([]Notice, error)
}

// ErrNotFound means the item doesn't exist.
var ErrNotFound = errors.New("item not found")

// Filter narrows List. Zero fields match everything.
type Filter struct {
	Type   item.Type
	States []lifecycle.State
	Space  string
}

// Match reports whether an item passes the filter.
func (f Filter) Match(it item.Item) bool {
	if f.Type != "" && it.Type != f.Type {
		return false
	}
	if len(f.States) > 0 && !slices.Contains(f.States, it.State) {
		return false
	}
	if f.Space != "" && !slices.Contains(it.Spaces, f.Space) {
		return false
	}
	return true
}

// ChangeOp is what happened to a stored item.
type ChangeOp string

// Change operations. ChangeResync says changes were lost, say to a slow
// watcher, so the watcher should re-read everything; its ID and Item are
// zero.
const (
	ChangePut    ChangeOp = "put"
	ChangeRemove ChangeOp = "remove"
	ChangeResync ChangeOp = "resync"
)

// Change is one stored item changing.
type Change struct {
	Op   ChangeOp
	ID   ulid.ULID
	Item item.Item // zero for removes
}

// Store is where tasks, plans and notes live.
type Store interface {
	Describe() Info
	Get(ctx context.Context, id ulid.ULID) (item.Item, error)
	Put(ctx context.Context, it item.Item) error
	Remove(ctx context.Context, id ulid.ULID) error
	List(ctx context.Context, f Filter) ([]item.Item, error)
	// Watch reports changes until ctx is cancelled, then closes the channel.
	Watch(ctx context.Context) (<-chan Change, error)
}

// Peer is another of your machines.
type Peer struct {
	Name string `json:"name" yaml:"name"`
	Addr string `json:"addr" yaml:"addr"`
}

// Transport is how daemons reach each other when the mesh is on. Herd adds
// no encryption of its own: implementations run over WireGuard, Tailscale
// or mTLS.
type Transport interface {
	Describe() Info
	Listen(ctx context.Context) (net.Listener, error)
	Dial(ctx context.Context, addr string) (net.Conn, error)
	Peers() []Peer
}
