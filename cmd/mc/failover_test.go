package main

import (
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
)

// TestMC_CoordinatorURLList (ADR-0028 RA-6): with URL 1 refusing, every kind of mc command
// (job read, submit through --coordinator-url, admin) reaches URL 2 once; an invalid list is refused
// before anything is sent.
func TestMC_CoordinatorURLList(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	c, k := ca.Server(t, now, "127.0.0.1")
	srvF := pkitest.Write(t, dir, "server", c, k)
	cfg, err := pki.ServerTLSConfig(srvF.Cert, srvF.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.Method+" "+r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/jobs":
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"job_id":"job_1","state":"QUEUED"}`)
		case "/v1/workers":
			io.WriteString(w, `{"workers":[]}`)
		default:
			io.WriteString(w, `{"clients":[]}`)
		}
	}))
	srv.TLS = cfg
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := "https://" + ln.Addr().String()
	ln.Close()
	list := refused + ", " + srv.URL

	t.Setenv("MINICLOUD_CA_FILE", caF.Cert)
	t.Setenv("MINICLOUD_COORDINATOR_URL", list)
	_, errBuf := setupTestIO(t)
	handleWorkers(nil)
	handleAdmin([]string{"client", "list"})
	t.Setenv("MINICLOUD_COORDINATOR_URL", "http://127.0.0.1:1") // the flag must win
	handleSubmit([]string{"--task", "echo", "--coordinator-url", list})
	if errBuf.Len() != 0 {
		t.Fatalf("stderr: %s", errBuf)
	}
	get := func(k string) int { mu.Lock(); defer mu.Unlock(); return hits[k] }
	for _, want := range []string{"GET /v1/workers", "GET /v1/admin/clients", "POST /v1/jobs"} {
		if n := get(want); n != 1 {
			t.Errorf("%s reached URL 2 %d times, want 1", want, n)
		}
	}

	t.Setenv("MINICLOUD_COORDINATOR_URL", srv.URL+","+srv.URL)
	_, errBuf = setupTestIO(t)
	handleWorkers(nil)
	if n := get("GET /v1/workers"); !strings.Contains(errBuf.String(), "repeats") || n != 1 {
		t.Fatalf("repeated URL: stderr %q, workers hits %d", errBuf, n)
	}
}
