package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// V2-3g: the backfill read for jobs without requirements. These tests replace the V2-3f probe
// (TestInvestigate_V23f_HeadOfLineBatchLimit) with the same setup: one node of 4096 MiB with 910 MiB
// available, so a 512 MiB job is holdable (512 <= 3686 usable) but blocked now (500 MiB headroom).

const (
	holDemandMB = 512
	holFallback = 2 * time.Second
)

var holMem = domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 256, ReservePercent: 10}

type holFixture struct {
	t     *testing.T
	ctx   context.Context
	h     storagetest.PlacementHarness
	pool  *pgxpool.Pool
	repo  *postgres.Repository // traced: every statement it sends is in tr
	tr    *postgres.StatementTracer
	b     int
	node  string
	base  time.Time
	seq   int
	slots int
}

// newHOL opts are applied after the default 100ms node lock timeout, so they can override it.
func newHOL(t *testing.T, b int, opts ...postgres.Option) *holFixture {
	t.Helper()
	h, pool, _ := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()
	tr := &postgres.StatementTracer{}
	cfg := pool.Config().Copy()
	cfg.ConnConfig.Tracer = tr
	traced, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	repo := postgres.NewRepository(traced, append([]postgres.Option{postgres.WithSweepLockTimeout(100 * time.Millisecond)}, opts...)...)
	repo.SetPlacementSettings(storage.PlacementSettings{Memory: holMem, Cooldown: time.Minute,
		WorkerTimeout: storagetest.AssignTestWorkerTimeout, BatchLimit: b})

	nid := storagetest.NodeTestID(1)
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: nid, ContractVersion: domain.ContractVersion, AgentVersion: "v",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(4096 * domain.MiB)},
	}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
		t.Fatalf("RegisterNode: %v", err)
	}
	h.Advance(t, time.Second)
	if err := repo.RecordNodeTelemetry(ctx, nid, domain.NodeTelemetryReport{
		ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(99), Seq: 1,
		NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64p(910 * domain.MiB)},
	}, storagetest.NodeTestInterval); err != nil {
		t.Fatalf("RecordNodeTelemetry: %v", err)
	}
	return &holFixture{t: t, ctx: ctx, h: h, pool: pool, repo: repo, tr: tr, b: b, node: nid, base: h.Now(t), slots: 12}
}

func (x *holFixture) worker(id string, tasks ...string) {
	x.t.Helper()
	nid := x.node
	if err := x.repo.UpsertWorker(x.ctx, &domain.Worker{
		ID: id, Version: "v", Status: domain.WorkerStatusHealthy, TotalSlots: x.slots,
		ExecutesConcurrently: true, SupportedTasks: tasks, NodeID: &nid, ChecksResources: true,
	}); err != nil {
		x.t.Fatalf("UpsertWorker %s: %v", id, err)
	}
	if err := x.repo.RecordPoll(x.ctx, id); err != nil {
		x.t.Fatalf("RecordPoll %s: %v", id, err)
	}
}

// submit queues a job one millisecond after the previous one, so created_at order is submit order.
func (x *holFixture) submit(id, ty string, req *domain.Requirements) {
	x.t.Helper()
	ts := x.base.Add(time.Duration(x.seq) * time.Millisecond)
	x.seq++
	if err := x.repo.SubmitJob(x.ctx, &domain.Job{
		ID: id, TaskType: ty, State: domain.StateQueued, Payload: []byte(`{}`), MaxAttempts: 1, TimeoutSeconds: 30,
		Requirements: req, CreatedAt: ts, UpdatedAt: ts,
	}); err != nil {
		x.t.Fatalf("SubmitJob %s: %v", id, err)
	}
}

// blocked queues k sleep jobs that are holdable but blocked now; full gives them os and arch too.
func (x *holFixture) blocked(k int, full bool) {
	for i := 0; i < k; i++ {
		req := &domain.Requirements{MemoryMB: i64p(holDemandMB)}
		if full {
			req.OS, req.Arch = strp("linux"), strp("amd64")
		}
		x.submit(fmt.Sprintf("j_mem_%03d", i), "sleep", req)
	}
}

