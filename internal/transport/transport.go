// Package transport carries mesh traffic between your own machines. Plain
// is TCP for networks that already encrypt, such as WireGuard or
// Tailscale. MTLS is standard mutual TLS with a small private CA, for when
// there's no tailnet. Herd adds no encryption of its own.
package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"slices"

	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/contract"
)

// Names of the built-in transports, as written in config.
const (
	NamePlain = "plain"
	NameMTLS  = "mtls"
)

// Plain is TCP with no encryption of its own. Use it only over WireGuard,
// Tailscale or another network that encrypts.
type Plain struct {
	addr  string
	peers []contract.Peer
}

// NewPlain returns a Plain transport that listens on addr.
func NewPlain(addr string, peers []contract.Peer) *Plain {
	return &Plain{addr: addr, peers: slices.Clone(peers)}
}

// Describe implements contract.Transport.
func (p *Plain) Describe() contract.Info {
	return contract.Info{
		Name: NamePlain, Kind: contract.KindTransport, Versions: []int{1},
		Description: "TCP for networks that already encrypt, such as WireGuard or Tailscale",
	}
}

// Listen implements contract.Transport.
func (p *Plain) Listen(ctx context.Context) (net.Listener, error) {
	var lc net.ListenConfig
	return lc.Listen(ctx, "tcp", p.addr)
}

// Dial implements contract.Transport.
func (p *Plain) Dial(ctx context.Context, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// Peers implements contract.Transport.
func (p *Plain) Peers() []contract.Peer { return slices.Clone(p.peers) }

// MTLS is mutual TLS between machines holding certs from the same mesh CA.
// Each side proves who it is; a machine from another mesh is refused.
type MTLS struct {
	plain  *Plain
	clk    clock.Clock
	pool   *x509.CertPool
	server *tls.Config
	client *tls.Config
}

// NewMTLS returns an MTLS transport for a machine's identity.
func NewMTLS(clk clock.Clock, id Identity, addr string, peers []contract.Peer) (*MTLS, error) {
	if id.leaf == nil || id.ca == nil {
		return nil, ErrNoIdentity
	}
	pool := x509.NewCertPool()
	pool.AddCert(id.ca)
	server := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{id.cert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
		Time:         clk.Now,
	}
	client := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{id.cert},
		// Peers are reached by address, so the name check is done below
		// against the mesh's own CA and the peer list, not DNS.
		InsecureSkipVerify: true, //nolint:gosec // verified in VerifyConnection
	}
	m := &MTLS{plain: NewPlain(addr, peers), clk: clk, pool: pool, server: server, client: client}
	client.VerifyConnection = func(cs tls.ConnectionState) error {
		return verify(cs, pool, clk, x509.ExtKeyUsageServerAuth, "")
	}
	return m, nil
}

// Describe implements contract.Transport.
func (m *MTLS) Describe() contract.Info {
	return contract.Info{
		Name: NameMTLS, Kind: contract.KindTransport, Versions: []int{1},
		Description: "mutual TLS with the mesh's own CA",
	}
}

// Listen implements contract.Transport.
func (m *MTLS) Listen(ctx context.Context) (net.Listener, error) {
	ln, err := m.plain.Listen(ctx)
	if err != nil {
		return nil, err
	}
	return tls.NewListener(ln, m.server), nil
}

// Dial implements contract.Transport. When addr belongs to a listed peer,
// the far end must hold that peer's cert.
func (m *MTLS) Dial(ctx context.Context, addr string) (net.Conn, error) {
	conf := m.client
	for _, p := range m.plain.peers {
		if p.Addr == addr && p.Name != "" {
			conf = m.client.Clone()
			want := p.Name
			conf.VerifyConnection = func(cs tls.ConnectionState) error {
				return verify(cs, m.pool, m.clk, x509.ExtKeyUsageServerAuth, want)
			}
			break
		}
	}
	d := tls.Dialer{Config: conf}
	return d.DialContext(ctx, "tcp", addr)
}

// Peers implements contract.Transport.
func (m *MTLS) Peers() []contract.Peer { return m.plain.Peers() }

// PeerName returns the machine name on the other end of an MTLS
// connection, or "" for any other connection.
func PeerName(c net.Conn) string {
	tc, ok := c.(*tls.Conn)
	if !ok {
		return ""
	}
	if err := tc.Handshake(); err != nil {
		return ""
	}
	return StateName(tc.ConnectionState())
}

// StateName returns the machine name in a TLS connection's peer cert, as
// an HTTP handler sees it in Request.TLS.
func StateName(cs tls.ConnectionState) string {
	if len(cs.PeerCertificates) == 0 {
		return ""
	}
	return cs.PeerCertificates[0].Subject.CommonName
}

func verify(cs tls.ConnectionState, pool *x509.CertPool, clk clock.Clock, usage x509.ExtKeyUsage, want string) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("mesh: the other machine sent no cert")
	}
	leaf := cs.PeerCertificates[0]
	inter := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	_, err := leaf.Verify(x509.VerifyOptions{
		Roots: pool, Intermediates: inter, CurrentTime: clk.Now(),
		KeyUsages: []x509.ExtKeyUsage{usage},
	})
	if err != nil {
		return fmt.Errorf("mesh: %w", err)
	}
	if want != "" && leaf.Subject.CommonName != want {
		return fmt.Errorf("mesh: expected %s, got %s", want, leaf.Subject.CommonName)
	}
	return nil
}

// New builds the transport the mesh config names. dir is the mesh folder
// holding this machine's cert, used by mTLS.
func New(clk clock.Clock, cfg config.Mesh, dir string) (contract.Transport, error) {
	switch cfg.Transport {
	case "", NameMTLS:
		id, err := LoadIdentity(dir)
		if err != nil {
			return nil, err
		}
		return NewMTLS(clk, id, cfg.Listen, cfg.Peers)
	case NamePlain:
		return NewPlain(cfg.Listen, cfg.Peers), nil
	}
	return nil, fmt.Errorf("mesh transport %q: use mtls, or plain over WireGuard or Tailscale", cfg.Transport)
}
