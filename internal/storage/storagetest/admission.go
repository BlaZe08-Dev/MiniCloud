package storagetest

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Shared admission cases of ADR-0023 slice V2-3c: rules 0 to 6 in the pass, the own arm (node check),
// the fallback arms and fifo_pull (bounded scan), the holdable candidate filter, the cool-down
// predicate, AM-9, and the ADR-0022 Section 14.4 rows that need admission. Requirements reach the
// repository through domain.Job (the API cannot send them before V2-3d2), and DECLINED attempts
// through PlacementHarness.SetDeclined (the decline path is V2-3d1).

// admCfg is one set of placement settings, applied to the repository and to every call.
type admCfg struct{ s storage.PlacementSettings }

func admUse(t *testing.T, h PlacementHarness, s storage.PlacementSettings) admCfg {
	t.Helper()
	h.Repo.(storage.PlacementConfigurable).SetPlacementSettings(s)
	return admCfg{s}
}

func (c admCfg) params() storage.AssignParams {
	p := AssignTestParams()
	p.Memory, p.Cooldown, p.WorkerTimeout, p.BatchLimit = c.s.Memory, c.s.Cooldown, c.s.WorkerTimeout, max(c.s.BatchLimit, 1)
	return p
}

func (c admCfg) opts(ageArm bool) storage.ClaimOptions {
	o := AssignTestClaimOpts(ageArm)
	o.Memory, o.Cooldown, o.WorkerTimeout, o.BatchLimit = c.s.Memory, c.s.Cooldown, c.s.WorkerTimeout, c.s.BatchLimit
	return o
}

// admNode registers node n with os, arch and memMB MiB (0: unknown total), and, when availMB >= 0, a
// fresh telemetry sample with availMB MiB available.
func admNode(t *testing.T, h PlacementHarness, n int, os, arch string, memMB, availMB int64) string {
	t.Helper()
	id := NodeTestID(n)
	hw := nodeHW(memMB * domain.MiB)
	hw.OS, hw.Arch = os, arch
	if memMB == 0 {
		hw.MemoryTotalBytes = nil
	}
	reg := domain.NodeRegistration{NodeID: id, DisplayName: "n", ContractVersion: domain.ContractVersion, AgentVersion: "v1.0.0", Hardware: hw}
	if _, err := h.Repo.RegisterNode(context.Background(), reg, NodeTestPolicy, NodeTestInterval); err != nil {
		t.Fatalf("RegisterNode(%s): %v", id, err)
	}
	if availMB >= 0 {
		placeTelemetry(t, h, id, availMB*domain.MiB)
	}
	return id
}

// admWorker registers a HEALTHY worker with a fresh heartbeat; slots > 1 executes concurrently; poll
// records a poll (pass eligibility).
func admWorker(t *testing.T, h PlacementHarness, id string, node *string, checks bool, slots int, poll bool) {
	t.Helper()
	err := h.Repo.UpsertWorker(context.Background(), &domain.Worker{
		ID: id, Version: "v1.0.0", TotalSlots: slots, ExecutesConcurrently: slots > 1, Status: domain.WorkerStatusHealthy,
		SupportedTasks: []string{placeTask, domain.ContainerTaskType}, LastHeartbeatAt: h.Now(t), NodeID: node, ChecksResources: checks,
	})
	if err != nil {
		t.Fatalf("UpsertWorker(%s): %v", id, err)
	}
	if poll {
		AssignPoll(t, h.AssignmentHarness, id)
	}
}

func admReq(mb int64, os, arch string) *domain.Requirements {
	r := &domain.Requirements{}
	if mb > 0 {
		r.MemoryMB = i64(mb)
	}
	if os != "" {
		r.OS = strp(os)
	}
	if arch != "" {
		r.Arch = strp(arch)
	}
	return r
}

// admPath is one placement path that admits (ADR-0023 Section 5.4). take reports whether worker w
// got job jobID through it. advance is how far the path moves the clock first.
type admPath struct {
	name    string
	advance time.Duration
	take    func(t *testing.T, h PlacementHarness, c admCfg, jobID, w string) bool
}

func admNoJob(t *testing.T, err error, what string) bool {
	t.Helper()
	if errors.Is(err, domain.ErrNoQueuedJobs) {
		return false
	}
	t.Fatalf("%s: %v", what, err)
	return false
}

var admPaths = []admPath{
	{"Pass", 0, func(t *testing.T, h PlacementHarness, c admCfg, jobID, w string) bool {
		if _, err := h.assignRepo(t).AssignQueuedJobs(context.Background(), c.params()); err != nil {
			t.Fatalf("AssignQueuedJobs: %v", err)
		}
		j := AssignJob(t, h.AssignmentHarness, jobID)
		return j.AssignedWorkerID != nil && *j.AssignedWorkerID == w
	}},
	{"FifoPull", 0, func(t *testing.T, h PlacementHarness, c admCfg, jobID, w string) bool {
		job, _, err := h.Repo.DispatchNextJob(context.Background(), w)
		if err != nil {
			return admNoJob(t, err, "DispatchNextJob")
		}
		return job.ID == jobID
	}},
	{"LapsesArm", 0, func(t *testing.T, h PlacementHarness, c admCfg, jobID, w string) bool {
		h.SetLapses(t, jobID, AssignTestMaxLapses)
		cl, err := h.assignRepo(t).ClaimForPoll(context.Background(), w, c.opts(false))
		if err != nil {
			return admNoJob(t, err, "ClaimForPoll")
		}
		return cl.Job.ID == jobID && cl.FallbackReason == domain.FallbackReasonLapses
	}},
	{"AgeArm", AssignTestFallbackAge + time.Minute, func(t *testing.T, h PlacementHarness, c admCfg, jobID, w string) bool {
		cl, err := h.assignRepo(t).ClaimForPoll(context.Background(), w, c.opts(true))
		if err != nil {
			return admNoJob(t, err, "ClaimForPoll")
		}
		return cl.Job.ID == jobID && cl.FallbackReason == domain.FallbackReasonAge
	}},
}

