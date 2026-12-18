package faultinject_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest"
)

type tlsRealEnv struct {
	*realEnv
	dir         string
	pkiDir      string
	caFile      string
	adminFile   string
	adminTok    string
	adminClient *http.Client
}

func newTLSRealEnv(t *testing.T) *tlsRealEnv {
	t.Helper()
	base := newRealEnv(t)
	base.url = "https://" + base.addr
	dir := t.TempDir()
	pkiDir := filepath.Join(dir, "pki")
	if err := os.MkdirAll(pkiDir, 0o700); err != nil {
		t.Fatalf("mkdir pki: %v", err)
	}
	e := &tlsRealEnv{
		realEnv: base,
		dir:     dir,
		pkiDir:  pkiDir,
		caFile:  filepath.Join(pkiDir, "ca.crt"),
	}

	coordBin := filepath.Join(e.bin, "coordinator")
	env := e.coordEnv(realGrace)
	e.mustRun("ca init", env, coordBin, "ca", "init")
	e.mustRun("ca issue-server", env, coordBin, "ca", "issue-server", "--host", "127.0.0.1")
	adminTok := strings.TrimSpace(e.mustRun("admin bootstrap", env, coordBin, "admin", "bootstrap"))
	e.adminTok = adminTok
	base.bearer = adminTok
	e.adminFile = filepath.Join(dir, "admin.token")
	if err := os.WriteFile(e.adminFile, []byte(adminTok+"\n"), 0o600); err != nil {
		t.Fatalf("write admin token: %v", err)
	}

	rt, err := pki.ClientTransport(e.url, e.caFile)
	if err != nil {
		t.Fatalf("client transport: %v", err)
	}
	e.adminClient = &http.Client{Transport: rt, Timeout: 5 * time.Second}
	base.client = e.adminClient
	return e
}

func (e *tlsRealEnv) coordEnv(grace time.Duration) []string {
	env := sectest.CoordinatorEnv(e.addr, e.pg.SchemaURL, realLease, grace)
	return append(env,
		"MINICLOUD_AUTH_MODE=on",
		"MINICLOUD_TLS_CERT_FILE="+filepath.Join(e.pkiDir, "server.crt"),
		"MINICLOUD_TLS_KEY_FILE="+filepath.Join(e.pkiDir, "server.key"),
		"MINICLOUD_TLS_CLIENT_CA_FILE="+e.caFile,
		"MINICLOUD_CA_KEY_FILE="+filepath.Join(e.pkiDir, "ca.key"),
	)
}

func (e *tlsRealEnv) mcEnv() []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"MINICLOUD_COORDINATOR_URL=" + e.url,
		"MINICLOUD_CA_FILE=" + e.caFile,
		"MINICLOUD_TOKEN=",
		"MINICLOUD_TOKEN_FILE=" + e.adminFile,
	}
}

func (e *tlsRealEnv) mustRun(what string, env []string, bin string, args ...string) string {
	e.t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}, env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		e.t.Fatalf("%s: %v\nstdout: %s\nstderr: %s", what, err, redact(out.String(), e.pg.SchemaURL), redact(errb.String(), e.pg.SchemaURL))
	}
	return out.String()
}

