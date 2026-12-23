package pki

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// NodeLifetime is the node certificate lifetime (ADR-0025 Section 4.3) [Proposed; placeholder].
const NodeLifetime = 90 * 24 * time.Hour

// ErrCSR marks a certificate request the coordinator refuses (ADR-0025 Section 6.2): the API answers 400.
var ErrCSR = errors.New("invalid certificate request")

// Issuer signs node certificates with the MiniCloud CA (enrollment and renewal).
type Issuer struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

// NewIssuer checks the CA certificate (a CA valid at now) and that caKeyPEM is its ECDSA P-256 key.
func NewIssuer(caCertPEM, caKeyPEM []byte, now time.Time) (*Issuer, error) {
	ca, err := parseCACert(caCertPEM, now)
	if err != nil {
		return nil, err
	}
	key, err := parseECKey(caKeyPEM)
	if err != nil {
		return nil, err
	}
	if !key.PublicKey.Equal(ca.PublicKey) {
		return nil, errors.New("CA key does not match the CA certificate")
	}
	return &Issuer{cert: ca, key: key}, nil
}

// LoadIssuer reads the CA certificate and the CA key (checked with ReadKeyFile) and calls NewIssuer.
func LoadIssuer(caFile, caKeyFile string, now time.Time) (*Issuer, error) {
	certPEM, err := readFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("CA certificate: %w", err)
	}
	keyPEM, err := ReadKeyFile(caKeyFile)
	if err != nil {
		return nil, err
	}
	return NewIssuer(certPEM, keyPEM, now)
}

// NodeCert is a signed node certificate and what the coordinator stores about it.
type NodeCert struct {
	PEM                 []byte
	Serial              string // lower-case hex, as CertSerial
	Fingerprint         []byte // SHA-256 of the DER certificate
	NotBefore, NotAfter time.Time
}

// IssueNode checks csrPEM and signs a client certificate for nodeID (ADR-0025 Sections 4.3 and 6.2).
// Checks: one PEM CERTIFICATE REQUEST block, it parses, its signature verifies (the caller holds the
// private key), and the key is ECDSA P-256; anything else is ErrCSR. Only the public key is taken from
// the request: subject (CommonName = nodeID), the single URI SAN minicloud:node:<nodeID>, key usage
// (client auth only), serial (128 random bits) and validity come from here, never from the CSR.
// nodeID must already be validated by the caller.
func (i *Issuer) IssueNode(csrPEM []byte, nodeID string, now time.Time) (*NodeCert, error) {
	block, rest := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("%w: must be exactly one PEM CERTIFICATE REQUEST block", ErrCSR)
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: does not parse", ErrCSR)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("%w: signature does not verify", ErrCSR)
	}
	pub, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%w: the key must be ECDSA P-256", ErrCSR)
	}
	sn, err := serial()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: sn,
		Subject:      pkix.Name{CommonName: nodeID},
		URIs:         []*url.URL{NodeURI(nodeID)},
		NotBefore:    now.Add(-NotBeforeSkew),
		NotAfter:     now.Add(NodeLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, i.cert, pub, i.key)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(der)
	return &NodeCert{PEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), Serial: CertSerial(tmpl),
		Fingerprint: sum[:], NotBefore: tmpl.NotBefore, NotAfter: tmpl.NotAfter}, nil
}

// ExpiredClientCert reports whether cert is a client certificate that this CA signed and whose
// validity has ended at now: a former node. crypto/x509 checks a leaf's dates before its signature,
// so an "expired" error alone says nothing about the signer. The chain is verified at the start of
// cert's validity, because a node certificate may outlive the CA certificate.
func (i *Issuer) ExpiredClientCert(cert *x509.Certificate, now time.Time) bool {
	if !now.After(cert.NotAfter) {
		return false
	}
	roots := x509.NewCertPool()
	roots.AddCert(i.cert)
	_, err := cert.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: cert.NotBefore, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	return err == nil
}

// NodeURI is the URI SAN that names a node: minicloud:node:<uuid>.
func NodeURI(nodeID string) *url.URL { return &url.URL{Scheme: "minicloud", Opaque: "node:" + nodeID} }

// NodeIDFromCert returns the node ID of a certificate with exactly one URI SAN minicloud:node:<id>.
// The coordinator identifies a node by this SAN, never by CommonName (ADR-0025 Section 4.3).
func NodeIDFromCert(c *x509.Certificate) (string, bool) {
	if len(c.URIs) != 1 || c.URIs[0].Scheme != "minicloud" || len(c.URIs[0].Opaque) <= len("node:") || c.URIs[0].Opaque[:5] != "node:" {
		return "", false
	}
	return c.URIs[0].Opaque[5:], true
}

// CertSerial is the serial number in lower-case hex, the key of node_credentials.
func CertSerial(c *x509.Certificate) string { return c.SerialNumber.Text(16) }

// CertFingerprint is the SHA-256 of the DER certificate.
func CertFingerprint(c *x509.Certificate) []byte {
	sum := sha256.Sum256(c.Raw)
	return sum[:]
}

// NewNodeKey makes a node's private key (ECDSA P-256, PKCS#8 PEM) and a CSR signed with it. The key
// never leaves the node: the caller writes keyPEM with mode 0600 and sends only csrPEM.
func NewNodeKey(nodeID string) (keyPEM, csrPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	return newCSR(key, nodeID)
}

func newCSR(key *ecdsa.PrivateKey, nodeID string) (keyPEM, csrPEM []byte, err error) {
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: nodeID}}, key)
	if err != nil {
		return nil, nil, err
	}
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), nil
}

// LoadNodeCert reads a node certificate and its key (ReadKeyFile rules) and returns the pair with Leaf set.
func LoadNodeCert(certFile, keyFile string) (*tls.Certificate, error) {
	keyPEM, err := ReadKeyFile(keyFile)
	if err != nil {
		return nil, err
	}
	certPEM, err := readFile(certFile)
	if err != nil {
		return nil, fmt.Errorf("node certificate: %w", err)
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("node certificate and key (%s, %s) do not form a valid pair", certFile, keyFile)
	}
	if pair.Leaf == nil {
		if pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0]); err != nil {
			return nil, fmt.Errorf("node certificate does not parse: %w", err)
		}
	}
	return &pair, nil
}

// NodeClientTransport is ClientTransport (https only) that also presents cert as the TLS client
// certificate (mTLS, ADR-0025 Section 4.4). cert may be nil (enrollment: server authentication only).
func NodeClientTransport(coordinatorURL, caFile string, cert *tls.Certificate) (http.RoundTripper, error) {
	rt, err := ClientTransport(coordinatorURL, caFile)
	if err != nil || rt == nil {
		return rt, err
	}
	if cert != nil {
		rt.(noRedirect).base.(*http.Transport).TLSClientConfig.Certificates = []tls.Certificate{*cert}
	}
	return rt, nil
}

// NodeClientTransportFunc is NodeClientTransport with the certificate read from cert at each TLS
// handshake, so a renewed certificate is used by every new connection without a restart.
func NodeClientTransportFunc(coordinatorURL, caFile string, cert func() *tls.Certificate) (http.RoundTripper, error) {
	rt, err := ClientTransport(coordinatorURL, caFile)
	if err != nil || rt == nil {
		return rt, err
	}
	rt.(noRedirect).base.(*http.Transport).TLSClientConfig.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		return cert(), nil
	}
	return rt, nil
}
