package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// TestAuditAfterID_LateCommitNotSkipped (V3-5i-audit F1): audit rows are written (insertAudit) inside
// the transaction of the change they record, so a BIGSERIAL id taken first can commit last. A puller
// that pages with after_id=<last id seen> must still receive that row. Fails while
// ListAuditEventsAfter can return ids past a lower id whose transaction is still open.
func TestAuditAfterID_LateCommitNotSkipped(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()
	ev := func(target string) *storage.AuditEvent {
		return &storage.AuditEvent{ActorKind: storage.ActorClient, ActorID: "cl_a", Event: storage.AuditContainerSubmitted, Target: target}
	}

	slow, err := pool.Begin(ctx) // e.g. a container submit whose transaction is still open
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = slow.Rollback(ctx) }()
	if err := postgres.InsertAudit(ctx, slow, ev("job_slow")); err != nil {
		t.Fatal(err)
	}
	// A second, short change commits meanwhile. It runs in a goroutine so a fix that serialises
	// audit inserts (the second waits for the first) does not deadlock this test.
	fastDone := make(chan error, 1)
	go func() {
		tx, err := pool.Begin(ctx)
		if err == nil {
			if err = postgres.InsertAudit(ctx, tx, ev("job_fast")); err == nil {
				err = tx.Commit(ctx)
			} else {
				_ = tx.Rollback(ctx)
			}
		}
		fastDone <- err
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
	seen := map[string]bool{}
	var cursor int64
	first, err := repo.ListAuditEventsAfter(ctx, 0, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range first {
		seen[e.Target], cursor = true, e.ID
	}
	if err := slow.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if !fastCommitted {
		if err := <-fastDone; err != nil {
			t.Fatal(err)
		}
	}
	next, err := repo.ListAuditEventsAfter(ctx, cursor, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range next {
		seen[e.Target] = true
	}
	if !seen["job_slow"] || !seen["job_fast"] {
		t.Fatalf("an event is never returned: seen %v; first pull %d events, cursor %d, next pull %d events",
			seen, len(first), cursor, len(next))
	}
}