func (e *tlsRealEnv) startCoordinator(grace time.Duration) *sectest.Proc {
	e.t.Helper()
	p := sectest.StartProc(e.t, "coordinator", filepath.Join(e.bin, "coordinator"), e.coordEnv(grace))
	if !sectest.WaitFor(15*time.Second, func() bool {
		resp, err := e.adminClient.Get(e.url + "/readyz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}) {
		e.t.Fatalf("coordinator not ready; output:\n%s", redact(p.Out.String(), e.pg.SchemaURL))
	}
	return p
}

var enrollRe = regexp.MustCompile(`enrolled node ([0-9a-f-]{36}) .*\ncertificate fingerprint (sha256:[0-9a-f]{64})`)

func (e *tlsRealEnv) enrollWorker(id, enrollURL string) string {
	e.t.Helper()
	mcBin := filepath.Join(e.bin, "mc")
	workerBin := filepath.Join(e.bin, "worker")

	tok := strings.TrimSpace(e.mustRun("enroll-token create", e.mcEnv(), mcBin, "admin", "enroll-token", "create"))
	tokFile := filepath.Join(e.dir, "enroll-"+id+".token")
	if err := os.WriteFile(tokFile, []byte(tok), 0o600); err != nil {
		e.t.Fatalf("write enroll token: %v", err)
	}
	stateDir := filepath.Join(e.dir, "node-"+id)
	wEnv := append(sectest.WorkerEnv(id, enrollURL, 1),
		"MINICLOUD_CA_FILE="+e.caFile,
		"MINICLOUD_NODE_STATE_DIR="+stateDir,
	)
	out := e.mustRun("worker enroll "+id, wEnv, workerBin, "enroll", "--token-file", tokFile, "--display-name", "node-"+id)
	m := enrollRe.FindStringSubmatch(out)
	if m == nil {
		e.t.Fatalf("worker enroll output for %s: %q", id, out)
	}
	e.mustRun("node approve "+id, e.mcEnv(), mcBin, "admin", "node", "approve", m[1], "--fingerprint", m[2], "--yes")
	return stateDir
}

func (e *tlsRealEnv) startWorker(id string, slots int, coordURL, stateDir string) *sectest.Proc {
	e.t.Helper()
	env := append(sectest.WorkerEnv(id, coordURL, slots),
		"MINICLOUD_CA_FILE="+e.caFile,
		"MINICLOUD_NODE_STATE_DIR="+stateDir,
	)
	return sectest.StartProc(e.t, "worker-"+id, filepath.Join(e.bin, "worker"), env)
}

func (e *tlsRealEnv) waitWorkerHealthy(id string, timeout time.Duration) {
	e.t.Helper()
	if !sectest.WaitFor(timeout, func() bool {
		w, err := e.reader.Repo.GetWorker(context.Background(), id)
		return err == nil && w.Status == domain.WorkerStatusHealthy
	}) {
		e.t.Fatalf("timed out waiting for worker %s HEALTHY", id)
	}
}

func assertProxyTrafficBeforeAndNoneDuring(t *testing.T, px *sectest.FaultProxy, mode sectest.ProxyMode, fn func()) {
	t.Helper()
	if px.ForwardedChunks.Load() == 0 {
		t.Fatalf("proxy ForwardedChunks = 0 before fault (proxy was bypassed)")
	}
	px.SetMode(mode)
	time.Sleep(10 * time.Millisecond) // let any chunk already past the mode check finish
	beforeFwd := px.ForwardedChunks.Load()
	beforeTry := px.ClientChunks.Load() + px.Accepted.Load()
	fn()
	duringFwd := px.ForwardedChunks.Load()
	if duringFwd != beforeFwd {
		t.Fatalf("proxy ForwardedChunks changed during partition: before=%d during=%d", beforeFwd, duringFwd)
	}
	duringTry := px.ClientChunks.Load() + px.Accepted.Load()
	if duringTry <= beforeTry {
		t.Fatalf("no worker traffic reached the proxy during the fault (before=%d after=%d)", beforeTry, duringTry)
	}
}

// TestFault_TLS_PartitionShort_AttemptSurvives covers ADR-0027 F1 over mTLS: a full partition
// shorter than the lease lets renewals fail and retry without aborting; after healing, attempt 1
// commits with no second attempt and no LEASE_EXPIRED event. The control keeps the partition past
// the sweep and verifies attempt 1 becomes LOST.
func TestFault_TLS_PartitionShort_AttemptSurvives(t *testing.T) {
	for _, tc := range []struct {
		name        string
		keepPastExp bool
	}{
		{"survives short partition", false},
		{"control: partition past sweep loses attempt", true},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			e := newTLSRealEnv(t)
			e.startCoordinator(realGrace)
			px := sectest.NewFaultProxy(t, e.addr)
			pxURL := "https://" + px.Addr()
			sd := e.enrollWorker("w1", pxURL)
			e.startWorker("w1", 1, pxURL, sd)
			e.waitWorkerHealthy("w1", 15*time.Second)

			durMS := 6000
			if tc.keepPastExp {
				durMS = 7000
			}
			job := e.submit("sleep", fmt.Sprintf(`{"duration_ms":%d}`, durMS), 3)
			var initExpiry time.Time
			e.waitJob(job, 15*time.Second, func(j *domain.Job, as []*domain.Attempt) bool {
				if hasRunningOn("w1")(j, as) && as[0].LeaseExpiresAt != nil {
					initExpiry = *as[0].LeaseExpiresAt
					return true
				}
				return false
			}, "attempt 1 running on w1")

			// Fix the partition start just after a renewal so the full 3s lease is ahead (G3).
			if !tc.keepPastExp {
				sectest.WaitFor(5*time.Second, func() bool {
					as := e.attempts(job)
					return len(as) > 0 && as[0].LeaseExpiresAt != nil && as[0].LeaseExpiresAt.After(initExpiry)
				})
			}

			assertProxyTrafficBeforeAndNoneDuring(t, px, sectest.ModeBlackhole, func() {
				if tc.keepPastExp {
					e.waitJob(job, 20*time.Second, func(_ *domain.Job, as []*domain.Attempt) bool {
						return as[0].State == domain.AttemptLost
					}, "attempt 1 swept to LOST")
				} else {
					time.Sleep(1100 * time.Millisecond) // shorter than 3s lease
				}
			})
			px.SetMode(sectest.ModeForward)

			if tc.keepPastExp {
				as := e.attempts(job)
				if as[0].State != domain.AttemptLost {
					t.Fatalf("attempt 1 = %s, want LOST", as[0].State)
				}
				return
			}

			e.waitJob(job, 20*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
				return j.State == domain.StateSucceeded
			}, "job to succeed after short partition")

			as := e.attempts(job)
			if len(as) != 1 || as[0].State != domain.AttemptCompleted {
				t.Fatalf("attempts = %s, want single COMPLETED attempt", summarize(as))
			}
			if n := e.reader.CountEvents(job, domain.JobEventLeaseExpired); n != 0 {
				t.Fatalf("LEASE_EXPIRED events = %d, want 0", n)
			}
			if e.reader.ResultRows(job) != 1 {
				t.Fatalf("result rows = %d, want 1", e.reader.ResultRows(job))
			}
			sectest.CheckInvariants(t, e.reader, []string{job})
		})
	}
}

