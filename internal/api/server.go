// Package api is the daemon's local API: JSON over HTTP on a Unix socket
// in $HERD_HOME, with a live feed of changes as server-sent events. The
// CLI, TUI and web UI are all clients of it. Nothing here listens on the
// network.
package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"herd/internal/handoff"

	"herd/internal/board"
	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/graph"
	"herd/internal/index"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/mesh"
	"herd/internal/nudge"
	"herd/internal/recap"
	"herd/internal/state"
)

// Server serves the API for one Core.
type Server struct {
	core    *core.Core
	version string
	started time.Time
	web     string
	mux     *http.ServeMux

	cfgMu    sync.RWMutex
	home     string
	cfg      config.Config
	hasCfg   bool
	onConfig func(config.Config)
	debug    DebugHooks

	// cfgWriteMu is held across every config load, change, save and
	// apply, so concurrent edits can't save over each other.
	cfgWriteMu sync.Mutex
	// spaceMu serialises space changes, which edit the config and then
	// the items that name the space.
	spaceMu sync.Mutex
}

// SetWeb records the web UI's address for health checks to report. Call
// it before serving.
func (s *Server) SetWeb(url string) { s.web = url }

// NewServer returns the API handler.
func NewServer(c *core.Core, clk clock.Clock, version string) *Server {
	s := &Server{core: c, version: version, started: clk.Now().UTC(), mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /v1/health", s.health)
	s.mux.HandleFunc("GET /v1/items", s.list)
	s.mux.HandleFunc("POST /v1/items", s.add)
	s.mux.HandleFunc("GET /v1/items/{ref}", s.get)
	s.mux.HandleFunc("PATCH /v1/items/{ref}", s.edit)
	s.mux.HandleFunc("POST /v1/items/{ref}/move", s.move)
	s.mux.HandleFunc("POST /v1/items/{ref}/undo", s.undo)
	s.mux.HandleFunc("POST /v1/items/{ref}/promote", s.promote)
	s.mux.HandleFunc("POST /v1/items/{ref}/file", s.file)
	s.mux.HandleFunc("DELETE /v1/items/{ref}", s.clear)
	s.mux.HandleFunc("POST /v1/capture", s.capture)
	s.mux.HandleFunc("GET /v1/board", s.board)
	s.mux.HandleFunc("GET /v1/search", s.search)
	s.mux.HandleFunc("POST /v1/rescan", s.rescan)
	s.mux.HandleFunc("GET /v1/loose-ends", s.looseEnds)
	s.mux.HandleFunc("GET /v1/repos", s.repos)
	s.mux.HandleFunc("POST /v1/repos/review", s.reviewRepos)
	s.mux.HandleFunc("POST /v1/loose-ends/{id}/link", s.linkLooseEnd)
	s.mux.HandleFunc("POST /v1/loose-ends/{id}/dismiss", s.dismissLooseEnd)
	s.mux.HandleFunc("POST /v1/loose-ends/dismiss-repo", s.dismissLooseEndsByRepo)
	s.mux.HandleFunc("GET /v1/nudge", s.nudge)
	s.mux.HandleFunc("POST /v1/items/{ref}/answer", s.answer)
	s.mux.HandleFunc("GET /v1/digest", s.digest)
	s.mux.HandleFunc("GET /v1/timeboxes", s.timeboxes)
	s.mux.HandleFunc("GET /v1/items/{ref}/resume", s.resume)
	s.mux.HandleFunc("POST /v1/items/{ref}/timebox", s.timebox)
	s.mux.HandleFunc("GET /v1/recap", s.recap)
	s.mux.HandleFunc("GET /v1/churn", s.churn)
	s.mux.HandleFunc("GET /v1/graph", s.graph)
	s.mux.HandleFunc("GET /v1/auto", s.auto)
	s.mux.HandleFunc("POST /v1/items/{ref}/keep", s.keep)
	s.mux.HandleFunc("POST /v1/items/{ref}/dismiss", s.dismissAuto)
	s.mux.HandleFunc("GET /v1/items/{ref}/export", s.export)
	s.mux.HandleFunc("POST /v1/items/{ref}/send", s.send)
	s.mux.HandleFunc("GET /v1/handoff-targets", s.handoffTargets)
	s.mux.HandleFunc("POST /v1/report", s.report)
	s.mux.HandleFunc("GET /v1/mesh", s.meshStatus)
	s.mux.HandleFunc("GET /v1/conflicts", s.conflicts)
	s.mux.HandleFunc("GET /v1/drift", s.drift)
	s.mux.HandleFunc("POST /v1/items/{ref}/resolve", s.resolve)
	s.mux.HandleFunc("GET /v1/config", s.getConfig)
	s.mux.HandleFunc("PUT /v1/config", s.updateConfig)
	s.mux.HandleFunc("GET /v1/projects", s.projects)
	s.mux.HandleFunc("POST /v1/projects/watch", s.watchProject)
	s.mux.HandleFunc("POST /v1/projects/unwatch", s.unwatchProject)
	s.mux.HandleFunc("POST /v1/projects/unhide", s.unhideProject)
	s.mux.HandleFunc("POST /v1/projects/pin", s.pinProject)
	s.mux.HandleFunc("POST /v1/projects/space", s.setProjectSpace)
	s.mux.HandleFunc("GET /v1/spaces", s.listSpaces)
	s.mux.HandleFunc("POST /v1/spaces", s.createSpace)
	s.mux.HandleFunc("POST /v1/spaces/rename", s.renameSpace)
	s.mux.HandleFunc("POST /v1/spaces/delete", s.deleteSpace)
	s.mux.HandleFunc("GET /v1/debug", s.debugInfo)
	s.mux.HandleFunc("POST /v1/restart", s.restart)
	s.mux.HandleFunc("GET /v1/snapshot", s.snapshot)
	s.mux.HandleFunc("GET /v1/events", s.events)
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	all, err := s.core.List(r.Context(), contract.Filter{})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, Health{Version: s.version, Started: s.started, Items: len(all), Web: s.web})
}

