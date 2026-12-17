// Package core is Herd's state: it joins the item store, the search index
// and the lifecycle rules into the operations every front end uses. The
// CLI, TUI, web UI and MCP server all go through the daemon's API, which
// calls this package, so they always see the same state.
package core

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/drift"
	"herd/internal/index"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/nudge"
	"herd/internal/state"
)

// Options configures a Core.
type Options struct {
	Clock clock.Clock
	Store contract.Store
	Index *index.Index
	// State keeps activity and undo history.
	State *state.DB
	// DoingTimeout is how long a Doing task may sit quiet. Defaults to 72h.
	DoingTimeout time.Duration
	// ActivityOn says whether an activity source counts. Nil counts all.
	ActivityOn func(source string) bool
	// SpacesFor maps a folder to the spaces configured for it.
	SpacesFor func(path string) []string
	// Entropy for new IDs. Defaults to crypto/rand.
	Entropy io.Reader
	// FindRepos runs the discovery scan. Nil means discovery is off.
	FindRepos func() ([]string, error)
	// QuickCapture switches on the quick-capture inbox actions.
	QuickCapture bool
	// TimeoutFor returns a repo's own Doing timeout from its
	// .herd/config.yaml, or 0 to use the default.
	TimeoutFor func(repo string) time.Duration
	// SessionResume switches on the "pick up where you left off" view.
	SessionResume bool
	// OpenRepo opens a repo, read-only, for the resume view, breadcrumbs and
	// finishing tasks whose branch is merged. Nil means repos aren't read.
	OpenRepo func(ctx context.Context, path string) (RepoReader, error)
	// Timebox switches on time boxes.
	Timebox bool
	// FileSave says file saves are watched, so a time's-up prompt waits
	// for the next save.
	FileSave bool
	// Nudges shape when nudges are asked.
	Nudges nudge.Rules
	// Handoff switches on Send to tool.
	Handoff bool
	// HandoffDir is the file target's folder when none is given.
	HandoffDir string
	// HandoffTargets are the plugin targets, by name.
	HandoffTargets map[string]contract.HandoffTarget
	// WatchedRepos lists the repos Herd watches, which the file target
	// won't write into outside their .herd folders.
	WatchedRepos func() []string
	// MCP lets tools report plans and notes in.
	MCP bool
	// Churn turns on the lines tracking strip; TokenSpend adds AI token
	// spend to it.
	Churn, TokenSpend bool
	// AutoRecord switches on auto-recorded tasks for work nobody wrote down.
	AutoRecord bool
	// Location is the time zone for quiet hours and the digest. Nil
	// means UTC.
	Location *time.Location
	// Mesh is the sync engine when the mesh is on, with this machine's
	// name and the transport it runs over. Nil means the mesh is off.
	Mesh                    Mesh
	MeshName, MeshTransport string
	// Divergence and Duplicates switch on the cross-machine repo
	// warnings; RepoReport describes this machine's repos for them.
	Divergence, Duplicates bool
	RepoReport             func(context.Context) (drift.Report, error)
}

// RuntimeConfig holds the module switches and settings that can be updated
// live without restarting the daemon.
type RuntimeConfig struct {
	QuickCapture  bool
	Timebox       bool
	FileSave      bool
	SessionResume bool
	AutoRecord    bool
	Handoff       bool
	MCP           bool
	Churn         bool
	TokenSpend    bool
	Divergence    bool
	Duplicates    bool
	DoingTimeout  time.Duration
	Nudges        nudge.Rules
	HandoffDir    string
}

// Core is the running state.
type Core struct {
	clock   clock.Clock
	store   contract.Store
	index   *index.Index
	state   *state.DB
	entropy io.Reader
	counts  func(string) bool
	spaces  func(string) []string

	findRepos  func() ([]string, error)
	timeoutFor func(string) time.Duration
	loc        *time.Location
	editing    atomic.Bool  // file writes still settling into a save
	lastSave   atomic.Int64 // when the last save finished, in Unix nanoseconds

	cfgMu sync.RWMutex
	cfg   RuntimeConfig

	mesh          Mesh
	meshName      string
	meshTransport string
	repoReport    func(context.Context) (drift.Report, error)
	handoffs      map[string]contract.HandoffTarget
	watched       func() []string
	openRepo      func(context.Context, string) (RepoReader, error)

	mu    sync.Mutex // serialises writes and entropy use
	boxMu sync.Mutex // serialises time box changes, so only one box runs
	subs  subscribers

	statesMu sync.Mutex
	states   map[ulid.ULID]lifecycle.State // each task's last known state, to log moves
}

