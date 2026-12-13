package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/core"
	"herd/internal/drift"
	"herd/internal/mesh"
)

type stubMesh struct {
	conflicts []mesh.Conflict
	resolved  string
}

func (s *stubMesh) Conflicts(context.Context) ([]mesh.Conflict, error) { return s.conflicts, nil }

func (s *stubMesh) Resolve(_ context.Context, _ ulid.ULID, body string) error {
	if len(s.conflicts) == 0 {
		return mesh.ErrNoConflict
	}
	s.resolved, s.conflicts = body, nil
	return nil
}

func (s *stubMesh) Peers(context.Context) ([]mesh.PeerStatus, error) {
	return []mesh.PeerStatus{{Name: "devbox", Addr: "10.0.0.2:7071"}}, nil
}

func TestMeshOverTheAPI(t *testing.T) {
	var se *api.StatusError
	if _, err := newClient(t).Mesh(t.Context()); !errors.As(err, &se) || se.Code != http.StatusForbidden {
		t.Fatalf("mesh while off = %v", err)
	}

	m := &stubMesh{}
	co := newCoreWith(t, func(o *core.Options) { o.Mesh, o.MeshName, o.MeshTransport = m, "laptop", "mtls" })
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())

	it, err := c.Add(t.Context(), api.AddRequest{Title: "Plan the migration"})
	if err != nil {
		t.Fatal(err)
	}
	m.conflicts = []mesh.Conflict{{ID: ulid.MustParse(it.ID), Title: it.Title, Body: "theirs", Other: "mine", From: "laptop"}}

	st, err := c.Mesh(t.Context())
	if err != nil || st.Name != "laptop" || st.Conflicts != 1 || len(st.Peers) != 1 {
		t.Fatalf("status = %+v, %v", st, err)
	}
	cs, err := c.Conflicts(t.Context())
	if err != nil || len(cs) != 1 || cs[0].Other != "mine" {
		t.Fatalf("conflicts = %+v, %v", cs, err)
	}
	if err := c.Resolve(t.Context(), it.ShortID, "merged"); err != nil {
		t.Fatal(err)
	}
	if m.resolved != "merged" {
		t.Fatalf("resolved %q", m.resolved)
	}
	if err := c.Resolve(t.Context(), it.ShortID, "again"); !errors.As(err, &se) || se.Code != http.StatusNotFound {
		t.Fatalf("resolving with nothing to resolve = %v", err)
	}
}

func TestDriftOverTheAPI(t *testing.T) {
	var se *api.StatusError
	if _, err := newClient(t).Drift(t.Context()); !errors.As(err, &se) || se.Code != http.StatusForbidden {
		t.Fatalf("drift while off = %v", err)
	}
	co := newCoreWith(t, func(o *core.Options) {
		o.Mesh, o.MeshName, o.Duplicates = &stubMesh{}, "laptop", true
		o.RepoReport = func(context.Context) (drift.Report, error) {
			return drift.Report{Repos: []drift.Repo{{Path: "/notes"}}}, nil
		}
	})
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	ws, err := api.NewClient(srv.URL, srv.Client()).Drift(t.Context())
	if err != nil || len(ws) != 0 {
		t.Fatalf("drift = %+v, %v", ws, err)
	}
}
