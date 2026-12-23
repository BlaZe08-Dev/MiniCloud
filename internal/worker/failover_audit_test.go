package worker_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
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

// TestFailover_Audit_DistrustDuringCertRenewal (audit item 5): when a worker with two URLs is
// distrusted while URL 1 hangs during certificate renewal, nothing reaches URL 2.
func TestFailover_Audit_DistrustDuringCertRenewal(t *testing.T) {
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

	nodeDir := filepath.Join(t.TempDir(), "node")
	if err := os.Mkdir(nodeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	const nodeID = "33333333-3333-4333-8333-333333333333"
	iss, _ := pki.NewIssuer(ca.CertPEM, ca.KeyPEM, now)
	key, csr, _ := pki.NewNodeKey(nodeID)
	nc, err := iss.IssueNode(csr, nodeID, now)
	if err != nil {
		t.Fatal(err)
	}
	pkitest.Write(t, nodeDir, "node", nc.PEM, key)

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
			dtWrite(t, nodeDir, worker.DistrustMarkerFile, []byte("ab 2026-12-23T10:00:00Z ra6-renew\n"))
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		<-done
		for _, c := range conns {
			c.Close()
		}
	})

	var hits2 atomic.Int64
	srv2 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits2.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	srv2.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv2.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv2.StartTLS()
	t.Cleanup(srv2.Close)

	cfg := &config.WorkerConfig{
		WorkerID: "w1", CoordinatorURL: "https://" + ln.Addr().String() + "," + srv2.URL,
		CAFile: caF.Cert, NodeStateDir: nodeDir, TotalSlots: 1, HeartbeatInterval: time.Second,
	}
	a := worker.NewAgent(cfg, executor.NewRegistry())
	if err := worker.SetupTLSForTest(a); err != nil {
		t.Fatalf("TLS setup: %v", err)
	}
	worker.SetMarkerDirForTest(a, nodeDir)

	err = worker.RenewNodeCertForTest(context.Background(), a)
	if err == nil || !strings.Contains(err.Error(), "distrusted") {
		t.Fatalf("RenewNodeCert = %v, want distrusted error", err)
	}
	if hits2.Load() != 0 {
		t.Fatalf("URL 2 received %d requests after distrust during renewal, want 0", hits2.Load())
	}
}

// TestFailover_Audit_EnrollOneTimeToken (audit item 7): enrolling with a URL list where URL 1
// fails before TLS/connection does not use up the one-time token; URL 2 receives it once and
// enrollment succeeds.
func TestFailover_Audit_EnrollOneTimeToken(t *testing.T) {
	now, dir := time.Now(), t.TempDir()
	ca, other := pkitest.NewCA(t, now), pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	goodCert, goodKey := ca.Server(t, now, "127.0.0.1")
	badCert, badKey := other.Server(t, now, "127.0.0.1")
	iss, _ := pki.NewIssuer(ca.CertPEM, ca.KeyPEM, now)

	const oneTimeToken = "enroll-once-secret"
	var tokenUses atomic.Int64
	var url1Hits atomic.Int64

	// URL 1: wrong CA (never gets HTTP request).
	c1, _ := tls.X509KeyPair(badCert, badKey)
	srv1 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		url1Hits.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))
	srv1.TLS = &tls.Config{Certificates: []tls.Certificate{c1}}
	srv1.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv1.StartTLS()
	t.Cleanup(srv1.Close)

	// URL 2: real CA, enforces one-time token.
	c2, _ := tls.X509KeyPair(goodCert, goodKey)
	srv2 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Token  string `json:"token"`
			NodeID string `json:"node_id"`
			CSR    string `json:"csr"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Token != oneTimeToken || tokenUses.Add(1) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		nc, err := iss.IssueNode([]byte(req.CSR), req.NodeID, now)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"certificate":        string(nc.PEM),
			"fingerprint_sha256": pki.Fingerprint(nc.PEM),
		})
	}))
	srv2.TLS = &tls.Config{Certificates: []tls.Certificate{c2}}
	srv2.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv2.StartTLS()
	t.Cleanup(srv2.Close)

	nodeDir := filepath.Join(t.TempDir(), "node")
	if err := os.Mkdir(nodeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.WorkerConfig{
		CoordinatorURL: srv1.URL + "," + srv2.URL,
		CAFile:         caF.Cert,
		NodeStateDir:   nodeDir,
	}
	nodeID, fp, err := worker.Enroll(context.Background(), cfg, oneTimeToken, "w-audit", false)
	if err != nil {
		t.Fatalf("Enroll failed: %v", err)
	}
	if nodeID == "" || fp == "" {
		t.Fatalf("empty nodeID=%q or fp=%q", nodeID, fp)
	}
	if url1Hits.Load() != 0 {
		t.Fatalf("URL 1 got %d requests, want 0", url1Hits.Load())
	}
	if tokenUses.Load() != 1 {
		t.Fatalf("tokenUses = %d, want 1", tokenUses.Load())
	}
}