// RuntimeConfig returns a snapshot of the current live module switches and
// settings.
func (c *Core) RuntimeConfig() RuntimeConfig {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.cfg
}

// ApplyConfig updates the live module switches and settings and publishes a
// ConfigChanged event.
func (c *Core) ApplyConfig(rc RuntimeConfig) {
	if rc.DoingTimeout <= 0 {
		rc.DoingTimeout = 72 * time.Hour
	}
	c.cfgMu.Lock()
	c.cfg = rc
	c.cfgMu.Unlock()
	c.subs.publish(Event{Kind: ConfigChanged})
}

type pathFinder interface {
	Path(ulid.ULID) (string, bool)
}

// ItemPath returns the on-disk file path for id when the store is backed by
// files, or "" otherwise.
func (c *Core) ItemPath(id ulid.ULID) string {
	if pf, ok := c.store.(pathFinder); ok {
		if p, ok := pf.Path(id); ok {
			return p
		}
	}
	return ""
}

// New starts a Core: it rebuilds the index from the store and follows the
// store's changes until ctx ends.
func New(ctx context.Context, o Options) (*Core, error) {
	if o.Clock == nil || o.Store == nil || o.Index == nil || o.State == nil {
		return nil, errors.New("core: clock, store, index and state are required")
	}
	if o.Entropy == nil {
		o.Entropy = rand.Reader
	}
	if o.DoingTimeout <= 0 {
		o.DoingTimeout = 72 * time.Hour
	}
	if o.Location == nil {
		o.Location = time.UTC
	}
	if o.ActivityOn == nil {
		o.ActivityOn = func(string) bool { return true }
	}
	if o.TimeoutFor == nil {
		o.TimeoutFor = func(string) time.Duration { return 0 }
	}
	if o.SpacesFor == nil {
		o.SpacesFor = func(string) []string { return nil }
	}
	c := &Core{
		clock: o.Clock, store: o.Store, index: o.Index, state: o.State, entropy: o.Entropy,
		counts: o.ActivityOn, spaces: o.SpacesFor, findRepos: o.FindRepos, timeoutFor: o.TimeoutFor,
		loc: o.Location, openRepo: o.OpenRepo,
		cfg: RuntimeConfig{
			QuickCapture:  o.QuickCapture,
			Timebox:       o.Timebox,
			FileSave:      o.FileSave,
			SessionResume: o.SessionResume,
			AutoRecord:    o.AutoRecord,
			Handoff:       o.Handoff,
			MCP:           o.MCP,
			Churn:         o.Churn,
			TokenSpend:    o.TokenSpend,
			Divergence:    o.Divergence,
			Duplicates:    o.Duplicates,
			DoingTimeout:  o.DoingTimeout,
			Nudges:        o.Nudges,
			HandoffDir:    o.HandoffDir,
		},
		mesh: o.Mesh, meshName: o.MeshName, meshTransport: o.MeshTransport,
		repoReport: o.RepoReport, handoffs: o.HandoffTargets, watched: o.WatchedRepos,
		states: map[ulid.ULID]lifecycle.State{},
	}
	changes, err := c.store.Watch(ctx)
	if err != nil {
		return nil, fmt.Errorf("watch store: %w", err)
	}
	if err := c.reindex(ctx); err != nil {
		return nil, err
	}
	go c.follow(ctx, changes)
	return c, nil
}

func (c *Core) reindex(ctx context.Context) error {
	all, err := c.store.List(ctx, contract.Filter{})
	if err != nil {
		return fmt.Errorf("list items: %w", err)
	}
	c.statesMu.Lock()
	for _, it := range all {
		if _, ok := c.states[it.ID]; !ok && it.Type == item.Task {
			c.states[it.ID] = it.State
		}
	}
	c.statesMu.Unlock()
	return c.index.Rebuild(ctx, all)
}

// noteState logs a task's move when its state differs from the last one
// seen, whoever made the change: Herd, a tool, or a hand edit. A new
// task is logged with no from state.
func (c *Core) noteState(ctx context.Context, it item.Item) {
	if it.Type != item.Task {
		return
	}
	c.statesMu.Lock()
	prev, ok := c.states[it.ID]
	c.states[it.ID] = it.State
	c.statesMu.Unlock()
	if ok && prev == it.State {
		return
	}
	_ = c.state.LogMove(ctx, state.Move{At: c.clock.Now(), Item: it.ID.String(), From: string(prev), To: string(it.State)})
}

