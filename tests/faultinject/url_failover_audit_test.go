package faultinject_test

import (
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest"
)

// TestFault_TLS_URLSwitchThreeURLsDefaultSettings (audit item 4): with the default lease (30 s)
// and default 3 s ConnectAttemptLimit, a worker configured with three URLs (URL 1 proxy, URL 2
// hanging dead blackhole, URL 3 coordinator) keeps its lease when URL 1 dies mid-job, skips URL 2
// within 3 s, renews through URL 3, and completes with one attempt and zero LEASE_EXPIRED events.
func TestFault_TLS_URLSwitchThreeURLsDefaultSettings(t *testing.T) {
	e := newTLSRealEnv(t)
	const defaultLease = 30 * time.Second
	env := sectest.CoordinatorEnv(e.addr, e.pg.SchemaURL, defaultLease, defaultLease)
	env = append(env,
		"MINICLOUD_AUTH_MODE=on",
		"MINICLOUD_TLS_CERT_FILE="+filepath.Join(e.pkiDir, "server.crt"),
		"MINICLOUD_TLS_KEY_FILE="+filepath.Join(e.pkiDir, "server.key"),
		"MINICLOUD_TLS_CLIENT_CA_FILE="+e.caFile,
		"MINICLOUD_CA_KEY_FILE="+filepath.Join(e.pkiDir, "ca.key"),
	)
	p := sectest.StartProc(t, "coordinator", filepath.Join(e.bin, "coordinator"), env)
	if !sectest.WaitFor(15*time.Second, func() bool {
		resp, err := e.adminClient.Get(e.url + "/readyz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}) {
		t.Fatalf("coordinator not ready; output:\n%s", redact(p.Out.String(), e.pg.SchemaURL))
	}

	px := sectest.NewFaultProxy(t, e.addr)
	// URL 2: hanging blackhole listener (accepts TCP, never answers TLS).
	hangLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hangLn.Close() })
	go func() {
		for {
			c, err := hangLn.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()

	list := "https://" + px.Addr() + ",https://" + hangLn.Addr().String() + "," + e.url
	sd := e.enrollWorker("w1", list)
	w := e.startWorker("w1", 1, list, sd)
	e.waitWorkerHealthy("w1", 15*time.Second)

	// Sleep 10 s (max allowed for sleep) with default 30 s lease and 1 s heartbeat:
	// when URL 1 dies mid-job, heartbeat/result skips hanging URL 2 (3 s) and reaches URL 3
	// well within the 30 s lease, completing with one attempt and zero LEASE_EXPIRED events.
	job := e.submit("sleep", `{"duration_ms":10000}`, 3)
	e.waitJob(job, 15*time.Second, func(j *domain.Job, as []*domain.Attempt) bool {
		return hasRunningOn("w1")(j, as) && as[0].LeaseExpiresAt != nil
	}, "attempt 1 running on w1")
	if px.ForwardedChunks.Load() == 0 {
		t.Fatal("control: no traffic went through URL 1")
	}

	px.Close()
	_ = w

	e.waitJob(job, 25*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
		return j.State == domain.StateSucceeded
	}, "job to succeed through URL 3")
	as := e.attempts(job)
	if len(as) != 1 || as[0].State != domain.AttemptCompleted {
		t.Fatalf("attempts = %s, want one COMPLETED attempt", summarize(as))
	}
	if n := e.reader.CountEvents(job, domain.JobEventLeaseExpired); n != 0 {
		t.Fatalf("LEASE_EXPIRED events = %d, want 0", n)
	}
	if e.reader.ResultRows(job) != 1 {
		t.Fatalf("result rows = %d, want 1", e.reader.ResultRows(job))
	}
	sectest.CheckInvariants(t, e.reader, []string{job})
}
