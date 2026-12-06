package postgres_test

import (
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// The coordinator side of the V2-3d2a wire, through the real handler over the PostgreSQL repository.
// The cases are shared (storagetest/wire.go); internal/storage/postgres runs the same ones on
// PostgreSQL.

func runWire(t *testing.T, name string) {
	t.Helper()
	storagetest.RunWireCase(t, name, newPostgresPlacementHarness)
}

func TestPostgres_Wire_JobView_Reasons(t *testing.T) { runWire(t, "JobView_Reasons") }
func TestPostgres_Wire_JobView_NoUnplaceableWhenHoldable(t *testing.T) {
	runWire(t, "JobView_NoUnplaceableWhenHoldableOrUnmarked")
}
func TestPostgres_Wire_JobView_FailsAtFromSinceAndLimitZero(t *testing.T) {
	runWire(t, "JobView_FailsAtFromSinceAndLimitZero")
}
func TestPostgres_Wire_JobView_FailedUnplaceable(t *testing.T) {
	runWire(t, "JobView_FailedUnplaceable")
}
func TestPostgres_Wire_JobView_FailedNotAdmitted(t *testing.T) {
	runWire(t, "JobView_FailedNotAdmitted")
}
func TestPostgres_Wire_JobView_CancelledAfterMarkedShowsNothing(t *testing.T) {
	runWire(t, "JobView_CancelledAfterMarkedShowsNothing")
}
func TestPostgres_Wire_Poll_ResourceCheck_FifoPull(t *testing.T) {
	runWire(t, "Poll_ResourceCheck_fifo_pull")
}
func TestPostgres_Wire_Poll_ResourceCheck_RoundRobin(t *testing.T) {
	runWire(t, "Poll_ResourceCheck_round_robin")
}
func TestPostgres_Wire_Decline_Success(t *testing.T) { runWire(t, "Decline_Success") }
func TestPostgres_Wire_Decline_CooldownVisibleThroughPoll(t *testing.T) {
	runWire(t, "Decline_CooldownVisibleThroughPoll")
}
func TestPostgres_Wire_Decline_Rejections(t *testing.T) { runWire(t, "Decline_Rejections") }
func TestPostgres_Wire_Decline_ReplayAfterTerminal(t *testing.T) {
	runWire(t, "Decline_ReplayAfterTerminal")
}
func TestPostgres_Wire_Decline_ZeroDemandNotAllowed(t *testing.T) {
	runWire(t, "Decline_ZeroDemandNotAllowed")
}

func TestPostgres_Wire_PollNodeReadFails_SweeperReclaimsTheUndeliveredAttempt(t *testing.T) {
	runWire(t, "Poll_NodeReadFails_SweeperReclaimsTheUndeliveredAttempt")
}