// admRefresh makes w present and its node's telemetry fresh again after the clock moved.
func admRefresh(t *testing.T, h PlacementHarness, w string, availMB int64) {
	t.Helper()
	wk, err := h.Repo.GetWorker(context.Background(), w)
	if err != nil {
		t.Fatalf("GetWorker(%s): %v", w, err)
	}
	if wk.NodeID != nil && availMB >= 0 {
		placeTelemetry(t, h, *wk.NodeID, availMB*domain.MiB)
	}
	if _, err := h.Repo.RecordHeartbeat(context.Background(), w, 1); err != nil {
		t.Fatalf("RecordHeartbeat(%s): %v", w, err)
	}
	AssignPoll(t, h.AssignmentHarness, w)
}

func admSettings() storage.PlacementSettings {
	return storage.PlacementSettings{Memory: placeHeadroom, Cooldown: 10 * time.Minute, WorkerTimeout: AssignTestWorkerTimeout, BatchLimit: AssignTestBatchLimit}
}

// RunLegacyWorkerZeroDemandUnchangedConstraintRefusedConformance (AM-9; ADR-0022 Section 14.4
// "Unknown"): on every admitting path a legacy worker (no node) takes a job without requirements as
// before, and never a job with os/arch or memory, even when a node worker makes that job holdable.
func RunLegacyWorkerZeroDemandUnchangedConstraintRefusedConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	for _, p := range admPaths {
		for _, tc := range []struct {
			name string
			req  *domain.Requirements
			want bool
		}{{"zero_requirements", nil, true}, {"os_only", admReq(0, "linux", ""), false}, {"arch_only", admReq(0, "", "amd64"), false}, {"memory", admReq(256, "", ""), false}} {
			t.Run(p.name+"/"+tc.name, func(t *testing.T) {
				h := newHarness(t)
				c := admUse(t, h, admSettings())
				node := admNode(t, h, 1, "linux", "amd64", 4096, 4096)
				admWorker(t, h, "w_node", &node, true, 1, false) // makes the job holdable, never polls
				placeSubmit(t, h, "job_1", tc.req)
				h.Advance(t, p.advance)
				admRefresh(t, h, "w_node", 4096)
				admWorker(t, h, "w_legacy", nil, true, 1, true)
				h.Repo.(storage.PlacementConfigurable).SetPlacementSettings(c.s)
				if got := p.take(t, h, c, "job_1", "w_legacy"); got != tc.want {
					t.Fatalf("legacy worker took the job: %v, want %v", got, tc.want)
				}
			})
		}
	}
}

// RunNodeReserveUnknownCapacityRefusesDemandConformance (ADR-0022 Section 14.4 "Unknown"): a demand
// job is refused on a node with an unknown memory total, while a fitting node elsewhere keeps it
// holdable.
func RunNodeReserveUnknownCapacityRefusesDemandConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	for _, p := range admPaths {
		t.Run(p.name, func(t *testing.T) {
			h := newHarness(t)
			c := admUse(t, h, admSettings())
			unknown := admNode(t, h, 1, "linux", "amd64", 0, 4096)
			fits := admNode(t, h, 2, "linux", "amd64", 4096, 4096)
			admWorker(t, h, "w_fits", &fits, true, 1, false)
			placeSubmit(t, h, "job_1", admReq(256, "", ""))
			h.Advance(t, p.advance)
			admRefresh(t, h, "w_fits", 4096)
			admWorker(t, h, "w_unknown", &unknown, true, 1, true)
			placeTelemetry(t, h, unknown, 4096*domain.MiB)
			if p.take(t, h, c, "job_1", "w_unknown") {
				t.Fatal("a worker on a node with an unknown memory total took a demand job")
			}
		})
	}
}

