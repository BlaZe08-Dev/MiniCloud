package storagetest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Shared placement storage cases of ADR-0023 slice V2-3b: the requirement, unplaceable,
// checks_resources and decline_reason columns, the node and demand snapshots of every claim path,
// assigned_node_id at reservation and at every clearing site, and the reserved and recent inputs
// (storage.Repository.NodeSnapshot) through the ADR-0022 Section 14.4 paths. Placement itself is
// unchanged in V2-3b: nothing here admits or refuses a job, except where a case feeds the snapshot to
// domain.Admit to show what V2-3c will see.

// PlacementHarness is an AssignmentHarness whose Advance also moves the node tables' timestamps,
// plus two seams for states the public API cannot reach yet.
type PlacementHarness struct {
	AssignmentHarness
	// ForceJobState sets a job's state directly (a terminal job with a RUNNING attempt).
	ForceJobState func(t *testing.T, jobID string, state domain.JobState)
	// ForceAttemptState sets an attempt's state directly (TIMED_OUT, which no path produces yet).
	ForceAttemptState func(t *testing.T, attemptID string, state domain.AttemptState)
	// SetNotBefore writes jobs.not_before = repository-now + in on a job in any state, bypassing the
	// state machine (a claim clears not_before, so a decline test needs the column forced).
	SetNotBefore func(t *testing.T, jobID string, in time.Duration)
	// SetDeclined sets an attempt DECLINED with reason and finished_at = now (the write path is V2-3d1).
	SetDeclined func(t *testing.T, attemptID string, reason domain.DeclineReason)
	// HoldableEval evaluates holdable(j) for every job through each evaluation the repository has
	// (name -> job ID -> holdable), with settings s: every SQL copy in PostgreSQL, the in-memory
	// function. Used by RunHoldableSQLMatchesDomainConformance.
	HoldableEval func(t *testing.T, s storage.PlacementSettings) map[string]map[string]bool
}

const (
	placeTask     = "echo"
	placeDemandMB = 512
	// placeNodeMem is the hardware memory total of every node here: 4 GiB, so 4096 MiB.
	placeNodeMem = int64(4096) * domain.MiB
)

func i64(v int64) *int64 { return &v }

// placeReq is a job requirement: demand mb (0 = none) and os linux.
func placeReq(mb int64) *domain.Requirements {
	r := &domain.Requirements{OS: strp("linux")}
	if mb > 0 {
		r.MemoryMB = i64(mb)
	}
	return r
}

// placeNode registers node n (NodeTestID) with placeNodeMem and a fresh telemetry sample showing all
// of it available, sets the repository's placement settings (placeSettings), and returns its ID. From
// V2-3c every placement path admits (ADR-0023 Section 5.2), so the node must pass rules 1 to 5.
func placeNode(t *testing.T, h PlacementHarness, n int) string {
	t.Helper()
	id := NodeTestID(n)
	if _, err := h.Repo.RegisterNode(context.Background(), nodeRegistration(id, "n", placeNodeMem), NodeTestPolicy, NodeTestInterval); err != nil {
		t.Fatalf("RegisterNode(%s): %v", id, err)
	}
	placeConfigure(t, h)
	placeTelemetry(t, h, id, placeNodeMem)
	return id
}

// placeSettings are the repository placement settings of these cases (SubmitJob, DispatchNextJob).
var placeSettings = storage.PlacementSettings{Memory: placeHeadroom, Cooldown: time.Minute, WorkerTimeout: AssignTestWorkerTimeout, BatchLimit: AssignTestBatchLimit}

func placeConfigure(t *testing.T, h PlacementHarness) {
	t.Helper()
	pc, ok := h.Repo.(storage.PlacementConfigurable)
	if !ok {
		t.Fatalf("%T does not implement storage.PlacementConfigurable", h.Repo)
	}
	pc.SetPlacementSettings(placeSettings)
}

// placeTelemetry records a fresh telemetry sample of node with avail bytes available, one second
// after the clock (a sample must not be older than its node).
func placeTelemetry(t *testing.T, h PlacementHarness, node string, avail int64) {
	t.Helper()
	h.Advance(t, time.Second)
	if err := h.Repo.RecordNodeTelemetry(context.Background(), node, domain.NodeTelemetryReport{
		ContractVersion: domain.ContractVersion, SessionID: NodeTestID(98), Seq: time.Now().UnixMicro(),
		NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64(avail)},
	}, NodeTestInterval); err != nil {
		t.Fatalf("RecordNodeTelemetry(%s): %v", node, err)
	}
}

// placeRefresh makes worker w present and admissible again after the clock moved: a heartbeat, a
// poll and a fresh telemetry sample of its node (ADR-0023 rule 5 fails closed on stale telemetry).
func placeRefresh(t *testing.T, h PlacementHarness, w string) {
	t.Helper()
	wk, err := h.Repo.GetWorker(context.Background(), w)
	if err != nil {
		t.Fatalf("GetWorker(%s): %v", w, err)
	}
	if wk.NodeID != nil {
		placeTelemetry(t, h, *wk.NodeID, placeNodeMem)
	}
	if _, err := h.Repo.RecordHeartbeat(context.Background(), w, 1); err != nil {
		t.Fatalf("RecordHeartbeat(%s): %v", w, err)
	}
	AssignPoll(t, h.AssignmentHarness, w)
}

