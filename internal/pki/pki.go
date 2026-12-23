// Package pki holds the transport-security helpers of ADR-0025 Section 4 (slice V3-2a): the
// coordinator's server tls.Config from files, the clients' TLS transport, private key file checks,
// and the MiniCloud CA (`coordinator ca init`, `coordinator ca issue-server`). Standard library only.
// No function here logs or returns key material in an error.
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
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Lifetimes and clock margin, ADR-0025 Sections 4.3 and 3.6 A16 [Proposed; placeholder].
const (
	CALifetime     = 5 * 365 * 24 * time.Hour
	ServerLifetime = 365 * 24 * time.Hour
	// NotBeforeSkew sets NotBefore back so a peer whose clock is slightly behind accepts a new certificate.
	NotBeforeSkew = 5 * time.Minute
)

// maxPEMBytes bounds every certificate or key file read.
const maxPEMBytes = 1 << 20

// getuid is the owner a key file must have; a test seam (a test cannot chown to another UID).
var getuid = os.Getuid

// ReadKeyFile reads a private key file after checking, on the opened file, that it is a regular
// file owned by this process's UID with no group or other permission bits (ADR-0025 Section 4.2,
// the SSH rule; 0600 and 0400 pass).
func ReadKeyFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("key file %s: %w", path, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("key file %s: %w", path, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("key file %s is not a regular file", path)
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		return nil, fmt.Errorf("key file %s has mode %#o; it must not be readable or writable by group or others (use 0600)", path, perm)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != getuid() {
		return nil, fmt.Errorf("key file %s is not owned by this process's user (uid %d)", path, getuid())
	}
	return readLimited(f, path)
}

func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readLimited(f, path)
}

func readLimited(r io.Reader, path string) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxPEMBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(b) > maxPEMBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, maxPEMBytes)
	}
	return b, nil
}

// parseCACert returns the single certificate of a CA certificate PEM file and checks that it is a
// CA valid at now.
func parseCACert(certPEM []byte, now time.Time) (*x509.Certificate, error) {
	block, rest := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("CA certificate file must hold exactly one PEM CERTIFICATE block")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("CA certificate does not parse: %w", err)
	}
	if !c.IsCA || !c.BasicConstraintsValid {
		return nil, errors.New("CA certificate is not a CA (basic constraints)")
	}
	if now.Before(c.NotBefore) || now.After(c.NotAfter) {
		return nil, fmt.Errorf("CA certificate is not valid now (valid %s to %s)", c.NotBefore.UTC().Format(time.RFC3339), c.NotAfter.UTC().Format(time.RFC3339))
	}
	return c, nil
}

// parseECKey parses a PKCS#8 PEM ECDSA P-256 private key, the only key type MiniCloud writes.
func parseECKey(keyPEM []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("key file must hold a PEM PRIVATE KEY (PKCS#8) block")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("private key does not parse as PKCS#8")
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, errors.New("private key is not ECDSA P-256")
	}
	return ec, nil
}

// ServerTLSConfig builds the coordinator listener's tls.Config for MINICLOUD_AUTH_MODE=on
// (ADR-0025 Section 4.1): TLS 1.3 minimum, the server certificate and key from certFile and keyFile,
// client certificates verified if given against the MiniCloud CA in caFile. It refuses, at startup:
// a key file (server or CA) failing ReadKeyFile; a server certificate that does not match its key
// or is not valid at now; a CA certificate that is not a CA or not valid at now; a CA key that does
// not match the CA certificate; and a server certificate that names the MiniCloud CA as its issuer
// but does not verify against it. A server certificate from another CA is accepted (OD-38 C).
func ServerTLSConfig(certFile, keyFile, caFile, caKeyFile string, now time.Time) (*tls.Config, error) {
	keyPEM, err := ReadKeyFile(keyFile)
	if err != nil {
		return nil, err
	}
	certPEM, err := readFile(certFile)
	if err != nil {
		return nil, fmt.Errorf("server certificate: %w", err)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("server certificate and key (%s, %s) do not form a valid pair", certFile, keyFile)
	}
	leaf := cert.Leaf
	if leaf == nil {
		if leaf, err = x509.ParseCertificate(cert.Certificate[0]); err != nil {
			return nil, fmt.Errorf("server certificate does not parse: %w", err)
		}
	}
	if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return nil, fmt.Errorf("server certificate %s is not valid now (valid %s to %s)", certFile,
			leaf.NotBefore.UTC().Format(time.RFC3339), leaf.NotAfter.UTC().Format(time.RFC3339))
	}

	caPEM, err := readFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("CA certificate: %w", err)
	}
	ca, err := parseCACert(caPEM, now)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", caFile, err)
	}
	caKeyPEM, err := ReadKeyFile(caKeyFile)
	if err != nil {
		return nil, err
	}
	caKey, err := parseECKey(caKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", caKeyFile, err)
	}
	if !caKey.PublicKey.Equal(ca.PublicKey) {
		return nil, fmt.Errorf("CA key %s does not match CA certificate %s", caKeyFile, caFile)
	}

	pool := x509.NewCertPool()
	pool.AddCert(ca)
	if bytes.Equal(leaf.RawIssuer, ca.RawSubject) {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
			return nil, fmt.Errorf("server certificate %s names the MiniCloud CA as issuer but does not verify against it: %w", certFile, err)
		}
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.VerifyClientCertIfGiven,
		ClientCAs:    pool,
	}, nil
}

