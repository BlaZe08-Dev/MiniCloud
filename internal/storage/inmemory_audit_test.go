package storage_test

import (
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

type auditClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *auditClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(time.Millisecond) // distinct, increasing instants
	return c.now
}

// TestConformance_Audit runs the V3-2f audit cases on the in-memory repository.
func TestConformance_Audit(t *testing.T) {
	storagetest.RunAuditConformance(t, func(t *testing.T) (storagetest.AuthRepo, storagetest.AuditAger) {
		clk := &auditClock{now: time.Now().UTC()}
		return storage.NewInMemoryRepository(storage.WithClock(clk)), func(t *testing.T, d time.Duration) {
			clk.mu.Lock()
			clk.now = clk.now.Add(d)
			clk.mu.Unlock()
		}
	})
}