// PlaceParams are AssignTestParams with the placement settings of these cases.
func PlaceParams() storage.AssignParams {
	p := AssignTestParams()
	p.Memory, p.Cooldown = placeSettings.Memory, placeSettings.Cooldown
	return p
}

// placeClaimOpts are AssignTestClaimOpts with the placement settings of these cases.
func placeClaimOpts(ageArm bool) storage.ClaimOptions {
	o := AssignTestClaimOpts(ageArm)
	o.Memory, o.Cooldown, o.WorkerTimeout, o.BatchLimit = placeSettings.Memory, placeSettings.Cooldown, placeSettings.WorkerTimeout, placeSettings.BatchLimit
	return o
}

// placePass runs one assignment pass with placeParams.
func placePass(t *testing.T, h PlacementHarness) storage.AssignResult {
	t.Helper()
	res, err := h.assignRepo(t).AssignQueuedJobs(context.Background(), PlaceParams())
	if err != nil {
		t.Fatalf("AssignQueuedJobs: %v", err)
	}
	return res
}

// placeWorker registers (or re-registers) a HEALTHY one-slot worker on node (nil: legacy) and records
// a poll, so the pass may reserve to it.
func placeWorker(t *testing.T, h PlacementHarness, id string, node *string) {
	t.Helper()
	err := h.Repo.UpsertWorker(context.Background(), &domain.Worker{
		ID: id, Version: "v1.0.0", TotalSlots: 1, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{placeTask},
		LastHeartbeatAt: h.Now(t), NodeID: node, ChecksResources: true,
	})
	if err != nil {
		t.Fatalf("UpsertWorker(%s): %v", id, err)
	}
	AssignPoll(t, h.AssignmentHarness, id)
}

func placeSubmit(t *testing.T, h PlacementHarness, id string, req *domain.Requirements) {
	t.Helper()
	placeSubmitTask(t, h, id, placeTask, req)
}

// placeSubmitTask is placeSubmit for a job of taskType.
func placeSubmitTask(t *testing.T, h PlacementHarness, id, taskType string, req *domain.Requirements) {
	t.Helper()
	err := h.Repo.SubmitJob(context.Background(), &domain.Job{
		ID: id, TaskType: taskType, Payload: []byte("{}"), State: domain.StateQueued, MaxAttempts: 3, TimeoutSeconds: 30,
		Requirements: req,
	})
	if err != nil {
		t.Fatalf("SubmitJob(%s): %v", id, err)
	}
}

func placeSnapshot(t *testing.T, h PlacementHarness, node string) *domain.NodeSnapshot {
	t.Helper()
	s, err := h.Repo.NodeSnapshot(context.Background(), node)
	if err != nil {
		t.Fatalf("NodeSnapshot(%s): %v", node, err)
	}
	return s
}

// expectReserved checks reserved_mem(node) and, with it, how much of it is live reservations.
func expectReserved(t *testing.T, h PlacementHarness, step, node string, wantReserved, wantReservations int64) {
	t.Helper()
	s := placeSnapshot(t, h, node)
	if got := s.ReservedMB(); got != wantReserved || s.ReservationsMB != wantReservations {
		t.Fatalf("%s: reserved(%s) = %d MiB with %d MiB of reservations (active %+v), want %d with %d",
			step, node, got, s.ReservationsMB, s.Active, wantReserved, wantReservations)
	}
}

func placeAttempt(t *testing.T, h PlacementHarness, id string) *domain.Attempt {
	t.Helper()
	a, err := h.Repo.GetAttempt(context.Background(), id)
	if err != nil {
		t.Fatalf("GetAttempt(%s): %v", id, err)
	}
	return a
}

func placeDispatch(t *testing.T, h PlacementHarness, jobID, workerID string) *domain.Attempt {
	t.Helper()
	a, err := h.Repo.DispatchJob(context.Background(), jobID, workerID)
	if err != nil {
		t.Fatalf("DispatchJob(%s, %s): %v", jobID, workerID, err)
	}
	return a
}

func placeClaim(t *testing.T, h PlacementHarness, workerID string, ageArm bool) *storage.AssignedClaim {
	t.Helper()
	c, err := h.assignRepo(t).ClaimForPoll(context.Background(), workerID, placeClaimOpts(ageArm))
	if err != nil {
		t.Fatalf("ClaimForPoll(%s): %v", workerID, err)
	}
	return c
}