// TestFault_TLS_PartitionLong_RetryAndLate409 covers ADR-0027 F2 and F2b over mTLS: a long
// partition sweeps attempt 1 LOST and retries on another worker; the healed worker gets 409 and
// aborts (F2) or gets 409 on late delivery when the task finished during the partition (F2b).
func TestFault_TLS_PartitionLong_RetryAndLate409(t *testing.T) {
	t.Run("F2: aborts on 409 renewal", func(t *testing.T) {
		e := newTLSRealEnv(t)
		e.startCoordinator(realGrace)
		px := sectest.NewFaultProxy(t, e.addr)
		pxURL := "https://" + px.Addr()
		sdZ := e.enrollWorker("wz", pxURL)
		sdB := e.enrollWorker("wb", e.url)
		wZ := e.startWorker("wz", 1, pxURL, sdZ)
		e.waitWorkerHealthy("wz", 15*time.Second)

		job := e.submit("sleep", `{"duration_ms":9000}`, 3)
		e.waitJob(job, 15*time.Second, hasRunningOn("wz"), "attempt 1 running on wz")

		assertProxyTrafficBeforeAndNoneDuring(t, px, sectest.ModeBlackhole, func() {
			e.waitJob(job, 25*time.Second, func(_ *domain.Job, as []*domain.Attempt) bool {
				return as[0].State == domain.AttemptLost
			}, "attempt 1 swept to LOST")
		})

		e.startWorker("wb", 1, e.url, sdB)
		px.SetMode(sectest.ModeForward)

		e.waitJob(job, 30*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
			return j.State == domain.StateSucceeded
		}, "job to succeed on wb")

		if !sectest.WaitFor(15*time.Second, func() bool {
			return strings.Contains(wZ.Out.String(), "coordinator declared the attempt lost; aborting task and suppressing the result")
		}) {
			t.Fatalf("wz did not log abort on 409; log:\n%s", wZ.Out.String())
		}

		as := e.attempts(job)
		if len(as) != 2 || as[0].State != domain.AttemptLost || as[1].State != domain.AttemptCompleted {
			t.Fatalf("attempts = %s, want LOST then COMPLETED", summarize(as))
		}
		if e.reader.ResultRows(job) != 1 {
			t.Fatalf("result rows = %d, want 1", e.reader.ResultRows(job))
		}
		if n := e.reader.CountEvents(job, domain.JobEventDiagnosticLateResult); n != 0 {
			t.Fatalf("DIAGNOSTIC_LATE_RESULT = %d, want 0", n)
		}
		sectest.CheckInvariants(t, e.reader, []string{job})
	})

	t.Run("F2b: task finishes during long partition and late result gets 409", func(t *testing.T) {
		e := newTLSRealEnv(t)
		e.startCoordinator(realGrace)
		px := sectest.NewFaultProxy(t, e.addr)
		pxURL := "https://" + px.Addr()
		sdZ := e.enrollWorker("wz", pxURL)
		sdB := e.enrollWorker("wb", e.url)
		wZ := e.startWorker("wz", 1, pxURL, sdZ)
		e.waitWorkerHealthy("wz", 15*time.Second)

		job := e.submit("sleep", `{"duration_ms":1200}`, 3)
		e.waitJob(job, 15*time.Second, hasRunningOn("wz"), "attempt 1 running on wz")

		assertProxyTrafficBeforeAndNoneDuring(t, px, sectest.ModeBlackhole, func() {
			// Wait past both task completion (1.2s) and lease sweep (3s+).
			e.waitJob(job, 25*time.Second, func(_ *domain.Job, as []*domain.Attempt) bool {
				return as[0].State == domain.AttemptLost
			}, "attempt 1 swept to LOST")
		})

		e.startWorker("wb", 1, e.url, sdB)
		px.SetMode(sectest.ModeForward)

		e.waitJob(job, 30*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
			return j.State == domain.StateSucceeded
		}, "job to succeed on wb")

		if !sectest.WaitFor(15*time.Second, func() bool {
			return e.reader.CountEvents(job, domain.JobEventDiagnosticLateResult) == 1
		}) {
			t.Fatalf("expected 1 DIAGNOSTIC_LATE_RESULT event, got %d; wz log:\n%s",
				e.reader.CountEvents(job, domain.JobEventDiagnosticLateResult), wZ.Out.String())
		}

		as := e.attempts(job)
		if len(as) != 2 || as[0].State != domain.AttemptLost || as[1].State != domain.AttemptCompleted {
			t.Fatalf("attempts = %s, want LOST then COMPLETED", summarize(as))
		}
		if e.reader.ResultRows(job) != 1 {
			t.Fatalf("result rows = %d, want 1", e.reader.ResultRows(job))
		}
		if n := e.reader.CountEvents(job, domain.JobEventDiagnosticLateResult); n != 1 {
			t.Fatalf("DIAGNOSTIC_LATE_RESULT = %d, want 1", n)
		}
		sectest.CheckInvariants(t, e.reader, []string{job})
	})

	t.Run("F2b: task finishes during partition and heals before sweep: accepted", func(t *testing.T) {
		e := newTLSRealEnv(t)
		e.startCoordinator(realGrace)
		px := sectest.NewFaultProxy(t, e.addr)
		pxURL := "https://" + px.Addr()
		sdZ := e.enrollWorker("wz", pxURL)
		e.startWorker("wz", 1, pxURL, sdZ)
		e.waitWorkerHealthy("wz", 15*time.Second)

		job := e.submit("sleep", `{"duration_ms":2200}`, 3)
		var initExpiry time.Time
		e.waitJob(job, 15*time.Second, func(j *domain.Job, as []*domain.Attempt) bool {
			if hasRunningOn("wz")(j, as) && as[0].LeaseExpiresAt != nil {
				initExpiry = *as[0].LeaseExpiresAt
				return true
			}
			return false
		}, "attempt 1 running on wz")

		// Start the partition just after a renewal so the full 3s lease is ahead.
		sectest.WaitFor(5*time.Second, func() bool {
			as := e.attempts(job)
			return len(as) > 0 && as[0].LeaseExpiresAt != nil && as[0].LeaseExpiresAt.After(initExpiry)
		})

		assertProxyTrafficBeforeAndNoneDuring(t, px, sectest.ModeBlackhole, func() {
			// Task (~1.2s remaining) finishes during the 1.6s partition, before the 3s lease sweep.
			time.Sleep(1600 * time.Millisecond)
		})
		px.SetMode(sectest.ModeForward)

		e.waitJob(job, 20*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
			return j.State == domain.StateSucceeded
		}, "job to succeed after healing before sweep")

		as := e.attempts(job)
		if len(as) != 1 || as[0].State != domain.AttemptCompleted || as[0].WorkerID != "wz" {
			t.Fatalf("attempts = %s, want single COMPLETED attempt on wz", summarize(as))
		}
		if n := e.reader.CountEvents(job, domain.JobEventLeaseExpired); n != 0 {
			t.Fatalf("LEASE_EXPIRED = %d, want 0", n)
		}
		if n := e.reader.CountEvents(job, domain.JobEventDiagnosticLateResult); n != 0 {
			t.Fatalf("DIAGNOSTIC_LATE_RESULT = %d, want 0", n)
		}
		if e.reader.ResultRows(job) != 1 {
			t.Fatalf("result rows = %d, want 1", e.reader.ResultRows(job))
		}
		sectest.CheckInvariants(t, e.reader, []string{job})
	})

	t.Run("heal before expiry: no second attempt", func(t *testing.T) {
		e := newTLSRealEnv(t)
		e.startCoordinator(realGrace)
		px := sectest.NewFaultProxy(t, e.addr)
		pxURL := "https://" + px.Addr()
		sdZ := e.enrollWorker("wz", pxURL)
		sdB := e.enrollWorker("wb", e.url)
		e.startWorker("wz", 1, pxURL, sdZ)
		e.waitWorkerHealthy("wz", 15*time.Second)

		job := e.submit("sleep", `{"duration_ms":6000}`, 3)
		var initExpiry time.Time
		e.waitJob(job, 15*time.Second, func(j *domain.Job, as []*domain.Attempt) bool {
			if hasRunningOn("wz")(j, as) && as[0].LeaseExpiresAt != nil {
				initExpiry = *as[0].LeaseExpiresAt
				return true
			}
			return false
		}, "attempt 1 running on wz")

		// Start wb after wz holds attempt 1, then partition wz briefly (< 3s lease).
		e.startWorker("wb", 1, e.url, sdB)
		e.waitWorkerHealthy("wb", 15*time.Second)
		sectest.WaitFor(5*time.Second, func() bool {
			as := e.attempts(job)
			return len(as) > 0 && as[0].LeaseExpiresAt != nil && as[0].LeaseExpiresAt.After(initExpiry)
		})

		assertProxyTrafficBeforeAndNoneDuring(t, px, sectest.ModeBlackhole, func() {
			time.Sleep(1100 * time.Millisecond)
		})
		px.SetMode(sectest.ModeForward)

		e.waitJob(job, 20*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
			return j.State == domain.StateSucceeded
		}, "job to succeed with no second attempt")

		as := e.attempts(job)
		if len(as) != 1 || as[0].State != domain.AttemptCompleted || as[0].WorkerID != "wz" {
			t.Fatalf("attempts = %s, want single COMPLETED attempt on wz", summarize(as))
		}
		if n := e.reader.CountEvents(job, domain.JobEventLeaseExpired); n != 0 {
			t.Fatalf("LEASE_EXPIRED = %d, want 0", n)
		}
		if e.reader.ResultRows(job) != 1 {
			t.Fatalf("result rows = %d, want 1", e.reader.ResultRows(job))
		}
		sectest.CheckInvariants(t, e.reader, []string{job})
	})
}

