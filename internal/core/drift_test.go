package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/core"
	"herd/internal/drift"
)

func TestDriftIsOffUntilSwitchedOn(t *testing.T) {
	var off *core.ModuleOffError
	r := newRig(t)
	if _, err := r.core.Drift(t.Context()); !errors.As(err, &off) || off.Key != "mesh.enabled" {
		t.Fatalf("with the mesh off = %v", err)
	}
	r = newRigWith(t, func(o *core.Options) { o.Mesh = &fakeMesh{resolved: map[ulid.ULID]string{}} })
	if _, err := r.core.Drift(t.Context()); !errors.As(err, &off) || off.Key != "divergence" {
		t.Fatalf("with both modules off = %v", err)
	}
}

func TestDriftComparesThisMachineWithItsPeers(t *testing.T) {
	main := func(head string, recent ...string) drift.Branch {
		return drift.Branch{Name: "main", Head: head, Recent: recent, Unpushed: len(recent) - 1}
	}
	r := newRigWith(t, func(o *core.Options) {
		o.Mesh, o.MeshName = &fakeMesh{resolved: map[ulid.ULID]string{}}, "laptop"
		o.Divergence = true
		o.RepoReport = func(context.Context) (drift.Report, error) {
			return drift.Report{Machine: "laptop", Repos: []drift.Repo{
				{Remote: "git@github.com:acme/herd-core.git", Path: "/code/herd-core", Branches: []drift.Branch{main("c3", "c3", "c2", "c1")}},
			}}, nil
		}
	})
	theirs, _ := json.Marshal(drift.Report{Machine: "devbox", Repos: []drift.Repo{
		{Remote: "https://github.com/acme/herd-core", Path: "/srv/herd-core", Branches: []drift.Branch{main("c1", "c1")}},
	}})
	if err := r.state.SetMeshReport(t.Context(), "devbox", string(theirs), time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	ws, err := r.core.Drift(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 1 || ws[0].Leader != "laptop" || ws[0].Summary != "laptop ahead by 2 commits (2 unpushed) on main, devbox behind" {
		t.Fatalf("warnings = %+v", ws)
	}
	if ws[0].Copies[0].Machine != "devbox" || ws[0].Copies[0].At.IsZero() {
		t.Fatalf("copies = %+v", ws[0].Copies)
	}
}
