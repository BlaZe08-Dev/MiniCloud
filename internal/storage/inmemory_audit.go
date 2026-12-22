package storage

import (
	"context"
	"maps"
	"time"
)

// auditLocked stores ev (the twin of an audit_events insert in the caller's transaction). The caller
// holds r.mu for writing.
func (r *InMemoryRepository) auditLocked(ev *AuditEvent) {
	r.auditSeq++
	cp := *ev
	cp.ID, cp.At, cp.Details = r.auditSeq, r.clock.Now(), maps.Clone(ev.Details)
	r.auditEvents = append(r.auditEvents, &cp)
}

func (r *InMemoryRepository) ListAuditEvents(ctx context.Context, since time.Duration, limit int) ([]*AuditEvent, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	cutoff := r.clock.Now().Add(-since)
	out := []*AuditEvent{}
	for i := len(r.auditEvents) - 1; i >= 0 && len(out) < limit; i-- {
		ev := r.auditEvents[i]
		if since > 0 && ev.At.Before(cutoff) {
			break // oldest first: every earlier event is older still
		}
		cp := *ev
		cp.Details = maps.Clone(ev.Details)
		out = append(out, &cp)
	}
	return out, nil
}

func (r *InMemoryRepository) ListAuditEventsAfter(ctx context.Context, afterID int64, since time.Duration, limit int) ([]*AuditEvent, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	cutoff := r.clock.Now().Add(-since)
	out := []*AuditEvent{}
	for _, ev := range r.auditEvents {
		if len(out) >= limit {
			break
		}
		if ev.ID <= afterID {
			continue
		}
		if since > 0 && ev.At.Before(cutoff) {
			continue
		}
		cp := *ev
		cp.Details = maps.Clone(ev.Details)
		out = append(out, &cp)
	}
	return out, nil
}

func (r *InMemoryRepository) DeleteExpiredAuditEvents(ctx context.Context, retention time.Duration, limit int) (int, error) {
	if retention <= 0 || limit <= 0 {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cutoff := r.clock.Now().Add(-retention)
	n := 0
	for n < len(r.auditEvents) && n < limit && r.auditEvents[n].At.Before(cutoff) {
		n++
	}
	r.auditEvents = append([]*AuditEvent(nil), r.auditEvents[n:]...)
	return n, nil
}
