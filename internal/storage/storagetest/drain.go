package storagetest

import (
	"context"
	"errors"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Shared drain cases of ADR-0026 Section 7.2 (slice V3-3b): drain and undrain with their audit rows,
// the heartbeat and re-registration keeping DRAINING (OD-50 B), the stale reaper leaving it alone, and
// the existing HEALTHY checks of the claim, the pass and admission excluding a drained worker while its
// running attempts renew, commit and decline. Every case has a HEALTHY control that shows the fixture
// can claim or reserve.

func drainRepo(t *testing.T, h PlacementHarness) storage.AuthRepository {
	t.Helper()
	ar, ok := h.Repo.(storage.AuthRepository)
	if !ok {
		t.Fatalf("%T does not implement storage.AuthRepository", h.Repo)
	}
	return ar
}

func setDrain(t *testing.T, h PlacementHarness, w string, drain bool) {
	t.Helper()
	if err := drainRepo(t, h).SetWorkerDraining(context.Background(), w, drain); err != nil {
		t.Fatalf("SetWorkerDraining(%s, %v): %v", w, drain, err)
	}
}

func workerStatus(t *testing.T, h PlacementHarness, w string) domain.WorkerStatus {
	t.Helper()
	wk, err := h.Repo.GetWorker(context.Background(), w)
	if err != nil {
		t.Fatalf("GetWorker(%s): %v", w, err)
	}
	return wk.Status
}

// drainAudit returns the worker.drained and worker.undrained rows, oldest first.
func drainAudit(t *testing.T, h PlacementHarness) []*storage.AuditEvent {
	t.Helper()
	evs, err := drainRepo(t, h).ListAuditEvents(context.Background(), 0, storage.MaxAuditListLimit)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	var out []*storage.AuditEvent
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Event == storage.AuditWorkerDrained || evs[i].Event == storage.AuditWorkerUndrained {
			out = append(out, evs[i])
		}
	}
	return out
}

// RunWorkerDrainConformance runs every drain case against one repository.
func RunWorkerDrainConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	t.Run("StatusAuditIdempotence", func(t *testing.T) { runDrainStatusAudit(t, newHarness(t)) })
	t.Run("HeartbeatAndReregistrationKeepDraining", func(t *testing.T) { runDrainHeartbeatReregister(t, newHarness(t)) })
	t.Run("StaleReaperLeavesDraining", func(t *testing.T) { runDrainStaleReaper(t, newHarness(t)) })
	t.Run("ClaimsRefuse", func(t *testing.T) { runDrainClaimsRefuse(t, newHarness(t)) })
	t.Run("PassRevokesWithoutLapse", func(t *testing.T) { runDrainPassRevokes(t, newHarness(t)) })
	t.Run("AdmissionSkips", func(t *testing.T) { runDrainAdmissionSkips(t, newHarness(t)) })
	t.Run("RunningAttemptsContinue", func(t *testing.T) { runDrainRunningAttempts(t, newHarness(t)) })
}

// Drain sets DRAINING and writes one worker.drained row with the node; a second drain changes nothing
// and writes no row; undrain sets HEALTHY with one worker.undrained row, a second undrain none; an
// unknown worker is ErrWorkerNotFound for both and writes nothing.
func runDrainStatusAudit(t *testing.T, h PlacementHarness) {
	ctx := context.Background()
	node := placeNode(t, h, 1)
	placeWorker(t, h, "w_1", &node)

	setDrain(t, h, "w_1", true)
	setDrain(t, h, "w_1", true)
	if s := workerStatus(t, h, "w_1"); s != domain.WorkerStatusDraining {
		t.Fatalf("after drain: status %s", s)
	}
	evs := drainAudit(t, h)
	if len(evs) != 1 || evs[0].Event != storage.AuditWorkerDrained || evs[0].Target != "w_1" || evs[0].Details["node_id"] != node {
		t.Fatalf("after two drains: want one worker.drained row for w_1 on %s, got %+v", node, evs)
	}

	setDrain(t, h, "w_1", false)
	setDrain(t, h, "w_1", false)
	if s := workerStatus(t, h, "w_1"); s != domain.WorkerStatusHealthy {
		t.Fatalf("after undrain: status %s", s)
	}
	evs = drainAudit(t, h)
	if len(evs) != 2 || evs[1].Event != storage.AuditWorkerUndrained || evs[1].Target != "w_1" {
		t.Fatalf("after two undrains: want drained then undrained, got %+v", evs)
	}

	for _, drain := range []bool{true, false} {
		if err := drainRepo(t, h).SetWorkerDraining(ctx, "w_nope", drain); !errors.Is(err, domain.ErrWorkerNotFound) {
			t.Fatalf("unknown worker (drain=%v): %v", drain, err)
		}
	}
	if n := len(drainAudit(t, h)); n != 2 {
		t.Fatalf("unknown worker wrote audit rows: %d", n)
	}
}

