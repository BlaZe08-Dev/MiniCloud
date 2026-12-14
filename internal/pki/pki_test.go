package pki_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
)

// setup is a MiniCloud CA and a server certificate for 127.0.0.1, written with the required modes.
type setup struct {
	dir    string
	ca     *pkitest.CA
	caF    pkitest.Files
	server pkitest.Files
}

func newSetup(t *testing.T) setup {
	t.Helper()
	now := time.Now()
	dir := t.TempDir()
	ca := pkitest.NewCA(t, now)
	c, k := ca.Server(t, now, "127.0.0.1", "coord.test")
	return setup{dir: dir, ca: ca, caF: pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM), server: pkitest.Write(t, dir, "server", c, k)}
}

func (s setup) config(t *testing.T) (*tls.Config, error) {
	t.Helper()
	return pki.ServerTLSConfig(s.server.Cert, s.server.Key, s.caF.Cert, s.caF.Key, time.Now())
}

func TestReadKeyFile_Modes(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		mode os.FileMode
		ok   bool
	}{{0o600, true}, {0o400, true}, {0o640, false}, {0o644, false}, {0o604, false}, {0o660, false}, {0o602, false}, {0o620, false}} {
		p := filepath.Join(dir, tc.mode.String())
		if err := os.WriteFile(p, []byte("k"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, tc.mode); err != nil {
			t.Fatal(err)
		}
		_, err := pki.ReadKeyFile(p)
		if (err == nil) != tc.ok {
			t.Errorf("mode %v: err = %v, want ok=%v", tc.mode, err, tc.ok)
		}
	}
	if _, err := pki.ReadKeyFile(dir); err == nil {
		t.Error("a directory was accepted as a key file")
	}
	if _, err := pki.ReadKeyFile(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing key file was accepted")
	}
}

