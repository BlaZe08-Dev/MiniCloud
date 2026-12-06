package api_test

import (
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// The coordinator side of the V2-3d2a wire, through the real handler over the in-memory repository.
// The cases are shared (storagetest/wire.go); internal/storage/postgres runs the same ones on
// PostgreSQL.

func runWire(t *testing.T, name string) {
	t.Helper()
	storagetest.RunWireCase(t, name, storagetest.NewMemoryWireHarness)
}

func TestAPI_JobView_Reasons(t *testing.T) { runWire(t, "JobView_Reasons") }
func TestAPI_JobView_NoUnplaceableWhenHoldable(t *testing.T) {
	runWire(t, "JobView_NoUnplaceableWhenHoldableOrUnmarked")
}
func TestAPI_JobView_FailsAtFromSinceAndLimitZero(t *testing.T) {
	runWire(t, "JobView_FailsAtFromSinceAndLimitZero")
}
func TestAPI_JobView_FailedUnplaceable(t *testing.T) { runWire(t, "JobView_FailedUnplaceable") }
func TestAPI_JobView_FailedNotAdmitted(t *testing.T) { runWire(t, "JobView_FailedNotAdmitted") }
func TestAPI_JobView_CancelledAfterMarkedShowsNothing(t *testing.T) {
	runWire(t, "JobView_CancelledAfterMarkedShowsNothing")
}
func TestAPI_Poll_ResourceCheck_FifoPull(t *testing.T) { runWire(t, "Poll_ResourceCheck_fifo_pull") }
func TestAPI_Poll_ResourceCheck_RoundRobin(t *testing.T) {
	runWire(t, "Poll_ResourceCheck_round_robin")
}
func TestAPI_Decline_Success(t *testing.T) { runWire(t, "Decline_Success") }
func TestAPI_Decline_CooldownVisibleThroughPoll(t *testing.T) {
	runWire(t, "Decline_CooldownVisibleThroughPoll")
}
func TestAPI_Decline_Rejections(t *testing.T)           { runWire(t, "Decline_Rejections") }
func TestAPI_Decline_ReplayAfterTerminal(t *testing.T)  { runWire(t, "Decline_ReplayAfterTerminal") }
func TestAPI_Decline_ZeroDemandNotAllowed(t *testing.T) { runWire(t, "Decline_ZeroDemandNotAllowed") }

func TestService_PollNodeReadFails_SweeperReclaimsTheUndeliveredAttempt(t *testing.T) {
	runWire(t, "Poll_NodeReadFails_SweeperReclaimsTheUndeliveredAttempt")
}