func parseStates(raw string) ([]lifecycle.State, error) {
	if raw == "" {
		return nil, nil
	}
	var out []lifecycle.State
	for _, p := range strings.Split(raw, ",") {
		st, err := lifecycle.ParseState(p)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	states, err := parseStates(q.Get("state"))
	if err != nil {
		badRequest(w, err)
		return
	}
	items, err := s.core.List(r.Context(), contract.Filter{Type: item.Type(q.Get("type")), States: states, Space: q.Get("space")})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.many(items))
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	states, err := parseStates(q.Get("state"))
	if err != nil {
		badRequest(w, err)
		return
	}
	limit := 0
	if l := q.Get("limit"); l != "" {
		if limit, err = strconv.Atoi(l); err != nil || limit < 0 {
			badRequest(w, fmt.Errorf("bad limit %q", l))
			return
		}
	}
	items, err := s.core.Search(r.Context(), index.Query{
		Text: q.Get("q"), Type: item.Type(q.Get("type")), States: states,
		Space: q.Get("space"), Repo: q.Get("repo"), Limit: limit,
	})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.many(items))
}

func (s *Server) add(w http.ResponseWriter, r *http.Request) {
	var req AddRequest
	if !decode(w, r, &req) {
		return
	}
	switch item.Type(req.Type) {
	case "", item.Task, item.Note:
	default:
		badRequest(w, fmt.Errorf("unknown type %q", req.Type))
		return
	}
	it, err := s.core.Add(r.Context(), core.AddRequest{
		Type: item.Type(req.Type), Title: req.Title, Body: req.Body, Spaces: req.Spaces,
		Tags: req.Tags, Parent: req.Parent, Links: req.Links,
	})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusCreated, s.fromItem(it))
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	it, err := s.core.Get(r.Context(), r.PathValue("ref"))
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.fromItem(it))
}

func (s *Server) move(w http.ResponseWriter, r *http.Request) {
	var req MoveRequest
	if !decode(w, r, &req) {
		return
	}
	st, err := lifecycle.ParseState(req.State)
	if err != nil {
		badRequest(w, err)
		return
	}
	it, err := s.core.Move(r.Context(), r.PathValue("ref"), st, req.Reason)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.fromItem(it))
}