func (x *holFixture) params() storage.AssignParams {
	return storage.AssignParams{AcceptWindow: 5 * time.Second, WorkerTimeout: storagetest.AssignTestWorkerTimeout,
		BatchLimit: x.b, MaxLapses: 3, Memory: holMem, Cooldown: time.Minute}
}

func (x *holFixture) opts(ageOpen bool) storage.ClaimOptions {
	return storage.ClaimOptions{MaxLapses: 3, FallbackAge: holFallback, AgeArmOpen: ageOpen, Memory: holMem,
		Cooldown: time.Minute, WorkerTimeout: storagetest.AssignTestWorkerTimeout, BatchLimit: x.b}
}

// backfills counts the backfill reads sent since the last tr.Reset.
func (x *holFixture) backfills() int {
	n := 0
	for _, q := range x.tr.SQL() {
		if q == postgres.PassBackfillSQL || q == postgres.ClaimScanBackfillSQL {
			n++
		}
	}
	return n
}

func (x *holFixture) assigned(id string) *string {
	x.t.Helper()
	j, err := x.repo.GetJob(x.ctx, id)
	if err != nil {
		x.t.Fatalf("GetJob %s: %v", id, err)
	}
	return j.AssignedWorkerID
}

// holPaths are the four ways a job reaches a worker: the round-robin pass (then the own arm), the
// fifo_pull claim scan, and the two round-robin fallback arms. Each returns the claimed job ID, ""
// when nothing was claimed (ErrNoQueuedJobs), and runs only after the jobs are queued.
var holPaths = []struct {
	name  string
	claim func(x *holFixture, workerID string) string
}{
	{"pass", func(x *holFixture, w string) string {
		if _, err := x.repo.AssignQueuedJobs(x.ctx, x.params()); err != nil {
			x.t.Fatalf("AssignQueuedJobs: %v", err)
		}
		return holClaimed(x, func() (string, error) {
			c, err := x.repo.ClaimForPoll(x.ctx, w, x.opts(false))
			if err != nil {
				return "", err
			}
			return c.Job.ID, nil
		})
	}},
	{"fifo_pull", func(x *holFixture, w string) string {
		return holClaimed(x, func() (string, error) {
			j, _, err := x.repo.DispatchNextJob(x.ctx, w)
			if err != nil {
				return "", err
			}
			return j.ID, nil
		})
	}},
	{"fallback_age", func(x *holFixture, w string) string {
		x.h.Advance(x.t, holFallback+time.Second) // the jobs dispatchable, and the pass silent, for FallbackAge
		x.worker(w, "sleep")                      // heartbeat and poll fresh again
		return holClaimed(x, func() (string, error) {
			c, err := x.repo.ClaimForPoll(x.ctx, w, x.opts(true))
			if err != nil {
				return "", err
			}
			if c.FallbackReason != domain.FallbackReasonAge {
				x.t.Fatalf("fallback reason %q, want age", c.FallbackReason)
			}
			return c.Job.ID, nil
		})
	}},
	{"fallback_lapses", func(x *holFixture, w string) string {
		if _, err := x.pool.Exec(x.ctx, `UPDATE jobs SET assignment_lapses = 3`); err != nil {
			x.t.Fatal(err)
		}
		return holClaimed(x, func() (string, error) {
			c, err := x.repo.ClaimForPoll(x.ctx, w, x.opts(false))
			if err != nil {
				return "", err
			}
			if c.FallbackReason != domain.FallbackReasonLapses {
				x.t.Fatalf("fallback reason %q, want lapses", c.FallbackReason)
			}
			return c.Job.ID, nil
		})
	}},
}

func holClaimed(x *holFixture, claim func() (string, error)) string {
	x.t.Helper()
	id, err := claim()
	if errors.Is(err, domain.ErrNoQueuedJobs) {
		return ""
	}
	if err != nil {
		x.t.Fatalf("claim: %v", err)
	}
	return id
}