// placeReserve runs a pass and checks that jobID was reserved to workerID with assigned_node_id
// wantNode (nil: none).
func placeReserve(t *testing.T, h PlacementHarness, jobID, workerID string, wantNode *string) {
	t.Helper()
	placePass(t, h)
	j := AssignJob(t, h.AssignmentHarness, jobID)
	if j.AssignedWorkerID == nil || *j.AssignedWorkerID != workerID {
		t.Fatalf("setup: %s reserved to %s, want %s", jobID, strOrNil(j.AssignedWorkerID), workerID)
	}
	if strOrNil(j.AssignedNodeID) != strOrNil(wantNode) {
		t.Fatalf("reservation of %s: assigned_node_id = %s, want %s", jobID, strOrNil(j.AssignedNodeID), strOrNil(wantNode))
	}
}

func i64OrNil(p *int64) string {
	if p == nil {
		return "<nil>"
	}
	return fmt.Sprint(*p)
}

func expectSnapshot(t *testing.T, step string, a *domain.Attempt, wantNode *string, wantDemand *int64) {
	t.Helper()
	if strOrNil(a.NodeID) != strOrNil(wantNode) || i64OrNil(a.DemandMemoryMB) != i64OrNil(wantDemand) {
		t.Fatalf("%s: attempt %s node_id = %s demand = %s, want node_id %s demand %s",
			step, a.ID, strOrNil(a.NodeID), i64OrNil(a.DemandMemoryMB), strOrNil(wantNode), i64OrNil(wantDemand))
	}
}

// RunPlacementColumnsRoundTripConformance: requirements and the unplaceable columns are stored and
// read back as plain fields; an empty requirements object reads back as none (decision D3); invalid
// requirements are refused with ErrInvalidRequest by both backends; checks_resources follows every
// registration; a DECLINED attempt reads back with its decline reason.
func RunPlacementColumnsRoundTripConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	h := newHarness(t)
	ctx := context.Background()

	at := h.Now(t).Add(-time.Minute).Truncate(time.Second).UTC()
	reason := domain.UnplaceableMemory
	full := &domain.Job{
		ID: "j_full", TaskType: placeTask, Payload: []byte("{}"), State: domain.StateQueued, MaxAttempts: 3, TimeoutSeconds: 30,
		Requirements:     &domain.Requirements{MemoryMB: i64(domain.MaxRequirementMemoryMB), OS: strp("linux"), Arch: strp("arm64")},
		UnplaceableSince: &at, UnplaceableReason: &reason, UnplaceableDetail: strp("needs 2147483647 MiB"),
		UnplaceableEpisodeAt: &at, WaitingSince: &at,
	}
	// CreateJob, not SubmitJob: from V2-3c submit computes the unplaceable columns and waiting_since
	// itself (ADR-0023 Section 6.1.4), so only CreateJob stores given values as they are.
	if err := h.Repo.CreateJob(ctx, full); err != nil {
		t.Fatalf("CreateJob(j_full): %v", err)
	}
	got := AssignJob(t, h.AssignmentHarness, "j_full")
	r := got.Requirements
	if r == nil || r.MemoryMB == nil || *r.MemoryMB != domain.MaxRequirementMemoryMB || strOrNil(r.OS) != "linux" || strOrNil(r.Arch) != "arm64" {
		t.Fatalf("requirements read back %+v, want memory %d os linux arch arm64", r, domain.MaxRequirementMemoryMB)
	}
	for name, p := range map[string]*time.Time{"unplaceable_since": got.UnplaceableSince, "unplaceable_episode_at": got.UnplaceableEpisodeAt, "waiting_since": got.WaitingSince} {
		if p == nil || !p.Equal(at) {
			t.Fatalf("%s read back %v, want %v", name, p, at)
		}
	}
	if got.UnplaceableReason == nil || *got.UnplaceableReason != reason || strOrNil(got.UnplaceableDetail) != "needs 2147483647 MiB" {
		t.Fatalf("unplaceable reason %v detail %s", got.UnplaceableReason, strOrNil(got.UnplaceableDetail))
	}

	placeSubmit(t, h, "j_empty", &domain.Requirements{})
	placeSubmit(t, h, "j_none", nil)
	for _, id := range []string{"j_empty", "j_none"} {
		if j := AssignJob(t, h.AssignmentHarness, id); j.Requirements != nil || j.UnplaceableSince != nil || j.UnplaceableReason != nil || j.WaitingSince != nil {
			t.Fatalf("%s: requirements %+v unplaceable %v %v waiting %v, want all none", id, j.Requirements, j.UnplaceableSince, j.UnplaceableReason, j.WaitingSince)
		}
	}
	for name, req := range map[string]*domain.Requirements{
		"memory_0": {MemoryMB: i64(0)}, "memory_over": {MemoryMB: i64(domain.MaxRequirementMemoryMB + 1)}, "os_upper": {OS: strp("Linux")},
	} {
		err := h.Repo.SubmitJob(ctx, &domain.Job{ID: "j_bad_" + name, TaskType: placeTask, Payload: []byte("{}"), State: domain.StateQueued, MaxAttempts: 3, TimeoutSeconds: 30, Requirements: req})
		if !errors.Is(err, domain.ErrInvalidRequest) {
			t.Fatalf("SubmitJob with requirements %s: err = %v, want ErrInvalidRequest", name, err)
		}
	}

	node := placeNode(t, h, 1)
	placeWorker(t, h, "w_1", &node)
	for _, want := range []bool{true, false, true} {
		err := h.Repo.UpsertWorker(ctx, &domain.Worker{ID: "w_1", Version: "v1.0.0", TotalSlots: 1, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{placeTask}, NodeID: &node, ChecksResources: want})
		if err != nil {
			t.Fatalf("UpsertWorker: %v", err)
		}
		w, err := h.Repo.GetWorker(ctx, "w_1")
		if err != nil || w.ChecksResources != want {
			t.Fatalf("GetWorker checks_resources = %v (err %v), want %v", w != nil && w.ChecksResources, err, want)
		}
		ws, err := h.Repo.ListWorkers(ctx)
		if err != nil || len(ws) != 1 || ws[0].ChecksResources != want {
			t.Fatalf("ListWorkers checks_resources (err %v), want %v", err, want)
		}
	}

	for _, c := range []struct {
		job    string
		req    *domain.Requirements
		reason domain.DeclineReason
	}{{"j_decl_mem", placeReq(placeDemandMB), domain.DeclineMemory}, {"j_decl_probe", nil, domain.DeclineProbeUnknown}} {
		placeSubmit(t, h, c.job, c.req)
		a := placeDispatch(t, h, c.job, "w_1")
		h.SetDeclined(t, a.ID, c.reason)
		got := placeAttempt(t, h, a.ID)
		list, err := h.Repo.ListAttemptsByJob(ctx, c.job)
		if err != nil || len(list) != 1 {
			t.Fatalf("ListAttemptsByJob(%s): %d attempts, err %v", c.job, len(list), err)
		}
		for _, x := range []*domain.Attempt{got, list[0]} {
			if x.State != domain.AttemptDeclined || x.DeclineReason == nil || *x.DeclineReason != c.reason {
				t.Fatalf("%s: state %s decline_reason %v, want DECLINED %s", c.job, x.State, x.DeclineReason, c.reason)
			}
		}
		if _, err := h.Repo.CancelJob(ctx, c.job); err != nil {
			t.Fatalf("CancelJob(%s): %v", c.job, err)
		}
		AssignPoll(t, h.AssignmentHarness, "w_1")
	}
}

