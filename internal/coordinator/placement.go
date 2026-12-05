package coordinator

import (
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Placement settings of ADR-0023 slice V2-3c (decision D5). The pass and the round-robin claim get
// them per call (assignParamsLocked, the ClaimOptions of pollRoundRobinLocked), the sweeper steps in
// storage.UnplaceableParams, and SubmitJob and DispatchNextJob through the repository's
// storage.PlacementConfigurable, which pushPlacementLocked keeps in step with the same values.

// SetPlacementSettings sets the memory reserve (MINICLOUD_RESOURCE_MEMORY_*), the decline cool-down
// and the unplaceable time limit. internal/config validates them (ADR-0023 Section 10).
func (s *Service) SetPlacementSettings(mem domain.MemoryHeadroom, cooldown, unplaceableTimeout time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.placementMemory = mem
	s.placementCooldown = cooldown
	s.unplaceableTimeout = unplaceableTimeout
	s.pushPlacementLocked()
}

// pushPlacementLocked hands the repository the placement inputs of SubmitJob and DispatchNextJob.
// The caller holds s.mu, or is NewService before the service is shared.
func (s *Service) pushPlacementLocked() {
	if pc, ok := s.repo.(storage.PlacementConfigurable); ok {
		pc.SetPlacementSettings(storage.PlacementSettings{
			Memory:        s.placementMemory,
			Cooldown:      s.placementCooldown,
			WorkerTimeout: s.workerTimeout,
			BatchLimit:    s.assignment.BatchLimit,
		})
	}
}
