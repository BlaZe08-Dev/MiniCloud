package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

func TestPostgres_CountOpenJobs(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()

	if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_a", Name: "a", Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_b", Name: "b", Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
		t.Fatal(err)
	}

	clA, clB := "cl_a", "cl_b"
	for _, j := range []*domain.Job{
		{ID: "j_a1", TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued, MaxAttempts: 1, TimeoutSeconds: 10, OwnerClientID: &clA},
		{ID: "j_a2", TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued, MaxAttempts: 1, TimeoutSeconds: 10, OwnerClientID: &clA},
		{ID: "j_b1", TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued, MaxAttempts: 1, TimeoutSeconds: 10, OwnerClientID: &clB},
	} {
		if err := repo.SubmitJob(ctx, j); err != nil {
			t.Fatalf("SubmitJob(%s): %v", j.ID, err)
		}
	}

	if n, err := repo.CountOpenJobs(ctx, &clA); err != nil || n != 2 {
		t.Fatalf("CountOpenJobs(clA) = %d (err=%v), want 2", n, err)
	}
	if n, err := repo.CountOpenJobs(ctx, &clB); err != nil || n != 1 {
		t.Fatalf("CountOpenJobs(clB) = %d (err=%v), want 1", n, err)
	}
	if n, err := repo.CountOpenJobs(ctx, nil); err != nil || n != 3 {
		t.Fatalf("CountOpenJobs(nil) = %d (err=%v), want 3", n, err)
	}

	// Cancelling j_a1 decrements both clA and global counts.
	if _, err := repo.CancelJob(ctx, "j_a1"); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.CountOpenJobs(ctx, &clA); err != nil || n != 1 {
		t.Fatalf("CountOpenJobs(clA) after cancel = %d (err=%v), want 1", n, err)
	}
	if n, err := repo.CountOpenJobs(ctx, nil); err != nil || n != 2 {
		t.Fatalf("CountOpenJobs(nil) after cancel = %d (err=%v), want 2", n, err)
	}
}

func TestPostgres_Enroll_NodeMaxCount(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool, postgres.WithNodeMaxCount(2))
	ctx := context.Background()

	if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_admin", Name: "admin", Scopes: []string{storage.ScopeAdmin}}); err != nil {
		t.Fatal(err)
	}
	newTok := func(id string, nodeID *string) []byte {
		_, hash, _ := storage.NewEnrollToken()
		if err := repo.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: id, Hash: hash, NodeID: nodeID, CreatedBy: "cl_admin"}, time.Hour); err != nil {
			t.Fatal(err)
		}
		return hash
	}

	n1 := storagetest.EnrollNodeID(1)
	n2 := storagetest.EnrollNodeID(2)
	n3 := storagetest.EnrollNodeID(3)

	if err := repo.Enroll(ctx, newTok("et_1", nil), "n1", storagetest.NewTestCred(n1)); err != nil {
		t.Fatalf("enroll n1: %v", err)
	}
	if err := repo.Enroll(ctx, newTok("et_2", nil), "n2", storagetest.NewTestCred(n2)); err != nil {
		t.Fatalf("enroll n2: %v", err)
	}

	// 3rd new node exceeds cap -> ErrNodeLimitReached and token is NOT consumed.
	tok3 := newTok("et_3", nil)
	if err := repo.Enroll(ctx, tok3, "n3", storagetest.NewTestCred(n3)); !errors.Is(err, domain.ErrNodeLimitReached) {
		t.Fatalf("enroll n3 over cap: err=%v, want ErrNodeLimitReached", err)
	}
	var usedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT used_at FROM enrollment_tokens WHERE id = 'et_3'`).Scan(&usedAt); err != nil {
		t.Fatal(err)
	}
	if usedAt != nil {
		t.Fatalf("token et_3 was consumed despite ErrNodeLimitReached (used_at=%v)", usedAt)
	}

	// Existing node n1 can re-enroll with a node-bound token at the cap.
	if err := repo.Enroll(ctx, newTok("et_4", &n1), "n1", storagetest.NewTestCred(n1)); err != nil {
		t.Fatalf("re-enroll existing n1 at cap: %v", err)
	}
}