// RunOwnArmNodeChangedRevokesConformance (ADR-0023 Section 5.4 row 2, decision D1): the own arm runs
// no admission and snapshots the reservation's node; a reservation made against another node than
// the worker's current one is revoked (JOB_ASSIGNMENT_REVOKED node_changed, assignment_lapses
// unchanged) and the poll goes on to the fallback arms in the same call; a reservation with
// assigned_node_id NULL gets no node check (V12).
func RunOwnArmNodeChangedRevokesConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	setup := func(t *testing.T) (PlacementHarness, admCfg, string, string) {
		h := newHarness(t)
		c := admUse(t, h, admSettings())
		a := admNode(t, h, 1, "linux", "amd64", 4096, 4096)
		b := admNode(t, h, 2, "linux", "amd64", 4096, 4096)
		admWorker(t, h, "w_1", &a, true, 1, true)
		return h, c, a, b
	}
	reserve := func(t *testing.T, h PlacementHarness, c admCfg, wantNode string) {
		if _, err := h.assignRepo(t).AssignQueuedJobs(ctx, c.params()); err != nil {
			t.Fatalf("AssignQueuedJobs: %v", err)
		}
		j := AssignJob(t, h.AssignmentHarness, "job_1")
		if j.AssignedWorkerID == nil || *j.AssignedWorkerID != "w_1" || strOrNil(j.AssignedNodeID) != wantNode {
			t.Fatalf("setup: reservation %v node %v", j.AssignedWorkerID, j.AssignedNodeID)
		}
	}
	t.Run("same_node_honoured", func(t *testing.T) {
		h, c, a, _ := setup(t)
		placeSubmit(t, h, "job_1", admReq(512, "linux", ""))
		reserve(t, h, c, a)
		// Admission would now refuse (the telemetry shows nothing free), but the reservation holds the
		// capacity: the own arm does not admit again.
		placeTelemetry(t, h, a, 0)
		AssignPoll(t, h.AssignmentHarness, "w_1")
		cl, err := h.assignRepo(t).ClaimForPoll(ctx, "w_1", c.opts(false))
		if err != nil || cl.Policy != domain.DispatchPolicyRoundRobin {
			t.Fatalf("own-arm claim: %+v %v", cl, err)
		}
		expectSnapshot(t, "same node", placeAttempt(t, h, cl.Attempt.ID), &a, i64(512))
	})
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed_node_revokes/fallback_%v", fallback), func(t *testing.T) {
			h, c, a, b := setup(t)
			placeSubmit(t, h, "job_1", admReq(512, "linux", ""))
			reserve(t, h, c, a)
			lapses := 1
			if fallback {
				lapses = AssignTestMaxLapses
			}
			h.SetLapses(t, "job_1", lapses)
			admWorker(t, h, "w_1", &b, true, 1, true) // re-registered on node B
			cl, err := h.assignRepo(t).ClaimForPoll(ctx, "w_1", c.opts(false))
			j := AssignJob(t, h.AssignmentHarness, "job_1")
			if !fallback {
				if !errors.Is(err, domain.ErrNoQueuedJobs) {
					t.Fatalf("claim after the move: %+v %v, want ErrNoQueuedJobs", cl, err)
				}
				if j.AssignedWorkerID != nil || j.AssignedNodeID != nil || j.AssignmentLapses != lapses || j.State != domain.StateQueued {
					t.Fatalf("revoked job: worker %v node %v lapses %d state %s", j.AssignedWorkerID, j.AssignedNodeID, j.AssignmentLapses, j.State)
				}
			} else {
				if err != nil || cl.Policy != domain.DispatchPolicyRoundRobinFallback || cl.FallbackReason != domain.FallbackReasonLapses {
					t.Fatalf("fallback claim after the revoke: %+v %v", cl, err)
				}
				expectSnapshot(t, "fallback after revoke", placeAttempt(t, h, cl.Attempt.ID), &b, i64(512))
			}
			n := 0
			for _, e := range admEvents(t, h, "job_1") {
				if e.EventType == domain.JobEventAssignmentRevoked {
					n++
					if e.Details["reason"] != "node_changed" || e.Details["worker_id"] != "w_1" {
						t.Fatalf("revoke details %v", e.Details)
					}
				}
			}
			if n != 1 {
				t.Fatalf("%d JOB_ASSIGNMENT_REVOKED events, want 1", n)
			}
		})
	}
	t.Run("null_assigned_node_no_check", func(t *testing.T) {
		h, c, _, b := setup(t)
		placeSubmit(t, h, "job_1", admReq(0, "linux", ""))
		h.SetReservation(t, "job_1", "w_1", time.Minute) // assigned_node_id NULL
		admWorker(t, h, "w_1", &b, true, 1, true)
		cl, err := h.assignRepo(t).ClaimForPoll(ctx, "w_1", c.opts(false))
		if err != nil || cl.Policy != domain.DispatchPolicyRoundRobin {
			t.Fatalf("own-arm claim with assigned_node_id NULL: %+v %v", cl, err)
		}
		expectSnapshot(t, "null node", placeAttempt(t, h, cl.Attempt.ID), &b, nil) // the worker's current node, no demand
	})
}

func admEvents(t *testing.T, h PlacementHarness, jobID string) []*domain.JobEvent {
	t.Helper()
	ev, err := h.Repo.ListEventsByJob(context.Background(), jobID)
	if err != nil {
		t.Fatalf("ListEventsByJob(%s): %v", jobID, err)
	}
	return ev
}

