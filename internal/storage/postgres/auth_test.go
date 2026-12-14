package postgres_test

import (
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// TestConformance_Auth runs the V3-2b client, token and job-owner cases on PostgreSQL.
func TestConformance_Auth(t *testing.T) {
	storagetest.RunAuthConformance(t, func(t *testing.T) storagetest.AuthRepo {
		pool, _ := setupTestPool(t)
		return postgres.NewRepository(pool)
	})
}
