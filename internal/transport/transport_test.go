package transport_test

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/contract"
	"herd/internal/contract/contracttest"
	"herd/internal/transport"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestPlainMeetsTheContract(t *testing.T) {
	contracttest.Transport(t, func(t *testing.T) (a, b contract.Transport, addr string) {
		addr = freeAddr(t)
		peers := []contract.Peer{{Name: "devbox", Addr: addr}}
		return transport.NewPlain("127.0.0.1:0", peers), transport.NewPlain(addr, nil), addr
	})
}

func TestPlainListsItsPeers(t *testing.T) {
	peers := []contract.Peer{{Name: "devbox", Addr: "10.0.0.2:7071"}}
	got := transport.NewPlain(":7071", peers).Peers()
	if len(got) != 1 || got[0] != peers[0] {
		t.Fatalf("Peers() = %v", got)
	}
}

func testCA(t *testing.T, clk clock.Clock, name string) *transport.CA {
	t.Helper()
	ca, err := transport.NewCA(clk, name)
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

func node(t *testing.T, ca *transport.CA, name string) transport.Identity {
	t.Helper()
	id, err := ca.Issue(name)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMTLSMeetsTheContract(t *testing.T) {
	clk := clock.Real{}
	ca := testCA(t, clk, "test mesh")
	contracttest.Transport(t, func(t *testing.T) (a, b contract.Transport, addr string) {
		addr = freeAddr(t)
		ta, err := transport.NewMTLS(clk, node(t, ca, "laptop"), "127.0.0.1:0", nil)
		if err != nil {
			t.Fatal(err)
		}
		tb, err := transport.NewMTLS(clk, node(t, ca, "devbox"), addr, nil)
		if err != nil {
			t.Fatal(err)
		}
		return ta, tb, addr
	})
}

// exchange dials b from a and returns the name b saw, or the error either
// side hit.
func exchange(t *testing.T, a, b contract.Transport, addr string) (string, error) {
	t.Helper()
	ln, err := b.Listen(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	seen := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			seen <- ""
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second)) //nolint:forbidigo // network deadlines are wall-clock
		buf := make([]byte, 1)
		if _, err := io.ReadFull(c, buf); err != nil {
			seen <- ""
			return
		}
		_, _ = c.Write(buf)
		seen <- transport.PeerName(c)
	}()
	c, err := a.Dial(t.Context(), addr)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second)) //nolint:forbidigo // network deadlines are wall-clock
	if _, err := c.Write([]byte{1}); err != nil {
		return "", err
	}
	if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
		return "", err
	}
	return <-seen, nil
}

func TestMTLSKnowsWhoDialled(t *testing.T) {
	clk := clock.Real{}
	ca := testCA(t, clk, "test mesh")
	addr := freeAddr(t)
	a, _ := transport.NewMTLS(clk, node(t, ca, "laptop"), "", nil)
	b, _ := transport.NewMTLS(clk, node(t, ca, "devbox"), addr, nil)
	got, err := exchange(t, a, b, addr)
	if err != nil {
		t.Fatal(err)
	}
	if got != "laptop" {
		t.Fatalf("PeerName = %q, want laptop", got)
	}
}

func TestMTLSRefusesAnotherMesh(t *testing.T) {
	clk := clock.Real{}
	ours := testCA(t, clk, "ours")
	theirs := testCA(t, clk, "theirs")
	addr := freeAddr(t)
	stranger, _ := transport.NewMTLS(clk, node(t, theirs, "laptop"), "", nil)
	b, _ := transport.NewMTLS(clk, node(t, ours, "devbox"), addr, nil)
	if _, err := exchange(t, stranger, b, addr); err == nil {
		t.Fatal("a machine from another mesh got through")
	}
}

func TestMTLSRefusesAnExpiredCert(t *testing.T) {
	start := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	old := clock.NewFake(start)
	ca := testCA(t, old, "test mesh")
	stale := node(t, ca, "laptop")
	old.Advance(2 * transport.CertLife)

	addr := freeAddr(t)
	a, _ := transport.NewMTLS(old, stale, "", nil)
	b, _ := transport.NewMTLS(old, node(t, ca, "devbox"), addr, nil)
	if _, err := exchange(t, a, b, addr); err == nil {
		t.Fatal("an expired cert got through")
	}
}

func TestIdentityRoundTripsThroughFiles(t *testing.T) {
	clk := clock.Real{}
	ca := testCA(t, clk, "test mesh")
	dir := t.TempDir()
	if err := ca.Save(dir); err != nil {
		t.Fatal(err)
	}
	if err := node(t, ca, "laptop").Save(dir); err != nil {
		t.Fatal(err)
	}

	again, err := transport.LoadCA(clk, dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := transport.LoadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if id.Name() != "laptop" {
		t.Fatalf("Name() = %q", id.Name())
	}
	addr := freeAddr(t)
	a, _ := transport.NewMTLS(clk, id, "", nil)
	b, _ := transport.NewMTLS(clk, node(t, again, "devbox"), addr, nil)
	if _, err := exchange(t, a, b, addr); err != nil {
		t.Fatalf("a reloaded identity could not talk to a cert from the reloaded CA: %v", err)
	}
}

func TestLoadIdentityWithoutFilesSaysHowToFixIt(t *testing.T) {
	_, err := transport.LoadIdentity(t.TempDir())
	if !errors.Is(err, transport.ErrNoIdentity) {
		t.Fatalf("err = %v, want ErrNoIdentity", err)
	}
}

func TestIssueRefusesBadNames(t *testing.T) {
	ca := testCA(t, clock.Real{}, "test mesh")
	for _, name := range []string{"", "Laptop", "a b", "../x"} {
		if _, err := ca.Issue(name); err == nil {
			t.Errorf("Issue(%q) worked", name)
		}
	}
}

func TestMTLSChecksAListedPeerIsWhoItSays(t *testing.T) {
	clk := clock.Real{}
	ca := testCA(t, clk, "test mesh")
	addr := freeAddr(t)
	peers := []contract.Peer{{Name: "devbox", Addr: addr}}
	a, _ := transport.NewMTLS(clk, node(t, ca, "laptop"), "", peers)
	impostor, _ := transport.NewMTLS(clk, node(t, ca, "homelab"), addr, nil)
	if _, err := exchange(t, a, impostor, addr); err == nil {
		t.Fatal("homelab answered for devbox")
	}
}

func TestNewPicksTheTransportFromConfig(t *testing.T) {
	clk := clock.Real{}
	dir := t.TempDir()
	if _, err := transport.New(clk, config.Mesh{Transport: "mtls", Listen: ":0"}, dir); !errors.Is(err, transport.ErrNoIdentity) {
		t.Fatalf("mtls with no cert: err = %v", err)
	}
	ca := testCA(t, clk, "test mesh")
	if err := node(t, ca, "laptop").Save(dir); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, want string }{{"", "mtls"}, {"mtls", "mtls"}, {"plain", "plain"}} {
		tr, err := transport.New(clk, config.Mesh{Transport: tc.name, Listen: ":0"}, dir)
		if err != nil {
			t.Fatalf("%q: %v", tc.name, err)
		}
		if got := tr.Describe().Name; got != tc.want {
			t.Errorf("%q: got %s", tc.name, got)
		}
	}
	if _, err := transport.New(clk, config.Mesh{Transport: "noise"}, dir); err == nil {
		t.Fatal("an unknown transport was accepted")
	}
}
