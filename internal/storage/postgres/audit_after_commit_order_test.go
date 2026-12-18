package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// TestAuditAfterID_LateCommitNotSkipped (V3-5i-audit F1): audit rows are written inside the
// transaction of the change they record, so a BIGSERIAL id taken first can commit last. A puller
// that pages with after_id=<last id seen> must still receive that row. Fails while
// ListAuditEventsAfter returns ids past a still-open lower id.
func TestAuditAfterID_LateCommitNotSkipped(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()

	slow, err := pool.Begin(ctx) // e.g. a container submit still running its transaction
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = slow.Rollback(ctx) }()
	var slowID int64
	if err := slow.QueryRow(ctx, `INSERT INTO audit_events (actor_kind, actor_id, event, target)
		VALUES ('client', 'cl_a', 'container.submitted', 'job_slow') RETURNING id`).Scan(&slowID); err != nil {
		t.Fatal(err)
	}
	// A second, short change commits while the first is still open. It runs in a goroutine so a fix
	// that serialises audit inserts (the second waits for the first) does not deadlock this test.
	fastDone := make(chan error, 1)
	var fastID int64
	go func() {
		fastDone <- pool.QueryRow(ctx, `INSERT INTO audit_events (actor_kind, actor_id, event, target)
			VALUES ('client', 'cl_b', 'container.submitted', 'job_fast') RETURNING id`).Scan(&fastID)
	}()
	fastCommitted := false
	select {
	case err := <-fastDone:
		if err != nil {
			t.Fatal(err)
		}
		fastCommitted = true
	case <-time.After(500 * time.Millisecond):
	}

	// The puller pulls now and keeps the highest id it received as its cursor.
	var cursor int64
	first, err := repo.ListAuditEventsAfter(ctx, 0, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range first {
		cursor = ev.ID
	}
	if err := slow.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if !fastCommitted {
		if err := <-fastDone; err != nil {
			t.Fatal(err)
		}
	}

	seen := map[int64]bool{}
	for _, ev := range first {
		seen[ev.ID] = true
	}
	next, err := repo.ListAuditEventsAfter(ctx, cursor, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range next {
		seen[ev.ID] = true
	}
	if !seen[slowID] || !seen[fastID] {
		t.Fatalf("event %d (committed after event %d) is never returned: first pull %d events, cursor %d, next pull %d events",
			slowID, fastID, len(first), cursor, len(next))
	}
}