// RunFallbackArmSkipsInadmissibleHeadConformance (INV-14 as amended, AM-10): both fallback arms skip
// a holdable head that this worker cannot be admitted for and claim the next admissible job.
func RunFallbackArmSkipsInadmissibleHeadConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	for _, p := range admPaths[2:] {
		t.Run(p.name, func(t *testing.T) {
			h := newHarness(t)
			c := admUse(t, h, admSettings())
			a := admNode(t, h, 1, "linux", "amd64", 4096, 2048)
			admWorker(t, h, "w_1", &a, true, 1, true)
			placeSubmit(t, h, "job_big", admReq(3000, "", "")) // static fits (3072), telemetry 2048-1024 does not
			placeSubmit(t, h, "job_small", admReq(512, "", ""))
			h.SetLapses(t, "job_big", AssignTestMaxLapses)
			h.Advance(t, p.advance)
			admRefresh(t, h, "w_1", 2048)
			if !p.take(t, h, c, "job_small", "w_1") {
				t.Fatal("the fallback arm did not claim the admissible job behind an inadmissible head")
			}
			if j := AssignJob(t, h.AssignmentHarness, "job_big"); j.State != domain.StateQueued {
				t.Fatalf("head state %s, want QUEUED", j.State)
			}
		})
	}
}

// RunFifoPullRulesAndBoundedScanConformance (INV-12r, V10): fifo_pull claims the oldest admissible
// job, reads at most B candidates (204 after B refusals), and still ignores assignment columns.
func RunFifoPullRulesAndBoundedScanConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	for _, b := range []int{3, 4} {
		t.Run(fmt.Sprintf("B=%d", b), func(t *testing.T) {
			h := newHarness(t)
			s := admSettings()
			s.BatchLimit = b
			admUse(t, h, s)
			a := admNode(t, h, 1, "linux", "amd64", 4096, 2048)
			admWorker(t, h, "w_1", &a, true, 1, true)
			admWorker(t, h, "w_other", &a, true, 1, true)
			for i := 1; i <= 3; i++ {
				placeSubmit(t, h, fmt.Sprintf("job_head_%d", i), admReq(3000, "", ""))
			}
			placeSubmit(t, h, "job_fit", admReq(512, "", ""))
			h.SetReservation(t, "job_fit", "w_other", time.Minute) // INV-12: fifo_pull ignores it
			job, _, err := h.Repo.DispatchNextJob(context.Background(), "w_1")
			if b == 3 {
				if !errors.Is(err, domain.ErrNoQueuedJobs) {
					t.Fatalf("B=3 with three inadmissible heads: %v %v, want ErrNoQueuedJobs", job, err)
				}
				return
			}
			if err != nil || job.ID != "job_fit" {
				t.Fatalf("B=4: %v %v, want job_fit", job, err)
			}
			for i := 1; i <= 3; i++ {
				if j := AssignJob(t, h.AssignmentHarness, fmt.Sprintf("job_head_%d", i)); j.State != domain.StateQueued {
					t.Fatalf("head %d state %s", i, j.State)
				}
			}
		})
	}
}

// RunBatchHeadSkipsNeverFitsProperty (INV-15 as amended, AM-2, V9): B jobs that no node can hold,
// then a fitting job: the pass with batch limit B reserves the fitting job.
func RunBatchHeadSkipsNeverFitsProperty(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	never := []*domain.Requirements{admReq(0, "windows", ""), admReq(0, "", "arm64"), admReq(8000, "", "")}
	for i := 0; i < 10; i++ {
		b := 1 + i%5
		t.Run(fmt.Sprintf("B=%d/%d", b, i), func(t *testing.T) {
			h := newHarness(t)
			s := admSettings()
			s.BatchLimit = b
			c := admUse(t, h, s)
			a := admNode(t, h, 1, "linux", "amd64", 4096, 4096)
			admWorker(t, h, "w_1", &a, true, 1, true)
			for k := 0; k < b; k++ {
				placeSubmit(t, h, fmt.Sprintf("job_never_%d", k), never[(i+k)%len(never)])
			}
			fit := admReq(512, "linux", "")
			if i%2 == 0 {
				fit = nil
			}
			placeSubmit(t, h, "job_fit", fit)
			if !admPaths[0].take(t, h, c, "job_fit", "w_1") {
				t.Fatal("the fitting job behind B never-fitting heads was not reserved")
			}
		})
	}
}

// RunPassS1WithMixedDemandProperty (AM-1, V8): the real pass over demand and zero-demand jobs keeps
// S1 over E(t, j), read from the JOB_ASSIGNED candidates; and a worker refused for a demand job is
// still picked for the zero-demand jobs after it.
func RunPassS1WithMixedDemandProperty(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	run := func(t *testing.T, seq []bool) []passDecision {
		h := newHarness(t)
		c := admUse(t, h, admSettings())
		a := admNode(t, h, 1, "linux", "amd64", 8192, 8192)
		b := admNode(t, h, 2, "linux", "amd64", 4096, 1400) // 1400 - 1024 < 512: refuses demand
		admWorker(t, h, "w_1", &a, true, 8, true)
		admWorker(t, h, "w_2", &a, true, 8, true)
		admWorker(t, h, "w_3", &b, true, 8, true)
		ids := make([]string, len(seq))
		for i, demand := range seq {
			ids[i] = fmt.Sprintf("job_%02d", i)
			var req *domain.Requirements
			if demand {
				req = admReq(512, "", "")
			}
			placeSubmit(t, h, ids[i], req)
		}
		if _, err := h.assignRepo(t).AssignQueuedJobs(ctx, c.params()); err != nil {
			t.Fatalf("AssignQueuedJobs: %v", err)
		}
		return passDecisions(t, h, ids)
	}
	t.Run("refused_worker_keeps_its_turn", func(t *testing.T) {
		ds := run(t, []bool{true, false, false, false})
		got := false
		for _, d := range ds[1:] {
			got = got || d.selected == "w_3"
		}
		if len(ds) != 4 || !got {
			t.Fatalf("decisions %+v: w_3 must be picked for a zero-demand job after its demand refusal", ds)
		}
	})
	rng := rand.New(rand.NewSource(23))
	for i := 0; i < 8; i++ {
		seq := make([]bool, 10)
		for k := range seq {
			seq[k] = rng.Intn(3) == 0
		}
		t.Run(fmt.Sprintf("random_%d", i), func(t *testing.T) {
			ds := run(t, seq)
			if len(ds) != len(seq) {
				t.Fatalf("%d decisions for %d jobs", len(ds), len(seq))
			}
			checkS1(t, ds)
		})
	}
}

