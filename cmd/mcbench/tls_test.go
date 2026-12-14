package main

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
)

// TestMcbench_CAFileChecks: run refuses an https coordinator URL without MINICLOUD_CA_FILE, and a CA
// file with an http URL, before any cluster starts (ADR-0025 Sections 4.2 and 4.4).
func TestMcbench_CAFileChecks(t *testing.T) {
	t.Cleanup(func() { apiTransport = nil })
	t.Setenv("MINICLOUD_CA_FILE", "")
	if err := runWithin(t, runArgs("https://127.0.0.1:18080", t.TempDir())); err == nil || !strings.Contains(err.Error(), "MINICLOUD_CA_FILE") {
		t.Fatalf("https without CA: %v", err)
	}
	t.Setenv("MINICLOUD_CA_FILE", "/nonexistent/ca.crt")
	if err := runWithin(t, runArgs("http://127.0.0.1:18080", t.TempDir())); err == nil || !strings.Contains(err.Error(), "not https") {
		t.Fatalf("http with CA: %v", err)
	}
}

// TestMcbench_APIUsesTLSTransport: NewAPI uses the transport run sets: TLS against the CA works
// (control) and a redirect is refused.
func TestMcbench_APIUsesTLSTransport(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	c, k := ca.Server(t, now, "127.0.0.1")
	srvF := pkitest.Write(t, dir, "server", c, k)
	cfg, err := pki.ServerTLSConfig(srvF.Cert, srvF.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "http://127.0.0.1:1/x", http.StatusTemporaryRedirect)
		}
	}))
	srv.TLS = cfg
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()

	t.Cleanup(func() { apiTransport = nil })
	if apiTransport, err = pki.ClientTransport(srv.URL, caF.Cert); err != nil {
		t.Fatal(err)
	}
	api := NewAPI(srv.URL)
	if code, _, _, err := api.do("GET", "/readyz", nil); err != nil || code != 200 {
		t.Fatalf("control: %d %v", code, err)
	}
	if _, _, _, err := api.do("GET", "/moved", nil); err == nil || !strings.Contains(err.Error(), "redirects are refused") {
		t.Fatalf("redirect: %v", err)
	}
}
