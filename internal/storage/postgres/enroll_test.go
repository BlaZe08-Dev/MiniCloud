package postgres_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// TestConformance_Enroll runs the V3-2c enrollment and node credential cases on PostgreSQL.
func TestConformance_Enroll(t *testing.T) {
	storagetest.RunEnrollConformance(t, func(t *testing.T) storagetest.AuthRepo {
		pool, _ := setupTestPool(t)
		return postgres.NewRepository(pool)
	})
}

// TestEnroll_TokenHashedAtRest: enrollment_tokens holds the SHA-256 digest of the raw token and
// nowhere the raw token (as text or bytes, in any column). Positive control: the digest is found.
func TestEnroll_TokenHashedAtRest(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()
	if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_admin", Name: "admin", Scopes: []string{storage.ScopeAdmin}}); err != nil {
		t.Fatal(err)
	}
	raw, hash, _ := storage.NewEnrollToken()
	if err := repo.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: "et_1", Hash: hash, CreatedBy: "cl_admin"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := repo.Enroll(ctx, hash, "box", storagetest.NewTestCred(storagetest.EnrollNodeID(1))); err != nil {
		t.Fatal(err)
	}
	var dump string
	var stored []byte
	if err := pool.QueryRow(ctx, `SELECT row_to_json(e)::text, token_hash FROM enrollment_tokens e`).Scan(&dump, &stored); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, storage.HashAPIToken(raw)) {
		t.Fatal("control: stored digest is not SHA-256 of the raw token")
	}
	if strings.Contains(dump, raw) || strings.Contains(dump, raw[4:]) || bytes.Contains(stored, []byte(raw)) {
		t.Fatalf("raw token stored: %s", dump)
	}
}