// placeClaimPath is one way a job reaches RUNNING.
type placeClaimPath struct {
	name string
	// run claims jobID with worker w (the only queued job), and returns the attempt.
	run func(t *testing.T, h PlacementHarness, jobID, w string) *domain.Attempt
}

var placeClaimPaths = []placeClaimPath{
	{"DispatchJob", func(t *testing.T, h PlacementHarness, jobID, w string) *domain.Attempt {
		return placeDispatch(t, h, jobID, w)
	}},
	{"DispatchNextJob", func(t *testing.T, h PlacementHarness, jobID, w string) *domain.Attempt {
		_, a, err := h.Repo.DispatchNextJob(context.Background(), w)
		if err != nil || a.JobID != jobID {
			t.Fatalf("DispatchNextJob(%s): %v", w, err)
		}
		return a
	}},
	{"OwnArm", func(t *testing.T, h PlacementHarness, jobID, w string) *domain.Attempt {
		placePass(t, h)
		c := placeClaim(t, h, w, false)
		if c.Policy != domain.DispatchPolicyRoundRobin || c.Job.ID != jobID {
			t.Fatalf("own-arm claim: policy %q job %s", c.Policy, c.Job.ID)
		}
		return c.Attempt
	}},
	{"LapsesArm", func(t *testing.T, h PlacementHarness, jobID, w string) *domain.Attempt {
		h.SetLapses(t, jobID, AssignTestMaxLapses)
		c := placeClaim(t, h, w, false)
		if c.FallbackReason != domain.FallbackReasonLapses {
			t.Fatalf("lapses-arm claim: reason %q", c.FallbackReason)
		}
		return c.Attempt
	}},
	{"AgeArm", func(t *testing.T, h PlacementHarness, jobID, w string) *domain.Attempt {
		h.Advance(t, AssignTestFallbackAge+time.Minute)
		placeRefresh(t, h, w)
		c := placeClaim(t, h, w, true)
		if c.FallbackReason != domain.FallbackReasonAge {
			t.Fatalf("age-arm claim: reason %q", c.FallbackReason)
		}
		return c.Attempt
	}},
}

// RunPlacementSnapshotEveryClaimPathConformance: every claim path (DispatchJob, fifo_pull's
// DispatchNextJob, the own arm and both fallback arms) writes attempts.node_id = the claiming worker's
// node and attempts.demand_memory_mb = the job's memory demand; a constraint-only job gets the node
// and no demand (ADR-0023 Section 5.4). The stored attempt and the returned one agree.
func RunPlacementSnapshotEveryClaimPathConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	for _, p := range placeClaimPaths {
		for _, demand := range []int64{placeDemandMB, 0} {
			name := p.name + "/demand"
			if demand == 0 {
				name = p.name + "/constraint_only"
			}
			t.Run(name, func(t *testing.T) {
				h := newHarness(t)
				node := placeNode(t, h, 1)
				placeWorker(t, h, "w_1", &node)
				placeSubmit(t, h, "job_1", placeReq(demand))
				returned := p.run(t, h, "job_1", "w_1")
				var want *int64
				if demand > 0 {
					want = i64(demand)
				}
				expectSnapshot(t, p.name+" (stored)", placeAttempt(t, h, returned.ID), &node, want)
				if returned.NodeID != nil || returned.DemandMemoryMB != nil {
					expectSnapshot(t, p.name+" (returned)", returned, &node, want)
				}
			})
		}
	}
}

