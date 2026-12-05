package coordinator_test

import (
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

type placementSpyRepo struct {
	*sweepFakeRepo
	settings []storage.PlacementSettings
}

func (r *placementSpyRepo) SetPlacementSettings(s storage.PlacementSettings) {
	r.settings = append(r.settings, s)
}

// TestAudit_V23c_Coordinator_SetAssignmentSettingsKeepsBatchLimitInStep (Attack 9):
// SetAssignmentSettings calls pushPlacementLocked so BatchLimit in PlacementSettings stays in step.
func TestAudit_V23c_Coordinator_SetAssignmentSettingsKeepsBatchLimitInStep(t *testing.T) {
	repo := &placementSpyRepo{sweepFakeRepo: newSweepFakeRepo()}
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 256}, time.Minute, 5*time.Minute)

	a := coordinator.DefaultAssignmentSettings()
	a.BatchLimit = 17
	if err := svc.SetAssignmentSettings(a); err != nil {
		t.Fatalf("SetAssignmentSettings: %v", err)
	}
	last := repo.settings[len(repo.settings)-1]
	if last.BatchLimit != 17 || last.Memory.MinFreeReserveMB != 256 || last.Cooldown != time.Minute {
		t.Fatalf("last PlacementSettings = %+v, want BatchLimit=17 MinFreeReserveMB=256 Cooldown=1m", last)
	}
}
