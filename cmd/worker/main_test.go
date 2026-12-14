package main

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// TestWorker_CoordinatorTransport: the real worker agent registers over TLS against the configured
// CA (control); a 307 answer to register is not followed (the target sees nothing); https without a
// CA file and http with one are refused; http without a CA leaves the default transport untouched.
func TestWorker_CoordinatorTransport(t *testing.T) {
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })

	dir, now := t.TempDir(), time.Now()
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	c, k := ca.Server(t, now, "127.0.0.1")
	srvF := pkitest.Write(t, dir, "server", c, k)
	tlsCfg, err := pki.ServerTLSConfig(srvF.Cert, srvF.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	var targetHits atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetHits.Add(1) }))
	defer target.Close()
	var registers atomic.Int64
	var redirect atomic.Bool
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/workers/register" {
			registers.Add(1)
			if redirect.Load() {
				http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
				return
			}
		}
		w.WriteHeader(http.StatusServiceUnavailable) // keep the agent retrying, nothing more
	}))
	srv.TLS = tlsCfg
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()

	runAgent := func() {
		cfg := &config.WorkerConfig{WorkerID: "w-tls", CoordinatorURL: srv.URL, CAFile: caF.Cert, TotalSlots: 1, HeartbeatInterval: time.Second}
		if err := useCoordinatorTransport(cfg); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
		defer cancel()
		_ = worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx)
	}
	runAgent()
	if registers.Load() == 0 {
		t.Fatal("control: the agent never reached register over TLS")
	}
	http.DefaultTransport = orig
	redirect.Store(true)
	before := registers.Load()
	runAgent()
	if registers.Load() == before {
		t.Fatal("the agent never sent register in the redirect run")
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target received %d requests", targetHits.Load())
	}

	for _, tc := range []struct{ url, ca, want string }{
		{srv.URL, "", "MINICLOUD_CA_FILE"},
		{"http://127.0.0.1:8080", caF.Cert, "not https"},
	} {
		http.DefaultTransport = orig
		err := useCoordinatorTransport(&config.WorkerConfig{CoordinatorURL: tc.url, CAFile: tc.ca})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %q: err = %v, want %q", tc.url, tc.ca, err, tc.want)
		}
	}
	http.DefaultTransport = orig
	if err := useCoordinatorTransport(&config.WorkerConfig{CoordinatorURL: "http://127.0.0.1:8080"}); err != nil || http.DefaultTransport != orig {
		t.Fatalf("http without CA changed the transport (err %v)", err)
	}
}