func (c *Core) follow(ctx context.Context, changes <-chan contract.Change) {
	for ch := range changes {
		switch ch.Op {
		case contract.ChangePut:
			_ = c.index.Upsert(ctx, ch.Item)
			c.noteState(ctx, ch.Item)
			c.subs.publish(Event{Kind: ItemChanged, ID: ch.ID, Item: ch.Item})
		case contract.ChangeRemove:
			_ = c.index.Delete(ctx, ch.ID)
			c.subs.publish(Event{Kind: ItemRemoved, ID: ch.ID})
		case contract.ChangeResync:
			c.resync(ctx)
		}
	}
}

// resync re-reads every item after the store lost changes: it logs any
// moves it missed, rebuilds the index and tells subscribers to re-read.
func (c *Core) resync(ctx context.Context) {
	all, err := c.store.List(ctx, contract.Filter{})
	if err != nil {
		return
	}
	for _, it := range all {
		c.noteState(ctx, it)
	}
	_ = c.index.Rebuild(ctx, all)
	c.subs.publish(Event{Kind: ItemChanged})
}

// AddRequest is a new task or note.
type AddRequest struct {
	Type   item.Type // defaults to task
	Title  string
	Body   string
	Spaces []string
	Tags   []string
	Parent string // another item's id or short id, or a directory or file path
	Links  map[string]string
	Origin item.Origin // defaults to manual
}

// Add creates an item.
func (c *Core) Add(ctx context.Context, r AddRequest) (item.Item, error) {
	return c.add(ctx, r, nil)
}

