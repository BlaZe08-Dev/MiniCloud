package postgres_test

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// TestAudit_V23g_OrderAndRelease covers Attack 2: z1 < z2 < z3 behind B blocked demand jobs.
// When z1 is locked by another transaction, z2 is taken; after z1 is released, z1 is taken next (not z3).
func TestAudit_V23g_OrderAndRelease(t *testing.T) {
	for _, path := range []string{"fifo_pull", "pass"} {
		t.Run(path, func(t *testing.T) {
			x := newHOL(t, 50)
			x.worker("w_1", "sleep")
			x.blocked(50, false)
			for _, id := range []string{"j_z1", "j_z2", "j_z3"} {
				x.submit(id, "sleep", nil)
			}

			holder, err := x.pool.Begin(x.ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = holder.Rollback(x.ctx) }()
			if _, err := holder.Exec(x.ctx, `SELECT id FROM jobs WHERE id = 'j_z1' FOR UPDATE`); err != nil {
				t.Fatal(err)
			}

			take := func() string {
				if path == "pass" {
					if _, err := x.repo.AssignQueuedJobs(x.ctx, x.params()); err != nil {
						t.Fatalf("AssignQueuedJobs: %v", err)
					}
					return holClaimed(x, func() (string, error) {
						c, err := x.repo.ClaimForPoll(x.ctx, "w_1", x.opts(false))
						if err != nil {
							return "", err
						}
						return c.Job.ID, nil
					})
				}
				return holClaimed(x, func() (string, error) {
					j, _, err := x.repo.DispatchNextJob(x.ctx, "w_1")
					if err != nil {
						return "", err
					}
					return j.ID, nil
				})
			}

			if got := take(); got != "j_z2" {
				t.Fatalf("while j_z1 locked: got %q, want j_z2", got)
			}
			if err := holder.Rollback(x.ctx); err != nil {
				t.Fatal(err)
			}
			if got := take(); got != "j_z1" {
				t.Fatalf("after j_z1 released: got %q, want j_z1", got)
			}
			if got := take(); got != "j_z3" {
				t.Fatalf("third take: got %q, want j_z3", got)
			}
		})
	}
}

// TestAudit_V23g_PassSkipLockedTriggerEdge covers Attack 3:
// passCandidateSQL uses FOR UPDATE OF j SKIP LOCKED. With K = B-1, B, B+1 and 0, 1, 2 locked
// blocked demand rows, LIMIT applies after SKIP LOCKED, so j_zero is never stalled.
func TestAudit_V23g_PassSkipLockedTriggerEdge(t *testing.T) {
	const b = 50
	for _, k := range []int{b - 1, b, b + 1} {
		for _, locked := range []int{0, 1, 2} {
			t.Run(fmt.Sprintf("K=%d_locked=%d", k, locked), func(t *testing.T) {
				x := newHOL(t, b)
				x.worker("w_1", "sleep")
				x.blocked(k, false)
				x.submit("j_zero", "sleep", nil)

				if locked > 0 {
					holder, err := x.pool.Begin(x.ctx)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = holder.Rollback(x.ctx) }()
					if _, err := holder.Exec(x.ctx, `SELECT id FROM jobs WHERE id LIKE 'j_mem_%' ORDER BY created_at ASC, id ASC LIMIT $1 FOR UPDATE`, locked); err != nil {
						t.Fatal(err)
					}
				}

				x.tr.Reset()
				res, err := x.repo.AssignQueuedJobs(x.ctx, x.params())
				if err != nil {
					t.Fatalf("AssignQueuedJobs: %v", err)
				}
				if x.assigned("j_zero") == nil {
					t.Fatalf("j_zero was NOT reserved (CandidatesRead=%d, Reserved=%d, backfills=%d)",
						res.CandidatesRead["sleep"], res.Reserved, x.backfills())
				}
				// Backfill fires iff unlocked blocked rows >= b (i.e. k - locked >= b).
				wantBackfills := 0
				if k-locked >= b {
					wantBackfills = 1
				}
				if got := x.backfills(); got != wantBackfills {
					t.Fatalf("backfills=%d, want %d (CandidatesRead=%d)", got, wantBackfills, res.CandidatesRead["sleep"])
				}
			})
		}
	}
}

