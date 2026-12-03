package storage

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// In-memory node storage (ADR-0022, slice V2-1b). It follows the rules of the PostgreSQL
// implementation under the repository mutex, with the injected Clock standing in for database
// time, so both repositories behave identically through the conformance suite
// (storagetest.RunNodeConformanceTests).

type inMemoryHardwareRow struct {
	version         int
	contractVersion int
	agentVersion    string
	hardware        domain.NodeHardware
	contentHash     string
	reportedAt      time.Time
}

type inMemoryTelemetryRow struct {
	contractVersion int
	sessionID       string
	seq             int64
	receivedAt      time.Time
	sampledAt       time.Time
	expiresAt       time.Time
	telemetry       domain.NodeTelemetry
}

type inMemoryNode struct {
	id          string
	displayName string
	createdAt   time.Time
	lastSeenAt  time.Time
	interval    time.Duration         // the telemetry interval last assigned (nodes.telemetry_interval_ms)
	hardware    []inMemoryHardwareRow // ascending version; the last element is current
	telemetry   *inMemoryTelemetryRow
}

func cloneInt64(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneString(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneHardware(h domain.NodeHardware) domain.NodeHardware {
	h.CPUModel = cloneString(h.CPUModel)
	h.CPULogicalCores = cloneInt64(h.CPULogicalCores)
	h.CPUPhysicalCores = cloneInt64(h.CPUPhysicalCores)
	h.MemoryTotalBytes = cloneInt64(h.MemoryTotalBytes)
	h.DiskTotalBytes = cloneInt64(h.DiskTotalBytes)
	h.GPUCount = cloneInt64(h.GPUCount)
	h.GPUModel = cloneString(h.GPUModel)
	h.GPUVRAMTotalBytes = cloneInt64(h.GPUVRAMTotalBytes)
	return h
}

func cloneTelemetry(t domain.NodeTelemetry) domain.NodeTelemetry {
	t.CPULoad1mMilli = cloneInt64(t.CPULoad1mMilli)
	t.MemoryAvailableBytes = cloneInt64(t.MemoryAvailableBytes)
	t.DiskFreeBytes = cloneInt64(t.DiskFreeBytes)
	return t
}

// RegisterNode implements storage.Repository (ADR-0022 Section 8.1) under the repository mutex.
func (r *InMemoryRepository) RegisterNode(ctx context.Context, reg domain.NodeRegistration, limit domain.HardwareChangePolicy, telemetryInterval time.Duration) (*domain.NodeRegistrationResult, error) {
	if err := reg.Validate(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.clock.Now().UTC()
	hash := reg.Hardware.ContentHash()
	newRow := func(version int) inMemoryHardwareRow {
		return inMemoryHardwareRow{
			version:         version,
			contractVersion: reg.ContractVersion,
			agentVersion:    reg.AgentVersion,
			hardware:        cloneHardware(reg.Hardware),
			contentHash:     hash,
			reportedAt:      now,
		}
	}

	n, exists := r.nodes[reg.NodeID]
	if !exists {
		r.nodes[reg.NodeID] = &inMemoryNode{
			id:          reg.NodeID,
			displayName: reg.DisplayName,
			createdAt:   now,
			lastSeenAt:  now,
			interval:    telemetryInterval,
			hardware:    []inMemoryHardwareRow{newRow(1)},
		}
		return &domain.NodeRegistrationResult{HardwareVersion: 1, TelemetryInterval: telemetryInterval}, nil
	}
	update := func() { n.displayName, n.lastSeenAt, n.interval = reg.DisplayName, now, telemetryInterval }
	if len(n.hardware) == 0 {
		update()
		n.hardware = []inMemoryHardwareRow{newRow(1)}
		return &domain.NodeRegistrationResult{HardwareVersion: 1, TelemetryInterval: telemetryInterval}, nil
	}

	newest := n.hardware[len(n.hardware)-1]
	if newest.contentHash == hash {
		// Unchanged hardware: never limited, never a hardware row. The nodes row is written only
		// when the name or the assigned interval changed or last_seen_at is NodeLastSeenRefresh old.
		seenRecently := now.Sub(n.lastSeenAt) < domain.NodeLastSeenRefresh
		if n.displayName != reg.DisplayName || n.interval != telemetryInterval || !seenRecently {
			update()
		}
		return &domain.NodeRegistrationResult{HardwareVersion: newest.version, TelemetryInterval: telemetryInterval}, nil
	}

	history := make([]domain.HardwareVersionTime, 0, len(n.hardware))
	for _, h := range n.hardware {
		history = append(history, domain.HardwareVersionTime{Version: h.version, ReportedAt: h.reportedAt})
	}
	if retryAfter, limited := domain.HardwareChangeLimit(history, now, limit); limited {
		return nil, &domain.NodeRateLimitedError{RetryAfter: retryAfter}
	}
	update()
	n.hardware = append(n.hardware, newRow(newest.version+1))
	if over := len(n.hardware) - domain.MaxHardwareHistory; over > 0 {
		n.hardware = append([]inMemoryHardwareRow(nil), n.hardware[over:]...)
	}
	return &domain.NodeRegistrationResult{HardwareVersion: newest.version + 1, TelemetryInterval: telemetryInterval}, nil
}

// RecordNodeTelemetry implements storage.Repository (ADR-0022 Section 3.3) under the repository
// mutex. Order of outcomes: unknown node (ErrNodeNotFound), then a sample age that puts sampled_at
// before the node's created_at (ErrInvalidRequest, nothing written), then the session and sequence
// rule (ErrTelemetryOutOfOrder). The clock is read once; the same value decides and is stored. The
// check is a direct map lookup only: no worker scan and no view building. expires_at uses the
// interval stored before this report; then telemetryInterval is stored.
func (r *InMemoryRepository) RecordNodeTelemetry(ctx context.Context, nodeID string, report domain.NodeTelemetryReport, telemetryInterval time.Duration) error {
	if err := report.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	n, exists := r.nodes[nodeID]
	if !exists {
		return domain.ErrNodeNotFound
	}
	now := r.clock.Now().UTC()
	sampledAt := now.Add(-time.Duration(report.SampleAgeMS) * time.Millisecond)
	if sampledAt.Before(n.createdAt) {
		return fmt.Errorf("%w: sample_age_ms puts sampled_at before the node was created", domain.ErrInvalidRequest)
	}
	if t := n.telemetry; t != nil && t.sessionID == report.SessionID && t.seq >= report.Seq {
		return domain.ErrTelemetryOutOfOrder
	}
	n.telemetry = &inMemoryTelemetryRow{
		contractVersion: report.ContractVersion,
		sessionID:       report.SessionID,
		seq:             report.Seq,
		receivedAt:      now,
		sampledAt:       sampledAt,
		expiresAt:       domain.TelemetryExpiresAt(now, n.interval),
		telemetry:       cloneTelemetry(report.NodeTelemetry),
	}
	n.interval = telemetryInterval
	return nil
}

// GetNode implements storage.Repository.
func (r *InMemoryRepository) GetNode(ctx context.Context, nodeID string) (*domain.NodeView, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	n, exists := r.nodes[nodeID]
	if !exists {
		return nil, domain.ErrNodeNotFound
	}
	return r.nodeViewLocked(n, r.workerIDsByNodeLocked(), r.clock.Now()), nil
}

// ListNodes implements storage.Repository: the nodes with id > afterID in ascending order, at most
// limit of them. It never returns a nil slice (audit A-05a).
func (r *InMemoryRepository) ListNodes(ctx context.Context, afterID string, limit int) ([]*domain.NodeView, error) {
	if err := domain.ValidateNodePageLimit(limit); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]string, 0, len(r.nodes))
	for id := range r.nodes {
		if id > afterID {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if len(ids) > limit {
		ids = ids[:limit]
	}
	// One pass over the workers per call, not one per node (audit A-03).
	byNode := r.workerIDsByNodeLocked()
	now := r.clock.Now()
	views := make([]*domain.NodeView, 0, len(ids))
	for _, id := range ids {
		views = append(views, r.nodeViewLocked(r.nodes[id], byNode, now))
	}
	return views, nil
}

// CountNodes implements storage.Repository.
func (r *InMemoryRepository) CountNodes(ctx context.Context) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.nodes), nil
}

// workerScanHook is set only by tests (inmemory_export_test.go). It is called once per worker entry
// visited by workerIDsByNodeLocked, so a test can prove the cost is O(workers) per call.
var workerScanHook func()

// workerIDsByNodeLocked maps each node ID to the sorted IDs of the workers that name it, in one
// pass over the workers. Must be called with mu held.
func (r *InMemoryRepository) workerIDsByNodeLocked() map[string][]string {
	byNode := make(map[string][]string)
	for id, w := range r.workers {
		if workerScanHook != nil {
			workerScanHook()
		}
		if w.NodeID != nil {
			byNode[*w.NodeID] = append(byNode[*w.NodeID], id)
		}
	}
	for _, ids := range byNode {
		sort.Strings(ids)
	}
	return byNode
}

// nodeViewLocked builds the read model of n from the per-call worker map; now decides stale. Must
// be called with mu held.
func (r *InMemoryRepository) nodeViewLocked(n *inMemoryNode, byNode map[string][]string, now time.Time) *domain.NodeView {
	v := &domain.NodeView{
		ID:                  n.id,
		DisplayName:         n.displayName,
		CreatedAt:           n.createdAt,
		LastSeenAt:          n.lastSeenAt,
		TelemetryIntervalMS: n.interval.Milliseconds(),
		WorkerIDs:           []string{},
	}
	if len(n.hardware) > 0 {
		cur := n.hardware[len(n.hardware)-1]
		v.Hardware = &domain.NodeHardwareView{
			Version:         cur.version,
			ContractVersion: cur.contractVersion,
			AgentVersion:    cur.agentVersion,
			ReportedAt:      cur.reportedAt,
			NodeHardware:    cloneHardware(cur.hardware),
		}
	}
	if t := n.telemetry; t != nil {
		v.Telemetry = &domain.NodeTelemetryView{
			ContractVersion: t.contractVersion,
			ReceivedAt:      t.receivedAt,
			SampledAt:       t.sampledAt,
			ExpiresAt:       t.expiresAt,
			Stale:           !now.Before(t.expiresAt),
			NodeTelemetry:   cloneTelemetry(t.telemetry),
		}
	}
	if ids := byNode[n.id]; len(ids) > 0 {
		v.WorkerIDs = append(v.WorkerIDs, ids...)
	}
	return v
}

// NodeSnapshot returns the admission inputs of nodeID under one read lock (Repository.NodeSnapshot).
func (r *InMemoryRepository) NodeSnapshot(ctx context.Context, nodeID string) (*domain.NodeSnapshot, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	n, ok := r.nodes[nodeID]
	if !ok {
		return nil, domain.ErrNodeNotFound
	}
	now := r.clock.Now()
	var active []domain.ActiveDemand
	for _, a := range r.attempts {
		if a.NodeID != nil && *a.NodeID == nodeID && a.DemandMemoryMB != nil &&
			(a.State == domain.AttemptPending || a.State == domain.AttemptRunning) {
			active = append(active, domain.ActiveDemand{MemoryMB: *a.DemandMemoryMB, StartedAt: a.StartedAt})
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].StartedAt.Before(active[j].StartedAt) })
	var reservations int64
	for _, j := range r.jobs {
		if j.AssignedNodeID != nil && *j.AssignedNodeID == nodeID && j.AssignedWorkerID != nil &&
			j.AssignmentExpiresAt != nil && j.AssignmentExpiresAt.After(now) {
			reservations += j.Requirements.DemandMB()
		}
	}
	return r.nodeViewLocked(n, nil, now).Snapshot(active, reservations), nil
}

// placementNodeLocked is the node a reservation or claim of j by workerID records: the worker's
// current node, and only for a job with requirements (ADR-0023 Section 5.4). Must be called with mu held.
func (r *InMemoryRepository) placementNodeLocked(j *domain.Job, workerID string) *string {
	if j.Requirements.IsEmpty() {
		return nil
	}
	return cloneString(r.workers[workerID].NodeID)
}

// demandSnapshot is the memory demand an attempt of j holds (nil without demand).
func demandSnapshot(j *domain.Job) *int64 {
	if j.Requirements == nil {
		return nil
	}
	return cloneInt64(j.Requirements.MemoryMB)
}