// A heartbeat keeps DRAINING and reports it; re-registration (UpsertWorker with HEALTHY, what
// Service.RegisterWorker sends) keeps DRAINING (OD-50 B). Control: the same calls on a HEALTHY or
// UNHEALTHY worker report not draining and set HEALTHY.
func runDrainHeartbeatReregister(t *testing.T, h PlacementHarness) {
	ctx := context.Background()
	AssignAddWorker(t, h.AssignmentHarness, "w_1", 1, placeTask)
	reregister := func(status domain.WorkerStatus) {
		t.Helper()
		if err := h.Repo.UpsertWorker(ctx, &domain.Worker{ID: "w_1", Version: "v2", TotalSlots: 1, Status: status,
			SupportedTasks: []string{placeTask}, LastHeartbeatAt: h.Now(t)}); err != nil {
			t.Fatalf("UpsertWorker: %v", err)
		}
	}

	if d, err := h.Repo.RecordHeartbeat(ctx, "w_1", 1); err != nil || d {
		t.Fatalf("control: heartbeat of a HEALTHY worker: draining=%v err=%v", d, err)
	}
	reregister(domain.WorkerStatusUnhealthy)
	reregister(domain.WorkerStatusHealthy)
	if s := workerStatus(t, h, "w_1"); s != domain.WorkerStatusHealthy {
		t.Fatalf("control: re-registration of a non-drained worker: status %s", s)
	}

	setDrain(t, h, "w_1", true)
	if d, err := h.Repo.RecordHeartbeat(ctx, "w_1", 1); err != nil || !d {
		t.Fatalf("heartbeat of a drained worker: draining=%v err=%v", d, err)
	}
	if s := workerStatus(t, h, "w_1"); s != domain.WorkerStatusDraining {
		t.Fatalf("heartbeat cleared the drain: status %s", s)
	}
	reregister(domain.WorkerStatusHealthy)
	if s := workerStatus(t, h, "w_1"); s != domain.WorkerStatusDraining {
		t.Fatalf("re-registration cleared the drain (OD-50 B): status %s", s)
	}
	if wk, _ := h.Repo.GetWorker(ctx, "w_1"); wk.Version != "v2" {
		t.Fatalf("re-registration of a drained worker did not update its row: version %q", wk.Version)
	}

	setDrain(t, h, "w_1", false)
	if d, err := h.Repo.RecordHeartbeat(ctx, "w_1", 1); err != nil || d {
		t.Fatalf("heartbeat after undrain: draining=%v err=%v", d, err)
	}
	if _, err := h.Repo.RecordHeartbeat(ctx, "w_nope", 1); !errors.Is(err, domain.ErrWorkerNotFound) {
		t.Fatalf("heartbeat of an unknown worker: %v", err)
	}
}

// A drained worker that stops heartbeating stays DRAINING (the reaper only moves HEALTHY), so it stays
// excluded. Control: a HEALTHY worker as stale is reaped.
func runDrainStaleReaper(t *testing.T, h PlacementHarness) {
	ctx := context.Background()
	AssignAddWorker(t, h.AssignmentHarness, "w_1", 1, placeTask)
	AssignAddWorker(t, h.AssignmentHarness, "w_2", 1, placeTask)
	setDrain(t, h, "w_1", true)
	h.Advance(t, 2*AssignTestWorkerTimeout)
	reaped, err := h.Repo.ReapStaleWorkers(ctx, AssignTestWorkerTimeout)
	if err != nil {
		t.Fatalf("ReapStaleWorkers: %v", err)
	}
	if len(reaped) != 1 || reaped[0] != "w_2" {
		t.Fatalf("want only the HEALTHY w_2 reaped (control), got %v", reaped)
	}
	if s := workerStatus(t, h, "w_1"); s != domain.WorkerStatusDraining {
		t.Fatalf("stale drained worker: status %s, want DRAINING", s)
	}
}

