package daemon_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/daemon"
	"herd/internal/transport"
)

type meshNode struct {
	name string
	home string
	clk  *clock.Fake
	api  *api.Client
}

func startMeshNode(t *testing.T, name, listen string, peers map[string]string, ca *transport.CA, extra ...string) *meshNode {
	t.Helper()
	home := shortHome(t)
	id, err := ca.Issue(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := id.Save(config.MeshDir(home)); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("mesh:\n  enabled: true\n  name: %s\n  listen: %s\n  interval: 1m\n  peers:\n", name, listen)
	for n, addr := range peers {
		cfg += fmt.Sprintf("    - {name: %s, addr: %q}\n", n, addr)
	}
	for _, e := range extra {
		cfg += e
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := daemon.Run(ctx, daemon.Options{Home: home, Clock: clk, Version: "t"}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	return &meshNode{name: name, home: home, clk: clk, api: c}
}

// until advances every node's clock by a sync interval until ok, or fails.
func until(t *testing.T, ok func() bool, nodes ...*meshNode) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !ok() {
		select {
		case <-deadline:
			t.Fatal("the mesh never settled")
		case <-time.After(20 * time.Millisecond):
		}
		for _, n := range nodes {
			n.clk.Advance(time.Minute)
		}
	}
}

func TestTwoDaemonsSyncOverMutualTLS(t *testing.T) {
	ca, err := transport.NewCA(clock.NewFake(time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)), "test")
	if err != nil {
		t.Fatal(err)
	}
	aAddr, bAddr := freeAddr(t), freeAddr(t)
	a := startMeshNode(t, "laptop", aAddr, map[string]string{"devbox": bAddr}, ca)
	b := startMeshNode(t, "devbox", bAddr, map[string]string{"laptop": aAddr}, ca)

	it, err := a.api.Add(t.Context(), api.AddRequest{Title: "Renew the TLS certs"})
	if err != nil {
		t.Fatal(err)
	}
	until(t, func() bool {
		got, err := b.api.Get(t.Context(), it.ID)
		return err == nil && got.Title == it.Title
	}, a, b)
	if found, err := b.api.Search(t.Context(), api.SearchOptions{Text: "TLS certs"}); err != nil || len(found) != 1 {
		t.Fatalf("search on devbox = %v, %v; want the synced item", found, err)
	}

	st, err := b.api.Mesh(t.Context())
	if err != nil || st.Name != "devbox" || st.Transport != "mtls" || len(st.Peers) != 1 {
		t.Fatalf("status = %+v, %v", st, err)
	}
	until(t, func() bool {
		st, _ := b.api.Mesh(t.Context())
		return len(st.Peers) == 1 && !st.Peers[0].OKAt.IsZero()
	}, a, b)
}

func TestMeshIsOffByDefault(t *testing.T) {
	home := shortHome(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = daemon.Run(ctx, daemon.Options{Home: home, Clock: clock.NewFake(time.Time{}), Version: "t"})
	}()
	t.Cleanup(func() { cancel(); <-done })
	c := api.Dial(daemon.SocketPath(home))
	waitUp(t, c)
	if _, err := c.Mesh(t.Context()); err == nil {
		t.Fatal("mesh status answered with the mesh off")
	}
}
