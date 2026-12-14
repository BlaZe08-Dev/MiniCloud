package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock proves ADR-0025 Section 6.6 step 2 (SEC-027):
// a request with a wrong token, a wrong worker or an attempt that is not the job's never waits for
// the jobs row lock. A second connection holds SELECT ... FOR UPDATE on the job row; each rejected
// request must answer while that lock is held. The control (a valid commit) must block until its
// context expires, which shows the hold is real and the test can see a lock wait.
func TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()

	for _, w := range []string{"w1", "w2"} {
		if err := repo.UpsertWorker(ctx, &domain.Worker{ID: w, Version: "v1.0.0", TotalSlots: 1, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{"echo"}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, j := range []string{"j1", "j2"} {
		if err := repo.SubmitJob(ctx, &domain.Job{ID: j, TaskType: "echo", Payload: []byte(`{"message":"x"}`), State: domain.StateQueued, MaxAttempts: 3, TimeoutSeconds: 30}); err != nil {
			t.Fatal(err)
		}
	}
	att, err := repo.DispatchJob(ctx, "j1", "w1")
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := repo.DispatchJob(ctx, "j2", "w2")
	if err != nil {
		t.Fatal(err)
	}

	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(ctx)
	if _, err := holder.Exec(ctx, `SELECT 1 FROM jobs WHERE id = 'j1' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}

	commit := func(c context.Context, attID, tok, w string) error {
		_, err := repo.CommitAttempt(c, "j1", attID, tok, w, domain.AttemptOutcome{Output: "ok"}, nil)
		return err
	}
	renew := func(c context.Context, attID, tok, w string) error {
		_, err := repo.RenewLease(c, "j1", attID, tok, w)
		return err
	}
	decline := func(c context.Context, attID, tok, w string) error {
		_, err := repo.DeclineAttempt(c, "j1", attID, tok, w, domain.DeclineMemory, storage.DeclineParams{MaxDeclines: 5})
		return err
	}
	methods := map[string]func(context.Context, string, string, string) error{"commit": commit, "renew": renew, "decline": decline}
	cases := []struct {
		name, attID, tok, w string
		want                error
	}{
		{"wrong_token", att.ID, "wrong-token", "w1", domain.ErrStaleAttempt},
		{"wrong_worker", att.ID, att.LeaseToken, "w2", domain.ErrWorkerMismatch},
		{"unknown_attempt", "att_nope", att.LeaseToken, "w1", domain.ErrStaleAttempt},
		{"foreign_attempt", foreign.ID, foreign.LeaseToken, "w2", domain.ErrStaleAttempt},
	}
	for _, c := range cases {
		for name, m := range methods {
			t.Run(c.name+"/"+name, func(t *testing.T) {
				cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				err := m(cctx, c.attID, c.tok, c.w)
				if errors.Is(err, context.DeadlineExceeded) || cctx.Err() != nil {
					t.Fatalf("request waited for the jobs row lock: %v", err)
				}
				if !errors.Is(err, c.want) {
					t.Fatalf("error %v, want %v", err, c.want)
				}
			})
		}
	}

	t.Run("control_valid_commit_blocks", func(t *testing.T) {
		cctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
		if err := commit(cctx, att.ID, att.LeaseToken, "w1"); err == nil || cctx.Err() == nil {
			t.Fatalf("a valid commit did not wait for the held jobs row lock: %v", err)
		}
	})
}