// TestAudit_V23g_NodeLockTimeoutBeforeBackfill covers Attack 4:
// A demand job first in the claim-scan window locks the worker's node; if another tx holds that
// node lock past sweepLockTimeout, claimScanTx returns ErrNoQueuedJobs before any backfill read.
func TestAudit_V23g_NodeLockTimeoutBeforeBackfill(t *testing.T) {
	x := newHOL(t, 50)
	x.worker("w_1", "sleep")
	x.blocked(50, false)
	x.submit("j_zero", "sleep", nil)

	holder, err := x.pool.Begin(x.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(x.ctx) }()
	if _, err := holder.Exec(x.ctx, `SELECT id FROM nodes WHERE id = $1 FOR UPDATE`, x.node); err != nil {
		t.Fatal(err)
	}

	x.tr.Reset()
	_, _, err = x.repo.DispatchNextJob(x.ctx, "w_1")
	if !errors.Is(err, domain.ErrNoQueuedJobs) {
		t.Fatalf("DispatchNextJob with locked node: %v, want ErrNoQueuedJobs", err)
	}
	if got := x.backfills(); got != 0 {
		t.Fatalf("backfills=%d when node lock timed out, want 0", got)
	}
}

// TestAudit_V23g_CoordinatorRepeatsAndDrain covers Attack 5:
// CandidatesRead counts only the first read. A pass whose reservation came from the backfill
// satisfies repeatsAfter (Reserved > 0 && CandidatesRead >= B), drains 30 zero-demand jobs in
// 30 passes (1 per pass), and stops cleanly (Reserved == 0) on pass 31 without looping forever.
func TestAudit_V23g_CoordinatorRepeatsAndDrain(t *testing.T) {
	const b = 50
	const zeroCount = 30
	x := newHOL(t, b)
	x.slots = 12
	for _, w := range []string{"w_1", "w_2", "w_3"} {
		x.worker(w, "sleep")
	}
	x.blocked(b, false)
	for i := 0; i < zeroCount; i++ {
		x.submit(fmt.Sprintf("j_z%02d", i), "sleep", nil)
	}

	workers := []string{"w_1", "w_2", "w_3"}
	passes := 0
	claimed := 0
	for {
		res, err := x.repo.AssignQueuedJobs(x.ctx, x.params())
		if err != nil {
			t.Fatalf("pass %d: %v", passes+1, err)
		}
		passes++
		// Mirror coordinator repeatsAfter(res, b):
		repeat := !res.Skipped && res.Reserved > 0 && res.CandidatesRead["sleep"] >= b
		if !repeat {
			break
		}
		// Workers poll and claim their reservations (and finish/free slots if needed, 3*12=36 slots > 30).
		// FLAKY-6: workers heartbeat as real ones do; with only the setup heartbeat a run longer than
		// WorkerTimeout (10 s, real clock) made every worker ineligible and stopped the drain early.
		for _, w := range workers {
			if _, err := x.repo.RecordHeartbeat(x.ctx, w, 0); err != nil {
				t.Fatalf("RecordHeartbeat %s: %v", w, err)
			}
			c, err := x.repo.ClaimForPoll(x.ctx, w, x.opts(false))
			if err == nil && c != nil {
				claimed++
			} else if err != nil && !errors.Is(err, domain.ErrNoQueuedJobs) {
				t.Fatalf("pass %d: ClaimForPoll %s: %v", passes, w, err)
			}
		}
		if passes > zeroCount+5 {
			t.Fatalf("looped too many passes (%d)", passes)
		}
	}
	if claimed != zeroCount {
		t.Fatalf("claimed=%d, want %d", claimed, zeroCount)
	}
	// 30 passes to reserve 1 job each, plus 1 final pass with Reserved=0 that stops repeating = 31 passes.
	if passes != zeroCount+1 {
		t.Fatalf("passes=%d, want %d (1 reservation per pass + 1 terminating pass)", passes, zeroCount+1)
	}
}