// RunPlacementZeroDemandWritesNoNodeColumnsConformance: a job without requirements gets
// jobs.assigned_node_id NULL at reservation and attempts.node_id and demand_memory_mb NULL on every
// claim path, although its worker has a node; its reservation to that worker is honoured by the own
// arm (ADR-0023 Section 5.4; mutant V12 needs this in V2-3c).
func RunPlacementZeroDemandWritesNoNodeColumnsConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	for _, p := range placeClaimPaths {
		t.Run(p.name, func(t *testing.T) {
			h := newHarness(t)
			node := placeNode(t, h, 1)
			placeWorker(t, h, "w_1", &node)
			placeSubmit(t, h, "job_1", nil)
			if p.name == "OwnArm" {
				placeReserve(t, h, "job_1", "w_1", nil)
				c := placeClaim(t, h, "w_1", false)
				if c.Policy != domain.DispatchPolicyRoundRobin {
					t.Fatalf("reservation not honoured: policy %q", c.Policy)
				}
				expectSnapshot(t, "own arm", placeAttempt(t, h, c.Attempt.ID), nil, nil)
				return
			}
			a := p.run(t, h, "job_1", "w_1")
			expectSnapshot(t, p.name, placeAttempt(t, h, a.ID), nil, nil)
			expectReserved(t, h, p.name, node, 0, 0)
		})
	}
}

// RunPlacementAssignedNodeClearedEverySiteConformance: assigned_node_id is cleared wherever
// assigned_worker_id is cleared (ADR-0023 Section 5.4): lapse, unhealthy revoke, own-arm claim,
// fallback claim, DispatchJob, DispatchNextJob and the cancel of a queued job. Each case starts from
// a reservation made by the pass with assigned_node_id set.
func RunPlacementAssignedNodeClearedEverySiteConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	sites := []struct {
		name  string
		clear func(t *testing.T, h PlacementHarness, node string)
	}{
		{"Lapse", func(t *testing.T, h PlacementHarness, _ string) {
			h.Advance(t, AssignTestAcceptWindow+time.Second)
			if res := placePass(t, h); res.Lapsed != 1 {
				t.Fatalf("pass lapsed %d reservations, want 1", res.Lapsed)
			}
		}},
		{"RevokeUnhealthy", func(t *testing.T, h PlacementHarness, node string) {
			for _, w := range []string{"w_1", "w_2"} { // w_2 unhealthy too, so the pass does not reserve again
				if err := h.Repo.UpsertWorker(ctx, &domain.Worker{ID: w, Version: "v1.0.0", TotalSlots: 1, Status: domain.WorkerStatusUnhealthy, SupportedTasks: []string{placeTask}, NodeID: &node}); err != nil {
					t.Fatalf("UpsertWorker(%s): %v", w, err)
				}
			}
			if res := placePass(t, h); res.Revoked != 1 {
				t.Fatalf("pass revoked %d reservations, want 1", res.Revoked)
			}
		}},
		{"OwnClaim", func(t *testing.T, h PlacementHarness, _ string) { placeClaim(t, h, "w_1", false) }},
		{"FallbackClaim", func(t *testing.T, h PlacementHarness, _ string) {
			h.Advance(t, AssignTestAcceptWindow+time.Second) // expired, not yet revoked
			h.SetLapses(t, "job_1", AssignTestMaxLapses)
			if c := placeClaim(t, h, "w_2", false); c.FallbackReason != domain.FallbackReasonLapses {
				t.Fatalf("fallback reason %q", c.FallbackReason)
			}
		}},
		{"DispatchJob", func(t *testing.T, h PlacementHarness, _ string) { placeDispatch(t, h, "job_1", "w_2") }},
		{"DispatchNextJob", func(t *testing.T, h PlacementHarness, _ string) {
			if _, _, err := h.Repo.DispatchNextJob(ctx, "w_2"); err != nil {
				t.Fatalf("DispatchNextJob: %v", err)
			}
		}},
		{"CancelQueued", func(t *testing.T, h PlacementHarness, _ string) {
			if j, err := h.Repo.CancelJob(ctx, "job_1"); err != nil || j.State != domain.StateCancelled {
				t.Fatalf("CancelJob: %v", err)
			}
		}},
	}
	for _, s := range sites {
		t.Run(s.name, func(t *testing.T) {
			h := newHarness(t)
			node := placeNode(t, h, 1)
			placeWorker(t, h, "w_1", &node)
			placeSubmit(t, h, "job_1", placeReq(placeDemandMB))
			placeReserve(t, h, "job_1", "w_1", &node)
			placeWorker(t, h, "w_2", &node) // after the pass, so the reservation went to w_1
			s.clear(t, h, node)
			j := AssignJob(t, h.AssignmentHarness, "job_1")
			if j.AssignedWorkerID != nil || j.AssignedNodeID != nil {
				t.Fatalf("after %s: assigned_worker_id %s assigned_node_id %s, want both NULL", s.name, strOrNil(j.AssignedWorkerID), strOrNil(j.AssignedNodeID))
			}
		})
	}
}

