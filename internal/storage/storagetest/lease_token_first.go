package storagetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Shared cases of ADR-0025 Section 6.6 (V3-2d, SEC-024, SEC-025, SEC-027): CommitAttempt, RenewLease
// and DeclineAttempt check that the attempt belongs to the job, the lease token and the worker before
// they lock the job row or read its state. Each backend runs RunLeaseTokenFirstConformance.

// ltfMethod is one of the three methods under test, called with the given credentials.
type ltfMethod struct {
	name string
	call func(d dCase, jobID, attemptID, token, workerID string) (*domain.LeaseRenewal, error)
}

var ltfMethods = []ltfMethod{
	{"commit", func(d dCase, jobID, attemptID, token, workerID string) (*domain.LeaseRenewal, error) {
		_, err := d.h.Repo.CommitAttempt(context.Background(), jobID, attemptID, token, workerID,
			domain.AttemptOutcome{ExitCode: 0, Output: "ok"}, conformanceBackoff(0))
		return nil, err
	}},
	{"renew", func(d dCase, jobID, attemptID, token, workerID string) (*domain.LeaseRenewal, error) {
		return d.h.Repo.RenewLease(context.Background(), jobID, attemptID, token, workerID)
	}},
	{"decline", func(d dCase, jobID, attemptID, token, workerID string) (*domain.LeaseRenewal, error) {
		_, err := d.h.Repo.DeclineAttempt(context.Background(), jobID, attemptID, token, workerID,
			domain.DeclineMemory, storage.DeclineParams{MaxDeclines: 5, Cooldown: declCooldown})
		return nil, err
	}},
}

// ltfScenario builds one job and attempt state on node A: the named attempt `att` is always w_a1's;
// `others` are the other attempt IDs of the job, checked for writes too.
type ltfScenario struct {
	name  string
	setup func(t *testing.T, d dCase) (att *domain.Attempt, others []string)
	// valid is today's answer (origin/main before V3-2d) to a fully valid request: nil, or the error.
	valid error
}

func ltfSweep(t *testing.T, d dCase) {
	t.Helper()
	d.h.Advance(t, 24*time.Hour)
	if _, err := d.h.Repo.SweepExpiredLeases(context.Background(), domain.SweepParams{Limit: 10, Backoff: conformanceBackoff(0)}); err != nil {
		t.Fatal(err)
	}
	d.h.Advance(t, time.Minute)
}

var ltfScenarios = []ltfScenario{
	{"running", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		return placeDispatch(t, d.h, "job_1", "w_a1"), nil
	}, nil},
	{"cancel_requested", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		if _, err := d.h.Repo.CancelJob(context.Background(), "job_1"); err != nil {
			t.Fatal(err)
		}
		return att, nil
	}, nil},
	{"lease_passed_not_swept", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		d.h.Advance(t, 24*time.Hour)
		return att, nil
	}, nil},
	{"terminal_running", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		d.h.ForceJobState(t, "job_1", domain.StateCancelled)
		return att, nil
	}, domain.ErrJobAlreadyTerminal},
	{"terminal_completed", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		if _, err := d.h.Repo.CommitAttempt(context.Background(), "job_1", att.ID, att.LeaseToken, "w_a1", domain.AttemptOutcome{Output: "first"}, nil); err != nil {
			t.Fatal(err)
		}
		return att, nil
	}, domain.ErrJobAlreadyTerminal},
	{"terminal_cancelled_attempt", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		d.h.ForceJobState(t, "job_1", domain.StateCancelled)
		ltfSweep(t, d) // closes the attempt CANCELLED
		return att, nil
	}, domain.ErrJobAlreadyTerminal},
	{"lost", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		ltfSweep(t, d)
		return att, nil
	}, domain.ErrLeaseExpired},
	{"lost_superseded", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		ltfSweep(t, d)
		return att, []string{placeDispatch(t, d.h, "job_1", "w_a2").ID}
	}, domain.ErrLeaseExpired},
	{"superseded_declined", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		old, _ := d.mustDecline(t, "job_1", "w_a1", domain.DeclineMemory, 5)
		return old, []string{placeDispatch(t, d.h, "job_1", "w_a2").ID}
	}, domain.ErrStaleAttempt},
	{"failed_retrying", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		if _, err := commitFailure(t, d.h.Repo, "job_1", att, "w_a1", domain.ClassTransient, conformanceBackoff(0)); err != nil {
			t.Fatal(err)
		}
		return att, nil
	}, domain.ErrStaleAttempt},
	{"timed_out", func(t *testing.T, d dCase) (*domain.Attempt, []string) {
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		d.h.ForceAttemptState(t, att.ID, domain.AttemptTimedOut)
		return att, nil
	}, domain.ErrStaleAttempt},
}

