package pki

import (
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"
)

// TestIssuer_ExpiredClientCert: only a client certificate this CA signed, after its end, is a former
// node; also when the CA certificate itself ended first.
func TestIssuer_ExpiredClientCert(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newIssuer := func() (*Issuer, []byte, []byte) {
		c, k, err := NewCA(t0)
		if err != nil {
			t.Fatal(err)
		}
		i, err := NewIssuer(c, k, t0)
		if err != nil {
			t.Fatal(err)
		}
		return i, c, k
	}
	parse := func(p []byte) *x509.Certificate {
		b, _ := pem.Decode(p)
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	node := func(i *Issuer, at time.Time) *x509.Certificate {
		const id = "11111111-1111-4111-8111-111111111111"
		_, csr, err := NewNodeKey(id)
		if err != nil {
			t.Fatal(err)
		}
		nc, err := i.IssueNode(csr, id, at)
		if err != nil {
			t.Fatal(err)
		}
		return parse(nc.PEM)
	}
	ours, caCert, caKey := newIssuer()
	other, _, _ := newIssuer()
	server, _, err := IssueServer(caCert, caKey, []string{"127.0.0.1"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	early, late := node(ours, t0), node(ours, t0.Add(CALifetime-time.Hour))

	for _, tc := range []struct {
		name string
		cert *x509.Certificate
		now  time.Time
		want bool
	}{
		{"last valid second", early, early.NotAfter, false},
		{"just expired", early, early.NotAfter.Add(time.Second), true},
		{"not valid yet", early, early.NotBefore.Add(-time.Second), false},
		{"expired after the CA", late, late.NotAfter.Add(time.Second), true},
		{"expired, another CA of the same name", node(other, t0), early.NotAfter.Add(time.Hour), false},
		{"expired server certificate", parse(server), t0.Add(2 * ServerLifetime), false},
	} {
		if got := ours.ExpiredClientCert(tc.cert, tc.now); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