// TestServerTLSConfig_Refusals: every startup refusal of ServerTLSConfig, each against the same
// valid setup, which must load (positive control).
func TestServerTLSConfig_Refusals(t *testing.T) {
	s := newSetup(t)
	cfg, err := s.config(t)
	if err != nil {
		t.Fatalf("valid setup refused: %v", err)
	}
	if cfg.MinVersion != tls.VersionTLS13 || cfg.ClientAuth != tls.VerifyClientCertIfGiven || cfg.ClientCAs == nil || len(cfg.Certificates) != 1 {
		t.Fatalf("tls.Config = MinVersion %x ClientAuth %v ClientCAs %v certs %d", cfg.MinVersion, cfg.ClientAuth, cfg.ClientCAs != nil, len(cfg.Certificates))
	}

	now := time.Now()
	foreign := pkitest.NewCA(t, now) // also named "MiniCloud CA", other key
	foreignF := pkitest.Write(t, s.dir, "foreign-ca", foreign.CertPEM, foreign.KeyPEM)
	expC, expK := s.ca.ServerValid(t, now.Add(-2*time.Hour), now.Add(-time.Hour), "127.0.0.1")
	expired := pkitest.Write(t, s.dir, "expired", expC, expK)
	futC, futK := s.ca.ServerValid(t, now.Add(time.Hour), now.Add(2*time.Hour), "127.0.0.1")
	future := pkitest.Write(t, s.dir, "future", futC, futK)
	fsC, fsK := foreign.Server(t, now, "127.0.0.1")
	foreignServer := pkitest.Write(t, s.dir, "foreign-server", fsC, fsK)
	oldCAc, oldCAk, err := pki.NewCA(now.Add(-2 * pki.CALifetime))
	if err != nil {
		t.Fatal(err)
	}
	oldCA := pkitest.Write(t, s.dir, "old-ca", oldCAc, oldCAk)
	mixed := pkitest.Files{Cert: s.server.Cert, Key: expired.Key} // key of another certificate

	open := func(name string, mode os.FileMode, src string) string {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(s.dir, name)
		if err := os.WriteFile(p, b, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	worldKey := open("world.key", 0o644, s.server.Key)
	groupCAKey := open("group-ca.key", 0o640, s.caF.Key)

	cases := []struct {
		name                     string
		cert, key, caCert, caKey string
		want                     string
	}{
		{"server key readable by others", s.server.Cert, worldKey, s.caF.Cert, s.caF.Key, "group or others"},
		{"CA key readable by group", s.server.Cert, s.server.Key, s.caF.Cert, groupCAKey, "group or others"},
		{"missing server cert", filepath.Join(s.dir, "nope.crt"), s.server.Key, s.caF.Cert, s.caF.Key, "server certificate"},
		{"missing server key", s.server.Cert, filepath.Join(s.dir, "nope.key"), s.caF.Cert, s.caF.Key, "nope.key"},
		{"missing CA key", s.server.Cert, s.server.Key, s.caF.Cert, filepath.Join(s.dir, "nope.key"), "nope.key"},
		{"cert and key do not match", mixed.Cert, mixed.Key, s.caF.Cert, s.caF.Key, "valid pair"},
		{"expired server cert", expired.Cert, expired.Key, s.caF.Cert, s.caF.Key, "not valid now"},
		{"server cert not yet valid", future.Cert, future.Key, s.caF.Cert, s.caF.Key, "not valid now"},
		{"expired CA cert", s.server.Cert, s.server.Key, oldCA.Cert, oldCA.Key, "not valid now"},
		{"CA key of another CA", s.server.Cert, s.server.Key, s.caF.Cert, foreignF.Key, "does not match"},
		{"CA cert is not a CA", s.server.Cert, s.server.Key, s.server.Cert, s.caF.Key, "not a CA"},
		{"server cert names the MiniCloud CA but another CA signed it", foreignServer.Cert, foreignServer.Key, s.caF.Cert, s.caF.Key, "does not verify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := pki.ServerTLSConfig(tc.cert, tc.key, tc.caCert, tc.caKey, time.Now())
			if err == nil || cfg != nil {
				t.Fatalf("accepted (cfg %v), want refusal containing %q", cfg != nil, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "PRIVATE KEY") {
				t.Fatalf("error carries key material: %v", err)
			}
		})
	}
}

// TestServerTLSConfig_OwnerCAServerCert: OD-38 C, a server certificate from the owner's own CA is
// accepted next to the MiniCloud CA (which still signs client certificates).
func TestServerTLSConfig_OwnerCAServerCert(t *testing.T) {
	s := newSetup(t)
	owner := pkitest.NewOtherCA(t, time.Now())
	c, k := owner.Server(t, time.Now(), "127.0.0.1")
	f := pkitest.Write(t, s.dir, "owner-server", c, k)
	if _, err := pki.ServerTLSConfig(f.Cert, f.Key, s.caF.Cert, s.caF.Key, time.Now()); err != nil {
		t.Fatalf("owner-CA server certificate refused: %v", err)
	}
	// And the client trusts it when given the owner's CA (not the MiniCloud CA).
	ownerCA := filepath.Join(s.dir, "owner-ca.crt")
	if err := os.WriteFile(ownerCA, owner.CertPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	srv := startTLS(t, f, s.caF)
	if _, err := get(t, srv.URL, ownerCA, nil); err != nil {
		t.Fatalf("client with the owner's CA: %v", err)
	}
	if _, err := get(t, srv.URL, s.caF.Cert, nil); err == nil {
		t.Fatal("client with the MiniCloud CA accepted the owner-CA server certificate")
	}
}

// startTLS serves a handler that counts calls with the coordinator's tls.Config.
func startTLS(t *testing.T, server, ca pkitest.Files) *countingServer {
	t.Helper()
	cfg, err := pki.ServerTLSConfig(server.Cert, server.Key, ca.Cert, ca.Key, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return startWith(t, cfg)
}

type countingServer struct {
	*httptest.Server
	hits atomic.Int64
}

func startWith(t *testing.T, cfg *tls.Config) *countingServer {
	t.Helper()
	cs := &countingServer{}
	cs.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cs.hits.Add(1)
		io.WriteString(w, "ok")
	}))
	cs.TLS = cfg
	cs.Config.ErrorLog = log.New(io.Discard, "", 0) // expected handshake failures
	cs.StartTLS()
	t.Cleanup(cs.Close)
	return cs
}

// get sends GET url through pki.ClientTransport(url, caFile); clientCert, if set, is presented.
func get(t *testing.T, url, caFile string, clientCert *tls.Certificate) (*http.Response, error) {
	t.Helper()
	rt, err := pki.ClientTransport(url, caFile)
	if err != nil {
		t.Fatalf("ClientTransport: %v", err)
	}
	if clientCert != nil {
		tr := pki.UnwrapTransportForTest(rt)
		tr.TLSClientConfig.Certificates = []tls.Certificate{*clientCert}
	}
	c := &http.Client{Transport: rt, Timeout: 5 * time.Second}
	resp, err := c.Get(url)
	if err == nil {
		resp.Body.Close()
	}
	return resp, err
}

// TestTLS_Handshake: ADR-0025 Section 11 transport rows. Positive control first: the right CA and
// name connect; then each vector fails at the handshake and the handler never runs.
func TestTLS_Handshake(t *testing.T) {
	s := newSetup(t)
	srv := startTLS(t, s.server, s.caF)
	if resp, err := get(t, srv.URL, s.caF.Cert, nil); err != nil || resp.StatusCode != 200 {
		t.Fatalf("positive control: resp %v err %v", resp, err)
	}
	if srv.hits.Load() != 1 {
		t.Fatalf("hits = %d after positive control", srv.hits.Load())
	}

	now := time.Now()
	foreign := pkitest.NewCA(t, now)
	foreignCA := filepath.Join(s.dir, "foreign.crt")
	if err := os.WriteFile(foreignCA, foreign.CertPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Run("client trusts a foreign CA", func(t *testing.T) {
		if _, err := get(t, srv.URL, foreignCA, nil); err == nil {
			t.Fatal("handshake succeeded with a foreign CA")
		}
	})
	t.Run("expired server certificate", func(t *testing.T) {
		c, k := s.ca.ServerValid(t, now.Add(-2*time.Hour), now.Add(-time.Hour), "127.0.0.1")
		pair, err := tls.X509KeyPair(c, k)
		if err != nil {
			t.Fatal(err)
		}
		exp := startWith(t, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}})
		if _, err := get(t, exp.URL, s.caF.Cert, nil); err == nil || !strings.Contains(err.Error(), "expired") {
			t.Fatalf("err = %v, want an expired-certificate failure", err)
		}
		if exp.hits.Load() != 0 {
			t.Fatal("handler ran")
		}
	})
	t.Run("wrong server name", func(t *testing.T) {
		c, k := s.ca.Server(t, now, "other.test")
		other := startTLS(t, pkitest.Write(t, s.dir, "other", c, k), s.caF)
		if _, err := get(t, other.URL, s.caF.Cert, nil); err == nil {
			t.Fatal("handshake succeeded with a certificate for another name")
		}
		if other.hits.Load() != 0 {
			t.Fatal("handler ran")
		}
	})
	t.Run("TLS 1.2 client", func(t *testing.T) {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(s.ca.CertPEM)
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MaxVersion: tls.VersionTLS12}}}
		if _, err := c.Get(srv.URL); err == nil {
			t.Fatal("TLS 1.2 client connected")
		}
		// Control: the same client allowed TLS 1.3 connects.
		c = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
		resp, err := c.Get(srv.URL)
		if err != nil {
			t.Fatalf("TLS 1.3 control: %v", err)
		}
		resp.Body.Close()
	})
	t.Run("client certificate from a foreign CA", func(t *testing.T) {
		cc := foreign.Client(t, now.Add(-time.Hour), now.Add(time.Hour))
		if _, err := get(t, srv.URL, s.caF.Cert, &cc); err == nil {
			t.Fatal("foreign client certificate accepted")
		}
	})
	t.Run("expired client certificate", func(t *testing.T) {
		cc := s.ca.Client(t, now.Add(-2*time.Hour), now.Add(-time.Hour))
		if _, err := get(t, srv.URL, s.caF.Cert, &cc); err == nil {
			t.Fatal("expired client certificate accepted")
		}
	})
	t.Run("valid client certificate", func(t *testing.T) {
		cc := s.ca.Client(t, now.Add(-time.Hour), now.Add(time.Hour))
		if resp, err := get(t, srv.URL, s.caF.Cert, &cc); err != nil || resp.StatusCode != 200 {
			t.Fatalf("resp %v err %v", resp, err)
		}
	})
	before := srv.hits.Load()
	t.Run("plain HTTP on the TLS port", func(t *testing.T) {
		resp, err := http.Get(strings.Replace(srv.URL, "https://", "http://", 1))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || bytes.Contains(body, []byte("ok")) {
			t.Fatalf("plain HTTP got %d %q, want 400 and no handler output", resp.StatusCode, body)
		}
	})
	if srv.hits.Load() != before {
		t.Fatal("handler ran for plain HTTP")
	}
}

