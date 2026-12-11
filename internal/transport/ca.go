package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"herd/internal/clock"
)

// How long certs last. A machine's cert is reissued with herd mesh invite
// before it runs out; the CA lasts much longer.
const (
	CertLife = 365 * 24 * time.Hour
	CALife   = 10 * 365 * 24 * time.Hour
)

// Files in a mesh folder (~/.herd/mesh).
const (
	CACertFile = "ca.pem"
	CAKeyFile  = "ca.key"
	CertFile   = "node.pem"
	KeyFile    = "node.key"
)

// ErrNoIdentity means this machine has no mesh cert yet.
var ErrNoIdentity = errors.New("no mesh cert on this machine: run herd mesh init on your first machine, then herd mesh invite and herd mesh join")

var machineName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidName reports whether name can be a machine's name in the mesh: lower
// case letters, digits and dashes, as in a host name.
func ValidName(name string) bool { return machineName.MatchString(name) }

// CA is a mesh's private certificate authority. It lives on the machine
// where the mesh was started and signs every machine's cert.
type CA struct {
	clk  clock.Clock
	cert *x509.Certificate
	key  ed25519.PrivateKey
}

// NewCA makes a new CA.
func NewCA(clk clock.Clock, name string) (*CA, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	now := clk.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: "herd mesh CA: " + name},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(CALife),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &CA{clk: clk, cert: cert, key: key}, nil
}

// Issue makes a cert for a machine.
func (ca *CA) Issue(name string) (Identity, error) {
	if !ValidName(name) {
		return Identity{}, fmt.Errorf("machine name %q: use lower case letters, digits and dashes", name)
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Identity{}, err
	}
	now := ca.clk.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: name},
		DNSNames:     []string{name},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(CertLife),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, pub, ca.key)
	if err != nil {
		return Identity{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return Identity{}, err
	}
	return Identity{
		cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf},
		leaf: leaf, ca: ca.cert,
	}, nil
}

// Save writes the CA's cert and key into dir. The key file is readable by
// you alone.
func (ca *CA) Save(dir string) error {
	key, err := x509.MarshalPKCS8PrivateKey(ca.key)
	if err != nil {
		return err
	}
	if err := writePEM(dir, CACertFile, "CERTIFICATE", ca.cert.Raw, 0o644); err != nil {
		return err
	}
	return writePEM(dir, CAKeyFile, "PRIVATE KEY", key, 0o600)
}

// LoadCA reads a CA saved with Save.
func LoadCA(clk clock.Clock, dir string) (*CA, error) {
	cert, err := readCert(filepath.Join(dir, CACertFile))
	if err != nil {
		return nil, err
	}
	der, err := readPEM(filepath.Join(dir, CAKeyFile), "PRIVATE KEY")
	if err != nil {
		return nil, err
	}
	k, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, err
	}
	key, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("mesh CA key is not an ed25519 key")
	}
	return &CA{clk: clk, cert: cert, key: key}, nil
}

// Identity is one machine's cert and key, with the CA cert that signed it.
type Identity struct {
	cert tls.Certificate
	leaf *x509.Certificate
	ca   *x509.Certificate
}

// Name is the machine's name in the mesh.
func (id Identity) Name() string {
	if id.leaf == nil {
		return ""
	}
	return id.leaf.Subject.CommonName
}

// Expires is when the machine's cert runs out.
func (id Identity) Expires() time.Time {
	if id.leaf == nil {
		return time.Time{}
	}
	return id.leaf.NotAfter
}

// Save writes the machine's cert, its key and the CA cert into dir.
func (id Identity) Save(dir string) error {
	key, err := x509.MarshalPKCS8PrivateKey(id.cert.PrivateKey)
	if err != nil {
		return err
	}
	if err := writePEM(dir, CACertFile, "CERTIFICATE", id.ca.Raw, 0o644); err != nil {
		return err
	}
	if err := writePEM(dir, CertFile, "CERTIFICATE", id.leaf.Raw, 0o644); err != nil {
		return err
	}
	return writePEM(dir, KeyFile, "PRIVATE KEY", key, 0o600)
}

// LoadIdentity reads an identity saved with Save. With no cert in dir it
// returns ErrNoIdentity.
func LoadIdentity(dir string) (Identity, error) {
	leaf, err := readCert(filepath.Join(dir, CertFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Identity{}, ErrNoIdentity
	}
	if err != nil {
		return Identity{}, err
	}
	ca, err := readCert(filepath.Join(dir, CACertFile))
	if err != nil {
		return Identity{}, err
	}
	der, err := readPEM(filepath.Join(dir, KeyFile), "PRIVATE KEY")
	if err != nil {
		return Identity{}, err
	}
	key, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return Identity{}, err
	}
	return Identity{
		cert: tls.Certificate{Certificate: [][]byte{leaf.Raw}, PrivateKey: key, Leaf: leaf},
		leaf: leaf, ca: ca,
	}, nil
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		panic(err) // crypto/rand never fails on supported systems
	}
	return n
}

func writePEM(dir, name, kind string, der []byte, mode os.FileMode) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data := pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
	tmp := filepath.Join(dir, "."+name+".tmp")
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

func readPEM(path, kind string) ([]byte, error) {
	data, err := os.ReadFile(path) //nolint:gosec // a file in this machine's mesh folder
	if err != nil {
		return nil, err
	}
	b, _ := pem.Decode(data)
	if b == nil || !strings.EqualFold(b.Type, kind) {
		return nil, fmt.Errorf("%s: not a PEM %s", path, strings.ToLower(kind))
	}
	return b.Bytes, nil
}

func readCert(path string) (*x509.Certificate, error) {
	der, err := readPEM(path, "CERTIFICATE")
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}
