package pki_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"net"
	"net/url"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
)

const nodeA = "11111111-1111-4111-8111-111111111111"

func csrPEM(t *testing.T, key crypto.Signer, tmpl *x509.CertificateRequest) []byte {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, tmpl, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

// TestIssueNode_CSRChecks pins ADR-0025 Section 6.2: a CSR whose signature does not verify, an RSA
// key, a P-384 key, a second PEM block or a non-CSR block is refused with ErrCSR; a CSR asking for
// another node's CommonName, DNS, IP, e-mail and URI SANs gets a certificate that carries only the
// coordinator's subject (CommonName = the node ID it was told) and the single URI SAN, client auth
// only, chaining to the CA. Positive control: NewNodeKey's CSR is signed.
func TestIssueNode_CSRChecks(t *testing.T) {
	now := time.Now()
	ca := pkitest.NewCA(t, now)
	iss, err := pki.NewIssuer(ca.CertPEM, ca.KeyPEM, now)
	if err != nil {
		t.Fatal(err)
	}

	_, good, err := pki.NewNodeKey(nodeA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := iss.IssueNode(good, nodeA, now); err != nil {
		t.Fatalf("control: %v", err)
	}

	b, _ := pem.Decode(good)
	tampered := append([]byte(nil), b.Bytes...)
	tampered[len(tampered)-1] ^= 0xff
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	cases := map[string][]byte{
		"bad signature": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: tampered}),
		"RSA key":       csrPEM(t, rsaKey, &x509.CertificateRequest{Subject: pkix.Name{CommonName: nodeA}}),
		"P-384 key":     csrPEM(t, p384, &x509.CertificateRequest{Subject: pkix.Name{CommonName: nodeA}}),
		"two blocks":    append(append([]byte(nil), good...), good...),
		"not a CSR":     ca.CertPEM,
		"garbage":       []byte("not pem"),
	}
	for name, in := range cases {
		if _, err := iss.IssueNode(in, nodeA, now); !errors.Is(err, pki.ErrCSR) {
			t.Errorf("%s: err %v, want ErrCSR", name, err)
		}
	}

	// A CSR that asks for another identity.
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	other := "22222222-2222-4222-8222-222222222222"
	evil := csrPEM(t, key, &x509.CertificateRequest{
		Subject:        pkix.Name{CommonName: other, Organization: []string{"evil"}},
		DNSNames:       []string{"coordinator.example"},
		IPAddresses:    []net.IP{net.ParseIP("10.0.0.1")},
		EmailAddresses: []string{"a@b.c"},
		URIs:           []*url.URL{pki.NodeURI(other)},
	})
	nc, err := iss.IssueNode(evil, nodeA, now)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(nc.PEM)
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	id, ok := pki.NodeIDFromCert(c)
	if !ok || id != nodeA || c.Subject.CommonName != nodeA || len(c.Subject.Organization) != 0 ||
		len(c.DNSNames)+len(c.IPAddresses)+len(c.EmailAddresses) != 0 || len(c.URIs) != 1 {
		t.Fatalf("issued certificate took identity from the CSR: cn %q org %v dns %v ip %v email %v uris %v",
			c.Subject.CommonName, c.Subject.Organization, c.DNSNames, c.IPAddresses, c.EmailAddresses, c.URIs)
	}
	if len(c.ExtKeyUsage) != 1 || c.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || c.IsCA {
		t.Fatalf("usage %v isCA %v", c.ExtKeyUsage, c.IsCA)
	}
	if !c.PublicKey.(*ecdsa.PublicKey).Equal(&key.PublicKey) || pki.CertSerial(c) != nc.Serial || string(pki.CertFingerprint(c)) != string(nc.Fingerprint) {
		t.Fatal("key, serial or fingerprint differ from the CSR key and the returned values")
	}
	pool := x509.NewCertPool()
	blk, _ = pem.Decode(ca.CertPEM)
	cac, _ := x509.ParseCertificate(blk.Bytes)
	pool.AddCert(cac)
	if _, err := c.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatalf("does not chain to the CA: %v", err)
	}
	if got := c.NotAfter.Sub(c.NotBefore); got != pki.NodeLifetime+pki.NotBeforeSkew {
		t.Fatalf("lifetime %v", got)
	}
}

// TestNodeIDFromCert: only exactly one minicloud:node: URI SAN names a node.
func TestNodeIDFromCert(t *testing.T) {
	u := func(s string) *url.URL { v, _ := url.Parse(s); return v }
	for _, tc := range []struct {
		uris []*url.URL
		ok   bool
	}{
		{[]*url.URL{pki.NodeURI(nodeA)}, true},
		{nil, false},
		{[]*url.URL{u("https://x/node:" + nodeA)}, false},
		{[]*url.URL{u("minicloud:node:")}, false},
		{[]*url.URL{u("minicloud:client:" + nodeA)}, false},
		{[]*url.URL{pki.NodeURI(nodeA), pki.NodeURI(nodeA)}, false},
	} {
		id, ok := pki.NodeIDFromCert(&x509.Certificate{URIs: tc.uris})
		if ok != tc.ok || (ok && id != nodeA) {
			t.Errorf("%v: %q %v", tc.uris, id, ok)
		}
	}
}