// TestAudit_V23g_PassBackfillLockHold covers Attack 6:
// While a pass transaction holds FOR UPDATE locks from passBackfillSQL on zero-demand rows,
// a concurrent fifo_pull poll skips those rows and returns ErrNoQueuedJobs.
func TestAudit_V23g_PassBackfillLockHold(t *testing.T) {
	x := newHOL(t, 50)
	x.worker("w_1", "sleep")
	x.blocked(50, false)
	x.submit("j_z1", "sleep", nil)

	// Simulate an open pass transaction holding FOR UPDATE SKIP LOCKED on the backfill row(s).
	passTx, err := x.pool.Begin(x.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = passTx.Rollback(x.ctx) }()
	rows, err := passTx.Query(x.ctx, `
		SELECT j.id FROM jobs j
		WHERE j.task_type = 'sleep' AND j.assigned_worker_id IS NULL AND j.assignment_lapses < 3
		  AND j.state = 'QUEUED'
		  AND j.req_memory_mb IS NULL AND j.req_os IS NULL AND j.req_arch IS NULL
		ORDER BY j.created_at ASC, j.id ASC
		LIMIT 50
		FOR UPDATE OF j SKIP LOCKED`)
	if err != nil {
		t.Fatal(err)
	}
	var lockedCount int
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		lockedCount++
	}
	rows.Close()
	if lockedCount != 1 {
		t.Fatalf("lockedCount=%d, want 1", lockedCount)
	}

	if _, _, err := x.repo.DispatchNextJob(x.ctx, "w_1"); !errors.Is(err, domain.ErrNoQueuedJobs) {
		t.Fatalf("DispatchNextJob during pass backfill lock hold: %v, want ErrNoQueuedJobs", err)
	}
}

// TestAudit_V23g_LapseArmParity covers Attack 8 (PostgreSQL side of K=B, B+1 on lapse arm).
func TestAudit_V23g_LapseArmParity(t *testing.T) {
	const b = 50
	for _, k := range []int{b, b + 1} {
		t.Run(fmt.Sprintf("K=%d", k), func(t *testing.T) {
			x := newHOL(t, b)
			x.worker("w_1", "sleep")
			x.blocked(k, false)
			x.submit("j_zero", "sleep", nil)
			if _, err := x.pool.Exec(x.ctx, `UPDATE jobs SET assignment_lapses = 3`); err != nil {
				t.Fatal(err)
			}
			c, err := x.repo.ClaimForPoll(x.ctx, "w_1", x.opts(false))
			if err != nil {
				t.Fatalf("ClaimForPoll: %v", err)
			}
			if c.Job.ID != "j_zero" || c.FallbackReason != domain.FallbackReasonLapses {
				t.Fatalf("got (%q, %q), want (j_zero, lapses)", c.Job.ID, c.FallbackReason)
			}
		})
	}
}

// TestAudit_V23g_LifecycleAndGuards covers Attack 9:
// worker not present, cancelled job, leased job, lapse budget exhausted on pass, and full
// accept -> heartbeat -> complete lifecycle of a backfilled job.
func TestAudit_V23g_LifecycleAndGuards(t *testing.T) {
	t.Run("worker_not_found", func(t *testing.T) {
		x := newHOL(t, 50)
		x.blocked(50, false)
		x.submit("j_zero", "sleep", nil)
		if _, _, err := x.repo.DispatchNextJob(x.ctx, "w_missing"); !errors.Is(err, domain.ErrWorkerNotFound) {
			t.Fatalf("DispatchNextJob: %v, want ErrWorkerNotFound", err)
		}
		if _, err := x.repo.ClaimForPoll(x.ctx, "w_missing", x.opts(false)); !errors.Is(err, domain.ErrWorkerNotFound) {
			t.Fatalf("ClaimForPoll: %v, want ErrWorkerNotFound", err)
		}
	})

	t.Run("cancelled_and_leased_not_claimed", func(t *testing.T) {
		x := newHOL(t, 50)
		x.worker("w_1", "sleep")
		x.blocked(50, false)
		x.submit("j_cancelled", "sleep", nil)
		x.submit("j_leased", "sleep", nil)
		if _, err := x.pool.Exec(x.ctx, `UPDATE jobs SET state = 'CANCELLED' WHERE id = 'j_cancelled'`); err != nil {
			t.Fatal(err)
		}
		if _, err := x.pool.Exec(x.ctx, `UPDATE jobs SET state = 'RUNNING' WHERE id = 'j_leased'`); err != nil {
			t.Fatal(err)
		}
		x.tr.Reset()
		if _, _, err := x.repo.DispatchNextJob(x.ctx, "w_1"); !errors.Is(err, domain.ErrNoQueuedJobs) {
			t.Fatalf("DispatchNextJob: %v, want ErrNoQueuedJobs", err)
		}
		if got := x.backfills(); got != 1 {
			t.Fatalf("backfills=%d, want 1", got)
		}
	})

	t.Run("pass_respects_max_lapses", func(t *testing.T) {
		x := newHOL(t, 50)
		x.worker("w_1", "sleep")
		x.blocked(50, false)
		x.submit("j_lapsed", "sleep", nil)
		if _, err := x.pool.Exec(x.ctx, `UPDATE jobs SET assignment_lapses = 3 WHERE id = 'j_lapsed'`); err != nil {
			t.Fatal(err)
		}
		if _, err := x.repo.AssignQueuedJobs(x.ctx, x.params()); err != nil {
			t.Fatal(err)
		}
		if x.assigned("j_lapsed") != nil {
			t.Fatal("pass reserved j_lapsed even though assignment_lapses >= MaxLapses")
		}
	})

	t.Run("full_lifecycle_accept_heartbeat_complete", func(t *testing.T) {
		x := newHOL(t, 50)
		x.worker("w_1", "sleep")
		x.blocked(50, false)
		x.submit("j_zero", "sleep", nil)

		if _, err := x.repo.AssignQueuedJobs(x.ctx, x.params()); err != nil {
			t.Fatalf("AssignQueuedJobs: %v", err)
		}
		c, err := x.repo.ClaimForPoll(x.ctx, "w_1", x.opts(false))
		if err != nil || c.Job.ID != "j_zero" {
			t.Fatalf("ClaimForPoll: (%v, %v), want j_zero", c, err)
		}
		if _, err := x.repo.RenewLease(x.ctx, c.Job.ID, c.Attempt.ID, c.Attempt.LeaseToken, "w_1"); err != nil {
			t.Fatalf("RenewLease: %v", err)
		}
		if _, err := x.repo.CommitAttempt(x.ctx, c.Job.ID, c.Attempt.ID, c.Attempt.LeaseToken, "w_1",
			domain.AttemptOutcome{ExitCode: 0, Output: "ok"}, nil); err != nil {
			t.Fatalf("CommitAttempt: %v", err)
		}
		got, err := x.repo.GetJob(x.ctx, "j_zero")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != domain.StateSucceeded {
			t.Fatalf("job state=%q, want SUCCEEDED", got.State)
		}
	})
}

