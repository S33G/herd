package daemon

import (
	"context"
	"os"
	"strings"
	"time"

	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/mesh"
	"herd/internal/state"
	"herd/internal/store/fsstore"
	"herd/internal/transport"
)

// newMesh builds the sync engine when the mesh is on. It syncs the home
// items folder only: repo .herd folders travel by Git.
func newMesh(clk clock.Clock, home string, cfg config.Mesh, items *fsstore.Dir, sdb *state.DB,
	report func(context.Context) ([]byte, error), logf func(string, ...any),
) (*mesh.Engine, string, string, error) {
	tr, err := transport.New(clk, cfg, config.MeshDir(home))
	if err != nil {
		return nil, "", "", err
	}
	name := cfg.Name
	if name == "" {
		if id, err := transport.LoadIdentity(config.MeshDir(home)); err == nil {
			name = id.Name()
		}
	}
	if name == "" {
		h, _ := os.Hostname()
		name = strings.ToLower(strings.SplitN(h, ".", 2)[0])
	}
	eng := mesh.New(mesh.Config{
		Name: name, Dir: items, Ledger: sdb, Clock: clk, Transport: tr,
		Every: time.Duration(cfg.Interval), Report: report, Logf: logf,
	})
	return eng, name, tr.Describe().Name, nil
}
