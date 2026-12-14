// Package pkitest makes throwaway certificates for tests (ADR-0025 Section 12: generated in memory,
// written only under t.TempDir(), never committed). Keys are written 0600 so pki.ReadKeyFile accepts them.
package pkitest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

// CA is a throwaway CA in memory.
type CA struct {
	CertPEM, KeyPEM []byte
	cert            *x509.Certificate
	key             *ecdsa.PrivateKey
}

// Files are paths of PEM files written by Write.
type Files struct{ Cert, Key string }

// NewCA is a MiniCloud CA made by pki.NewCA at now.
func NewCA(t testing.TB, now time.Time) *CA {
	t.Helper()
	c, k, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	return parse(t, c, k)
}

// NewOtherCA is a CA with another name, standing for the owner's own CA (OD-38 C).
func NewOtherCA(t testing.TB, now time.Time) *CA {
	t.Helper()
	key := genKey(t)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Owner Test CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return parse(t, pemCert(der), pemKey(t, key))
}

// Server issues a server certificate for hosts at now with pki.IssueServer (MiniCloud CA), or by
// hand with the same shape for a CA made by NewOtherCA.
func (ca *CA) Server(t testing.TB, now time.Time, hosts ...string) (certPEM, keyPEM []byte) {
	t.Helper()
	if ca.cert.Subject.CommonName == "MiniCloud CA" {
		c, k, err := pki.IssueServer(ca.CertPEM, ca.KeyPEM, hosts, now)
		if err != nil {
			t.Fatal(err)
		}
		return c, k
	}
	return ca.leaf(t, now, now.Add(time.Hour), x509.ExtKeyUsageServerAuth, hosts)
}

// ServerValid issues a server certificate for hosts valid notBefore..notAfter (for expired and
// not-yet-valid cases, which pki.IssueServer cannot make).
func (ca *CA) ServerValid(t testing.TB, notBefore, notAfter time.Time, hosts ...string) (certPEM, keyPEM []byte) {
	t.Helper()
	return ca.leaf(t, notBefore, notAfter, x509.ExtKeyUsageServerAuth, hosts)
}

// Client issues a client-auth certificate valid notBefore..notAfter (node certificates are V3-2c;
// this only exercises the listener's ClientAuth setting).
func (ca *CA) Client(t testing.TB, notBefore, notAfter time.Time) tls.Certificate {
	t.Helper()
	c, k := ca.leaf(t, notBefore, notAfter, x509.ExtKeyUsageClientAuth, nil)
	pair, err := tls.X509KeyPair(c, k)
	if err != nil {
		t.Fatal(err)
	}
	return pair
}

func (ca *CA) leaf(t testing.TB, notBefore, notAfter time.Time, usage x509.ExtKeyUsage, hosts []string) (certPEM, keyPEM []byte) {
	t.Helper()
	key := genKey(t)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "test leaf"},
		NotBefore: notBefore, NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return pemCert(der), pemKey(t, key)
}

// Write writes certPEM (0644) and keyPEM (0600) into dir under name.crt and name.key.
func Write(t testing.TB, dir, name string, certPEM, keyPEM []byte) Files {
	t.Helper()
	f := Files{Cert: filepath.Join(dir, name+".crt"), Key: filepath.Join(dir, name+".key")}
	if err := os.WriteFile(f.Cert, certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.Key, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func parse(t testing.TB, certPEM, keyPEM []byte) *CA {
	t.Helper()
	b, _ := pem.Decode(certPEM)
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := pem.Decode(keyPEM)
	k, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return &CA{CertPEM: certPEM, KeyPEM: keyPEM, cert: c, key: k.(*ecdsa.PrivateKey)}
}

func genKey(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func pemCert(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func pemKey(t testing.TB, k *ecdsa.PrivateKey) []byte {
	t.Helper()
	b, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b})
}
