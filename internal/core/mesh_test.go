package core_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oklog/ulid/v2"

	"herd/internal/core"
	"herd/internal/mesh"
)

type fakeMesh struct {
	conflicts []mesh.Conflict
	resolved  map[ulid.ULID]string
}

func (f *fakeMesh) Conflicts(context.Context) ([]mesh.Conflict, error) { return f.conflicts, nil }

func (f *fakeMesh) Resolve(_ context.Context, id ulid.ULID, body string) error {
	for _, c := range f.conflicts {
		if c.ID == id {
			f.resolved[id] = body
			return nil
		}
	}
	return mesh.ErrNoConflict
}

func (f *fakeMesh) Peers(context.Context) ([]mesh.PeerStatus, error) {
	return []mesh.PeerStatus{{Name: "devbox", Addr: "10.0.0.2:7071"}}, nil
}

func TestMeshIsOffUntilSwitchedOn(t *testing.T) {
	r := newRig(t)
	var off *core.ModuleOffError
	_, err := r.core.MeshStatus(t.Context())
	if !errors.As(err, &off) || off.Key != "mesh.enabled" || err.Error() != "the mesh is off: set mesh.enabled: true in config.yaml" {
		t.Fatalf("MeshStatus with the mesh off = %v", err)
	}
	if _, err := r.core.Conflicts(t.Context()); !errors.As(err, &off) {
		t.Fatalf("Conflicts with the mesh off = %v", err)
	}
}

func TestMeshStatusAndConflicts(t *testing.T) {
	m := &fakeMesh{resolved: map[ulid.ULID]string{}}
	r := newRigWith(t, func(o *core.Options) { o.Mesh, o.MeshName, o.MeshTransport = m, "laptop", "mtls" })
	it, _ := r.core.Add(t.Context(), core.AddRequest{Title: "Plan the migration"})
	m.conflicts = []mesh.Conflict{{ID: it.ID, Title: it.Title, Body: "theirs", Other: "mine", From: "laptop"}}

	st, err := r.core.MeshStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.Name != "laptop" || st.Transport != "mtls" || len(st.Peers) != 1 || st.Conflicts != 1 {
		t.Fatalf("status = %+v", st)
	}
	cs, _ := r.core.Conflicts(t.Context())
	if len(cs) != 1 {
		t.Fatalf("conflicts = %+v", cs)
	}
	if err := r.core.ResolveConflict(t.Context(), it.ShortID(), "merged"); err != nil {
		t.Fatal(err)
	}
	if m.resolved[it.ID] != "merged" {
		t.Fatalf("resolved = %+v", m.resolved)
	}
	other, _ := r.core.Add(t.Context(), core.AddRequest{Title: "No conflict here"})
	if err := r.core.ResolveConflict(t.Context(), other.ShortID(), "x"); !errors.Is(err, mesh.ErrNoConflict) {
		t.Fatalf("resolving a calm item = %v", err)
	}
}