// TestBackfill_V23g_HeadOfLine_ZeroDemandClaimed is the V2-3f probe turned into the regression test:
// K blocked demand jobs ahead of one job without requirements. The job is claimed for every K, with
// the default B and with B raised, on every path. The backfill read runs exactly when the first
// read returned B rows and nothing could be taken from them.
func TestBackfill_V23g_HeadOfLine_ZeroDemandClaimed(t *testing.T) {
	for _, path := range holPaths {
		for _, tc := range []struct {
			k, b          int
			wantBackfills int
		}{
			{49, 50, 0},  // window full (49 + the job), the job taken in it: no second read
			{50, 50, 1},  // the job is the first row past the window
			{51, 50, 1},  // the job is two rows past the window
			{50, 500, 0}, // window short: nothing hidden, no second read
			{51, 500, 0},
		} {
			t.Run(fmt.Sprintf("%s/K=%d_B=%d", path.name, tc.k, tc.b), func(t *testing.T) {
				x := newHOL(t, tc.b)
				x.worker("w_1", "sleep")
				x.blocked(tc.k, false)
				x.submit("j_zero", "sleep", nil)
				x.tr.Reset()
				if got := path.claim(x, "w_1"); got != "j_zero" {
					t.Fatalf("claimed %q, want j_zero", got)
				}
				if got := x.backfills(); got != tc.wantBackfills {
					t.Fatalf("%d backfill reads, want %d", got, tc.wantBackfills)
				}
			})
		}
	}
}

// TestBackfill_V23g_ShortWindow_NoSecondRead: the first read returns fewer than B rows and nothing in
// it can be taken. Nothing was hidden, so the backfill read does not run.
func TestBackfill_V23g_ShortWindow_NoSecondRead(t *testing.T) {
	for _, path := range holPaths {
		t.Run(path.name, func(t *testing.T) {
			x := newHOL(t, 50)
			x.worker("w_1", "sleep")
			x.blocked(49, false)
			x.tr.Reset()
			if got := path.claim(x, "w_1"); got != "" {
				t.Fatalf("claimed %q, want nothing", got)
			}
			if got := x.backfills(); got != 0 {
				t.Fatalf("%d backfill reads after a short window, want 0", got)
			}
		})
	}
}

// TestBackfill_V23g_DemandJobsNotOvertaken: B blocked jobs with memory, os and arch at the head. A
// younger job with requirements that would fit is still hidden (the documented limit), whichever
// one requirement it has, including os-only and arch-only jobs, which are not in the backfill class.
// The blocked jobs are untouched: QUEUED, not reserved, no attempt.
func TestBackfill_V23g_DemandJobsNotOvertaken(t *testing.T) {
	for _, path := range holPaths {
		for _, behind := range []struct {
			name string
			req  domain.Requirements
		}{
			{"memory_only", domain.Requirements{MemoryMB: i64p(100)}},
			{"os_only", domain.Requirements{OS: strp("linux")}},
			{"arch_only", domain.Requirements{Arch: strp("amd64")}},
			{"memory_and_os", domain.Requirements{MemoryMB: i64p(100), OS: strp("linux")}},
		} {
			t.Run(path.name+"/"+behind.name, func(t *testing.T) {
				x := newHOL(t, 50)
				x.worker("w_1", "sleep")
				x.blocked(50, true)
				req := behind.req
				x.submit("j_fits", "sleep", &req)
				x.tr.Reset()
				if got := path.claim(x, "w_1"); got != "" {
					t.Fatalf("claimed %q, want nothing (a demand job behind a full blocked window stays hidden)", got)
				}
				if got := x.backfills(); got != 1 {
					t.Fatalf("%d backfill reads, want 1 (it runs and finds nothing)", got)
				}
				var touched, attempts int
				if err := x.pool.QueryRow(x.ctx, `SELECT COUNT(*) FROM jobs WHERE state <> 'QUEUED' OR assigned_worker_id IS NOT NULL`).Scan(&touched); err != nil {
					t.Fatal(err)
				}
				if err := x.pool.QueryRow(x.ctx, `SELECT COUNT(*) FROM attempts`).Scan(&attempts); err != nil {
					t.Fatal(err)
				}
				if touched != 0 || attempts != 0 {
					t.Fatalf("%d jobs left QUEUED-unreserved, %d attempts; want 0 and 0", touched, attempts)
				}
			})
		}
	}
}