// TestFault_TLS_CoordinatorRestartDuringPartition covers ADR-0027 F3 over mTLS: coordinator is
// killed while the worker is partitioned; healing within startup grace lets attempt 1 commit, while
// healing after startup grace sweeps attempt 1 LOST.
func TestFault_TLS_CoordinatorRestartDuringPartition(t *testing.T) {
	for _, tc := range []struct {
		name      string
		grace     time.Duration
		healAfter bool
	}{
		{"heal within startup grace", 8 * time.Second, false},
		{"control: heal after startup grace", realGrace, true},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			e := newTLSRealEnv(t)
			c1 := e.startCoordinator(tc.grace)
			px := sectest.NewFaultProxy(t, e.addr)
			pxURL := "https://" + px.Addr()
			sd := e.enrollWorker("w1", pxURL)
			e.startWorker("w1", 1, pxURL, sd)
			e.waitWorkerHealthy("w1", 15*time.Second)

			job := e.submit("sleep", `{"duration_ms":5000}`, 3)
			e.waitJob(job, 15*time.Second, hasRunningOn("w1"), "attempt 1 running on w1")

			assertProxyTrafficBeforeAndNoneDuring(t, px, sectest.ModeBlackhole, func() {
				c1.Kill9()
				e.pg.Exec(t, "UPDATE attempts SET lease_expires_at = clock_timestamp() - interval '1 second' WHERE state = 'RUNNING'")
				c2 := e.startCoordinator(tc.grace)
				if tc.healAfter {
					e.waitJob(job, 25*time.Second, func(_ *domain.Job, as []*domain.Attempt) bool {
						return as[0].State == domain.AttemptLost
					}, "attempt 1 swept after grace")
				} else if !sectest.WaitFor(10*time.Second, func() bool {
					return strings.Contains(c2.Out.String(), "held back by grace")
				}) {
					t.Fatalf("coordinator did not hold back expired attempt during grace; log:\n%s", redact(c2.Out.String(), e.pg.SchemaURL))
				}
			})
			px.SetMode(sectest.ModeForward)

			e.waitJob(job, 30*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
				return j.State == domain.StateSucceeded
			}, "job to succeed")

			as := e.attempts(job)
			if tc.healAfter {
				if len(as) != 2 || as[0].State != domain.AttemptLost || as[1].State != domain.AttemptCompleted {
					t.Fatalf("attempts = %s, want LOST then COMPLETED", summarize(as))
				}
			} else {
				if len(as) != 1 || as[0].State != domain.AttemptCompleted {
					t.Fatalf("attempts = %s, want single COMPLETED attempt", summarize(as))
				}
			}
			if e.reader.ResultRows(job) != 1 {
				t.Fatalf("result rows = %d, want 1", e.reader.ResultRows(job))
			}
			sectest.CheckInvariants(t, e.reader, []string{job})
		})
	}
}