func TestClientTransport_Modes(t *testing.T) {
	s := newSetup(t)
	cases := []struct {
		url, ca string
		nilRT   bool
		wantErr string
	}{
		{"http://127.0.0.1:8080", "", true, ""},
		{"", "", true, ""},
		{"http://127.0.0.1:8080", s.caF.Cert, false, "not https"},
		{"HTTP://127.0.0.1:8080", s.caF.Cert, false, "not https"},
		{"%%", s.caF.Cert, false, "not https"},
		{"https://127.0.0.1:8443", "", false, "needs MINICLOUD_CA_FILE"},
		{"https://127.0.0.1:8443", filepath.Join(s.dir, "missing.crt"), false, "MINICLOUD_CA_FILE"},
		{"https://127.0.0.1:8443", s.server.Key, false, "no PEM certificate"},
		{"https://127.0.0.1:8443", s.caF.Cert, false, ""},
		{"HTTPS://127.0.0.1:8443", s.caF.Cert, false, ""},
	}
	for _, tc := range cases {
		rt, err := pki.ClientTransport(tc.url, tc.ca)
		switch {
		case tc.wantErr != "":
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%q %q: err = %v, want %q", tc.url, tc.ca, err, tc.wantErr)
			}
		case err != nil:
			t.Errorf("%q %q: %v", tc.url, tc.ca, err)
		case (rt == nil) != tc.nilRT:
			t.Errorf("%q %q: transport nil = %v, want %v", tc.url, tc.ca, rt == nil, tc.nilRT)
		}
		if rt != nil {
			tr := pki.UnwrapTransportForTest(rt)
			if tr.TLSClientConfig.MinVersion != tls.VersionTLS13 || tr.TLSClientConfig.RootCAs == nil || tr.TLSClientConfig.InsecureSkipVerify {
				t.Errorf("%q: client tls.Config not TLS 1.3 with own roots", tc.url)
			}
		}
	}
}