// TestBackfill_V23g_OrderAndTaskTypes: jobs without requirements behind a full window are taken
// oldest first, one per pass reservation; the backfill never takes a type the worker does not
// support; a blocked window of one type does not hold back another type in the pass.
func TestBackfill_V23g_OrderAndTaskTypes(t *testing.T) {
	t.Run("fifo_pull_oldest_first", func(t *testing.T) {
		x := newHOL(t, 50)
		x.worker("w_1", "sleep")
		x.blocked(50, false)
		for _, id := range []string{"j_z1", "j_z2", "j_z3"} {
			x.submit(id, "sleep", nil)
		}
		for _, want := range []string{"j_z1", "j_z2", "j_z3", ""} {
			if got := holPaths[1].claim(x, "w_1"); got != want {
				t.Fatalf("claimed %q, want %q", got, want)
			}
		}
	})
	t.Run("pass_reserves_first_that_passes_per_pass", func(t *testing.T) {
		x := newHOL(t, 50)
		x.worker("w_1", "sleep")
		x.blocked(50, false)
		for _, id := range []string{"j_z1", "j_z2", "j_z3"} {
			x.submit(id, "sleep", nil)
		}
		for pass, want := range [][]bool{{true, false, false}, {true, true, false}} {
			if _, err := x.repo.AssignQueuedJobs(x.ctx, x.params()); err != nil {
				t.Fatal(err)
			}
			for i, id := range []string{"j_z1", "j_z2", "j_z3"} {
				if got := x.assigned(id) != nil; got != want[i] {
					t.Fatalf("after pass %d: %s reserved=%v, want %v", pass+1, id, got, want[i])
				}
			}
		}
	})
	t.Run("unsupported_type_never_taken", func(t *testing.T) {
		for _, path := range holPaths {
			t.Run(path.name, func(t *testing.T) {
				x := newHOL(t, 50)
				x.worker("w_1", "sleep")
				x.blocked(50, false)
				x.submit("j_echo", "echo", nil)
				x.submit("j_sleep", "sleep", nil)
				if got := path.claim(x, "w_1"); got != "j_sleep" {
					t.Fatalf("claimed %q, want j_sleep (j_echo is a type w_1 does not run)", got)
				}
				if x.assigned("j_echo") != nil {
					t.Fatal("j_echo reserved for a worker that does not run echo")
				}
			})
		}
	})
	t.Run("pass_other_type_unaffected", func(t *testing.T) {
		x := newHOL(t, 50)
		x.worker("w_1", "sleep", "echo")
		x.blocked(50, false)
		x.submit("j_echo", "echo", nil)
		x.submit("j_sleep", "sleep", nil)
		res, err := x.repo.AssignQueuedJobs(x.ctx, x.params())
		if err != nil {
			t.Fatal(err)
		}
		if res.Reserved != 2 || x.assigned("j_echo") == nil || x.assigned("j_sleep") == nil {
			t.Fatalf("reserved %d (echo %v, sleep %v), want both", res.Reserved, x.assigned("j_echo"), x.assigned("j_sleep"))
		}
	})
}