// ClientTransport returns the transport the worker, mc and mcbench use for coordinatorURL
// (ADR-0025 Section 4.4). For a URL that is not https and no caFile it returns nil, nil: the caller
// keeps today's client unchanged. caFile with a URL that is not https is refused, so a typo cannot
// send credentials in clear. An https URL needs caFile: the transport trusts only that CA (never
// the system roots), requires TLS 1.3, checks the server name against the URL host, and refuses
// every redirect. coordinatorURL may be an ordered, comma-separated list (ADR-0028 Section 18.2
// RA-6, ParseCoordinatorURLs): then each host is verified under its own name against the same CA,
// and the transport fails over between them before any request byte is sent (failover).
func ClientTransport(coordinatorURL, caFile string) (http.RoundTripper, error) {
	urls, err := ParseCoordinatorURLs(coordinatorURL)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(urls[0])
	https := err == nil && u.Scheme == "https"
	switch {
	case !https && caFile == "":
		return nil, nil
	case !https:
		return nil, errors.New("MINICLOUD_CA_FILE is set but the coordinator URL is not https")
	case caFile == "":
		return nil, errors.New("an https coordinator URL needs MINICLOUD_CA_FILE (the CA the coordinator's certificate is checked against)")
	}
	caPEM, err := readFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("MINICLOUD_CA_FILE: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("MINICLOUD_CA_FILE %s holds no PEM certificate", caFile)
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool}
	if len(urls) == 1 {
		return noRedirect{t}, nil
	}
	f := &failover{base: noRedirect{t}}
	for _, s := range urls {
		u, _ := url.Parse(s) // ParseCoordinatorURLs checked every entry
		f.urls = append(f.urls, u)
	}
	return f, nil
}

// httpTransport is the *http.Transport inside a ClientTransport result.
func httpTransport(rt http.RoundTripper) *http.Transport {
	if f, ok := rt.(*failover); ok {
		rt = f.base
	}
	return rt.(noRedirect).base.(*http.Transport)
}

// noRedirect refuses any 3xx answer with a Location, whatever the client's CheckRedirect, so no
// request (and no credential) is ever sent to a redirect target (F-V2-3d2b-audit-4). The Location
// value is attacker-controlled and is not put in the error.
type noRedirect struct{ base http.RoundTripper }

func (n noRedirect) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := n.base.RoundTrip(r)
	if err == nil && resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.Header.Get("Location") != "" {
		resp.Body.Close()
		return nil, fmt.Errorf("coordinator answered HTTP %d with a redirect; redirects are refused", resp.StatusCode)
	}
	return resp, err
}

func serial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
}

func encode(der []byte, key *ecdsa.PrivateKey) (certPEM, keyPEM []byte, err error) {
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}), nil
}

// NewCA makes the MiniCloud CA (ADR-0025 Section 4.3): ECDSA P-256, self-signed, IsCA, MaxPathLen 0,
// key usage CertSign, valid from now-NotBeforeSkew for CALifetime.
func NewCA(now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	sn, err := serial()
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          sn,
		Subject:               pkix.Name{CommonName: "MiniCloud CA"},
		NotBefore:             now.Add(-NotBeforeSkew),
		NotAfter:              now.Add(CALifetime),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	return encode(der, key)
}

// IssueServer signs a server certificate with the MiniCloud CA (ADR-0025 Section 4.3): a new ECDSA
// P-256 key, server auth only, valid from now-NotBeforeSkew for ServerLifetime. Each host is an IP
// SAN if it parses as an IP, else a DNS SAN; at least one is required.
func IssueServer(caCertPEM, caKeyPEM []byte, hosts []string, now time.Time) (certPEM, keyPEM []byte, err error) {
	if len(hosts) == 0 {
		return nil, nil, errors.New("at least one --host is required")
	}
	ca, err := parseCACert(caCertPEM, now)
	if err != nil {
		return nil, nil, err
	}
	caKey, err := parseECKey(caKeyPEM)
	if err != nil {
		return nil, nil, err
	}
	if !caKey.PublicKey.Equal(ca.PublicKey) {
		return nil, nil, errors.New("CA key does not match the CA certificate")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	sn, err := serial()
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: sn,
		Subject:      pkix.Name{CommonName: hosts[0]},
		NotBefore:    now.Add(-NotBeforeSkew),
		NotAfter:     now.Add(ServerLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else if h != "" {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		} else {
			return nil, nil, errors.New("--host must not be empty")
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, err
	}
	return encode(der, key)
}

// Fingerprint is "sha256:<hex>" of the first certificate in certPEM, or "" if there is none.
func Fingerprint(certPEM []byte) string {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return ""
	}
	sum := sha256.Sum256(block.Bytes)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// WriteFile writes data to path with mode, creating the parent directory with 0700 if missing.
// Without force an existing file is never replaced. With force the data goes to a temporary file in
// the same directory, which is then renamed over path, so a reader never sees a half-written file.
func WriteFile(path string, data []byte, mode os.FileMode, force bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if !force {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	}
	f, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