// TestAudit_V23g_HealthyAndExactB covers Attack 10:
// - exact B blocked jobs with nothing behind: backfill runs (1) and finds nothing;
// - B-1 blocked jobs with nothing behind: backfill does not run (0);
// - healthy cases (empty queue, short queue, claimable job in first window): 0 backfill reads.
func TestAudit_V23g_HealthyAndExactB(t *testing.T) {
	t.Run("exact_B_vs_B_minus_1_nothing_behind", func(t *testing.T) {
		for _, k := range []int{49, 50} {
			want := 0
			if k == 50 {
				want = 1
			}
			for _, path := range holPaths {
				t.Run(fmt.Sprintf("%s/K=%d", path.name, k), func(t *testing.T) {
					x := newHOL(t, 50)
					x.worker("w_1", "sleep")
					x.blocked(k, false)
					x.tr.Reset()
					if got := path.claim(x, "w_1"); got != "" {
						t.Fatalf("claimed %q, want nothing", got)
					}
					if got := x.backfills(); got != want {
						t.Fatalf("backfills=%d, want %d", got, want)
					}
				})
			}
		}
	})

	t.Run("healthy_cases_zero_backfills", func(t *testing.T) {
		// 1. Empty queue
		x := newHOL(t, 50)
		x.worker("w_1", "sleep")
		x.tr.Reset()
		if _, err := x.repo.AssignQueuedJobs(x.ctx, x.params()); err != nil {
			t.Fatal(err)
		}
		if _, _, err := x.repo.DispatchNextJob(x.ctx, "w_1"); !errors.Is(err, domain.ErrNoQueuedJobs) {
			t.Fatalf("empty DispatchNextJob: %v", err)
		}
		if got := x.backfills(); got != 0 {
			t.Fatalf("empty queue backfills=%d, want 0", got)
		}

		// 2. Claimable job in short queue
		x.submit("j_ok", "sleep", nil)
		x.tr.Reset()
		if _, err := x.repo.AssignQueuedJobs(x.ctx, x.params()); err != nil {
			t.Fatal(err)
		}
		if got := x.backfills(); got != 0 {
			t.Fatalf("short claimable pass backfills=%d, want 0", got)
		}
		if j, _, err := x.repo.DispatchNextJob(x.ctx, "w_1"); err != nil || j.ID != "j_ok" {
			t.Fatalf("DispatchNextJob: (%v, %v), want j_ok", j, err)
		}
		if got := x.backfills(); got != 0 {
			t.Fatalf("short claimable poll backfills=%d, want 0", got)
		}
	})
}

