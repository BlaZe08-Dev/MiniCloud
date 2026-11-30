package coordinator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// DefaultNodeMaxCount is the node ceiling default (audit A-04), a placeholder, not measured;
// cmd/coordinator overrides it from MINICLOUD_NODE_MAX_COUNT.
const DefaultNodeMaxCount = 10000

// SetNodeSettings sets the hardware change limit (OD-23: at most maxChanges changed hardware versions
// per node in any rolling window) and the node ceiling. maxChanges must be
// 1..domain.MaxHardwareMaxChanges so the kept history can always answer the count; window and
// maxCount must be positive. The startup bounds of the window (1m..24h) are internal/config's.
func (s *Service) SetNodeSettings(maxChanges int, window time.Duration, maxCount int) error {
	if maxChanges < 1 || maxChanges > domain.MaxHardwareMaxChanges {
		return fmt.Errorf("node hardware max changes must be 1..%d, got %d", domain.MaxHardwareMaxChanges, maxChanges)
	}
	if window <= 0 {
		return fmt.Errorf("node hardware change window must be positive, got %v", window)
	}
	if maxCount <= 0 {
		return fmt.Errorf("node max count must be positive, got %d", maxCount)
	}
	s.nodeHardwareLimit = domain.HardwareChangePolicy{MaxChanges: maxChanges, Window: window}
	s.nodeMaxCount = maxCount
	return nil
}

// SetNodeTelemetryInterval sets the telemetry interval the coordinator assigns to every node
// (MINICLOUD_NODE_TELEMETRY_INTERVAL, OD-23): domain.MinTelemetryInterval..MaxTelemetryInterval.
func (s *Service) SetNodeTelemetryInterval(d time.Duration) error {
	if err := domain.ValidateTelemetryInterval(d); err != nil {
		return err
	}
	s.nodeTelemetryInterval = d
	return nil
}

// RegisterNode validates a node registration (ADR-0022 Section 9) and stores it. The node ceiling is
// soft: before a new ID is registered, CountNodes is compared with the ceiling, but the check and
// the insert are not one transaction, so concurrent registrations of new IDs may overshoot it by at
// most the number of concurrent requests. A node that already exists is never refused by it.
func (s *Service) RegisterNode(ctx context.Context, reg domain.NodeRegistration) (*domain.NodeRegistrationResult, error) {
	if err := domain.ValidateNodeID(reg.NodeID); err != nil {
		return nil, err
	}
	if !domain.IsSupportedContractVersion(reg.ContractVersion) {
		return nil, domain.ErrUnsupportedContractVersion
	}
	if err := reg.Validate(); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetNode(ctx, reg.NodeID); err != nil {
		if !errors.Is(err, domain.ErrNodeNotFound) {
			return nil, err
		}
		n, err := s.repo.CountNodes(ctx)
		if err != nil {
			return nil, err
		}
		if n >= s.nodeMaxCount {
			slog.Warn("node limit reached; new node refused", "node_id", reg.NodeID, "class", "node_limit_reached")
			return nil, domain.ErrNodeLimitReached
		}
	}
	res, err := s.repo.RegisterNode(ctx, reg, s.nodeHardwareLimit, s.nodeTelemetryInterval)
	if err != nil {
		if errors.Is(err, domain.ErrNodeRateLimited) {
			slog.Info("node registration rate limited", "node_id", reg.NodeID, "class", "rate_limited")
		}
		return nil, err
	}
	return res, nil
}

// RecordNodeTelemetry validates and stores a telemetry report. The coordinator keeps only the
// stateless checks (node id, contract version, report.Validate). The rules that need state are
// enforced by storage on the repository clock, in this order: unknown node (ErrNodeNotFound, 404),
// then sample_age_ms putting sampled_at before the node's created_at (ErrInvalidRequest, 400), then
// the session and sequence rule (ErrTelemetryOutOfOrder, 409). It never reads the node first
// (ADR-0022 Section 8.3: one conditional upsert per report). An accepted report returns the
// interval now assigned to the node, so a changed setting reaches a running node within one report.
func (s *Service) RecordNodeTelemetry(ctx context.Context, nodeID string, report domain.NodeTelemetryReport) (time.Duration, error) {
	if err := domain.ValidateNodeID(nodeID); err != nil {
		return 0, err
	}
	if !domain.IsSupportedContractVersion(report.ContractVersion) {
		return 0, domain.ErrUnsupportedContractVersion
	}
	if err := report.Validate(); err != nil {
		return 0, err
	}
	interval := s.nodeTelemetryInterval
	if err := s.repo.RecordNodeTelemetry(ctx, nodeID, report, interval); err != nil {
		return 0, err
	}
	return interval, nil
}

// GetNode returns the read model of one node.
func (s *Service) GetNode(ctx context.Context, nodeID string) (*domain.NodeView, error) {
	if err := domain.ValidateNodeID(nodeID); err != nil {
		return nil, err
	}
	return s.repo.GetNode(ctx, nodeID)
}

// ListNodes returns one page of nodes after afterID ("" for the start), at most limit.
func (s *Service) ListNodes(ctx context.Context, afterID string, limit int) ([]*domain.NodeView, error) {
	if err := domain.ValidateNodePageLimit(limit); err != nil {
		return nil, err
	}
	if afterID != "" {
		if err := domain.ValidateNodeID(afterID); err != nil {
			return nil, err
		}
	}
	return s.repo.ListNodes(ctx, afterID, limit)
}

// NodeNow returns the coordinator clock, used by the API for the display-only telemetry age.
func (s *Service) NodeNow() time.Time { return s.clock.Now() }