type passDecision struct {
	id         int64
	selected   string
	candidates map[string]bool
}

func passDecisions(t *testing.T, h PlacementHarness, jobIDs []string) []passDecision {
	t.Helper()
	var ds []passDecision
	for _, id := range jobIDs {
		for _, e := range admEvents(t, h, id) {
			if e.EventType != domain.JobEventAssigned {
				continue
			}
			d := passDecision{id: e.ID, selected: fmt.Sprint(e.Details["selected"]), candidates: map[string]bool{}}
			switch cs := e.Details["candidates"].(type) {
			case []string:
				for _, c := range cs {
					d.candidates[c] = true
				}
			case []any:
				for _, c := range cs {
					d.candidates[fmt.Sprint(c)] = true
				}
			}
			ds = append(ds, d)
		}
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i].id < ds[j].id })
	return ds
}

// checkS1: for decisions d1 < d2 that both pick y, every other worker eligible at every decision in
// between (including d2, where it was passed over by the cursor) was picked in between.
func checkS1(t *testing.T, ds []passDecision) {
	t.Helper()
	for i := range ds {
		for j := i + 1; j < len(ds); j++ {
			if ds[j].selected != ds[i].selected {
				continue
			}
			for z := range ds[j].candidates {
				if z == ds[i].selected {
					continue
				}
				always, picked := true, false
				for k := i + 1; k <= j; k++ {
					always = always && ds[k].candidates[z]
					picked = picked || (k < j && ds[k].selected == z)
				}
				if always && !picked {
					t.Fatalf("S1: %s picked at decisions %d and %d, %s eligible throughout and never picked: %+v", ds[i].selected, i, j, z, ds)
				}
			}
			break
		}
	}
}

// RunCooldownEveryPathConformance (ADR-0023 Section 7.2, OV-8, rule 6, V4, V13): the cool-down
// predicate in the pass and every admitting claim path. A memory decline skips the whole node, a
// probe_unknown decline only the declining worker; a decline exactly cooldown old is not live; a
// worker that moved nodes since its memory decline is judged by its current node.
func RunCooldownEveryPathConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	const cooldown = 10 * time.Minute
	cases := []struct {
		name                  string
		decliner, declineNode string // the declining worker, and the node it is on when it declines
		reason                domain.DeclineReason
		age                   time.Duration // how old the decline is when the path runs
		want                  bool          // w_a1 on node A is admitted
	}{
		{"boundary_not_live", "w_a1", "A", domain.DeclineMemory, cooldown, true},
		{"one_second_inside", "w_a1", "A", domain.DeclineMemory, cooldown - time.Second, false},
		{"memory_other_worker_same_node", "w_a2", "A", domain.DeclineMemory, time.Second, false},
		{"memory_same_worker_other_node_then_moved", "w_a1", "B", domain.DeclineMemory, time.Second, true},
		{"probe_unknown_same_worker_other_node", "w_a1", "B", domain.DeclineProbeUnknown, time.Second, false},
		{"probe_unknown_other_worker_same_node", "w_a2", "A", domain.DeclineProbeUnknown, time.Second, true},
	}
	for _, p := range admPaths {
		for _, tc := range cases {
			t.Run(p.name+"/"+tc.name, func(t *testing.T) {
				h := newHarness(t)
				s := admSettings()
				s.Cooldown = cooldown
				c := admUse(t, h, s)
				nodes := map[string]string{"A": admNode(t, h, 1, "linux", "amd64", 4096, 4096), "B": admNode(t, h, 2, "linux", "amd64", 4096, 4096)}
				a := nodes["A"]
				admWorker(t, h, "w_a1", &a, true, 1, false)
				admWorker(t, h, "w_a2", &a, true, 1, false)
				placeSubmit(t, h, "job_1", admReq(512, "", ""))
				h.Advance(t, p.advance) // the age arm needs an old job; the decline comes after
				dn := nodes[tc.declineNode]
				admWorker(t, h, tc.decliner, &dn, true, 1, false)
				att := placeDispatch(t, h, "job_1", tc.decliner)
				h.SetDeclined(t, att.ID, tc.reason)
				h.ForceJobState(t, "job_1", domain.StateQueued)
				admWorker(t, h, tc.decliner, &a, true, 1, false) // back on (or onto) node A
				h.Advance(t, tc.age-time.Second)                 // admRefresh's telemetry moves the last second
				admRefresh(t, h, "w_a1", 4096)
				if _, err := h.Repo.GetJob(ctx, "job_1"); err != nil {
					t.Fatal(err)
				}
				if got := p.take(t, h, c, "job_1", "w_a1"); got != tc.want {
					t.Fatalf("w_a1 admitted: %v, want %v", got, tc.want)
				}
			})
		}
	}
}