// placeRunning makes job_1 (demand placeDemandMB) RUNNING on w_1 on a fresh node and checks that the
// node holds its demand.
func placeRunning(t *testing.T, h PlacementHarness) (node string, a *domain.Attempt) {
	t.Helper()
	node = placeNode(t, h, 1)
	placeWorker(t, h, "w_1", &node)
	placeSubmit(t, h, "job_1", placeReq(placeDemandMB))
	a = placeDispatch(t, h, "job_1", "w_1")
	expectReserved(t, h, "after claim", node, placeDemandMB, 0)
	return node, a
}

// RunNodeReserveReleasedOnCommitSuccessConformance (ADR-0022 Section 14.4 "Completion"): a successful
// commit sets the attempt COMPLETED and reserved(node) drops by its demand (kills R3).
func RunNodeReserveReleasedOnCommitSuccessConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	h := newHarness(t)
	node, a := placeRunning(t, h)
	if s := placeSnapshot(t, h, node); len(s.Active) != 1 || s.Active[0].MemoryMB != placeDemandMB || !s.Active[0].StartedAt.Equal(a.StartedAt) {
		t.Fatalf("active demand %+v, want one row of %d MiB started at %v", s.Active, placeDemandMB, a.StartedAt)
	}
	if _, err := h.Repo.CommitAttempt(context.Background(), "job_1", a.ID, a.LeaseToken, "w_1", domain.AttemptOutcome{ExitCode: 0}, conformanceBackoff(0)); err != nil {
		t.Fatalf("CommitAttempt: %v", err)
	}
	expectReserved(t, h, "after successful commit", node, 0, 0)
}

// RunNodeReserveReleasedOnCommitFailureConformance (ADR-0022 Section 14.4 "Failure"): a failed commit
// releases the demand and the job waits in RETRYING with none; a late commit on an already terminal
// job closes the still RUNNING attempt and releases its demand.
func RunNodeReserveReleasedOnCommitFailureConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	t.Run("failure", func(t *testing.T) {
		h := newHarness(t)
		node, a := placeRunning(t, h)
		j, err := h.Repo.CommitAttempt(ctx, "job_1", a.ID, a.LeaseToken, "w_1",
			domain.AttemptOutcome{ExitCode: 1, ErrorClassification: domain.ClassTransient}, conformanceBackoff(time.Hour))
		if err != nil || j.State != domain.StateRetrying {
			t.Fatalf("CommitAttempt failure: state %v err %v, want RETRYING", j, err)
		}
		expectReserved(t, h, "after failed commit", node, 0, 0)
	})
	t.Run("late_terminal_commit", func(t *testing.T) {
		h := newHarness(t)
		node, a := placeRunning(t, h)
		h.ForceJobState(t, "job_1", domain.StateCancelled)
		if _, err := h.Repo.CommitAttempt(ctx, "job_1", a.ID, a.LeaseToken, "w_1", domain.AttemptOutcome{ExitCode: 0}, conformanceBackoff(0)); !errors.Is(err, domain.ErrJobAlreadyTerminal) {
			t.Fatalf("late commit: err %v, want ErrJobAlreadyTerminal", err)
		}
		if st := placeAttempt(t, h, a.ID).State; st == domain.AttemptRunning {
			t.Fatalf("late commit left the attempt RUNNING")
		}
		expectReserved(t, h, "after late terminal commit", node, 0, 0)
	})
}

// RunNodeReserveCancellationConformance (ADR-0022 Section 14.4 "Cancellation"): cancelling a queued
// job clears its reservation and releases its demand; cancelling a RUNNING job only requests the
// cancel, and the attempt keeps its demand until the worker commits.
func RunNodeReserveCancellationConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	t.Run("queued", func(t *testing.T) {
		h := newHarness(t)
		node := placeNode(t, h, 1)
		placeWorker(t, h, "w_1", &node)
		placeSubmit(t, h, "job_1", placeReq(placeDemandMB))
		placeReserve(t, h, "job_1", "w_1", &node)
		expectReserved(t, h, "live reservation", node, placeDemandMB, placeDemandMB)
		if _, err := h.Repo.CancelJob(ctx, "job_1"); err != nil {
			t.Fatalf("CancelJob: %v", err)
		}
		expectReserved(t, h, "after cancel", node, 0, 0)
	})
	t.Run("running", func(t *testing.T) {
		h := newHarness(t)
		node, a := placeRunning(t, h)
		if j, err := h.Repo.CancelJob(ctx, "job_1"); err != nil || j.State != domain.StateCancelRequested {
			t.Fatalf("CancelJob: %v %v, want CANCEL_REQUESTED", j, err)
		}
		expectReserved(t, h, "cancel requested", node, placeDemandMB, 0)
		if _, err := h.Repo.CommitAttempt(ctx, "job_1", a.ID, a.LeaseToken, "w_1", domain.AttemptOutcome{ExitCode: 0}, conformanceBackoff(0)); err != nil {
			t.Fatalf("CommitAttempt: %v", err)
		}
		expectReserved(t, h, "after commit", node, 0, 0)
	})
}