// TestBackfill_V23g_RulesStillApply: the backfill goes through the same per-candidate rules. An
// unhealthy worker and a worker without a free slot get nothing; a job locked elsewhere is skipped
// (SKIP LOCKED, in the pass read and in the claim scan); two workers polling at once never claim the
// same job; the fallback arm predicate still applies. The refusal cap and the decline cool-down
// cannot apply: a job without requirements cannot be declined, and rule 0 of domain.Admit skips
// rule 6 for it in either read.
func TestBackfill_V23g_RulesStillApply(t *testing.T) {
	t.Run("unhealthy_worker", func(t *testing.T) {
		x := newHOL(t, 50)
		x.worker("w_1", "sleep")
		x.blocked(50, false)
		x.submit("j_zero", "sleep", nil)
		if _, err := x.pool.Exec(x.ctx, `UPDATE workers SET status = 'UNHEALTHY'`); err != nil {
			t.Fatal(err)
		}
		x.tr.Reset()
		if _, err := x.repo.AssignQueuedJobs(x.ctx, x.params()); err != nil {
			t.Fatal(err)
		}
		if x.assigned("j_zero") != nil {
			t.Fatal("j_zero reserved for an UNHEALTHY worker")
		}
		if got := x.backfills(); got != 0 {
			t.Fatalf("%d backfill reads after the early exit (no eligible worker), want 0", got)
		}
		if _, _, err := x.repo.DispatchNextJob(x.ctx, "w_1"); !errors.Is(err, domain.ErrWorkerUnhealthy) {
			t.Fatalf("DispatchNextJob: %v, want ErrWorkerUnhealthy", err)
		}
	})
	t.Run("pass_early_exit_no_backfill", func(t *testing.T) {
		// A full holdable window (heartbeat fresh), but no eligible worker (poll stale): the pass takes
		// its early exit and does not run the backfill read.
		x := newHOL(t, 50)
		x.worker("w_1", "sleep")
		x.blocked(50, false)
		x.submit("j_zero", "sleep", nil)
		if _, err := x.pool.Exec(x.ctx, `UPDATE workers SET last_poll_at = clock_timestamp() - interval '1 minute'`); err != nil {
			t.Fatal(err)
		}
		x.tr.Reset()
		res, err := x.repo.AssignQueuedJobs(x.ctx, x.params())
		if err != nil {
			t.Fatal(err)
		}
		if res.CandidatesRead["sleep"] != 50 || x.assigned("j_zero") != nil {
			t.Fatalf("read %d, j_zero reserved %v; want a full window of 50 and no reservation", res.CandidatesRead["sleep"], x.assigned("j_zero"))
		}
		if got := x.backfills(); got != 0 {
			t.Fatalf("%d backfill reads after the early exit, want 0", got)
		}
	})
	t.Run("no_free_slot", func(t *testing.T) {
		x := newHOL(t, 50)
		x.slots = 1
		x.worker("w_1", "sleep")
		x.blocked(50, false)
		x.submit("j_z1", "sleep", nil)
		x.submit("j_z2", "sleep", nil)
		if got := holPaths[1].claim(x, "w_1"); got != "j_z1" {
			t.Fatalf("claimed %q, want j_z1", got)
		}
		if _, err := x.repo.AssignQueuedJobs(x.ctx, x.params()); err != nil {
			t.Fatal(err)
		}
		if x.assigned("j_z2") != nil {
			t.Fatal("j_z2 reserved for a worker with no free slot")
		}
		if _, _, err := x.repo.DispatchNextJob(x.ctx, "w_1"); !errors.Is(err, domain.ErrWorkerNoCapacity) {
			t.Fatalf("DispatchNextJob: %v, want ErrWorkerNoCapacity", err)
		}
	})
	t.Run("skip_locked", func(t *testing.T) {
		for _, path := range holPaths {
			t.Run(path.name, func(t *testing.T) {
				x := newHOL(t, 50)
				x.worker("w_1", "sleep")
				x.blocked(50, false)
				x.submit("j_z1", "sleep", nil)
				x.submit("j_z2", "sleep", nil)
				if path.name == "fallback_age" {
					// Advance before the row lock: Advance writes jobs and would wait on it.
					x.h.Advance(t, holFallback+time.Second)
					x.worker("w_1", "sleep")
				}
				holder, err := x.pool.Begin(x.ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = holder.Rollback(x.ctx) }()
				if _, err := holder.Exec(x.ctx, `SELECT id FROM jobs WHERE id = 'j_z1' FOR UPDATE`); err != nil {
					t.Fatal(err)
				}
				var got string
				if path.name == "fallback_age" {
					got = holClaimed(x, func() (string, error) {
						c, err := x.repo.ClaimForPoll(x.ctx, "w_1", x.opts(true))
						if err != nil {
							return "", err
						}
						return c.Job.ID, nil
					})
				} else if path.name == "fallback_lapses" {
					if _, err := x.pool.Exec(x.ctx, `UPDATE jobs SET assignment_lapses = 3 WHERE id <> 'j_z1'`); err != nil {
						t.Fatal(err)
					}
					got = holClaimed(x, func() (string, error) {
						c, err := x.repo.ClaimForPoll(x.ctx, "w_1", x.opts(false))
						if err != nil {
							return "", err
						}
						return c.Job.ID, nil
					})
				} else if path.name == "pass" {
					if _, err := x.repo.AssignQueuedJobs(x.ctx, x.params()); err != nil {
						t.Fatalf("AssignQueuedJobs: %v", err)
					}
					if a := x.assigned("j_z2"); a != nil {
						got = "j_z2"
					}
				} else {
					got = path.claim(x, "w_1")
				}
				if got != "j_z2" {
					t.Fatalf("got %q, want j_z2 (j_z1 is locked elsewhere)", got)
				}
			})
		}
	})
	t.Run("two_workers_never_share", func(t *testing.T) {
		// Both workers share one node, so one dispatch waits on the other's node lock; 100ms is too
		// short under load and the wait would time out as ErrNoQueuedJobs (FLAKY-5).
		x := newHOL(t, 50, postgres.WithSweepLockTimeout(5*time.Second))
		x.worker("w_1", "sleep")
		x.worker("w_2", "sleep")
		x.blocked(50, false)
		const rounds = 5
		for i := 0; i < 2*rounds; i++ {
			x.submit(fmt.Sprintf("j_z%02d", i), "sleep", nil)
		}
		seen := map[string]string{}
		for r := 0; r < rounds; r++ {
			var wg sync.WaitGroup
			got := make([]string, 2)
			errs := make([]error, 2)
			for i, w := range []string{"w_1", "w_2"} {
				wg.Add(1)
				go func(i int, w string) {
					defer wg.Done()
					j, _, err := x.repo.DispatchNextJob(x.ctx, w)
					if err == nil {
						got[i] = j.ID
					}
					errs[i] = err
				}(i, w)
			}
			wg.Wait()
			for i, w := range []string{"w_1", "w_2"} {
				if errs[i] != nil {
					t.Fatalf("round %d %s: %v", r, w, errs[i])
				}
				if prev, dup := seen[got[i]]; dup {
					t.Fatalf("round %d: %s claimed by %s and %s", r, got[i], prev, w)
				}
				seen[got[i]] = w
			}
		}
		var multi int
		if err := x.pool.QueryRow(x.ctx, `SELECT COUNT(*) FROM (SELECT job_id FROM attempts GROUP BY job_id HAVING COUNT(*) > 1) d`).Scan(&multi); err != nil {
			t.Fatal(err)
		}
		if multi != 0 || len(seen) != 2*rounds {
			t.Fatalf("%d jobs with more than one attempt, %d distinct claims; want 0 and %d", multi, len(seen), 2*rounds)
		}
	})
	t.Run("refusal_cap_cannot_apply", func(t *testing.T) {
		// A job without requirements cannot be declined (ErrDeclineNotAllowed), so the refusal cap and
		// the cool-down, which count declines, never apply to a job the backfill takes.
		x := newHOL(t, 50)
		x.worker("w_1", "sleep")
		x.blocked(50, false)
		x.submit("j_z1", "sleep", nil)
		j, att, err := x.repo.DispatchNextJob(x.ctx, "w_1")
		if err != nil || j.ID != "j_z1" {
			t.Fatalf("claim %v %v, want j_z1", j, err)
		}
		_, err = x.repo.DeclineAttempt(x.ctx, j.ID, att.ID, att.LeaseToken, "w_1", domain.DeclineMemory,
			storage.DeclineParams{MaxDeclines: 1, Cooldown: time.Minute})
		if !errors.Is(err, domain.ErrDeclineNotAllowed) {
			t.Fatalf("DeclineAttempt: %v, want ErrDeclineNotAllowed", err)
		}
	})
	t.Run("arm_still_applies", func(t *testing.T) {
		// The blocked window is on the lapse arm; the job without requirements is on no arm (no
		// lapses, age arm closed), so the fallback backfill must not take it.
		x := newHOL(t, 50)
		x.worker("w_1", "sleep")
		x.blocked(50, false)
		x.submit("j_zero", "sleep", nil)
		if _, err := x.pool.Exec(x.ctx, `UPDATE jobs SET assignment_lapses = 3 WHERE id <> 'j_zero'`); err != nil {
			t.Fatal(err)
		}
		x.tr.Reset()
		if _, err := x.repo.ClaimForPoll(x.ctx, "w_1", x.opts(false)); !errors.Is(err, domain.ErrNoQueuedJobs) {
			t.Fatalf("ClaimForPoll: %v, want ErrNoQueuedJobs", err)
		}
		if got := x.backfills(); got != 1 {
			t.Fatalf("%d backfill reads, want 1", got)
		}
	})
}
