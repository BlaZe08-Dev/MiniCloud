package postgres_test

import (
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// ADR-0023 slice V2-3d1: the shared decline cases (storagetest/decline.go), one test per case.

func runDeclineCase(t *testing.T, name string) {
	t.Helper()
	for _, c := range storagetest.DeclineCases {
		if c.Name == name {
			c.Run(t, newPostgresPlacementHarness)
			return
		}
	}
	t.Fatalf("no decline case %q", name)
}

func TestUsedAttempts_BudgetAndBackoff(t *testing.T) {
	storagetest.RunUsedAttemptsBudgetAndBackoffConformance(t, newPostgresPlacementHarness)
}

func TestConformance_Decline_Requeue(t *testing.T) { runDeclineCase(t, "Requeue") }

func TestConformance_Decline_ReleasesDemandAndSlotInOneStep(t *testing.T) {
	runDeclineCase(t, "ReleasesDemandAndSlotInOneStep")
}

func TestConformance_Decline_UsesNoRetry(t *testing.T) { runDeclineCase(t, "UsesNoRetry") }

func TestConformance_Decline_CooldownMemoryBlocksEveryWorkerOfTheNode(t *testing.T) {
	runDeclineCase(t, "CooldownMemoryBlocksEveryWorkerOfTheNode")
}

func TestConformance_Decline_CooldownProbeUnknownBlocksOnlyTheWorker(t *testing.T) {
	runDeclineCase(t, "CooldownProbeUnknownBlocksOnlyTheWorker")
}

func TestConformance_Decline_CooldownContainerUnavailableBlocksOnlyTheWorker(t *testing.T) {
	runDeclineCase(t, "CooldownContainerUnavailableBlocksOnlyTheWorker")
}

func TestConformance_Decline_ContainerUnavailableOnlyForContainerAttempts(t *testing.T) {
	runDeclineCase(t, "ContainerUnavailableOnlyForContainerAttempts")
}

func TestConformance_Decline_CooldownWindowBoundary(t *testing.T) {
	runDeclineCase(t, "CooldownWindowBoundary")
}

func TestConformance_Decline_CapFailsTheJobAndNotOneEarlier(t *testing.T) {
	runDeclineCase(t, "CapFailsTheJobAndNotOneEarlier")
}

func TestConformance_Decline_CancelRequestedCancels(t *testing.T) {
	runDeclineCase(t, "CancelRequestedCancels")
}

func TestConformance_Decline_CancelWinsOverTheCap(t *testing.T) {
	runDeclineCase(t, "CancelWinsOverTheCap")
}

func TestConformance_Decline_RepeatedDeclineWritesNothing(t *testing.T) {
	runDeclineCase(t, "RepeatedDeclineWritesNothing")
}

func TestConformance_Decline_NotALapse(t *testing.T) { runDeclineCase(t, "NotALapse") }

func TestConformance_Decline_ErrorOrder(t *testing.T) { runDeclineCase(t, "ErrorOrder") }

func TestConformance_Decline_AcceptedPastLeaseExpiryUntilSwept(t *testing.T) {
	runDeclineCase(t, "AcceptedPastLeaseExpiryUntilSwept")
}

func TestConformance_Decline_TerminalJobClosesStillRunningAttempt(t *testing.T) {
	runDeclineCase(t, "TerminalJobClosesStillRunningAttempt")
}

func TestConformance_Decline_NotAllowedWritesNothing(t *testing.T) {
	runDeclineCase(t, "NotAllowedWritesNothing")
}

func TestConformance_Decline_EventDetailShapes(t *testing.T) { runDeclineCase(t, "EventDetailShapes") }

func TestConformance_Decline_RequeueClearsNotBefore(t *testing.T) {
	runDeclineCase(t, "RequeueClearsNotBefore")
}

// ADR-0025 Section 6.6 (V3-2d): attempt, token and worker are checked before the job row is locked.
func TestConformance_LeaseTokenFirst(t *testing.T) {
	storagetest.RunLeaseTokenFirstConformance(t, newPostgresPlacementHarness)
}