// RunNodeReserveTwoWorkersOneNodeNoOvercommitConformance (ADR-0022 Section 14.4 "Atomicity"): two
// workers on one node with room for one 512 MiB job, two jobs, two concurrent fallback claims:
// exactly one attempt.
func RunNodeReserveTwoWorkersOneNodeNoOvercommitConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	for round := 0; round < 5; round++ {
		h := newHarness(t)
		c := admUse(t, h, admSettings())
		a := admNode(t, h, 1, "linux", "amd64", 1536, 1536) // offers 512 MiB after the 1024 MiB reserve
		admWorker(t, h, "w_1", &a, true, 1, true)
		admWorker(t, h, "w_2", &a, true, 1, true)
		for _, id := range []string{"job_1", "job_2"} {
			placeSubmit(t, h, id, admReq(512, "", ""))
			h.SetLapses(t, id, AssignTestMaxLapses)
		}
		var wg sync.WaitGroup
		var mu sync.Mutex
		claimed := 0
		for _, w := range []string{"w_1", "w_2"} {
			wg.Add(1)
			go func(w string) {
				defer wg.Done()
				_, err := h.assignRepo(t).ClaimForPoll(context.Background(), w, c.opts(false))
				mu.Lock()
				defer mu.Unlock()
				if err == nil {
					claimed++
				} else if !errors.Is(err, domain.ErrNoQueuedJobs) {
					t.Errorf("ClaimForPoll(%s): %v", w, err)
				}
			}(w)
		}
		wg.Wait()
		if claimed != 1 {
			t.Fatalf("round %d: %d claims on a node with room for one", round, claimed)
		}
	}
}

// RunNodeReserveTelemetryAndHeadroomConformance (ADR-0022 Section 14.4 "Telemetry never guarantees",
// "Headroom (memory)", "Headroom never raises", "Hardware shrink"), through fifo_pull.
func RunNodeReserveTelemetryAndHeadroomConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	claims := func(t *testing.T, h PlacementHarness, w string) bool {
		t.Helper()
		_, _, err := h.Repo.DispatchNextJob(ctx, w)
		if err != nil {
			return admNoJob(t, err, "DispatchNextJob")
		}
		return true
	}
	t.Run("fresh_telemetry_cannot_exceed_capacity", func(t *testing.T) {
		h := newHarness(t)
		admUse(t, h, admSettings())
		a := admNode(t, h, 1, "linux", "amd64", 4096, 4096)
		admWorker(t, h, "w_run", &a, true, 1, false)
		admWorker(t, h, "w_1", &a, true, 1, true)
		placeSubmit(t, h, "job_run", admReq(3000, "", ""))
		placeDispatch(t, h, "job_run", "w_run")
		placeTelemetry(t, h, a, 4096*domain.MiB) // shows everything free
		placeSubmit(t, h, "job_1", admReq(512, "", ""))
		if claims(t, h, "w_1") {
			t.Fatal("telemetry admitted beyond capacity - reserved (3000 + 512 > 3072)")
		}
	})
	for _, stale := range []string{"stale", "absent"} {
		t.Run(stale+"_telemetry_never_satisfies", func(t *testing.T) {
			h := newHarness(t)
			admUse(t, h, admSettings())
			avail := int64(4096)
			if stale == "absent" {
				avail = -1
			}
			a := admNode(t, h, 1, "linux", "amd64", 4096, avail)
			admWorker(t, h, "w_1", &a, true, 1, true)
			placeSubmit(t, h, "job_1", admReq(256, "", ""))
			if stale == "stale" {
				h.Advance(t, 3*NodeTestInterval)
				admRefresh(t, h, "w_1", -1)
			}
			if claims(t, h, "w_1") {
				t.Fatalf("%s telemetry admitted a demand job", stale)
			}
			placeSubmit(t, h, "job_zero", nil)
			if !claims(t, h, "w_1") {
				t.Fatal("a zero-demand job was refused")
			}
		})
	}
	t.Run("headroom_max_of_min_and_percent", func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			demand, avail int64
			want          bool
		}{{"exact_fit", 2048, 4096, true}, {"telemetry_short", 2048, 4095, false}} {
			t.Run(tc.name, func(t *testing.T) {
				h := newHarness(t)
				s := admSettings()
				s.Memory = domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512, ReservePercent: 50} // 2048 on 4096
				admUse(t, h, s)
				a := admNode(t, h, 1, "linux", "amd64", 4096, tc.avail)
				admWorker(t, h, "w_1", &a, true, 1, true)
				placeSubmit(t, h, "job_1", admReq(tc.demand, "", ""))
				if got := claims(t, h, "w_1"); got != tc.want {
					t.Fatalf("claimed %v, want %v", got, tc.want)
				}
			})
		}
	})
	t.Run("headroom_never_raises", func(t *testing.T) {
		rng := rand.New(rand.NewSource(7))
		for i := 0; i < 6; i++ {
			h := newHarness(t)
			admUse(t, h, admSettings())
			running := int64(1 + rng.Intn(3000))
			demand := 3072 - running + 1 + int64(rng.Intn(100)) // static refuses
			a := admNode(t, h, 1, "linux", "amd64", 4096, 4096)
			admWorker(t, h, "w_run", &a, true, 1, false)
			admWorker(t, h, "w_1", &a, true, 1, true)
			placeSubmit(t, h, "job_run", admReq(running, "", ""))
			placeDispatch(t, h, "job_run", "w_run")
			placeTelemetry(t, h, a, int64(rng.Intn(4097))*domain.MiB)
			placeSubmit(t, h, "job_1", admReq(demand, "", ""))
			if claims(t, h, "w_1") {
				t.Fatalf("iteration %d: running %d + demand %d > 3072 admitted", i, running, demand)
			}
		}
	})
	t.Run("hardware_shrink_does_not_preempt", func(t *testing.T) {
		h := newHarness(t)
		admUse(t, h, admSettings())
		a := admNode(t, h, 1, "linux", "amd64", 4096, 4096)
		admWorker(t, h, "w_run", &a, true, 1, false)
		admWorker(t, h, "w_1", &a, true, 1, true)
		placeSubmit(t, h, "job_run", admReq(2048, "", ""))
		run := placeDispatch(t, h, "job_run", "w_run")
		admNode(t, h, 1, "linux", "amd64", 2560, 2560) // new hardware version: offers 1536 < 2048 reserved
		placeSubmit(t, h, "job_1", admReq(256, "", ""))
		if claims(t, h, "w_1") {
			t.Fatal("a shrunk node with reserved > capacity accepted new demand")
		}
		if at := placeAttempt(t, h, run.ID); at.State != domain.AttemptRunning {
			t.Fatalf("running attempt %s after the shrink", at.State)
		}
	})
}

