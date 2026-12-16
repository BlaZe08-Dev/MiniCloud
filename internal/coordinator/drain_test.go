package coordinator_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestService_DrainedPollIsNoWork (ADR-0026 Section 5.2): under both dispatch policies a drained
// worker's poll answers ErrNoQueuedJobs (the API's 204) while a job is queued, re-registration keeps the
// drain (OD-50 B), and an UNHEALTHY worker still gets ErrWorkerUnhealthy. Control: after undrain the
// same poll claims the job.
func TestService_DrainedPollIsNoWork(t *testing.T) {
	for _, policy := range []string{string(domain.DispatchPolicyFifoPull), string(domain.DispatchPolicyRoundRobin)} {
		t.Run(policy, func(t *testing.T) {
			ctx := context.Background()
			svc, _, repo := setupTestCoordinator(10 * time.Second)
			if err := svc.SetDispatchPolicy(policy); err != nil {
				t.Fatal(err)
			}
			register := func(id string) {
				t.Helper()
				if err := svc.RegisterWorker(ctx, &domain.Worker{ID: id, Version: "v1", TotalSlots: 1, SupportedTasks: []string{"echo"}}); err != nil {
					t.Fatal(err)
				}
			}
			register("w_1")
			register("w_2")
			if _, err := svc.SubmitJob(ctx, "echo", []byte(`{"message":"hi"}`), 30, 3); err != nil {
				t.Fatal(err)
			}
			drain := repo.(storage.AuthRepository).SetWorkerDraining
			if err := drain(ctx, "w_1", true); err != nil {
				t.Fatal(err)
			}
			register("w_1")
			if a, err := svc.PollWork(ctx, "w_1"); !errors.Is(err, domain.ErrNoQueuedJobs) {
				t.Fatalf("drained poll: assignment %+v err %v, want ErrNoQueuedJobs", a, err)
			}
			if err := repo.UpsertWorker(ctx, &domain.Worker{ID: "w_2", Version: "v1", TotalSlots: 1, Status: domain.WorkerStatusUnhealthy, SupportedTasks: []string{"echo"}}); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.PollWork(ctx, "w_2"); !errors.Is(err, domain.ErrWorkerUnhealthy) {
				t.Fatalf("UNHEALTHY poll: %v, want ErrWorkerUnhealthy", err)
			}
			if err := drain(ctx, "w_1", false); err != nil {
				t.Fatal(err)
			}
			if a, err := svc.PollWork(ctx, "w_1"); err != nil || a == nil {
				t.Fatalf("control: undrained poll: assignment %+v err %v", a, err)
			}
		})
	}
}
