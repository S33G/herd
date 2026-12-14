package mesh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/state"
	"herd/internal/store/fsstore"
)

// DefaultEvery is how often a machine pulls from its peers.
const DefaultEvery = 30 * time.Second

// pageSize is how many changes one pull asks for.
const pageSize = 200

// maxResponse caps what a peer may send in one answer.
const maxResponse = 64 << 20

// Config wires an Engine.
type Config struct {
	Name      string       // this machine
	Dir       *fsstore.Dir // ~/.herd/items, and nothing else
	Ledger    *state.DB    // mesh records, peer cursors, reports, nudge marks
	Clock     clock.Clock  //
	Transport contract.Transport
	Every     time.Duration // 0 means DefaultEvery
	// Report returns this machine's repo state report, sent to peers as is.
	Report func(context.Context) ([]byte, error)
	Logf   func(format string, args ...any)
}

// Engine syncs one machine with its peers. Each machine serves its changes
// and pulls from every listed peer; nothing is pushed.
type Engine struct {
	cfg    Config
	hlc    *HLC
	client *http.Client

	mu sync.Mutex // one scan or merge at a time
}

// New returns an Engine.
func New(cfg Config) *Engine {
	if cfg.Every <= 0 {
		cfg.Every = DefaultEvery
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	e := &Engine{cfg: cfg, hlc: NewHLC(cfg.Clock, cfg.Name)}
	e.client = &http.Client{
		Timeout: time.Minute,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				// HTTP adds :80 to a peer address that has no port.
				for _, p := range cfg.Transport.Peers() {
					if net.JoinHostPort(p.Addr, "80") == addr {
						addr = p.Addr
					}
				}
				return cfg.Transport.Dial(ctx, addr)
			},
			DisableCompression: true,
		},
	}
	return e
}

// Start catches the clock up with the ledger and serves this machine's
// changes until ctx ends.
func (e *Engine) Start(ctx context.Context) error {
	recs, err := e.cfg.Ledger.MeshItems(ctx)
	if err != nil {
		return err
	}
	for _, r := range recs {
		e.hlc.Observe(Stamp(r.Stamp))
	}
	ln, err := e.cfg.Transport.Listen(ctx)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: e.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	return nil
}

// Run serves and pulls from every peer every Config.Every until ctx ends.
func (e *Engine) Run(ctx context.Context) error {
	if err := e.Start(ctx); err != nil {
		return err
	}
	for {
		e.Round(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-e.cfg.Clock.After(e.cfg.Every):
		}
	}
}

// Round notes local changes, then pulls from every peer.
func (e *Engine) Round(ctx context.Context) {
	if err := e.scan(ctx); err != nil {
		e.cfg.Logf("mesh: %v", err)
		return
	}
	for _, p := range e.cfg.Transport.Peers() {
		if ctx.Err() != nil {
			return
		}
		e.syncPeer(ctx, p)
	}
	// Connections last one round: a peer that went away is noticed by
	// the next round's dial, not by a stale pooled connection.
	e.client.CloseIdleConnections()
}

// file is an item as the mesh sends it.
func file(it item.Item) (string, error) {
	data, err := item.Marshal(it)
	return string(data), err
}

// scan gives a fresh stamp to every item changed or deleted since it was
// last seen.
func (e *Engine) scan(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	recs, err := e.cfg.Ledger.MeshItems(ctx)
	if err != nil {
		return err
	}
	items, err := e.cfg.Dir.List(ctx, contract.Filter{})
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, it := range items {
		id := it.ID.String()
		seen[id] = true
		f, err := file(it)
		if err != nil {
			continue
		}
		r, ok := recs[id]
		if ok && !r.Gone && r.Sum == Sum(f) {
			continue
		}
		base, seen := r.Base, lineage(r.Seen, nil, r.Base, Sum(it.Body))
		if !ok || r.Gone {
			base, seen = Sum(it.Body), lineage(r.Seen, nil, Sum(it.Body))
		}
		if err := e.cfg.Ledger.PutMeshItem(ctx, state.MeshRecord{
			ID: id, Stamp: string(e.hlc.Now()), Base: base, Sum: Sum(f), Other: r.Other, OtherFrom: r.OtherFrom, Seen: seen,
		}); err != nil {
			return err
		}
	}
	ids := make([]string, 0, len(recs))
	for id := range recs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if r := recs[id]; !r.Gone && !seen[id] {
			if err := e.cfg.Ledger.PutMeshItem(ctx, state.MeshRecord{ID: id, Stamp: string(e.hlc.Now()), Base: r.Base, Gone: true, Seen: r.Seen}); err != nil {
				return err
			}
		}
	}
	return nil
}