// HoldableModel is one random scenario of RunHoldableSQLMatchesDomainConformance, and the Go verdict.
type holdNode struct {
	os, arch string
	memMB    int64 // 0: unknown
}

// RunHoldableSQLMatchesDomainConformance (ADR-0023 Section 6.1.1, V17): every evaluation of
// holdable(j) the repository has (h.HoldableEval: the SQL copies in PostgreSQL, the in-memory
// function) equals domain.Holdable computed here over the same inputs: random hardware (unknown
// totals, totals around 2 GiB), present and absent workers, legacy and checks_resources = false
// workers, random memory settings (minimum reserves from 2048 MiB, which overflow int4 without the
// bigint cast), and jobs at exact fit and 1 MiB over.
func RunHoldableSQLMatchesDomainConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	rng := rand.New(rand.NewSource(61))
	oses, arches := []string{"linux", "darwin"}, []string{"amd64", "arm64"}
	totals := []int64{0, 2047, 2048, 2049, 4096, 3000, 65536}
	mins := []int64{0, 512, 2048, 3000}
	pcts := []int64{0, 10, 50}
	// Fixed case first (V17): the only fitting worker has checks_resources = false, so a memory job is
	// not holdable and an os-only job is.
	t.Run("checks_resources_false_only", func(t *testing.T) {
		h := newHarness(t)
		s := admUse(t, h, admSettings()).s
		n := admNode(t, h, 1, "linux", "amd64", 4096, -1)
		admWorker(t, h, "w_nocheck", &n, false, 1, false)
		placeSubmit(t, h, "job_mem", admReq(512, "", ""))
		placeSubmit(t, h, "job_os", admReq(0, "linux", ""))
		for name, got := range h.HoldableEval(t, s) {
			if got["job_mem"] || !got["job_os"] {
				t.Errorf("%s: job_mem holdable %v (want false), job_os %v (want true)", name, got["job_mem"], got["job_os"])
			}
		}
	})
	for it := 0; it < 25; it++ {
		t.Run(fmt.Sprintf("scenario_%d", it), func(t *testing.T) {
			h := newHarness(t)
			if h.HoldableEval == nil {
				t.Fatal("harness has no HoldableEval")
			}
			mem := domain.MemoryHeadroom{Configured: rng.Intn(5) > 0, MinFreeReserveMB: mins[rng.Intn(len(mins))], ReservePercent: pcts[rng.Intn(len(pcts))]}
			if !mem.Configured {
				mem.MinFreeReserveMB, mem.ReservePercent = 0, 0
			}
			s := admSettings()
			s.Memory = mem
			admUse(t, h, s)
			var nodes []holdNode
			var ids []string
			for n := 0; n < 1+rng.Intn(3); n++ {
				hn := holdNode{oses[rng.Intn(2)], arches[rng.Intn(2)], totals[rng.Intn(len(totals))]}
				nodes = append(nodes, hn)
				ids = append(ids, admNode(t, h, n+1, hn.os, hn.arch, hn.memMB, -1))
			}
			// Absent workers (heartbeat older than the worker timeout) are registered first and aged by
			// moving the clock: PostgreSQL stamps last_heartbeat_at itself.
			type spec struct {
				id       string
				node     *string
				k        int
				checks   bool
				supports bool
				status   domain.WorkerStatus
				stale    bool
			}
			var specs []spec
			for w := 0; w < rng.Intn(5); w++ {
				sp := spec{id: fmt.Sprintf("w_%d", w), checks: rng.Intn(3) > 0, supports: rng.Intn(4) > 0, status: domain.WorkerStatusHealthy, k: rng.Intn(len(ids) + 1)}
				if sp.k < len(ids) {
					sp.node = &ids[sp.k]
				}
				switch rng.Intn(6) {
				case 0:
					sp.stale = true
				case 1:
					sp.status = domain.WorkerStatusUnhealthy
				}
				specs = append(specs, sp)
			}
			upsert := func(sp spec) {
				err := h.Repo.UpsertWorker(context.Background(), &domain.Worker{ID: sp.id, Version: "v", TotalSlots: 1, Status: sp.status,
					SupportedTasks: map[bool][]string{true: {placeTask}, false: {"other"}}[sp.supports], LastHeartbeatAt: h.Now(t), NodeID: sp.node, ChecksResources: sp.checks})
				if err != nil {
					t.Fatalf("UpsertWorker: %v", err)
				}
			}
			for _, sp := range specs {
				if sp.stale {
					upsert(sp)
				}
			}
			h.Advance(t, 2*AssignTestWorkerTimeout)
			var present []domain.PlacementWorker
			for _, sp := range specs {
				if !sp.stale {
					upsert(sp)
				}
				if sp.stale || !sp.supports || sp.status != domain.WorkerStatusHealthy {
					continue // not present for the type
				}
				pw := domain.PlacementWorker{WorkerID: sp.id, ChecksResources: sp.checks}
				if sp.node != nil {
					hn := nodes[sp.k]
					hw := &domain.NodeHardware{OS: hn.os, Arch: hn.arch}
					if hn.memMB > 0 {
						hw.MemoryTotalBytes = i64(hn.memMB * domain.MiB)
					}
					pw.Node = &domain.NodeSnapshot{NodeID: *sp.node, Hardware: hw}
				}
				present = append(present, pw)
			}
			want := map[string]bool{}
			for j := 0; j < 8; j++ {
				id := fmt.Sprintf("job_%d", j)
				var req *domain.Requirements
				switch rng.Intn(4) {
				case 0:
					req = admReq(0, oses[rng.Intn(2)], arches[rng.Intn(2)])
				case 1, 2:
					hn := nodes[rng.Intn(len(nodes))]
					d := int64(1 + rng.Intn(4096))
					if hn.memMB > 0 && mem.Configured {
						d = max(1, domain.FloorMiB(hn.memMB*domain.MiB)-mem.ReserveMB(hn.memMB*domain.MiB)+int64(rng.Intn(2)))
					}
					os := ""
					if rng.Intn(2) == 0 {
						os = hn.os
					}
					req = admReq(d, os, "")
				default:
					req = nil
				}
				placeSubmit(t, h, id, req)
				want[id] = domain.Holdable(req, placeTask, present, mem).Holdable
			}
			for name, got := range h.HoldableEval(t, s) {
				for id, w := range want {
					if got[id] != w {
						t.Errorf("%s: %s holdable %v, domain.Holdable %v (memory %+v nodes %+v)", name, id, got[id], w, mem, nodes)
					}
				}
			}
		})
	}
}