// Every claim path refuses a drained worker: the poll freshness write, the round-robin claim with both
// fallback arms open, and fifo_pull. Control: after undrain the same worker claims the job.
func runDrainClaimsRefuse(t *testing.T, h PlacementHarness) {
	ctx := context.Background()
	ar := h.assignRepo(t)
	AssignAddWorker(t, h.AssignmentHarness, "w_1", 1, placeTask)
	AssignSubmit(t, h.AssignmentHarness, "job_1", placeTask)
	h.Advance(t, AssignTestFallbackAge+AssignTestAcceptWindow) // old enough for the age arm
	setDrain(t, h, "w_1", true)
	if _, err := h.Repo.RecordHeartbeat(ctx, "w_1", 1); err != nil {
		t.Fatalf("RecordHeartbeat: %v", err)
	}

	if err := ar.RecordPoll(ctx, "w_1"); !errors.Is(err, domain.ErrWorkerUnhealthy) {
		t.Fatalf("RecordPoll of a drained worker: %v", err)
	}
	for _, age := range []bool{false, true} {
		if c, err := ar.ClaimForPoll(ctx, "w_1", AssignTestClaimOpts(age)); !errors.Is(err, domain.ErrWorkerUnhealthy) {
			t.Fatalf("ClaimForPoll(age arm %v) of a drained worker: claim %+v err %v", age, c, err)
		}
	}
	if _, _, err := h.Repo.DispatchNextJob(ctx, "w_1"); !errors.Is(err, domain.ErrWorkerUnhealthy) {
		t.Fatalf("DispatchNextJob of a drained worker: %v", err)
	}
	if _, err := h.Repo.DispatchJob(ctx, "job_1", "w_1"); !errors.Is(err, domain.ErrWorkerUnhealthy) {
		t.Fatalf("DispatchJob to a drained worker: %v", err)
	}
	if atts, _ := h.Repo.ListAttemptsByJob(ctx, "job_1"); len(atts) != 0 {
		t.Fatalf("a refused claim created attempts: %d", len(atts))
	}

	setDrain(t, h, "w_1", false)
	AssignPoll(t, h.AssignmentHarness, "w_1")
	c, err := ar.ClaimForPoll(ctx, "w_1", AssignTestClaimOpts(true))
	if err != nil || c.Job.ID != "job_1" {
		t.Fatalf("control: the undrained worker could not claim job_1: claim %+v err %v", c, err)
	}
}

// The pass revokes a drained worker's reservation without counting a lapse (the UNHEALTHY path) and
// reserves nothing new to it. Control: the reservation existed before the drain.
func runDrainPassRevokes(t *testing.T, h PlacementHarness) {
	AssignAddWorker(t, h.AssignmentHarness, "w_1", 1, placeTask)
	AssignPoll(t, h.AssignmentHarness, "w_1")
	AssignSubmit(t, h.AssignmentHarness, "job_1", placeTask)
	AssignRunPass(t, h.AssignmentHarness)
	if w := AssignJob(t, h.AssignmentHarness, "job_1").AssignedWorkerID; w == nil || *w != "w_1" {
		t.Fatalf("control: job_1 not reserved to w_1: %v", w)
	}
	setDrain(t, h, "w_1", true)
	res := AssignRunPass(t, h.AssignmentHarness)
	got := AssignJob(t, h.AssignmentHarness, "job_1")
	if res.Revoked != 1 || got.AssignedWorkerID != nil {
		t.Fatalf("drained worker's reservation not revoked: revoked=%d assigned=%v", res.Revoked, got.AssignedWorkerID)
	}
	if got.AssignmentLapses != 0 {
		t.Fatalf("revoke for a drained worker counted a lapse: %d", got.AssignmentLapses)
	}
	if res := AssignRunPass(t, h.AssignmentHarness); res.Reserved != 0 {
		t.Fatalf("the pass reserved to a drained worker: %+v", res)
	}
}