// TestFault_TLS_FlappingLink covers ADR-0027 F4 (flapping) over mTLS: up periods long enough for
// one renewal keep the lease and attempt 1 commits with worker HEALTHY; up periods too short for a
// renewal let the attempt be swept LOST.
func TestFault_TLS_FlappingLink(t *testing.T) {
	for _, tc := range []struct {
		name    string
		shortUp bool
		downDur time.Duration
		upDur   time.Duration
		cycles  int
	}{
		{"up periods allow renewal", false, 800 * time.Millisecond, 1600 * time.Millisecond, 3},
		{"control: up periods too short for renewal", true, 2000 * time.Millisecond, 50 * time.Millisecond, 3},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			e := newTLSRealEnv(t)
			e.startCoordinator(realGrace)
			px := sectest.NewFaultProxy(t, e.addr)
			pxURL := "https://" + px.Addr()
			sd := e.enrollWorker("w1", pxURL)
			e.startWorker("w1", 1, pxURL, sd)
			e.waitWorkerHealthy("w1", 15*time.Second)

			job := e.submit("sleep", `{"duration_ms":6500}`, 3)
			e.waitJob(job, 15*time.Second, hasRunningOn("w1"), "attempt 1 running on w1")

			if px.ForwardedChunks.Load() == 0 {
				t.Fatalf("proxy ForwardedChunks = 0 before flapping")
			}

			for i := 0; i < tc.cycles; i++ {
				assertProxyTrafficBeforeAndNoneDuring(t, px, sectest.ModeDrop, func() {
					time.Sleep(tc.downDur)
				})
				px.SetMode(sectest.ModeForward)
				time.Sleep(tc.upDur)
			}

			e.waitJob(job, 30*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
				return j.State == domain.StateSucceeded
			}, "job to succeed")

			as := e.attempts(job)
			if tc.shortUp {
				if len(as) < 2 || as[0].State != domain.AttemptLost {
					t.Fatalf("control: attempts = %s, want attempt 1 LOST", summarize(as))
				}
			} else {
				if len(as) != 1 || as[0].State != domain.AttemptCompleted {
					t.Fatalf("attempts = %s, want single COMPLETED attempt", summarize(as))
				}
				e.waitWorkerHealthy("w1", 15*time.Second)
			}
			if e.reader.ResultRows(job) != 1 {
				t.Fatalf("result rows = %d, want 1", e.reader.ResultRows(job))
			}
			sectest.CheckInvariants(t, e.reader, []string{job})
		})
	}
}