// ltfSlots reads a worker's available slots.
func ltfSlots(t *testing.T, d dCase, workerID string) int {
	t.Helper()
	w, err := d.h.Repo.GetWorker(context.Background(), workerID)
	if err != nil {
		t.Fatalf("GetWorker(%s): %v", workerID, err)
	}
	return w.AvailableSlots
}

// ltfRejectsWritingNothing calls fn and fails unless it returned want (a WorkerMismatchError when
// want is ErrWorkerMismatch) and left the job, its events, the attempts and both workers' slots as
// they were.
func ltfRejectsWritingNothing(t *testing.T, d dCase, step string, att *domain.Attempt, others []string, want error, fn func() error) {
	t.Helper()
	s1, s2 := ltfSlots(t, d, "w_a1"), ltfSlots(t, d, "w_a2")
	d.expectWritesNothing(t, step, att.JobID, append([]string{att.ID}, others...), func() {
		err := fn()
		var wm *domain.WorkerMismatchError
		if errors.Is(want, domain.ErrWorkerMismatch) && !errors.As(err, &wm) {
			t.Fatalf("%s: error %v, want WorkerMismatchError", step, err)
		}
		expectErr(t, step, err, want)
	})
	if a, b := ltfSlots(t, d, "w_a1"), ltfSlots(t, d, "w_a2"); a != s1 || b != s2 {
		t.Fatalf("%s: slots changed: w_a1 %d -> %d, w_a2 %d -> %d", step, s1, a, s2, b)
	}
}

