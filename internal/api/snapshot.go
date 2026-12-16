package api

import (
	"net/http"
	"time"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/item"
)

// Snapshot is everything the web UI shows, in one reply, so a page load or
// a refresh after a live event is a single request. Each section has the
// same shape as its own endpoint's reply, and every list is [] rather than
// null.
type Snapshot struct {
	Version string `json:"version"`
	// Now is the server's clock, in RFC 3339, so clients count time boxes
	// down on the same clock.
	Now     string      `json:"now"`
	Modules ModulesView `json:"modules"`
	Notes   NotesView   `json:"notes"`
	// Mesh says this daemon runs the mesh; Editable says the config can be
	// changed through the API.
	Mesh     bool `json:"mesh"`
	Editable bool `json:"editable"`
	// Items is every item, in every space; clients filter.
	Items []Item `json:"items"`
	// Board is GET /v1/board with the same space and parked parameters.
	Board Board `json:"board"`
	// Nudge is GET /v1/nudge with the same space.
	Nudge     NudgeReply  `json:"nudge"`
	LooseEnds []LooseEnd  `json:"loose_ends"`
	Auto      AutoCard    `json:"auto"`
	Timeboxes []Timebox   `json:"timeboxes"` // empty while time-boxing is off
	Projects  []Project   `json:"projects"`
	Spaces    []SpaceInfo `json:"spaces"`
	// Conflicts is empty unless the mesh runs; Drift is empty unless it
	// runs with divergence or duplicate_repos on.
	Conflicts []Conflict     `json:"conflicts"`
	Drift     []DriftWarning `json:"drift"`
	// Churn is this week's GET /v1/churn, or null while churn is off.
	Churn *Churn `json:"churn"`
}

// snapshot answers GET /v1/snapshot?space=<name>&parked=1. It reads the
// store and the config once and builds each section with the same code as
// that section's own endpoint.
func (s *Server) snapshot(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	space, parked := q.Get("space"), q.Get("parked") == "1"
	cfg, _, editable := s.loadConfig()
	rc := s.core.RuntimeConfig()
	all, err := s.core.List(ctx, contract.Filter{})
	if err != nil {
		fail(w, err)
		return
	}
	out := Snapshot{
		Version: s.version, Now: s.core.Now().UTC().Format(time.RFC3339),
		Modules: modulesView(cfg), Notes: notesView(cfg),
		Mesh: s.core.MeshOn(), Editable: editable,
		Items: s.many(all), Auto: newAutoCard(core.AutoTasksIn(all), s.fromItem),
		Spaces: buildSpaces(cfg, all), Timeboxes: []Timebox{},
		Conflicts: []Conflict{}, Drift: []DriftWarning{},
	}
	entries, err := s.core.EntriesOf(ctx, all)
	if err != nil {
		fail(w, err)
		return
	}
	out.Board = s.buildBoard(entries, space, parked)
	n, ok, err := s.core.NudgeIn(ctx, entries, space)
	if err != nil {
		fail(w, err)
		return
	}
	out.Nudge = s.nudgeReply(n, ok)
	if out.LooseEnds, err = s.buildLooseEnds(ctx); err != nil {
		fail(w, err)
		return
	}
	if rc.Timebox {
		byID := make(map[string]item.Item, len(all))
		for _, it := range all {
			byID[it.ID.String()] = it
		}
		out.Timeboxes, err = s.buildTimeboxes(ctx, func(id string) (item.Item, bool) {
			it, ok := byID[id]
			return it, ok
		})
		if err != nil {
			fail(w, err)
			return
		}
	}
	repos, err := s.core.Repos(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	out.Projects = buildProjects(cfg, repos, all)
	if out.Mesh {
		if out.Conflicts, err = s.core.Conflicts(ctx); err != nil {
			fail(w, err)
			return
		}
		if rc.Divergence || rc.Duplicates {
			ws, err := s.core.Drift(ctx)
			if err != nil {
				fail(w, err)
				return
			}
			if ws != nil {
				out.Drift = ws
			}
		}
	}
	if rc.Churn {
		wk, err := s.core.Churn(ctx, 0)
		if err != nil {
			fail(w, err)
			return
		}
		out.Churn = &wk
	}
	reply(w, http.StatusOK, out)
}