// TestFault_TLS_SlowLink covers ADR-0027 F4 (slow link) over mTLS: 200 ms one-way delay succeeds,
// 1500 ms one-way delay fails cleanly (exceeding the 2 s ReadHeaderTimeout / 5 s ReadTimeout), and
// removing the delay recovers without restarting the worker.
func TestFault_TLS_SlowLink(t *testing.T) {
	e := newTLSRealEnv(t)
	e.startCoordinator(realGrace)
	px := sectest.NewFaultProxy(t, e.addr)
	pxURL := "https://" + px.Addr()
	sd1 := e.enrollWorker("w1", pxURL)
	sd2 := e.enrollWorker("w2", e.url)

	// Phase 1: 200 ms one-way delay succeeds.
	px.SetDelay(200 * time.Millisecond)
	px.SetMode(sectest.ModeDelay)
	w1 := e.startWorker("w1", 1, pxURL, sd1)
	e.waitWorkerHealthy("w1", 20*time.Second)

	job1 := e.submit("echo", `{"message":"slow-ok"}`, 1)
	e.waitJob(job1, 20*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
		return j.State == domain.StateSucceeded
	}, "job1 under 200ms delay")
	w1.Kill9()

	// Phase 2: 1500 ms one-way delay fails cleanly for a new connection (w2).
	px.SetDelay(1500 * time.Millisecond)
	px.SetMode(sectest.ModeDelay)
	w2 := e.startWorker("w2", 1, pxURL, sd2)
	job2 := e.submit("echo", `{"message":"slow-recover"}`, 1)

	// Wait 25s: w2 must fail to register/poll through the 1500ms proxy (exceeds 2s/5s/10s server limits).
	time.Sleep(25 * time.Second)
	if _, err := e.reader.Repo.GetWorker(context.Background(), "w2"); err == nil {
		t.Fatalf("w2 registered despite 1500ms one-way delay")
	}
	if j := e.job(job2); j.State != domain.StateQueued {
		t.Fatalf("job2 state = %s during 1500ms delay, want QUEUED", j.State)
	}
	if !w2.Alive() {
		t.Fatalf("w2 exited during 1500ms delay; log:\n%s", w2.Out.String())
	}

	// Phase 3: delay ends -> w2 recovers and completes job2 without restart.
	px.SetMode(sectest.ModeForward)
	e.waitJob(job2, 20*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
		return j.State == domain.StateSucceeded
	}, "job2 after delay ends")
	e.waitWorkerHealthy("w2", 15*time.Second)
	sectest.CheckInvariants(t, e.reader, []string{job1, job2})
}

