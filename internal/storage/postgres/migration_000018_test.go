package postgres_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
	"github.com/jackc/pgx/v5"
)

func TestPostgres_ListJobs(t *testing.T) {
	storagetest.RunJobListConformance(t, func(t *testing.T) storagetest.AuthRepo {
		pool, _ := setupTestPool(t)
		return postgres.NewRepository(pool)
	})
}

// TestMigration000018_UpgradeFrom17AddsListIndexes applies 000018 to a database at 000017 that holds a
// job: one migration applied, earlier checksums unchanged, the two partial indexes, a re-run applying nothing.
func TestMigration000018_UpgradeFrom17AddsListIndexes(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()
	m17, all := migrationsUpTo(t, 16) // version 15 is unused, so entry 16 is version 17
	if len(all) < 17 || all[16].Name != "000018_jobs_owner_list_index.sql" {
		t.Fatalf("migration after 000017 is not 000018_jobs_owner_list_index.sql; got %d migrations (last %q)", len(all), all[len(all)-1].Name)
	}
	if n, err := m17.Migrate(ctx, conn); err != nil || n != 16 {
		t.Fatalf("migrating to 000017: applied=%d err=%v", n, err)
	}
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state) VALUES ('job_old', 'echo', '{}', 'QUEUED')`)
	checksumsSQL := `SELECT version::text || ':' || sha256_checksum FROM schema_migrations ORDER BY version`
	before := scanStrings(t, conn, checksumsSQL)
	m18, _ := migrationsUpTo(t, 17)
	if n, err := m18.Migrate(ctx, conn); err != nil || n != 1 {
		t.Fatalf("upgrading 000017 -> 000018: applied=%d err=%v", n, err)
	}
	after := scanStrings(t, conn, checksumsSQL)
	if len(after) != 17 || strings.Join(after[:16], "|") != strings.Join(before, "|") || after[16] != "18:"+all[16].Checksum {
		t.Fatalf("checksums before %v after %v", before, after)
	}
	defs := scanStrings(t, conn, `SELECT indexdef FROM pg_indexes WHERE schemaname = $1 AND indexname LIKE 'idx_jobs_owner_%created' ORDER BY indexname`, schema)
	if len(defs) != 2 || !strings.HasSuffix(defs[0], "(owner_client_id, created_at DESC, id DESC) WHERE (owner_client_id IS NOT NULL)") ||
		!strings.HasSuffix(defs[1], "(owner_client_id, state, created_at DESC, id DESC) WHERE (owner_client_id IS NOT NULL)") {
		t.Fatalf("indexes = %v", defs)
	}
	if n, err := m18.Migrate(ctx, conn); err != nil || n != 0 {
		t.Fatalf("re-run after 000018: applied=%d err=%v, want 0 and nil", n, err)
	}
}

// explainer returns the plan of a statement instead of its rows.
type explainer struct{ conn *pgx.Conn }

func (e explainer) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return e.conn.Query(ctx, "EXPLAIN "+sql, args...)
}

// TestListJobs_PlannerUsesOwnerIndexes: among 20000 finished jobs of another client, the list of a
// client with few or no jobs, and a state filter that matches nothing, never read the whole table.
func TestListJobs_PlannerUsesOwnerIndexes(t *testing.T) {
	conn, _ := setupTestSchema(t)
	ctx := context.Background()
	if _, err := postgres.NewMigrator().Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	mustExec(t, conn, `INSERT INTO api_clients (id, name, scopes) VALUES ('cl_big', 'big', '{}'), ('cl_few', 'few', '{}')`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, created_at, owner_client_id)
		SELECT 'j' || g, 'echo', '{}', 'SUCCEEDED', now() - interval '1 day' + g * interval '1 ms', CASE WHEN g <= 5 THEN 'cl_few' ELSE 'cl_big' END
		FROM generate_series(1, 20000) g`)
	mustExec(t, conn, `ANALYZE jobs`)
	big, few, none := "cl_big", "cl_few", "cl_none"
	after := &storage.JobCursor{CreatedAt: time.Now(), ID: "j9"}
	for name, tc := range map[string]struct {
		q     storage.JobListQuery
		index string
	}{
		"few":        {storage.JobListQuery{Owner: &few, Limit: 50}, "idx_jobs_owner_created"},
		"few page 2": {storage.JobListQuery{Owner: &few, Limit: 50, After: after}, "idx_jobs_owner_created"},
		"none":       {storage.JobListQuery{Owner: &none, Limit: 50}, "idx_jobs_owner_created"},
		"big state":  {storage.JobListQuery{Owner: &big, State: domain.StateCancelled, Limit: 50}, "idx_jobs_owner_state_created"},
	} {
		rows, err := postgres.QueryJobList(ctx, explainer{conn}, tc.q)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		plan := strings.Join(lines, "\n")
		if !strings.Contains(plan, tc.index+" ") || strings.Contains(plan, "Seq Scan") || strings.Contains(plan, "Sort") {
			t.Errorf("%s: plan does not read %s in order:\n%s", name, tc.index, plan)
		}
	}
}
