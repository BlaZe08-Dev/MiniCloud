package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// TestConformance_Audit runs the V3-2f audit cases on PostgreSQL.
func TestConformance_Audit(t *testing.T) {
	storagetest.RunAuditConformance(t, func(t *testing.T) (storagetest.AuthRepo, storagetest.AuditAger) {
		pool, _ := setupTestPool(t)
		return postgres.NewRepository(pool), func(t *testing.T, d time.Duration) {
			if _, err := pool.Exec(context.Background(), `UPDATE audit_events SET at = at - $1 * interval '1 microsecond'`, d.Microseconds()); err != nil {
				t.Fatal(err)
			}
		}
	})
}