// TestFault_TLS_ServerNameChange covers ADR-0027 F5 (certificate part) over mTLS: a worker
// connecting to https://localhost:<port> refuses a server certificate issued only for 127.0.0.1
// (no request reaches a handler); reissuing the server certificate with localhost lets it recover.
func TestFault_TLS_ServerNameChange(t *testing.T) {
	e := newTLSRealEnv(t)
	c1 := e.startCoordinator(realGrace)
	px := sectest.NewFaultProxy(t, e.addr)
	_, port, _ := strings.Cut(px.Addr(), ":")
	localhostURL := "https://localhost:" + port

	// Enroll using 127.0.0.1 (matches initial server cert), then run worker against localhost.
	sd := e.enrollWorker("w1", "https://"+px.Addr())
	w1 := e.startWorker("w1", 1, localhostURL, sd)

	if !sectest.WaitFor(15*time.Second, func() bool {
		out := w1.Out.String()
		return strings.Contains(out, "x509:") || strings.Contains(out, "certificate")
	}) {
		t.Fatalf("worker did not log TLS name verification failure; log:\n%s", w1.Out.String())
	}
	if _, err := e.reader.Repo.GetWorker(context.Background(), "w1"); err == nil {
		t.Fatalf("w1 registered despite mismatched server certificate")
	}

	// Reissue server certificate with both 127.0.0.1 and localhost, then restart coordinator.
	c1.Kill9()
	coordBin := filepath.Join(e.bin, "coordinator")
	e.mustRun("ca reissue-server", e.coordEnv(realGrace), coordBin, "ca", "issue-server", "--host", "127.0.0.1", "--host", "localhost", "--force")
	e.startCoordinator(realGrace)

	e.waitWorkerHealthy("w1", 20*time.Second)
	job := e.submit("echo", `{"message":"renamed"}`, 1)
	e.waitJob(job, 15*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
		return j.State == domain.StateSucceeded
	}, "job after certificate reissue")
	sectest.CheckInvariants(t, e.reader, []string{job})
}