// wireItem is one change as it travels between machines.
type wireItem struct {
	ID        string   `json:"id"`
	Stamp     Stamp    `json:"stamp"`
	Base      string   `json:"base"`
	Gone      bool     `json:"gone,omitempty"`
	File      string   `json:"file,omitempty"`
	Other     string   `json:"other,omitempty"`
	OtherFrom string   `json:"other_from,omitempty"`
	Seen      []string `json:"seen,omitempty"`
	Seq       int64    `json:"seq"`
}

type changesReply struct {
	Node  string     `json:"node"`
	Items []wireItem `json:"items"`
	Next  int64      `json:"next"`
	More  bool       `json:"more"`
}

type wireMark struct {
	SnoozedUntil time.Time `json:"snoozed_until,omitzero"`
	DismissedAt  time.Time `json:"dismissed_at,omitzero"`
}

type stateReply struct {
	Node   string              `json:"node"`
	Nudges map[string]wireMark `json:"nudges"`
	Report json.RawMessage     `json:"report,omitempty"`
}

// Handler serves this machine's changes to peers.
func (e *Engine) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /mesh/v1/changes", e.serveChanges)
	mux.HandleFunc("GET /mesh/v1/state", e.serveState)
	return mux
}

func (e *Engine) serveChanges(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if err := e.scan(r.Context()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	e.mu.Lock()
	recs, err := e.cfg.Ledger.MeshChanges(r.Context(), after, pageSize+1)
	reply := changesReply{Node: e.cfg.Name, Next: after, Items: []wireItem{}}
	if err == nil {
		if len(recs) > pageSize {
			recs, reply.More = recs[:pageSize], true
		}
		for _, rec := range recs {
			wi := wireItem{ID: rec.ID, Stamp: Stamp(rec.Stamp), Base: rec.Base, Gone: rec.Gone, Other: rec.Other, OtherFrom: rec.OtherFrom, Seen: rec.Seen, Seq: rec.Seq}
			if !rec.Gone {
				if wi.File, err = e.localFile(r.Context(), rec.ID); err != nil {
					break
				}
			}
			reply.Items = append(reply.Items, wi)
			reply.Next = rec.Seq
		}
	}
	e.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, reply)
}