// TestAudit_V23g_ConcurrentPassAndTwoWorkers covers Attack 11:
// Two workers polling fifo_pull concurrently with AssignQueuedJobs running at the same time
// against a full blocked window and 20 zero-demand jobs. No duplicate claims, no duplicate attempts,
// all 20 jobs claimed.
func TestAudit_V23g_ConcurrentPassAndTwoWorkers(t *testing.T) {
	const b = 50
	const zeroCount = 20
	x := newHOL(t, b)
	x.slots = 20
	x.worker("w_1", "sleep")
	x.worker("w_2", "sleep")
	x.blocked(b, false)
	for i := 0; i < zeroCount; i++ {
		x.submit(fmt.Sprintf("j_z%02d", i), "sleep", nil)
	}

	var mu sync.Mutex
	seen := make(map[string]int)
	var stop atomic.Bool
	var wg sync.WaitGroup

	// Pass goroutine
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			_, _ = x.repo.AssignQueuedJobs(x.ctx, x.params())
			time.Sleep(2 * time.Millisecond)
		}
	}()

	// Two fifo_pull worker goroutines
	for _, w := range []string{"w_1", "w_2"} {
		wg.Add(1)
		go func(w string) {
			defer wg.Done()
			for {
				mu.Lock()
				done := len(seen) >= zeroCount
				mu.Unlock()
				if done {
					return
				}
				j, _, err := x.repo.DispatchNextJob(x.ctx, w)
				if errors.Is(err, domain.ErrNoQueuedJobs) {
					time.Sleep(time.Millisecond)
					continue
				}
				if err != nil {
					t.Errorf("%s DispatchNextJob: %v", w, err)
					return
				}
				mu.Lock()
				seen[j.ID]++
				if len(seen) >= zeroCount {
					stop.Store(true)
				}
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()

	if len(seen) != zeroCount {
		t.Fatalf("claimed %d distinct jobs, want %d", len(seen), zeroCount)
	}
	for id, cnt := range seen {
		if cnt != 1 {
			t.Fatalf("job %s claimed %d times, want 1", id, cnt)
		}
	}
	var multi int
	if err := x.pool.QueryRow(x.ctx, `SELECT COUNT(*) FROM (SELECT job_id FROM attempts GROUP BY job_id HAVING COUNT(*) > 1) d`).Scan(&multi); err != nil {
		t.Fatal(err)
	}
	if multi != 0 {
		t.Fatalf("%d jobs have >1 attempt, want 0", multi)
	}
}

// TestAudit_V23g_M18_ArmPredicateInBackfill covers Attack 12:
// K = B blocked demand jobs (on lapse arm) + B zero-demand jobs (NOT on lapse arm, lapses=0) +
// 1 zero-demand job ON the lapse arm (lapses=3). With the arm predicate in claimScanBackfillSQL,
// claimScanBackfillSQL skips the B non-arm zero-demand jobs and finds j_lapsed. If M18 drops the
// arm predicate from claimScanBackfillSQL, LIMIT B fills with the B non-arm zero-demand jobs,
// claimScanLockSQL rejects all B of them, and j_lapsed is missed (ErrNoQueuedJobs).
func TestAudit_V23g_M18_ArmPredicateInBackfill(t *testing.T) {
	const b = 50
	x := newHOL(t, b)
	x.worker("w_1", "sleep")
	x.blocked(b, false)
	for i := 0; i < b; i++ {
		x.submit(fmt.Sprintf("j_nonarm_%02d", i), "sleep", nil)
	}
	x.submit("j_lapsed", "sleep", nil)
	if _, err := x.pool.Exec(x.ctx, `UPDATE jobs SET assignment_lapses = 3 WHERE id LIKE 'j_mem_%' OR id = 'j_lapsed'`); err != nil {
		t.Fatal(err)
	}

	c, err := x.repo.ClaimForPoll(x.ctx, "w_1", x.opts(false))
	if err != nil {
		t.Fatalf("ClaimForPoll: %v, want j_lapsed", err)
	}
	if c.Job.ID != "j_lapsed" || c.FallbackReason != domain.FallbackReasonLapses {
		t.Fatalf("got (%q, %q), want (j_lapsed, lapses)", c.Job.ID, c.FallbackReason)
	}
}
