package core

import (
	"context"

	"github.com/oklog/ulid/v2"

	"herd/internal/mesh"
)

// Mesh is what core needs from the sync engine.
type Mesh interface {
	Conflicts(ctx context.Context) ([]mesh.Conflict, error)
	Resolve(ctx context.Context, id ulid.ULID, body string) error
	Peers(ctx context.Context) ([]mesh.PeerStatus, error)
}

// MeshStatus is how syncing with your other machines is going.
type MeshStatus struct {
	Name      string            `json:"name"`
	Transport string            `json:"transport"`
	Peers     []mesh.PeerStatus `json:"peers"`
	Conflicts int               `json:"conflicts"`
}

// MeshOn reports whether this daemon runs the mesh.
func (c *Core) MeshOn() bool { return c.mesh != nil }

func (c *Core) needMesh() error {
	if c.mesh == nil {
		return &ModuleOffError{Module: "the mesh", Key: "mesh.enabled"}
	}
	return nil
}

// MeshStatus reports this machine's name, its peers and how many items
// wait for you to settle a conflict.
func (c *Core) MeshStatus(ctx context.Context) (MeshStatus, error) {
	if err := c.needMesh(); err != nil {
		return MeshStatus{}, err
	}
	peers, err := c.mesh.Peers(ctx)
	if err != nil {
		return MeshStatus{}, err
	}
	cs, err := c.mesh.Conflicts(ctx)
	if err != nil {
		return MeshStatus{}, err
	}
	if peers == nil {
		peers = []mesh.PeerStatus{}
	}
	return MeshStatus{Name: c.meshName, Transport: c.meshTransport, Peers: peers, Conflicts: len(cs)}, nil
}

// Conflicts lists items edited on two machines while they were apart.
func (c *Core) Conflicts(ctx context.Context) ([]mesh.Conflict, error) {
	if err := c.needMesh(); err != nil {
		return nil, err
	}
	cs, err := c.mesh.Conflicts(ctx)
	if cs == nil {
		cs = []mesh.Conflict{}
	}
	return cs, err
}

// ResolveConflict settles an item's conflict with the body you picked or
// merged.
func (c *Core) ResolveConflict(ctx context.Context, ref, body string) error {
	if err := c.needMesh(); err != nil {
		return err
	}
	it, err := c.Get(ctx, ref)
	if err != nil {
		return err
	}
	return c.mesh.Resolve(ctx, it.ID, body)
}