func (s *Server) edit(w http.ResponseWriter, r *http.Request) {
	var req EditRequest
	if !decode(w, r, &req) {
		return
	}
	it, err := s.core.Edit(r.Context(), r.PathValue("ref"), core.EditRequest{
		Title: req.Title, Body: req.Body, Spaces: req.Spaces, Tags: req.Tags, Parent: req.Parent,
		Links: req.Links, DoingTimeout: req.DoingTimeout, Timebox: req.Timebox, ParkUntil: req.ParkUntil,
		Pinned: req.Pinned, Breadcrumb: req.Breadcrumb,
	})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.fromItem(it))
}

func (s *Server) undo(w http.ResponseWriter, r *http.Request) {
	it, err := s.core.Undo(r.Context(), r.PathValue("ref"))
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.fromItem(it))
}

func (s *Server) board(w http.ResponseWriter, r *http.Request) {
	entries, err := s.core.Entries(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	q := r.URL.Query()
	reply(w, http.StatusOK, s.buildBoard(entries, q.Get("space"), q.Get("parked") == "1"))
}

// buildBoard lays entries out as the Today strip and the three columns.
func (s *Server) buildBoard(entries []board.Entry, space string, parked bool) Board {
	v := board.View{Space: space, ShowParked: parked}
	cols := board.Columns(entries, v)
	return Board{
		Today: s.boardEntries(board.Today(entries, v.Space)),
		Todo:  s.boardEntries(cols[lifecycle.Todo]),
		Doing: s.boardEntries(cols[lifecycle.Doing]),
		Done:  s.boardEntries(cols[lifecycle.DoneColumn]),
	}
}

func (s *Server) boardEntries(es []board.Entry) []BoardEntry {
	out := make([]BoardEntry, len(es))
	for i, e := range es {
		out[i] = BoardEntry{Item: s.fromItem(e.Item), LastActivity: e.LastActivity}
	}
	return out
}

func (s *Server) rescan(w http.ResponseWriter, r *http.Request) {
	if err := s.core.Rescan(r.Context()); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, errors.New("streaming unsupported"))
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	ch := s.core.Subscribe(ctx)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": herd\n\n")
	flusher.Flush()
	for ev := range ch {
		data, _ := json.Marshal(s.wireEvent(ev))
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Kind, data); err != nil {
			return
		}
		flusher.Flush()
	}
}

// wireEvent turns a core event into its live-feed shape.
func (s *Server) wireEvent(ev core.Event) Event {
	out := Event{Kind: string(ev.Kind)}
	if !ev.ID.IsZero() {
		out.ID = ev.ID.String()
	}
	if !ev.Item.ID.IsZero() {
		it := s.fromItem(ev.Item)
		out.Item = &it
	}
	switch ev.Kind {
	case core.LooseEndAdded, core.LooseEndRemoved:
		out.ID, out.Repo = ev.LooseEnd, ev.Repo
	case core.RepoAdded, core.RepoRemoved:
		// The path stays in ID too, for clients written before Repo.
		out.ID, out.Repo = ev.Repo, ev.Repo
	case core.ItemStarted, core.ItemFinished, core.ItemReturned, core.ItemSwept:
		out.From = string(ev.From)
		out.Cause, out.Branch = ev.Cause, ev.Branch
		if ev.Repo != "" {
			out.Repo = ev.Repo
		}
	case core.DigestReady:
		out.Digest = ev.Digest
	}
	return out
}

func (s *Server) fromItem(it item.Item) Item {
	out := FromItem(it)
	if p := s.core.ItemPath(it.ID); p != "" {
		out.FilePath = p
	}
	return out
}

func (s *Server) many(items []item.Item) []Item {
	out := make([]Item, len(items))
	for i, it := range items {
		out[i] = s.fromItem(it)
	}
	return out
}