// add lets internal sources initialise metadata before the item becomes visible.
func (c *Core) add(ctx context.Context, r AddRequest, initialise func(*item.Item)) (item.Item, error) {
	title := strings.TrimSpace(r.Title)
	if title == "" {
		return item.Item{}, errors.New("a title is required")
	}
	if r.Type == "" {
		r.Type = item.Task
	}
	if r.Origin == "" {
		r.Origin = item.Manual
	}
	parent, err := c.resolveParent(ctx, r.Parent)
	if err != nil {
		return item.Item{}, err
	}
	if len(r.Spaces) == 0 {
		r.Spaces = c.inheritSpaces(ctx, parent, r.Links["repo"])
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	it, err := item.New(c.clock, c.entropy, r.Type, title)
	if err != nil {
		return item.Item{}, err
	}
	it.Body, it.Spaces, it.Tags, it.Origin, it.Parent = r.Body, r.Spaces, r.Tags, r.Origin, parent
	if len(r.Links) > 0 {
		it.Links = r.Links
	}
	if initialise != nil {
		initialise(&it)
	}
	if err := it.Validate(); err != nil {
		return item.Item{}, err
	}
	return it, c.put(ctx, it)
}

// resolveParent turns a parent reference into what is stored: a path is
// kept as written, anything else must name an item.
func (c *Core) resolveParent(ctx context.Context, ref string) (string, error) {
	if ref == "" || strings.ContainsAny(ref, `/\`) || strings.HasPrefix(ref, "~") {
		return ref, nil
	}
	p, err := c.Get(ctx, ref)
	if err != nil {
		return "", fmt.Errorf("parent: %w", err)
	}
	return p.ID.String(), nil
}

// inheritSpaces gives a new item its parent's spaces, or those configured
// for its folder or repo.
func (c *Core) inheritSpaces(ctx context.Context, parent, repo string) []string {
	if parent != "" {
		if id, err := ulid.ParseStrict(parent); err == nil {
			if p, err := c.store.Get(ctx, id); err == nil {
				return p.Spaces
			}
		} else if sp := c.spaces(parent); len(sp) > 0 {
			return sp
		}
	}
	if repo != "" {
		return c.spaces(repo)
	}
	return nil
}

func (c *Core) put(ctx context.Context, it item.Item) error {
	if err := c.store.Put(ctx, it); err != nil {
		return err
	}
	c.noteState(ctx, it)
	// Index now as well as from the change feed, so a search straight
	// after a write sees it.
	return c.index.Upsert(ctx, it)
}

// AmbiguousError is returned when a short reference matches more than one item.
type AmbiguousError struct {
	Ref     string
	Matches []item.Item
}

func (e *AmbiguousError) Error() string {
	return fmt.Sprintf("%q matches %d items; use more of the id", e.Ref, len(e.Matches))
}

// Get finds an item by its full ID or by the end of its ID, as shown in
// file names, case-insensitively.
func (c *Core) Get(ctx context.Context, ref string) (item.Item, error) {
	ref = strings.ToUpper(strings.TrimSpace(ref))
	if ref == "" {
		return item.Item{}, errors.New("no item given")
	}
	if id, err := ulid.ParseStrict(ref); err == nil {
		return c.store.Get(ctx, id)
	}
	all, err := c.store.List(ctx, contract.Filter{})
	if err != nil {
		return item.Item{}, err
	}
	var matches []item.Item
	for _, it := range all {
		if strings.HasSuffix(it.ID.String(), ref) {
			matches = append(matches, it)
		}
	}
	switch len(matches) {
	case 0:
		return item.Item{}, fmt.Errorf("%q: %w", ref, contract.ErrNotFound)
	case 1:
		return matches[0], nil
	default:
		return item.Item{}, &AmbiguousError{Ref: ref, Matches: matches}
	}
}

// List returns items passing f, oldest first.
func (c *Core) List(ctx context.Context, f contract.Filter) ([]item.Item, error) {
	return c.store.List(ctx, f)
}

// Search runs q against the index and returns the items, best first.
func (c *Core) Search(ctx context.Context, q index.Query) ([]item.Item, error) {
	ids, err := c.index.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]item.Item, 0, len(ids))
	for _, id := range ids {
		it, err := c.store.Get(ctx, id)
		if errors.Is(err, contract.ErrNotFound) {
			continue // index briefly behind the files
		}
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, nil
}

// Update applies change to an item and saves it, bumping Updated. The
// item is read under the write lock, so two updates to one item at once
// each see the other's change rather than saving over it.
func (c *Core) Update(ctx context.Context, ref string, change func(*item.Item) error) (item.Item, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	it, err := c.Get(ctx, ref)
	if err != nil {
		return item.Item{}, err
	}
	it = it.Clone() // never change the stored copy in place
	if err := change(&it); err != nil {
		return item.Item{}, err
	}
	it.Updated = c.clock.Now().UTC().Truncate(time.Second)
	if err := it.Validate(); err != nil {
		return item.Item{}, err
	}
	return it, c.put(ctx, it)
}

// Move changes a task's state. Dropping needs a reason. Moving a task
// into Doing starts its timeout afresh.
func (c *Core) Move(ctx context.Context, ref string, to lifecycle.State, reason string) (item.Item, error) {
	it, err := c.move(ctx, ref, to, reason)
	if err == nil && to.Column() == lifecycle.Doing {
		err = c.state.Touch(ctx, it.ID.String(), c.clock.Now(), "board")
	}
	return it, err
}

func (c *Core) move(ctx context.Context, ref string, to lifecycle.State, reason string) (item.Item, error) {
	return c.Update(ctx, ref, func(it *item.Item) error {
		if it.Type != item.Task {
			return fmt.Errorf("only tasks have a state; %q is a %s", it.Title, it.Type)
		}
		if !lifecycle.CanTransition(it.State, to) {
			return fmt.Errorf("can't move from %s to %s", it.State, to)
		}
		if to == lifecycle.Dropped && strings.TrimSpace(reason) == "" {
			return errors.New("say why it's dropped")
		}
		it.State = to
		if to == lifecycle.Dropped {
			it.DropReason = strings.TrimSpace(reason)
		}
		if to != lifecycle.Parked {
			it.ParkUntil = time.Time{}
		}
		return nil
	})
}

// Rescan re-reads the store for edits made outside Herd, if it can, and
// looks for new and removed repos if discovery is on.
func (c *Core) Rescan(ctx context.Context) error {
	if r, ok := c.store.(interface{ Rescan() error }); ok {
		if err := r.Rescan(); err != nil {
			return err
		}
	}
	if err := c.reindex(ctx); err != nil {
		return err
	}
	_, err := c.DiscoverRepos(ctx)
	return err
}

// repoOf returns the repo an item belongs to: the one whose .herd folder
// holds it, or the one it links to.
func (c *Core) repoOf(it item.Item) string {
	if s, ok := c.store.(interface{ RepoOf(ulid.ULID) string }); ok {
		if r := s.RepoOf(it.ID); r != "" {
			return r
		}
	}
	return it.Links["repo"]
}
