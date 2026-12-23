package faultinject_test

import (
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest"
)

// TestFault_TLS_URLSwitchDuringJob (ADR-0028 RA-6): a real worker enrolled and started with
// MINICLOUD_COORDINATOR_URL=<proxy>,<coordinator> runs a job through URL 1 (the proxy); URL 1 then
// dies (listener closed, live connections cut). The lease is renewed through URL 2, and the job
// succeeds with one attempt, one result and no LEASE_EXPIRED event.
func TestFault_TLS_URLSwitchDuringJob(t *testing.T) {
	e := newTLSRealEnv(t)
	e.startCoordinator(realGrace)
	px := sectest.NewFaultProxy(t, e.addr)
	list := "https://" + px.Addr() + "," + e.url
	sd := e.enrollWorker("w1", list)
	w := e.startWorker("w1", 1, list, sd)
	e.waitWorkerHealthy("w1", 15*time.Second)

	job := e.submit("sleep", `{"duration_ms":6000}`, 3)
	e.waitJob(job, 15*time.Second, func(j *domain.Job, as []*domain.Attempt) bool {
		return hasRunningOn("w1")(j, as) && as[0].LeaseExpiresAt != nil
	}, "attempt 1 running on w1")
	if px.ForwardedChunks.Load() == 0 {
		t.Fatal("control: no traffic went through URL 1, so the switch proves nothing")
	}

	px.Close()
	switched := time.Now()
	var renewedAt time.Time
	e.waitJob(job, 10*time.Second, func(_ *domain.Job, as []*domain.Attempt) bool {
		// a lease end more than one lease after the switch can only come from a renewal through URL 2
		if as[0].LeaseExpiresAt != nil && as[0].LeaseExpiresAt.After(switched.Add(realLease)) {
			renewedAt = *as[0].LeaseExpiresAt
			return true
		}
		return as[0].State == domain.AttemptCompleted
	}, "lease renewed after URL 1 died")
	if renewedAt.IsZero() {
		t.Fatalf("the attempt completed before any renewal after the switch was seen; log:\n%s", w.Out.String())
	}

	e.waitJob(job, 20*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
		return j.State == domain.StateSucceeded
	}, "job to succeed through URL 2")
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