func (e *Engine) serveState(w http.ResponseWriter, r *http.Request) {
	marks, err := e.cfg.Ledger.NudgeMarks(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reply := stateReply{Node: e.cfg.Name, Nudges: map[string]wireMark{}}
	for id, m := range marks {
		reply.Nudges[id] = wireMark(m)
	}
	if e.cfg.Report != nil {
		if rep, err := e.cfg.Report(r.Context()); err == nil && json.Valid(rep) {
			reply.Report = rep
		}
	}
	writeJSON(w, reply)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (e *Engine) localFile(ctx context.Context, id string) (string, error) {
	uid, err := ulid.Parse(id)
	if err != nil {
		return "", err
	}
	it, err := e.cfg.Dir.Get(ctx, uid)
	if err != nil {
		return "", err
	}
	return file(it)
}

func (e *Engine) get(ctx context.Context, peer contract.Peer, path string, q url.Values, v any) error {
	u := url.URL{Scheme: "http", Host: peer.Addr, Path: path, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck // read-only
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", resp.Status, bytes.TrimSpace(body))
	}
	return json.Unmarshal(body, v)
}

// syncPeer pulls a peer's changes since last time, then its nudge marks
// and repo report, and records how it went.
func (e *Engine) syncPeer(ctx context.Context, peer contract.Peer) {
	st, err := e.cfg.Ledger.MeshPeer(ctx, peer.Name)
	if err != nil {
		e.cfg.Logf("mesh: %v", err)
		return
	}
	if err := e.pull(ctx, peer, &st); err != nil {
		st.Err, st.ErrAt = err.Error(), e.cfg.Clock.Now()
		e.cfg.Logf("mesh: %s: %v", peer.Name, err)
	} else {
		st.Err, st.OKAt = "", e.cfg.Clock.Now()
	}
	if err := e.cfg.Ledger.SetMeshPeer(ctx, st); err != nil {
		e.cfg.Logf("mesh: %v", err)
	}
}

func (e *Engine) pull(ctx context.Context, peer contract.Peer, st *state.MeshPeer) error {
	for {
		var page changesReply
		if err := e.get(ctx, peer, "/mesh/v1/changes", url.Values{"after": {strconv.FormatInt(st.Cursor, 10)}}, &page); err != nil {
			return err
		}
		for _, wi := range page.Items {
			if err := e.apply(ctx, wi); err != nil {
				return fmt.Errorf("item %s: %w", wi.ID, err)
			}
		}
		st.Cursor = page.Next
		if err := e.cfg.Ledger.SetMeshPeer(ctx, *st); err != nil {
			return err
		}
		if !page.More {
			break
		}
	}
	var s stateReply
	if err := e.get(ctx, peer, "/mesh/v1/state", nil, &s); err != nil {
		return err
	}
	for id, m := range s.Nudges {
		if err := e.cfg.Ledger.MergeNudge(ctx, id, state.NudgeMark(m)); err != nil {
			return err
		}
	}
	if len(s.Report) > 0 {
		return e.cfg.Ledger.SetMeshReport(ctx, peer.Name, string(s.Report), e.cfg.Clock.Now())
	}
	return nil
}

// apply merges one change from a peer into this machine.
func (e *Engine) apply(ctx context.Context, w wireItem) error {
	uid, err := ulid.Parse(w.ID)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hlc.Observe(w.Stamp)

	l, known, err := e.cfg.Ledger.MeshItem(ctx, w.ID)
	if err != nil {
		return err
	}
	local, lerr := e.cfg.Dir.Get(ctx, uid)
	has := lerr == nil
	if known && !l.Gone && !has {
		l.Gone = true // deleted here since the last scan
	}

	if !has {
		if w.Gone {
			if !known || w.Stamp > Stamp(l.Stamp) {
				return e.cfg.Ledger.PutMeshItem(ctx, state.MeshRecord{ID: w.ID, Stamp: string(w.Stamp), Base: w.Base, Gone: true, Seen: lineage(l.Seen, w.Seen)})
			}
			return nil
		}
		remote, err := item.Parse([]byte(w.File))
		if err != nil {
			return err
		}
		edited := Sum(remote.Body) != w.Base
		if known && w.Stamp <= Stamp(l.Stamp) && !edited {
			return nil // deleted here after that version
		}
		return e.write(ctx, remote, state.MeshRecord{
			ID: w.ID, Stamp: string(w.Stamp), Base: Sum(remote.Body), Other: w.Other, OtherFrom: w.OtherFrom,
			Seen: lineage(l.Seen, w.Seen, Sum(remote.Body)),
		})
	}

	lfile, err := file(local)
	if err != nil {
		return err
	}
	if !known {
		l = state.MeshRecord{ID: w.ID, Base: Sum(local.Body), Sum: Sum(lfile), Seen: []string{Sum(local.Body)}}
	}
	if w.Gone {
		if w.Stamp <= Stamp(l.Stamp) {
			return nil
		}
		if Sum(local.Body) != l.Base {
			// Edited here while deleted there: the edit lives on.
			l.Stamp = string(e.hlc.Now())
			return e.cfg.Ledger.PutMeshItem(ctx, l)
		}
		if err := e.cfg.Dir.Remove(ctx, uid); err != nil {
			return err
		}
		return e.cfg.Ledger.PutMeshItem(ctx, state.MeshRecord{ID: w.ID, Stamp: string(w.Stamp), Base: l.Base, Gone: true, Seen: lineage(l.Seen, w.Seen)})
	}

	remote, err := item.Parse([]byte(w.File))
	if err != nil {
		return err
	}
	m := mergeBody(
		version{Stamp: Stamp(l.Stamp), Base: l.Base, Seen: l.Seen, Body: local.Body},
		version{Stamp: w.Stamp, Base: w.Base, Seen: w.Seen, Body: remote.Body},
	)
	front, other, otherFrom := local, l.Other, l.OtherFrom
	if w.Stamp > Stamp(l.Stamp) {
		front, other, otherFrom = remote, w.Other, w.OtherFrom
	}
	// A body comes with the conflict its machine set aside, or settled.
	switch {
	case m.Conflict:
	case m.From == sideRemote:
		other, otherFrom = w.Other, w.OtherFrom
	case m.From == sideLocal:
		other, otherFrom = l.Other, l.OtherFrom
	}
	if m.Conflict {
		// Kept, and credited to the machine that made the version set aside.
		other, otherFrom = m.Loser, Stamp(l.Stamp).Node()
		if w.Stamp < Stamp(l.Stamp) {
			otherFrom = w.Stamp.Node()
		}
	}
	result := front.Clone()
	result.Body = m.Body
	rfile, err := file(result)
	if err != nil {
		return err
	}
	sameLocal := rfile == lfile && other == l.Other
	sameRemote := rfile == w.File && other == w.Other
	next := state.MeshRecord{
		ID: w.ID, Stamp: l.Stamp, Base: m.Base, Sum: Sum(rfile), Other: other, OtherFrom: otherFrom,
		Seen: lineage(l.Seen, w.Seen, Sum(local.Body), Sum(remote.Body)),
	}
	switch {
	case sameRemote && w.Stamp > Stamp(l.Stamp):
		next.Stamp = string(w.Stamp)
	case sameLocal:
		if next.Base == l.Base && next.OtherFrom == l.OtherFrom && slices.Equal(next.Seen, l.Seen) {
			return nil // nothing new
		}
	default:
		next.Stamp = string(e.hlc.Now())
	}
	if rfile == lfile {
		return e.cfg.Ledger.PutMeshItem(ctx, next)
	}
	return e.write(ctx, result, next)
}

// write saves an item from a peer and records it, with the checksum of
// what was written.
func (e *Engine) write(ctx context.Context, it item.Item, rec state.MeshRecord) error {
	if err := e.cfg.Dir.Put(ctx, it); err != nil {
		return err
	}
	f, err := file(it)
	if err != nil {
		return err
	}
	rec.Sum = Sum(f)
	return e.cfg.Ledger.PutMeshItem(ctx, rec)
}

// Conflict is an item whose body was edited on two machines while they
// were apart. The item holds the later edit; Other is the one set aside.
type Conflict struct {
	ID      ulid.ULID `json:"id"`
	ShortID string    `json:"short_id"`
	Title   string    `json:"title"`
	Body    string    `json:"body"`
	Other   string    `json:"other"`
	From    string    `json:"from"` // the machine Other came from
}

// Conflicts lists items waiting for you to pick a body or merge them.
func (e *Engine) Conflicts(ctx context.Context) ([]Conflict, error) {
	recs, err := e.cfg.Ledger.MeshItems(ctx)
	if err != nil {
		return nil, err
	}
	var out []Conflict
	for _, r := range recs {
		if r.Gone || r.OtherFrom == "" {
			continue
		}
		uid, err := ulid.Parse(r.ID)
		if err != nil {
			continue
		}
		it, err := e.cfg.Dir.Get(ctx, uid)
		if err != nil {
			continue
		}
		out = append(out, Conflict{ID: uid, ShortID: it.ShortID(), Title: it.Title, Body: it.Body, Other: r.Other, From: r.OtherFrom})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID.Compare(out[j].ID) < 0 })
	return out, nil
}

// ErrNoConflict means the item has no conflict to resolve.
var ErrNoConflict = errors.New("no conflict on that item")

// Resolve settles a conflict with the body you picked or merged. Every
// machine takes it on its next sync.
func (e *Engine) Resolve(ctx context.Context, id ulid.ULID, body string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, ok, err := e.cfg.Ledger.MeshItem(ctx, id.String())
	if err != nil {
		return err
	}
	if !ok || r.OtherFrom == "" {
		return ErrNoConflict
	}
	it, err := e.cfg.Dir.Get(ctx, id)
	if err != nil {
		return err
	}
	r.Seen = lineage(r.Seen, nil, Sum(it.Body), Sum(r.Other), Sum(body))
	it.Body = body
	it.Updated = e.cfg.Clock.Now()
	r.Stamp, r.Other, r.OtherFrom = string(e.hlc.Now()), "", ""
	return e.write(ctx, it, r)
}

// PeerStatus is how syncing with one peer is going.
type PeerStatus struct {
	Name  string    `json:"name"`
	Addr  string    `json:"addr"`
	OKAt  time.Time `json:"ok_at,omitzero"`
	Err   string    `json:"err,omitempty"`
	ErrAt time.Time `json:"err_at,omitzero"`
}

// Peers reports each listed peer's sync state.
func (e *Engine) Peers(ctx context.Context) ([]PeerStatus, error) {
	var out []PeerStatus
	for _, p := range e.cfg.Transport.Peers() {
		st, err := e.cfg.Ledger.MeshPeer(ctx, p.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, PeerStatus{Name: p.Name, Addr: p.Addr, OKAt: st.OKAt, Err: st.Err, ErrAt: st.ErrAt})
	}
	return out, nil
}
