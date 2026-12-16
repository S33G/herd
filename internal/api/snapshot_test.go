package api_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/drift"
	"herd/internal/mesh"
)

func sameJSON(t *testing.T, what string, got, want any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("%s differs:\n snapshot: %s\n endpoint: %s", what, g, w)
	}
}

func TestSnapshotMatchesTheSingleEndpoints(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	writeConfigFile(t, home, `
modules:
  timebox: true
  churn: true
  auto_record: true
  quick_capture: true
spaces:
  work: []
`)
	cfg, err := config.LoadUnexpanded(home)
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC))
	co := newCoreWith(t, func(o *core.Options) {
		o.Clock, o.Timebox, o.Churn, o.AutoRecord, o.QuickCapture = clk, true, true, true, true
	})
	srv := api.NewServer(co, clk, "v-snap")
	srv.SetConfig(home, cfg)
	ts := newTestServer(t, srv)
	c := api.NewClient(ts.URL, ts.Client())

	repo := filepath.Join(home, "app")
	if err := c.WatchProject(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetProjectSpace(ctx, repo, "work"); err != nil {
		t.Fatal(err)
	}
	a, _ := c.Add(ctx, api.AddRequest{Title: "Work task", Links: map[string]string{"repo": repo}})
	if _, err := c.Move(ctx, a.ID, "moving", ""); err != nil {
		t.Fatal(err)
	}
	b, _ := c.Add(ctx, api.AddRequest{Title: "Parked", Spaces: []string{"work"}})
	if _, err := c.Move(ctx, b.ID, "parked", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Add(ctx, api.AddRequest{Title: "Personal", Spaces: []string{"home"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Capture(ctx, "a stray thought"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Timebox(ctx, a.ID, api.TimeboxRequest{Action: "start", For: "25m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := co.Record(ctx, contract.Event{Kind: contract.EventBranchCreated, Repo: "/code/r", Branch: "feat/noticed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := co.Record(ctx, contract.Event{Kind: contract.EventCommit, Repo: "/code/loose", Branch: "b"}); err != nil {
		t.Fatal(err)
	}
	clk.Advance(20 * 24 * time.Hour) // old enough to nudge

	snap, err := c.Snapshot(ctx, "work", true)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Version != "v-snap" || snap.Now != clk.Now().UTC().Format(time.RFC3339) {
		t.Errorf("version %q, now %q", snap.Version, snap.Now)
	}
	if snap.Mesh || len(snap.Conflicts) != 0 || len(snap.Drift) != 0 {
		t.Errorf("mesh %v, conflicts %v, drift %v", snap.Mesh, snap.Conflicts, snap.Drift)
	}

	conf, _ := c.Config(ctx)
	sameJSON(t, "modules", snap.Modules, conf.Config.Modules)
	sameJSON(t, "notes", snap.Notes, conf.Config.Notes)
	if snap.Editable != conf.Editable {
		t.Errorf("editable = %v, want %v", snap.Editable, conf.Editable)
	}
	items, _ := c.List(ctx, api.ListOptions{})
	sameJSON(t, "items", snap.Items, items)
	if len(snap.Items) != 5 {
		t.Errorf("items = %d, want all 5", len(snap.Items))
	}
	board, _ := c.Board(ctx, "work", true)
	sameJSON(t, "board", snap.Board, board)
	_, nudgeBody := getBody(t, ts, "/v1/nudge?space=work")
	var nudge api.NudgeReply
	if err := json.Unmarshal([]byte(nudgeBody), &nudge); err != nil {
		t.Fatal(err)
	}
	if nudge.Nudge == nil {
		t.Error("expected a nudge to compare")
	}
	sameJSON(t, "nudge", snap.Nudge, nudge)
	les, _ := c.LooseEnds(ctx)
	sameJSON(t, "loose ends", snap.LooseEnds, les)
	auto, _ := c.Auto(ctx)
	sameJSON(t, "auto", snap.Auto, auto)
	boxes, _ := c.Timeboxes(ctx)
	sameJSON(t, "timeboxes", snap.Timeboxes, boxes)
	projects, _ := c.Projects(ctx)
	sameJSON(t, "projects", snap.Projects, projects)
	spaces, _ := c.Spaces(ctx)
	sameJSON(t, "spaces", snap.Spaces, spaces)
	churn, _ := c.Churn(ctx, 0)
	if snap.Churn == nil {
		t.Fatal("churn is on but missing")
	}
	sameJSON(t, "churn", *snap.Churn, churn)
}

func TestSnapshotListsAreNeverNull(t *testing.T) {
	ctx := t.Context()
	ts := newTestServer(t, api.NewServer(newCore(t), clock.NewFake(time.Time{}), "test"))
	_, body := getBody(t, ts, "/v1/snapshot")
	for _, want := range []string{
		`"items":[]`, `"loose_ends":[]`, `"timeboxes":[]`, `"projects":[]`, `"spaces":[]`,
		`"conflicts":[]`, `"drift":[]`, `"churn":null`, `"today":[]`, `"nudge":{"nudge":null}`,
		`"auto":{"summary":"","items":[]}`, `"editable":false`, `"mesh":false`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("snapshot lacks %s: %s", want, body)
		}
	}
	c := api.NewClient(ts.URL, ts.Client())
	if _, err := c.Snapshot(ctx, "", false); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotCarriesMeshConflictsAndDrift(t *testing.T) {
	ctx := t.Context()
	m := &stubMesh{}
	co := newCoreWith(t, func(o *core.Options) {
		o.Mesh, o.MeshName, o.Duplicates = m, "laptop", true
		o.RepoReport = func(context.Context) (drift.Report, error) {
			return drift.Report{Repos: []drift.Repo{{Path: "/notes"}}}, nil
		}
	})
	ts := newTestServer(t, api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	c := api.NewClient(ts.URL, ts.Client())
	it, _ := c.Add(ctx, api.AddRequest{Title: "Plan the migration"})
	m.conflicts = []mesh.Conflict{{ID: ulid.MustParse(it.ID), Title: it.Title, Body: "theirs", Other: "mine", From: "laptop"}}
	snap, err := c.Snapshot(ctx, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Mesh {
		t.Error("mesh is on but the snapshot says off")
	}
	cs, _ := c.Conflicts(ctx)
	sameJSON(t, "conflicts", snap.Conflicts, cs)
	ws, _ := c.Drift(ctx)
	sameJSON(t, "drift", snap.Drift, ws)
}
