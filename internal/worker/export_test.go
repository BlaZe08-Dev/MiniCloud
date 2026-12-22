package worker

import (
	"context"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
)

// The result-delivery backoff settings are unexported production constants. The external tests read
// them through these names so a row for that caller tracks the production values.
const (
	DeliveryBackoffBaseForTest = deliveryBackoffBase
	DeliveryBackoffMaxForTest  = deliveryBackoffMax
)

// Test seams for the bounded pool (ADR-0019). Hooks must be set before Run.

// SetSlotWaitHook sets the hook called when the poll loop finds no free slot and blocks.
func SetSlotWaitHook(a *Agent, f func()) { a.onSlotWait = f }

// SetAttemptDoneHook sets the hook called by an attempt goroutine right after it released its slot.
func SetAttemptDoneHook(a *Agent, f func()) { a.onAttemptDone = f }

// RunningForTest is the number of attempts currently holding a slot.
func RunningForTest(a *Agent) int64 { return a.running.Load() }

// AvailableSlotsForTest is the value register and heartbeat report now.
func AvailableSlotsForTest(a *Agent) int { return a.availableSlots() }

// SendHeartbeatForTest sends one heartbeat, as the heartbeat goroutine does on a tick.
func SendHeartbeatForTest(ctx context.Context, a *Agent) error { return a.sendHeartbeat(ctx) }

// CloseIdleConnectionsForTest closes the agent's idle HTTP connections (goroutine-leak checks).
func CloseIdleConnectionsForTest(a *Agent) { a.httpClient.CloseIdleConnections() }

// SetProbeFactoryForTest replaces the probe constructor Run uses when node reporting is on (test
// only; call before Run).
func SetProbeFactoryForTest(a *Agent, f func(stateDir string) platform.Probe) { a.newProbe = f }

// SetHTTPTimeoutForTest sets the agent's HTTP client timeout (test only; call before Run).
func SetHTTPTimeoutForTest(a *Agent, d time.Duration) { a.httpClient.Timeout = d }

// AttachNodeForTest stores id as the attached node ID, as the node goroutine does.
func AttachNodeForTest(a *Agent, id string) { a.nodeAttached.Store(&id) }

// AttachedNodeForTest returns the attached node ID (nil when detached).
func AttachedNodeForTest(a *Agent) *string { return a.nodeAttached.Load() }

// RegisterForTest runs one worker registration, as Run and the poll and heartbeat paths do.
func RegisterForTest(ctx context.Context, a *Agent) error { return a.register(ctx) }

// NodeWokenForTest reports (and consumes) a pending wake of the node goroutine.
func NodeWokenForTest(a *Agent) bool {
	select {
	case <-a.nodeWake:
		return true
	default:
		return false
	}
}

// Test seams for the final memory check (resource_check.go).

// SetCheckProbeForTest sets the probe of the final memory check (nil: none, as with reporting off).
func SetCheckProbeForTest(a *Agent, p platform.Probe) {
	a.checkMu.Lock()
	defer a.checkMu.Unlock()
	a.checkProbe = p
}

// SetNowForTest replaces the wall clock that stamps an assignment's receipt time and decides when the
// node certificate is due for renewal (call before work).
func SetNowForTest(a *Agent, now func() time.Time) { a.now = now }

// CheckedForTest is the number of attempts recorded as having passed the check and not ended.
func CheckedForTest(a *Agent) int {
	a.checkMu.Lock()
	defer a.checkMu.Unlock()
	return len(a.checked)
}

// DetachNodeForTest clears the attached node ID, as the node goroutine does on detach.
func DetachNodeForTest(a *Agent) { a.nodeAttached.Store(nil) }

// SampleMemoryForTest makes one sampleMemory call under checkMu, as its callers do.
func SampleMemoryForTest(ctx context.Context, a *Agent) (*int64, error) {
	a.checkMu.Lock()
	defer a.checkMu.Unlock()
	return a.sampleMemory(ctx)
}

// ErrProbeBusyForTest is errProbeBusy.
var ErrProbeBusyForTest = errProbeBusy

// QuickRepollDelaysForTest are the sleeps after the empty polls that follow a commit (WORKER-REPOLL).
var QuickRepollDelaysForTest = quickRepollDelays

// SetPendingStatusBaseForTest shortens the first wait of the pending-approval loop; it returns the restore.
func SetPendingStatusBaseForTest(d time.Duration) func() {
	old := pendingStatusBase
	pendingStatusBase = d
	return func() { pendingStatusBase = old }
}

// SetRenewStepForTest sets the hook called after each step of a key and certificate replacement; it
// returns the restore.
func SetRenewStepForTest(f func(step string) error) func() {
	old := renewStep
	renewStep = f
	return func() { renewStep = old }
}

// SetupTLSForTest runs the agent's TLS setup (including recovery of an unfinished renewal).
func SetupTLSForTest(a *Agent) error { return a.setupTLS() }

// RenewNodeCertForTest renews the node certificate once.
func RenewNodeCertForTest(ctx context.Context, a *Agent) error { return a.renewNodeCert(ctx) }

// CertRenewLoopForTest runs the renewal loop until ctx ends.
func CertRenewLoopForTest(ctx context.Context, a *Agent) { a.certRenewLoop(ctx) }

// NodeCertSerialForTest is the serial of the certificate the agent uses.
func NodeCertSerialForTest(a *Agent) string { return pki.CertSerial(a.nodeCert.Load().Leaf) }

// SetDrainWaitHook sets the hook called each time the poll loop is about to block on a drain.
func SetDrainWaitHook(a *Agent, f func()) { a.onDrainWait = f }

// DrainingForTest reports whether the agent holds the coordinator's drain flag.
func DrainingForTest(a *Agent) bool {
	a.drainMu.Lock()
	defer a.drainMu.Unlock()
	return a.drainOn
}

// StartContainerForTest runs the container startup check and capability refresh (runContainer) for
// task with check as the self-check; nil check means the real one with node reporting on. It returns
// the function that stops and waits for the refresh and the deadline reaper.
func StartContainerForTest(ctx context.Context, a *Agent, task *container.Task, check func(ctx context.Context, full bool) error) func() {
	if check == nil {
		check = containerCheck(task, true)
	}
	return a.runContainer(ctx, task, check)
}

// Test seams for worker distrust (distrust.go, ADR-0028 Section 21).

// SetDistrustStepForTest replaces the hook called after each step of Distrust and returns the restore.
func SetDistrustStepForTest(f func(step string) error) func() {
	prev := distrustStep
	distrustStep = f
	return func() { distrustStep = prev }
}

// SetDistrustFaultForTest replaces the hook that can fail each write or removal of Distrust and
// returns the restore.
func SetDistrustFaultForTest(f func(op string) error) func() {
	prev := distrustFault
	distrustFault = f
	return func() { distrustFault = prev }
}

// SetMarkerDirForTest sets the state directory whose marker the agent watches, as Run does.
func SetMarkerDirForTest(a *Agent, dir string) { a.markerDir = dir }
