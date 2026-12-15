package main

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

type retentionCountRepo struct {
	storage.Repository
	retention atomic.Int64
}

func (r *retentionCountRepo) DeleteExpiredAuditEvents(ctx context.Context, retention time.Duration, limit int) (int, error) {
	r.retention.Store(int64(retention))
	return 0, nil
}

// TestMain_ConfigureService_AppliesAuditRetention: MINICLOUD_AUDIT_RETENTION reaches the lease sweeper
// through configureService (a sweeper tick deletes with that retention), and is logged at startup;
// 0 makes no delete call.
func TestMain_ConfigureService_AppliesAuditRetention(t *testing.T) {
	for _, retention := range []time.Duration{0, 48 * time.Hour} {
		logs := captureLogs(t)
		cfg := testConfig()
		cfg.AuditRetention = retention
		repo := &retentionCountRepo{Repository: newMemoryRepository(cfg)}
		svc := newTestService(cfg, repo)
		if err := configureService(svc, cfg); err != nil {
			t.Fatal(err)
		}
		if err := svc.NewLeaseSweeper(time.Second).Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := time.Duration(repo.retention.Load()); got != retention {
			t.Fatalf("sweeper deleted with retention %v, want %v", got, retention)
		}
		logged := false
		logs.mu.Lock()
		for _, r := range logs.records {
			r.Attrs(func(a slog.Attr) bool {
				logged = logged || (r.Message == "audit event retention" && a.Key == "retention" && a.Value.String() == retention.String())
				return true
			})
		}
		logs.mu.Unlock()
		if !logged {
			t.Fatalf("no startup line with the effective retention %v", retention)
		}
	}
}