// TestClientTransport_RefusesRedirect: a 307 from the coordinator is not followed, so the
// Authorization header never reaches the target. Control: without the redirect the request succeeds.
func TestClientTransport_RefusesRedirect(t *testing.T) {
	s := newSetup(t)
	var targetHits atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetHits.Add(1) }))
	defer target.Close()
	cfg, err := s.config(t)
	if err != nil {
		t.Fatal(err)
	}
	coord := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, target.URL+"/steal", http.StatusTemporaryRedirect)
			return
		}
		io.WriteString(w, "ok")
	}))
	coord.TLS = cfg
	coord.StartTLS()
	defer coord.Close()

	rt, err := pki.ClientTransport(coord.URL, s.caF.Cert)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: rt} // default CheckRedirect: the transport alone must refuse
	do := func(path string) (*http.Response, error) {
		req, _ := http.NewRequest("POST", coord.URL+path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer mct_secret")
		return c.Do(req)
	}
	resp, err := do("/ok")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("control: resp %v err %v", resp, err)
	}
	resp.Body.Close()
	if _, err := do("/redirect"); err == nil || !strings.Contains(err.Error(), "redirects are refused") {
		t.Fatalf("err = %v, want redirect refusal", err)
	} else if strings.Contains(err.Error(), target.URL) || strings.Contains(err.Error(), "mct_secret") {
		t.Fatalf("error leaks the Location or the token: %v", err)
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target received %d requests", targetHits.Load())
	}
}