const maxBody = 1 << 20

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		badRequest(w, fmt.Errorf("bad request body: %w", err))
		return false
	}
	return true
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func badRequest(w http.ResponseWriter, err error) {
	reply(w, http.StatusBadRequest, Error{Error: err.Error()})
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusUnprocessableEntity
	var amb *core.AmbiguousError
	var off *core.ModuleOffError
	switch {
	case errors.As(err, &off), errors.Is(err, handoff.ErrInsideRepo):
		code = http.StatusForbidden
	case errors.Is(err, core.ErrRunsWhereYouAre):
		code = http.StatusBadRequest
	case errors.Is(err, contract.ErrNotFound), errors.Is(err, mesh.ErrNoConflict), errors.Is(err, core.ErrNoLooseEnd), errors.Is(err, core.ErrNoTimebox), errors.Is(err, core.ErrNoTarget):
		code = http.StatusNotFound
	case errors.Is(err, core.ErrNotAuto):
		code = http.StatusConflict
	case errors.As(err, &amb):
		code = http.StatusConflict
	case errors.Is(err, core.ErrBadAnswer):
		code = http.StatusUnprocessableEntity
	case internalError(err):
		code = http.StatusInternalServerError
	}
	reply(w, code, Error{Error: err.Error()})
}

// internalError reports whether err is Herd's own storage failing, rather
// than the request being wrong: a file, socket or database error. Anything
// else that reaches fail is taken as a request Herd can't carry out.
func internalError(err error) bool {
	var (
		pathErr *fs.PathError
		linkErr *os.LinkError
		sysErr  *os.SyscallError
		errno   syscall.Errno
		dbErr   interface{ Code() int } // modernc.org/sqlite's *Error
	)
	return errors.As(err, &pathErr) || errors.As(err, &linkErr) || errors.As(err, &sysErr) ||
		errors.As(err, &errno) || errors.As(err, &dbErr) ||
		errors.Is(err, sql.ErrConnDone) || errors.Is(err, sql.ErrTxDone) || errors.Is(err, driver.ErrBadConn)
}

func (s *Server) looseEnds(w http.ResponseWriter, r *http.Request) {
	les, err := s.buildLooseEnds(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, les)
}

// buildLooseEnds lists the open loose ends, never nil.
func (s *Server) buildLooseEnds(ctx context.Context) ([]LooseEnd, error) {
	les, err := s.core.LooseEnds(ctx)
	if les == nil {
		les = []LooseEnd{}
	}
	return les, err
}

func (s *Server) linkLooseEnd(w http.ResponseWriter, r *http.Request) {
	var req LinkRequest
	if !decode(w, r, &req) {
		return
	}
	it, err := s.core.LinkLooseEnd(r.Context(), r.PathValue("id"), req.Task)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.fromItem(it))
}

func (s *Server) dismissLooseEnd(w http.ResponseWriter, r *http.Request) {
	if err := s.core.DismissLooseEnd(r.Context(), r.PathValue("id")); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) dismissLooseEndsByRepo(w http.ResponseWriter, r *http.Request) {
	var req DismissRepoRequest
	if !decode(w, r, &req) {
		return
	}
	n, err := s.core.DismissLooseEndsByRepo(r.Context(), req.Repo)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, DismissRepoReply{Dismissed: n})
}

func (s *Server) repos(w http.ResponseWriter, r *http.Request) {
	rs, err := s.core.Repos(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	if rs == nil {
		rs = []Repo{}
	}
	reply(w, http.StatusOK, rs)
}

func (s *Server) reviewRepos(w http.ResponseWriter, r *http.Request) {
	if err := s.core.ReviewRepos(r.Context()); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) capture(w http.ResponseWriter, r *http.Request) {
	var req CaptureRequest
	if !decode(w, r, &req) {
		return
	}
	it, err := s.core.Capture(r.Context(), req.Text)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusCreated, s.fromItem(it))
}

func (s *Server) recap(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	by, err := recap.ParseBy(q.Get("by"))
	if err != nil {
		badRequest(w, err)
		return
	}
	back, err := weeksBack(q.Get("back"))
	if err != nil {
		badRequest(w, err)
		return
	}
	rep, err := s.core.Recap(r.Context(), core.RecapRequest{Space: q.Get("space"), By: by, Back: back})
	if err != nil {
		fail(w, err)
		return
	}
	if q.Get("format") == "markdown" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = io.WriteString(w, recap.Markdown(rep))
		return
	}
	reply(w, http.StatusOK, rep)
}