// RunNodeReserveLeaseExpiryConformance (ADR-0022 Section 14.4 "Lease expiry"): the sweeper releases an
// expired attempt's demand; an expired reservation holds nothing even before the pass revokes it;
// a worker marked UNHEALTHY keeps its attempts' demand until their leases are swept.
func RunNodeReserveLeaseExpiryConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	t.Run("sweep", func(t *testing.T) {
		h := newHarness(t)
		node, _ := placeRunning(t, h)
		h.Advance(t, domain.DefaultLeaseDuration+time.Second)
		if res := conformanceSweep(t, h.Repo, domain.SweepParams{Backoff: conformanceBackoff(0)}); len(res.Swept) != 1 {
			t.Fatalf("sweep closed %d attempts, want 1", len(res.Swept))
		}
		expectReserved(t, h, "after sweep", node, 0, 0)
	})
	t.Run("lapse", func(t *testing.T) {
		h := newHarness(t)
		node := placeNode(t, h, 1)
		placeWorker(t, h, "w_1", &node)
		placeSubmit(t, h, "job_1", placeReq(placeDemandMB))
		placeReserve(t, h, "job_1", "w_1", &node)
		h.Advance(t, AssignTestAcceptWindow)
		expectReserved(t, h, "reservation expired, not yet revoked", node, 0, 0)
		placePass(t, h)
		expectReserved(t, h, "after the pass", node, 0, 0)
	})
	t.Run("unhealthy_keeps", func(t *testing.T) {
		h := newHarness(t)
		node, _ := placeRunning(t, h)
		h.Advance(t, time.Minute)
		if reaped, err := h.Repo.ReapStaleWorkers(ctx, AssignTestWorkerTimeout); err != nil || len(reaped) != 1 {
			t.Fatalf("ReapStaleWorkers: %v %v", reaped, err)
		}
		expectReserved(t, h, "worker UNHEALTHY, lease not swept", node, placeDemandMB, 0)
	})
}

// RunNodeReserveClaimMovesDemandWithoutDoubleCountConformance (ADR-0022 Section 14.4 "Claim moves
// demand"): the own-arm claim moves the demand from the reservation sum to the attempt sum in one
// transaction, so reserved(node) is the same before and after (kills R2).
func RunNodeReserveClaimMovesDemandWithoutDoubleCountConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	h := newHarness(t)
	node := placeNode(t, h, 1)
	placeWorker(t, h, "w_1", &node)
	placeSubmit(t, h, "job_1", placeReq(placeDemandMB))
	placeReserve(t, h, "job_1", "w_1", &node)
	expectReserved(t, h, "before claim", node, placeDemandMB, placeDemandMB)
	placeClaim(t, h, "w_1", false)
	expectReserved(t, h, "after claim", node, placeDemandMB, 0)
}

// placeHeadroom: 1024 MiB reserve, so a 4096 MiB node offers 3072 MiB.
var placeHeadroom = domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}

// RunNodeReserveLiveReservationBlocksPlacementConformance (ADR-0022 Section 14.4 "Live reservation
// blocks placement"), the reserved-derivation half: V2-3b has no admission in placement, so the case
// feeds NodeSnapshot to domain.Admit. A live reservation of 2048 MiB on a node that offers 3072 MiB
// makes a second 2048 MiB job refused by the static rule for a worker of that node; once the
// reservation lapses the same job is admitted (kills R2).
func RunNodeReserveLiveReservationBlocksPlacementConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	h := newHarness(t)
	ctx := context.Background()
	node := placeNode(t, h, 1)
	placeWorker(t, h, "w_1", &node)
	placeWorker(t, h, "w_2", &node)
	placeSubmit(t, h, "job_1", placeReq(2048))
	placePass(t, h)
	seq := int64(0)
	admit := func(step string, wantOK bool, wantRefusal domain.AdmissionRefusal) {
		t.Helper()
		seq++
		h.Advance(t, time.Second) // the telemetry sample must not be older than the node
		if err := h.Repo.RecordNodeTelemetry(ctx, node, domain.NodeTelemetryReport{
			ContractVersion: domain.ContractVersion, SessionID: NodeTestID(99), Seq: seq,
			NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64(placeNodeMem)},
		}, NodeTestInterval); err != nil {
			t.Fatalf("%s: RecordNodeTelemetry: %v", step, err)
		}
		ok, refusal := domain.Admit(domain.AdmissionInput{
			Requirements: placeReq(2048), Memory: placeHeadroom, Now: h.Now(t),
			Worker: domain.PlacementWorker{WorkerID: "w_2", ChecksResources: true, Node: placeSnapshot(t, h, node)},
		})
		if ok != wantOK || refusal != wantRefusal {
			t.Fatalf("%s: Admit = %v %q, want %v %q", step, ok, refusal, wantOK, wantRefusal)
		}
	}
	admit("live reservation", false, domain.RefusalStatic)
	h.Advance(t, AssignTestAcceptWindow)
	placePass(t, h) // the polls are older than the accept window: nothing is reserved again
	if j := AssignJob(t, h.AssignmentHarness, "job_1"); j.AssignedWorkerID != nil {
		t.Fatalf("setup: job_1 reserved again to %s", *j.AssignedWorkerID)
	}
	admit("after the lapse", true, domain.RefusalNone)
}