func TestNewCA_IssueServer_Shape(t *testing.T) {
	now := time.Now()
	caPEM, caKeyPEM, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	ca := parseCert(t, caPEM)
	if !ca.IsCA || !ca.BasicConstraintsValid || ca.MaxPathLen != 0 || !ca.MaxPathLenZero || ca.KeyUsage != x509.KeyUsageCertSign {
		t.Fatalf("CA flags: IsCA %v MaxPathLen %d zero %v KeyUsage %v", ca.IsCA, ca.MaxPathLen, ca.MaxPathLenZero, ca.KeyUsage)
	}
	checkP256(t, ca)
	checkValidity(t, ca, now, pki.CALifetime)
	if ca.SerialNumber.BitLen() < 64 {
		t.Fatalf("serial has %d bits", ca.SerialNumber.BitLen())
	}

	certPEM, _, err := pki.IssueServer(caPEM, caKeyPEM, []string{"coord.test", "127.0.0.1", "::1"}, now)
	if err != nil {
		t.Fatal(err)
	}
	leaf := parseCert(t, certPEM)
	checkP256(t, leaf)
	checkValidity(t, leaf, now, pki.ServerLifetime)
	if leaf.IsCA || len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Fatalf("server cert IsCA %v ExtKeyUsage %v", leaf.IsCA, leaf.ExtKeyUsage)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "coord.test" || len(leaf.IPAddresses) != 2 {
		t.Fatalf("SANs: DNS %v IP %v", leaf.DNSNames, leaf.IPAddresses)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	for _, name := range []string{"coord.test", "127.0.0.1", "::1"} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: name}); err != nil {
			t.Errorf("verify for %s: %v", name, err)
		}
	}

	for _, hosts := range [][]string{nil, {""}, {"a.test", ""}} {
		if _, _, err := pki.IssueServer(caPEM, caKeyPEM, hosts, now); err == nil {
			t.Errorf("hosts %q accepted", hosts)
		}
	}
	other, otherKey, _ := pki.NewCA(now)
	if _, _, err := pki.IssueServer(caPEM, otherKey, []string{"a.test"}, now); err == nil {
		t.Error("CA key of another CA accepted")
	}
	if _, _, err := pki.IssueServer(certPEM, caKeyPEM, []string{"a.test"}, now); err == nil {
		t.Error("a non-CA certificate accepted as the CA")
	}
	_ = other
}

func parseCert(t *testing.T, p []byte) *x509.Certificate {
	t.Helper()
	b, _ := pem.Decode(p)
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func checkP256(t *testing.T, c *x509.Certificate) {
	t.Helper()
	if k, ok := c.PublicKey.(*ecdsa.PublicKey); !ok || k.Curve != elliptic.P256() {
		t.Fatalf("public key is not ECDSA P-256: %T", c.PublicKey)
	}
}

func checkValidity(t *testing.T, c *x509.Certificate, now time.Time, life time.Duration) {
	t.Helper()
	if d := now.Sub(c.NotBefore); d < pki.NotBeforeSkew-time.Second || d > pki.NotBeforeSkew+time.Second {
		t.Fatalf("NotBefore is %v before now, want %v", d, pki.NotBeforeSkew)
	}
	if d := c.NotAfter.Sub(now); d < life-time.Second || d > life+time.Second {
		t.Fatalf("NotAfter is %v after now, want %v", d, life)
	}
}

func TestWriteFile_NoOverwriteWithoutForce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub")
	p := filepath.Join(dir, "k.key")
	if err := pki.WriteFile(p, []byte("one"), 0o600, false); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("created dir mode %v, want 0700", fi.Mode().Perm())
	}
	if err := pki.WriteFile(p, []byte("two"), 0o600, false); err == nil {
		t.Fatal("overwrote without force")
	}
	if b, _ := os.ReadFile(p); string(b) != "one" {
		t.Fatalf("content changed to %q", b)
	}
	if err := pki.WriteFile(p, []byte("three"), 0o600, true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	fi, _ := os.Stat(p)
	if string(b) != "three" || fi.Mode().Perm() != 0o600 {
		t.Fatalf("after force: %q mode %v", b, fi.Mode().Perm())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("temporary file left behind: %d entries", len(entries))
	}
}