// weeksBack reads the back parameter: 0 for this week, 1 for last week.
func weeksBack(v string) (int, error) {
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, errors.New("back is a number of weeks, 0 or more")
	}
	return n, nil
}

func (s *Server) churn(w http.ResponseWriter, r *http.Request) {
	back, err := weeksBack(r.URL.Query().Get("back"))
	if err != nil {
		badRequest(w, err)
		return
	}
	wk, err := s.core.Churn(r.Context(), back)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, wk)
}

func (s *Server) graph(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := graph.ParseFilter(q.Get("by"))
	if err != nil {
		badRequest(w, err)
		return
	}
	g, err := s.core.Graph(r.Context(), q.Get("space"), f)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, g)
}

func (s *Server) auto(w http.ResponseWriter, r *http.Request) {
	its, err := s.core.AutoTasks(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, newAutoCard(its, s.fromItem))
}

func (s *Server) keep(w http.ResponseWriter, r *http.Request) {
	it, err := s.core.KeepAuto(r.Context(), r.PathValue("ref"))
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.fromItem(it))
}

func (s *Server) dismissAuto(w http.ResponseWriter, r *http.Request) {
	if err := s.core.DismissAuto(r.Context(), r.PathValue("ref")); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) promote(w http.ResponseWriter, r *http.Request) {
	it, err := s.core.Promote(r.Context(), r.PathValue("ref"))
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.fromItem(it))
}

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	var req FileRequest
	if !decode(w, r, &req) {
		return
	}
	it, err := s.core.File(r.Context(), r.PathValue("ref"), req.Parent)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.fromItem(it))
}

func (s *Server) clear(w http.ResponseWriter, r *http.Request) {
	if err := s.core.Clear(r.Context(), r.PathValue("ref")); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) nudge(w http.ResponseWriter, r *http.Request) {
	n, ok, err := s.core.Nudge(r.Context(), r.URL.Query().Get("space"))
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.nudgeReply(n, ok))
}

// nudgeReply wraps the current nudge, if there is one.
func (s *Server) nudgeReply(n nudge.Nudge, ok bool) NudgeReply {
	var out NudgeReply
	if ok {
		out.Nudge = &Nudge{
			Kind: string(n.Kind), Question: n.Question, Answers: n.Answers,
			QuietDays: int(n.Quiet.Hours() / 24), Item: s.fromItem(n.Item),
		}
	}
	return out
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	var req AnswerRequest
	if !decode(w, r, &req) {
		return
	}
	it, err := s.core.AnswerNudge(r.Context(), r.PathValue("ref"), req)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s.fromItem(it))
}

func (s *Server) digest(w http.ResponseWriter, r *http.Request) {
	d, err := s.core.Digest(r.Context(), r.URL.Query().Get("space"))
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, d)
}

func (s *Server) boxView(ctx context.Context, b state.Timebox) (Timebox, error) {
	it, err := s.core.Get(ctx, b.ID)
	if err != nil {
		return Timebox{}, err
	}
	return s.boxOf(b, it), nil
}

// boxOf is a time box with its task, as the API sends it.
func (s *Server) boxOf(b state.Timebox, it item.Item) Timebox {
	v := Timebox{
		Item: s.fromItem(it), Running: b.Running(),
		BudgetSeconds:    int(b.Budget / time.Second),
		RemainingSeconds: int(b.Remaining(s.core.Now()) / time.Second),
	}
	if b.Running() {
		v.EndsAt = b.EndsAt()
	}
	return v
}

func (s *Server) timeboxes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out, err := s.buildTimeboxes(ctx, func(id string) (item.Item, bool) {
		it, err := s.core.Get(ctx, id)
		return it, err == nil
	})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, out)
}

// buildTimeboxes lists every time box whose task task finds, never nil.
func (s *Server) buildTimeboxes(ctx context.Context, task func(id string) (item.Item, bool)) ([]Timebox, error) {
	boxes, err := s.core.Timeboxes(ctx)
	if err != nil {
		return nil, err
	}
	out := []Timebox{}
	for _, b := range boxes {
		if it, ok := task(b.ID); ok {
			out = append(out, s.boxOf(b, it))
		}
	}
	return out, nil
}