// Admission: a demand job whose only admissible worker is drained is not reserved to it and cannot be
// claimed by fifo_pull. Control: after undrain the pass reserves it to that worker.
func runDrainAdmissionSkips(t *testing.T, h PlacementHarness) {
	node := placeNode(t, h, 1)
	placeWorker(t, h, "w_1", &node)
	setDrain(t, h, "w_1", true)
	placeSubmit(t, h, "job_1", placeReq(placeDemandMB))
	if res := placePass(t, h); res.Reserved != 0 {
		t.Fatalf("demand job reserved to a drained worker: %+v", res)
	}
	if _, _, err := h.Repo.DispatchNextJob(context.Background(), "w_1"); !errors.Is(err, domain.ErrWorkerUnhealthy) {
		t.Fatalf("fifo_pull claim by a drained worker: %v", err)
	}
	setDrain(t, h, "w_1", false)
	placeRefresh(t, h, "w_1")
	placePass(t, h)
	if w := AssignJob(t, h.AssignmentHarness, "job_1").AssignedWorkerID; w == nil || *w != "w_1" {
		t.Fatalf("control: after undrain job_1 not reserved to w_1: %v", w)
	}
}

// Running attempts of a drained worker continue: renew, commit and decline succeed (none of them checks
// the worker status, ADR-0026 Section 7.2).
func runDrainRunningAttempts(t *testing.T, h PlacementHarness) {
	ctx := context.Background()
	node := placeNode(t, h, 1)
	if err := h.Repo.UpsertWorker(ctx, &domain.Worker{ID: "w_1", Version: "v1.0.0", TotalSlots: 2, Status: domain.WorkerStatusHealthy,
		SupportedTasks: []string{placeTask}, LastHeartbeatAt: h.Now(t), NodeID: &node, ChecksResources: true}); err != nil {
		t.Fatalf("UpsertWorker: %v", err)
	}
	placeSubmit(t, h, "job_1", placeReq(placeDemandMB))
	placeSubmit(t, h, "job_2", placeReq(placeDemandMB))
	var atts []*domain.Attempt
	for range 2 {
		_, a, err := h.Repo.DispatchNextJob(ctx, "w_1")
		if err != nil {
			t.Fatalf("control: DispatchNextJob: %v", err)
		}
		atts = append(atts, a)
	}
	setDrain(t, h, "w_1", true)

	if _, err := h.Repo.RenewLease(ctx, atts[0].JobID, atts[0].ID, atts[0].LeaseToken, "w_1"); err != nil {
		t.Fatalf("RenewLease on a drained worker: %v", err)
	}
	j, err := h.Repo.CommitAttempt(ctx, atts[0].JobID, atts[0].ID, atts[0].LeaseToken, "w_1", domain.AttemptOutcome{ExitCode: 0}, conformanceBackoff(0))
	if err != nil || j.State != domain.StateSucceeded {
		t.Fatalf("CommitAttempt on a drained worker: job %+v err %v", j, err)
	}
	j, err = h.Repo.DeclineAttempt(ctx, atts[1].JobID, atts[1].ID, atts[1].LeaseToken, "w_1", domain.DeclineMemory, storage.DeclineParams{MaxDeclines: 5, Cooldown: declCooldown})
	if err != nil || j.State != domain.StateQueued {
		t.Fatalf("DeclineAttempt on a drained worker: job %+v err %v", j, err)
	}
	if s := workerStatus(t, h, "w_1"); s != domain.WorkerStatusDraining {
		t.Fatalf("attempt traffic cleared the drain: %s", s)
	}
	if wk, _ := h.Repo.GetWorker(ctx, "w_1"); wk.AvailableSlots != wk.TotalSlots {
		t.Fatalf("drained worker not idle after its attempts ended: %d of %d free", wk.AvailableSlots, wk.TotalSlots)
	}
}
