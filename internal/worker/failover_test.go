package worker_test

import (
	"context"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// TestFailover_DistrustTwoURLs (ADR-0028 RA-6 with Section 21): with two coordinator URLs, a
// distrusted worker sends nothing to either. Cases: the marker exists before the request; the
// marker appears while URL 1's connection attempt hangs (the request must not then go to URL 2).
// Control: the same hang without a marker moves the request to URL 2.
func TestFailover_DistrustTwoURLs(t *testing.T) {
	old := pki.ConnectAttemptLimit
	pki.ConnectAttemptLimit = 300 * time.Millisecond
	t.Cleanup(func() { pki.ConnectAttemptLimit = old })

	now, dir := time.Now(), t.TempDir()
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	sc, sk := ca.Server(t, now, "127.0.0.1")
	cert, err := tls.X509KeyPair(sc, sk)
	if err != nil {
		t.Fatal(err)
	}
	counting := func(hits *atomic.Int64) string {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv.URL
	}
	// hanging accepts and never answers; onAccept runs at each accepted connection.
	hanging := func(onAccept func()) string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		var conns []net.Conn
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				conns = append(conns, c)
				onAccept()
			}
		}()
		t.Cleanup(func() {
			ln.Close()
			<-done
			for _, c := range conns {
				c.Close()
			}
		})
		return "https://" + ln.Addr().String()
	}

	for _, tc := range []struct {
		name       string
		before     bool // marker written before the request
		duringURL1 bool // marker written when URL 1 accepts the connection
		hangURL1   bool
		wantURL2   int64
	}{
		{name: "marker before the request", before: true},
		{name: "marker during URL 1's connection attempt", duringURL1: true, hangURL1: true},
		{name: "control: no marker, URL 1 hangs", hangURL1: true, wantURL2: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nodeDir := filepath.Join(t.TempDir(), "node")
			if err := os.Mkdir(nodeDir, 0o700); err != nil {
				t.Fatal(err)
			}
			const nodeID = "22222222-2222-4222-8222-222222222222"
			iss, _ := pki.NewIssuer(ca.CertPEM, ca.KeyPEM, now)
			key, csr, _ := pki.NewNodeKey(nodeID)
			nc, err := iss.IssueNode(csr, nodeID, now)
			if err != nil {
				t.Fatal(err)
			}
			pkitest.Write(t, nodeDir, "node", nc.PEM, key)
			mark := func() { dtWrite(t, nodeDir, worker.DistrustMarkerFile, []byte("ab 2026-12-23T10:00:00Z ra6\n")) }

			var hits1, hits2 atomic.Int64
			url1 := counting(&hits1)
			if tc.hangURL1 {
				url1 = hanging(func() {
					if tc.duringURL1 {
						mark()
					}
				})
			}
			url2 := counting(&hits2)
			cfg := &config.WorkerConfig{WorkerID: "w1", CoordinatorURL: url1 + "," + url2, CAFile: caF.Cert,
				NodeStateDir: nodeDir, TotalSlots: 1, HeartbeatInterval: time.Second}
			a := worker.NewAgent(cfg, executor.NewRegistry())
			if err := worker.SetupTLSForTest(a); err != nil {
				t.Fatalf("TLS setup: %v", err)
			}
			worker.SetMarkerDirForTest(a, nodeDir)
			if tc.before {
				mark()
			}
			err = worker.RegisterForTest(context.Background(), a)
			if tc.wantURL2 == 0 {
				if err == nil || !strings.Contains(err.Error(), "distrusted") {
					t.Fatalf("register = %v, want the distrusted refusal", err)
				}
				if err := worker.SendHeartbeatForTest(context.Background(), a); err == nil {
					t.Fatal("heartbeat succeeded after the marker")
				}
			}
			if hits1.Load() != 0 || hits2.Load() != tc.wantURL2 {
				t.Fatalf("URL 1 hits %d, URL 2 hits %d; want 0 and %d", hits1.Load(), hits2.Load(), tc.wantURL2)
			}
		})
	}
}