// TestFault_TLS_WorkerFrozen covers ADR-0027 F6 (process part) over mTLS: SIGSTOP shorter than
// the lease lets attempt 1 commit on SIGCONT; SIGSTOP longer than the lease sweeps attempt 1 LOST
// and retries on a second worker.
func TestFault_TLS_WorkerFrozen(t *testing.T) {
	t.Run("frozen shorter than lease commits", func(t *testing.T) {
		e := newTLSRealEnv(t)
		e.startCoordinator(realGrace)
		px := sectest.NewFaultProxy(t, e.addr)
		pxURL := "https://" + px.Addr()
		sd := e.enrollWorker("w1", pxURL)
		w1 := e.startWorker("w1", 1, pxURL, sd)
		t.Cleanup(func() { _ = syscall.Kill(w1.PID, syscall.SIGCONT) })
		e.waitWorkerHealthy("w1", 15*time.Second)

		job := e.submit("sleep", `{"duration_ms":2000}`, 3)
		e.waitJob(job, 15*time.Second, hasRunningOn("w1"), "attempt 1 running on w1")

		if err := syscall.Kill(w1.PID, syscall.SIGSTOP); err != nil {
			t.Fatalf("SIGSTOP: %v", err)
		}
		time.Sleep(1000 * time.Millisecond)
		if err := syscall.Kill(w1.PID, syscall.SIGCONT); err != nil {
			t.Fatalf("SIGCONT: %v", err)
		}

		e.waitJob(job, 20*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
			return j.State == domain.StateSucceeded
		}, "job to succeed after short freeze")

		as := e.attempts(job)
		if len(as) != 1 || as[0].State != domain.AttemptCompleted {
			t.Fatalf("attempts = %s, want single COMPLETED attempt", summarize(as))
		}
		if n := e.reader.CountEvents(job, domain.JobEventLeaseExpired); n != 0 {
			t.Fatalf("LEASE_EXPIRED events = %d, want 0", n)
		}
		sectest.CheckInvariants(t, e.reader, []string{job})
	})

	t.Run("frozen longer than lease is swept and retried", func(t *testing.T) {
		e := newTLSRealEnv(t)
		e.startCoordinator(realGrace)
		px := sectest.NewFaultProxy(t, e.addr)
		pxURL := "https://" + px.Addr()
		sd1 := e.enrollWorker("w1", pxURL)
		sd2 := e.enrollWorker("w2", e.url)
		w1 := e.startWorker("w1", 1, pxURL, sd1)
		t.Cleanup(func() { _ = syscall.Kill(w1.PID, syscall.SIGCONT) })
		e.waitWorkerHealthy("w1", 15*time.Second)

		job := e.submit("sleep", `{"duration_ms":2000}`, 3)
		e.waitJob(job, 15*time.Second, hasRunningOn("w1"), "attempt 1 running on w1")

		if err := syscall.Kill(w1.PID, syscall.SIGSTOP); err != nil {
			t.Fatalf("SIGSTOP: %v", err)
		}
		e.waitJob(job, 25*time.Second, func(_ *domain.Job, as []*domain.Attempt) bool {
			return as[0].State == domain.AttemptLost
		}, "attempt 1 swept while w1 frozen")

		e.startWorker("w2", 1, e.url, sd2)
		_ = syscall.Kill(w1.PID, syscall.SIGCONT)

		e.waitJob(job, 25*time.Second, func(j *domain.Job, _ []*domain.Attempt) bool {
			return j.State == domain.StateSucceeded
		}, "job to succeed on w2")

		as := e.attempts(job)
		if len(as) != 2 || as[0].State != domain.AttemptLost || as[1].State != domain.AttemptCompleted {
			t.Fatalf("attempts = %s, want LOST then COMPLETED", summarize(as))
		}
		if e.reader.ResultRows(job) != 1 {
			t.Fatalf("result rows = %d, want 1", e.reader.ResultRows(job))
		}
		sectest.CheckInvariants(t, e.reader, []string{job})
	})
}