// RunWorkerReRegisterKeepsNodeDemandConformance (ADR-0022 Section 14.4 "Re-registration (attempts)"
// and "Re-registration (reservation)"): a worker on node A that holds a RUNNING attempt, or a live
// reservation, re-registers with no node, then with node B, then with A again; reserved(A) and
// reserved(B) never change, because the demand is summed by the snapshot node columns and never
// through workers.node_id (kills R9). That the claim after the move does not honour the reservation
// is V2-3c (the own-arm node check).
func RunWorkerReRegisterKeepsNodeDemandConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	for _, kind := range []string{"attempts", "reservation"} {
		t.Run(kind, func(t *testing.T) {
			h := newHarness(t)
			nodeA, nodeB := placeNode(t, h, 1), placeNode(t, h, 2)
			placeWorker(t, h, "w_1", &nodeA)
			placeSubmit(t, h, "job_1", placeReq(placeDemandMB))
			wantRes := int64(0)
			if kind == "attempts" {
				placeDispatch(t, h, "job_1", "w_1")
			} else {
				placeReserve(t, h, "job_1", "w_1", &nodeA)
				wantRes = placeDemandMB
			}
			for _, step := range []struct {
				name string
				node *string
			}{{"no node", nil}, {"node B", &nodeB}, {"node A again", &nodeA}} {
				placeWorker(t, h, "w_1", step.node)
				expectReserved(t, h, "re-registered with "+step.name+", node A", nodeA, placeDemandMB, wantRes)
				expectReserved(t, h, "re-registered with "+step.name+", node B", nodeB, 0, 0)
			}
		})
	}
}

// RunNodeSnapshotRecentWindowConformance: the snapshot carries the node's telemetry interval and the
// active attempts' claim times, so recent_mem(n) (ADR-0023 Section 5.3) counts an attempt claimed
// within one interval before the sample and not one claimed earlier, while reserved_mem counts both.
// An unknown node is ErrNodeNotFound.
func RunNodeSnapshotRecentWindowConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	h := newHarness(t)
	ctx := context.Background()
	if _, err := h.Repo.NodeSnapshot(ctx, NodeTestID(42)); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Fatalf("NodeSnapshot(unknown) err = %v, want ErrNodeNotFound", err)
	}
	node := placeNode(t, h, 1)
	placeWorker(t, h, "w_old", &node)
	placeWorker(t, h, "w_new", &node)
	placeSubmit(t, h, "job_old", placeReq(100))
	placeSubmit(t, h, "job_new", placeReq(200))
	h.SetLapses(t, "job_old", AssignTestMaxLapses)
	placeClaim(t, h, "w_old", false)
	h.Advance(t, 3*NodeTestInterval)
	h.SetLapses(t, "job_new", AssignTestMaxLapses)
	placeRefresh(t, h, "w_new")
	placeClaim(t, h, "w_new", false)
	h.Advance(t, NodeTestInterval/2)
	if err := h.Repo.RecordNodeTelemetry(ctx, node, domain.NodeTelemetryReport{
		ContractVersion: domain.ContractVersion, SessionID: NodeTestID(99), Seq: 1,
		NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64(placeNodeMem)},
	}, NodeTestInterval); err != nil {
		t.Fatalf("RecordNodeTelemetry: %v", err)
	}
	s := placeSnapshot(t, h, node)
	if s.TelemetryInterval != NodeTestInterval || s.Telemetry == nil || s.Hardware == nil || s.Hardware.MemoryTotalBytes == nil || *s.Hardware.MemoryTotalBytes != placeNodeMem {
		t.Fatalf("snapshot interval %v telemetry %+v hardware %+v", s.TelemetryInterval, s.Telemetry, s.Hardware)
	}
	if got := s.ReservedMB(); got != 300 {
		t.Fatalf("reserved = %d MiB, want 300 (both active attempts)", got)
	}
	if got := s.RecentMB(s.Telemetry.SampledAt); got != 200 {
		t.Fatalf("recent = %d MiB, want 200 (only the attempt claimed within one interval of the sample); active %+v sampled %v",
			got, s.Active, s.Telemetry.SampledAt)
	}
}