func (s *Server) timebox(w http.ResponseWriter, r *http.Request) {
	var req TimeboxRequest
	if !decode(w, r, &req) {
		return
	}
	var d time.Duration
	if req.For != "" {
		pd, err := item.ParseDuration(req.For)
		if err != nil {
			reply(w, http.StatusBadRequest, Error{Error: "time box length: " + err.Error()})
			return
		}
		d = time.Duration(pd)
	}
	ctx, ref := r.Context(), r.PathValue("ref")
	var b state.Timebox
	var err error
	switch req.Action {
	case "start":
		b, err = s.core.StartTimebox(ctx, ref, d)
	case "pause":
		b, err = s.core.PauseTimebox(ctx, ref)
	case "resume":
		b, err = s.core.ResumeTimebox(ctx, ref)
	case "extend":
		b, err = s.core.ExtendTimebox(ctx, ref, d)
	case "cancel":
		if err = s.core.CancelTimebox(ctx, ref); err == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	default:
		reply(w, http.StatusBadRequest, Error{Error: "action must be start, pause, resume, extend or cancel"})
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	v, err := s.boxView(ctx, b)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, v)
}

func (s *Server) resume(w http.ResponseWriter, r *http.Request) {
	res, err := s.core.Resume(r.Context(), r.PathValue("ref"))
	if err != nil {
		fail(w, err)
		return
	}
	out := Resume{
		Task: s.fromItem(res.Task), Breadcrumb: res.Breadcrumb, Repo: res.Repo, Branch: res.Branch,
		Worktree: res.Worktree, RepoError: res.RepoError,
	}
	for _, c := range res.Commits {
		out.Commits = append(out.Commits, Commit{Hash: c.Hash, Subject: c.Subject, Time: c.Time})
	}
	for _, c := range res.Changes {
		out.Changes = append(out.Changes, Change{Code: c.Code, Path: c.Path})
	}
	if res.LastNote != nil {
		n := s.fromItem(*res.LastNote)
		out.LastNote = &n
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	it, data, err := s.core.Export(r.Context(), r.PathValue("ref"))
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, Export{Name: it.FileName(), Markdown: string(data)})
}

func (s *Server) send(w http.ResponseWriter, r *http.Request) {
	var req SendRequest
	if !decode(w, r, &req) {
		return
	}
	where, err := s.core.Send(r.Context(), r.PathValue("ref"), req.Target, req.Dir)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, SendReply{Result: where})
}

func (s *Server) handoffTargets(w http.ResponseWriter, _ *http.Request) {
	names := s.core.HandoffTargets()
	if names == nil {
		names = []string{}
	}
	reply(w, http.StatusOK, names)
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	var req ReportRequest
	if !decode(w, r, &req) {
		return
	}
	kinds := map[string]contract.EventKind{"plan": contract.EventPlan, "note": contract.EventItem}
	kind, ok := kinds[req.Kind]
	if !ok {
		badRequest(w, fmt.Errorf("kind is plan or note, not %q", req.Kind))
		return
	}
	got, err := s.core.Report(r.Context(), contract.Event{
		Kind: kind, Tool: req.Tool, Session: req.Key, Title: req.Title, Text: req.Text,
		ItemID: req.Parent, Repo: req.Repo, Branch: req.Branch, Source: "api",
	})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, ReportReply{Item: s.fromItem(got.Item), Created: got.Created, Kept: got.Kept, Matched: got.Matched})
}

func (s *Server) meshStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.core.MeshStatus(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, st)
}

func (s *Server) conflicts(w http.ResponseWriter, r *http.Request) {
	cs, err := s.core.Conflicts(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, cs)
}

func (s *Server) resolve(w http.ResponseWriter, r *http.Request) {
	var req ResolveRequest
	if !decode(w, r, &req) {
		return
	}
	if err := s.core.ResolveConflict(r.Context(), r.PathValue("ref"), req.Body); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) drift(w http.ResponseWriter, r *http.Request) {
	ws, err := s.core.Drift(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	if ws == nil {
		ws = []DriftWarning{}
	}
	reply(w, http.StatusOK, ws)
}