// Exported setup for the PostgreSQL-only admission tests (lock order and re-checks need a second
// connection, so they live in package postgres_test).

// AdmissionUse applies the default admission test settings and returns them.
func AdmissionUse(t *testing.T, h PlacementHarness) storage.PlacementSettings {
	t.Helper()
	return admUse(t, h, admSettings()).s
}

// AdmissionNode registers node n (linux/amd64, memMB MiB) with fresh telemetry showing availMB.
func AdmissionNode(t *testing.T, h PlacementHarness, n int, memMB, availMB int64) string {
	t.Helper()
	return admNode(t, h, n, "linux", "amd64", memMB, availMB)
}

// AdmissionWorker registers a present, polled worker on node (nil: legacy) with slots slots.
func AdmissionWorker(t *testing.T, h PlacementHarness, id string, node *string, slots int) {
	t.Helper()
	admWorker(t, h, id, node, true, slots, true)
}

// AdmissionSubmit submits a job of the test task type with mb MiB of memory demand (0: none).
func AdmissionSubmit(t *testing.T, h PlacementHarness, id string, mb int64) {
	t.Helper()
	var req *domain.Requirements
	if mb > 0 {
		req = admReq(mb, "", "")
	}
	placeSubmit(t, h, id, req)
}

// AdmissionSubmitOS submits a job of the test task type that requires os.
func AdmissionSubmitOS(t *testing.T, h PlacementHarness, id, os string) {
	t.Helper()
	placeSubmit(t, h, id, admReq(0, os, ""))
}

// AdmissionParams are the pass parameters for s.
func AdmissionParams(s storage.PlacementSettings) storage.AssignParams { return admCfg{s}.params() }

// AdmissionTask is the task type of the admission jobs and workers.
const AdmissionTask = placeTask
