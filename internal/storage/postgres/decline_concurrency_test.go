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
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

func declineConcSetup(t *testing.T) (storagetest.PlacementHarness, string) {
	t.Helper()
	h := newPostgresPlacementHarness(t)
	node := storagetest.AdmissionNode(t, h, 1, 4096, 4096)
	storagetest.AdmissionUse(t, h)
	storagetest.AdmissionWorker(t, h, "w_1", &node, 1)
	return h, node
}

func declineParams() storage.DeclineParams {
	return storage.DeclineParams{MaxDeclines: 5, Cooldown: time.Minute}
}

// A decline, a cancel and a lease sweep race for the same RUNNING attempt whose lease has passed:
// no deadlock, and exactly one of the decline and the sweeper closes the attempt (ADR-0023 Section 7.1,
// ADR-0014, ADR-0017 INV-8). Several rounds per run; run with -race -count=50.
func TestPostgresRepository_DeclineAttempt_RacesCancelAndSweep_OneWinner(t *testing.T) {
	h, _ := declineConcSetup(t)
	ctx := context.Background()
	for round := range 5 {
		jobID := fmt.Sprintf("job_%d", round)
		storagetest.AdmissionSubmit(t, h, jobID, 512)
		att, err := h.Repo.DispatchJob(ctx, jobID, "w_1")
		if err != nil {
			t.Fatalf("DispatchJob: %v", err)
		}
		h.Advance(t, time.Hour) // the lease has passed; the sweeper may act
		var (
			wg                            sync.WaitGroup
			declineErr, cancelErr, swpErr error
			swept                         *domain.SweepResult
			start                         = make(chan struct{})
		)
		wg.Add(3)
		go func() {
			defer wg.Done()
			<-start
			_, declineErr = h.Repo.DeclineAttempt(ctx, jobID, att.ID, att.LeaseToken, "w_1", domain.DeclineMemory, declineParams())
		}()
		go func() {
			defer wg.Done()
			<-start
			_, cancelErr = h.Repo.CancelJob(ctx, jobID)
		}()
		go func() {
			defer wg.Done()
			<-start
			swept, swpErr = h.Repo.SweepExpiredLeases(ctx, domain.SweepParams{Limit: 10, Backoff: func(int) time.Duration { return 0 }})
		}()
		close(start)
		wg.Wait()

		if swpErr != nil || cancelErr != nil {
			t.Fatalf("round %d: sweep %v, cancel %v", round, swpErr, cancelErr)
		}
		if declineErr != nil && !errors.Is(declineErr, domain.ErrStaleAttempt) && !errors.Is(declineErr, domain.ErrLeaseExpired) && !errors.Is(declineErr, domain.ErrJobAlreadyTerminal) {
			t.Fatalf("round %d: decline error %v is not a clean rejection", round, declineErr)
		}
		a, _ := h.Repo.GetAttempt(ctx, att.ID)
		events, _ := h.Repo.ListEventsByJob(ctx, jobID)
		count := func(typ domain.JobEventType) int {
			n := 0
			for _, e := range events {
				if e.EventType == typ {
					n++
				}
			}
			return n
		}
		// The sweeper's mark: LEASE_EXPIRED, or, on a CANCEL_REQUESTED job, JOB_CANCELLED {resolved_by: lease_sweeper}.
		bySweeper := 0
		for _, e := range events {
			if e.EventType == domain.JobEventCancelled && e.Details["resolved_by"] == "lease_sweeper" {
				bySweeper++
			}
		}
		declined, expired, late := count(domain.JobEventDeclined), count(domain.JobEventLeaseExpired)+bySweeper, count(domain.JobEventDiagnosticLateResult)
		switch a.State {
		case domain.AttemptDeclined:
			if declineErr != nil || declined != 1 || expired != 0 || late != 0 {
				t.Fatalf("round %d: attempt DECLINED but decline err %v, %d JOB_DECLINED, %d LEASE_EXPIRED, %d late", round, declineErr, declined, expired, late)
			}
		case domain.AttemptLost, domain.AttemptCancelled:
			// Closed by the sweeper (LEASE_EXPIRED) or by the decline's own terminal-job cleanup
			// (DIAGNOSTIC_LATE_RESULT, the cancel having made the job terminal first); the sweeper counts as LEASE_EXPIRED or its JOB_CANCELLED: exactly one of them.
			if declineErr == nil || declined != 0 || expired+late != 1 {
				t.Fatalf("round %d: attempt %s but decline err %v, %d JOB_DECLINED, %d LEASE_EXPIRED, %d late", round, a.State, declineErr, declined, expired, late)
			}
		default:
			t.Fatalf("round %d: attempt still %s (sweep result %+v)", round, a.State, swept)
		}
		if j, _ := h.Repo.GetJob(ctx, jobID); j.State != domain.StateCancelled {
			t.Fatalf("round %d: job %s, want CANCELLED (cancel wins on every order)", round, j.State)
		}
	}
}

// Two concurrent declines of one attempt: one succeeds, the other is stale.
func TestPostgresRepository_DeclineAttempt_TwoConcurrent_OneWins(t *testing.T) {
	h, _ := declineConcSetup(t)
	ctx := context.Background()
	for round := range 5 {
		jobID := fmt.Sprintf("job_%d", round)
		storagetest.AdmissionSubmit(t, h, jobID, 512)
		att, err := h.Repo.DispatchJob(ctx, jobID, "w_1")
		if err != nil {
			t.Fatalf("DispatchJob: %v", err)
		}
		errs := make([]error, 2)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = h.Repo.DeclineAttempt(ctx, jobID, att.ID, att.LeaseToken, "w_1", domain.DeclineMemory, declineParams())
			}()
		}
		close(start)
		wg.Wait()
		ok, stale := 0, 0
		for _, e := range errs {
			switch {
			case e == nil:
				ok++
			case errors.Is(e, domain.ErrStaleAttempt):
				stale++
			default:
				t.Fatalf("round %d: unexpected error %v", round, e)
			}
		}
		if ok != 1 || stale != 1 {
			t.Fatalf("round %d: %d successes and %d stale, want 1 and 1 (%v)", round, ok, stale, errs)
		}
		events, _ := h.Repo.ListEventsByJob(ctx, jobID)
		n := 0
		for _, e := range events {
			if e.EventType == domain.JobEventDeclined {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("round %d: %d JOB_DECLINED events, want 1", round, n)
		}
	}
}