// RunLeaseTokenFirstConformance holds both repositories to ADR-0025 Section 6.6.
func RunLeaseTokenFirstConformance(t *testing.T, nh func(t *testing.T) PlacementHarness) {
	byName := map[string]ltfScenario{}
	for _, s := range ltfScenarios {
		byName[s.name] = s
	}
	setup := func(t *testing.T, name string) (dCase, *domain.Attempt, []string) {
		t.Helper()
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		att, others := byName[name].setup(t, d)
		return d, att, others
	}

	// One subtest per line of the Section 6.6 changed-answers table, for every method it names.
	t.Run("ChangedAnswers", func(t *testing.T) {
		rows := []struct {
			row       string
			scenarios []string
			methods   []string // nil: all three
			token     bool     // true: the attempt's own token
			worker    string
			want      error
		}{
			{"wrong_token_terminal_running", []string{"terminal_running"}, []string{"commit", "decline"}, false, "w_a1", domain.ErrStaleAttempt},
			{"wrong_token_terminal_not_running", []string{"terminal_running"}, []string{"renew"}, false, "w_a1", domain.ErrStaleAttempt},
			{"wrong_token_terminal_closed", []string{"terminal_completed", "terminal_cancelled_attempt"}, nil, false, "w_a1", domain.ErrStaleAttempt},
			{"wrong_token_lost", []string{"lost", "lost_superseded"}, nil, false, "w_a1", domain.ErrStaleAttempt},
			{"wrong_token_wrong_worker_follows_wrong_token", []string{"terminal_running", "lost"}, nil, false, "w_a2", domain.ErrStaleAttempt},
			{"right_token_wrong_worker_terminal", []string{"terminal_running", "terminal_completed", "terminal_cancelled_attempt"}, nil, true, "w_a2", domain.ErrWorkerMismatch},
			{"right_token_wrong_worker_lost", []string{"lost", "lost_superseded"}, nil, true, "w_a2", domain.ErrWorkerMismatch},
			{"right_token_wrong_worker_superseded_or_closed", []string{"superseded_declined", "failed_retrying", "timed_out"}, nil, true, "w_a2", domain.ErrWorkerMismatch},
		}
		for _, r := range rows {
			for _, sc := range r.scenarios {
				for _, m := range ltfMethods {
					if r.methods != nil && !contains(r.methods, m.name) {
						continue
					}
					t.Run(r.row+"/"+sc+"/"+m.name, func(t *testing.T) {
						d, att, others := setup(t, sc)
						token := "wrong-token"
						if r.token {
							token = att.LeaseToken
						}
						ltfRejectsWritingNothing(t, d, r.row, att, others, r.want, func() error {
							_, err := m.call(d, "job_1", att.ID, token, r.worker)
							return err
						})
					})
				}
			}
		}
		// Unknown attempt ID, or an attempt ID of another job, on a terminal job.
		for _, m := range ltfMethods {
			t.Run("unknown_or_foreign_attempt_terminal/"+m.name, func(t *testing.T) {
				d, att, _ := setup(t, "terminal_running")
				d.submit(t, "job_2", 3)
				foreign := placeDispatch(t, d.h, "job_2", "w_a2")
				ltfRejectsWritingNothing(t, d, "unknown attempt", att, nil, domain.ErrStaleAttempt, func() error {
					_, err := m.call(d, "job_1", "att_does_not_exist", att.LeaseToken, "w_a1")
					return err
				})
				ltfRejectsWritingNothing(t, d, "foreign attempt", foreign, nil, domain.ErrStaleAttempt, func() error {
					_, err := m.call(d, "job_1", foreign.ID, foreign.LeaseToken, "w_a2")
					return err
				})
				d.expectWritesNothing(t, "foreign attempt, terminal job", "job_1", []string{att.ID}, func() {})
			})
		}
	})

	// An attempt ID of another job, with that job's valid token and worker, never passes: the
	// attempt must match attempts.job_id, not only attempts.id. Both on a live and a terminal job.
	t.Run("ForeignAttemptWithItsOwnTokenRejected", func(t *testing.T) {
		for _, named := range []string{"running", "terminal_running"} {
			for _, m := range ltfMethods {
				t.Run(named+"/"+m.name, func(t *testing.T) {
					d, att, _ := setup(t, named)
					d.submit(t, "job_2", 3)
					foreign := placeDispatch(t, d.h, "job_2", "w_a2")
					job1Events := d.events(t, "job_1")
					ltfRejectsWritingNothing(t, d, "foreign attempt", foreign, nil, domain.ErrStaleAttempt, func() error {
						_, err := m.call(d, "job_1", foreign.ID, foreign.LeaseToken, "w_a2")
						return err
					})
					if got := d.events(t, "job_1"); len(got) != len(job1Events) {
						t.Fatalf("named job's events changed: %v -> %v", job1Events, got)
					}
					if a := placeAttempt(t, d.h, att.ID); a.State != domain.AttemptRunning {
						t.Fatalf("named job's attempt changed to %s", a.State)
					}
					// An unknown job ID is still JOB_NOT_FOUND, even with a real attempt and token.
					_, err := m.call(d, "job_nope", foreign.ID, foreign.LeaseToken, "w_a2")
					expectErr(t, "unknown job", err, domain.ErrJobNotFound)
				})
			}
		}
	})

	// A fully valid request (attempt of this job, its token, its worker) gets today's answer in
	// every state. The expectations are origin/main's answers; this table also passes there.
	t.Run("ValidRequestUnchanged", func(t *testing.T) {
		for _, sc := range ltfScenarios {
			for _, m := range ltfMethods {
				t.Run(sc.name+"/"+m.name, func(t *testing.T) {
					d, att, _ := setup(t, sc.name)
					ren, err := m.call(d, "job_1", att.ID, att.LeaseToken, "w_a1")
					if sc.valid == nil {
						if err != nil {
							t.Fatalf("valid request: %v, want success", err)
						}
					} else {
						expectErr(t, "valid request", err, sc.valid)
					}
					if m.name == "renew" && err == nil && ren.CancelRequested != (sc.name == "cancel_requested") {
						t.Fatalf("cancel_requested = %v", ren.CancelRequested)
					}
				})
			}
		}
	})

	// SEC-022 is unaffected: a wrong-token commit on a terminal job no longer closes the RUNNING
	// attempt, so its slot stays held until the sweeper closes the attempt at lease expiry and
	// releases it; a valid late commit still closes it at once.
	t.Run("WrongTokenOnTerminalJobLeavesSlotToSweeper", func(t *testing.T) {
		d, att, _ := setup(t, "terminal_running")
		if got := ltfSlots(t, d, "w_a1"); got != 0 {
			t.Fatalf("setup: w_a1 has %d free slots, want 0", got)
		}
		_, err := ltfMethods[0].call(d, "job_1", att.ID, "wrong-token", "w_a1")
		expectErr(t, "wrong-token commit", err, domain.ErrStaleAttempt)
		if a := placeAttempt(t, d.h, att.ID); a.State != domain.AttemptRunning {
			t.Fatalf("attempt %s after a wrong-token commit, want RUNNING", a.State)
		}
		if got := ltfSlots(t, d, "w_a1"); got != 0 {
			t.Fatalf("slot released by a wrong-token commit: %d free", got)
		}
		ltfSweep(t, d)
		if a := placeAttempt(t, d.h, att.ID); a.State != domain.AttemptCancelled {
			t.Fatalf("attempt %s after sweep, want CANCELLED", a.State)
		}
		if got := ltfSlots(t, d, "w_a1"); got != 1 {
			t.Fatalf("sweep did not release the slot: %d free, want 1", got)
		}

		// Contrast: the valid late commit still reaches rejectTerminalCommit and frees the slot.
		d2, att2, _ := setup(t, "terminal_running")
		_, err = ltfMethods[0].call(d2, "job_1", att2.ID, att2.LeaseToken, "w_a1")
		expectErr(t, "valid late commit", err, domain.ErrJobAlreadyTerminal)
		if got := ltfSlots(t, d2, "w_a1"); got != 1 {
			t.Fatalf("valid late commit did not release the slot: %d free", got)
		}
	})
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
