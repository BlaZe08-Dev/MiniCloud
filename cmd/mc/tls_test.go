package main

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
)

// tlsCoordinator serves /v1/workers over the coordinator's tls.Config, and /v1/jobs/{id} as a 307 to
// a second server that counts what reaches it. It returns the URL, the CA file and the target hits.
func tlsCoordinator(t *testing.T) (url, caFile string, targetHits *atomic.Int64) {
	t.Helper()
	dir, now := t.TempDir(), time.Now()
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	c, k := ca.Server(t, now, "127.0.0.1")
	srvF := pkitest.Write(t, dir, "server", c, k)
	cfg, err := pki.ServerTLSConfig(srvF.Cert, srvF.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	targetHits = &atomic.Int64{}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetHits.Add(1) }))
	t.Cleanup(target.Close)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/jobs/") {
			http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
			return
		}
		io.WriteString(w, `{"workers":[]}`)
	}))
	srv.TLS = cfg
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.URL, caF.Cert, targetHits
}

// TestMC_TLSClient: ADR-0025 Section 4.4 for mc. https with the CA works (control); a redirect is
// refused and never reaches its target; https without the CA and http with a CA are refused.
func TestMC_TLSClient(t *testing.T) {
	url, caFile, hits := tlsCoordinator(t)
	t.Setenv("MINICLOUD_COORDINATOR_URL", url)
	t.Setenv("MINICLOUD_CA_FILE", caFile)

	_, errBuf := setupTestIO(t)
	handleWorkers(nil)
	if errBuf.Len() != 0 {
		t.Fatalf("control (https with CA): %s", errBuf)
	}

	_, errBuf = setupTestIO(t)
	handleGet([]string{"job_1"})
	if !strings.Contains(errBuf.String(), "redirects are refused") || hits.Load() != 0 {
		t.Fatalf("redirect: stderr %q, target hits %d", errBuf, hits.Load())
	}

	t.Setenv("MINICLOUD_CA_FILE", "")
	_, errBuf = setupTestIO(t)
	handleWorkers(nil)
	if !strings.Contains(errBuf.String(), "MINICLOUD_CA_FILE") {
		t.Fatalf("https without CA: stderr %q", errBuf)
	}

	t.Setenv("MINICLOUD_CA_FILE", caFile)
	t.Setenv("MINICLOUD_COORDINATOR_URL", strings.Replace(url, "https://", "http://", 1))
	_, errBuf = setupTestIO(t)
	handleWorkers(nil)
	if !strings.Contains(errBuf.String(), "not https") {
		t.Fatalf("http with CA: stderr %q", errBuf)
	}
}
