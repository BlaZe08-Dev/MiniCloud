package storagetest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Shared unplaceable cases of ADR-0023 slice V2-3c (Sections 6.1.3 to 6.1.5) and the D4 site tests
// (every write of waiting_since and of the four unplaceable columns). An unplaceable job here asks for
// os "windows" while the only present worker runs on a linux node (reason os); a windows node with a
// present worker makes it holdable. The time limit is uLimit, the episode delay the worker timeout.

const uLimit = time.Minute

type uCase struct {
	h PlacementHarness
	p storage.UnplaceableParams
}

// UnplaceableCase is one named case; CoreUnplaceableCases and UnplaceableCases list them so each
// backend registers one test per case.
type UnplaceableCase struct {
	Name string
	Run  func(t *testing.T, newHarness func(t *testing.T) PlacementHarness)
}

func uSetup(t *testing.T, newHarness func(t *testing.T) PlacementHarness) uCase {
	t.Helper()
	h := newHarness(t)
	s := admUse(t, h, admSettings()).s
	node := admNode(t, h, 1, "linux", "amd64", 4096, -1)
	admWorker(t, h, "w_linux", &node, true, 1, false)
	return uCase{h, storage.UnplaceableParams{Memory: s.Memory, WorkerTimeout: s.WorkerTimeout, Timeout: uLimit, Limit: 100}}
}

func (u uCase) submit(t *testing.T, id string) {
	t.Helper()
	placeSubmit(t, u.h, id, admReq(0, "windows", ""))
}

// advance moves the clock and keeps the given workers present (default: w_linux).
func (u uCase) advance(t *testing.T, d time.Duration, workers ...string) {
	t.Helper()
	u.h.Advance(t, d)
	if len(workers) == 0 {
		workers = []string{"w_linux"}
	}
	for _, w := range workers {
		if w == "" {
			continue
		}
		if _, err := u.h.Repo.RecordHeartbeat(context.Background(), w, 0); err != nil {
			t.Fatalf("RecordHeartbeat(%s): %v", w, err)
		}
	}
}

func (u uCase) windows(t *testing.T) {
	t.Helper()
	n := admNode(t, u.h, 2, "windows", "amd64", 4096, -1)
	admWorker(t, u.h, "w_win", &n, true, 1, true)
}

func (u uCase) mark(t *testing.T) storage.UnplaceableResult {
	t.Helper()
	res, err := u.h.Repo.(storage.UnplaceableRepository).MarkUnplaceable(context.Background(), u.p)
	if err != nil {
		t.Fatalf("MarkUnplaceable: %v", err)
	}
	return res
}

func (u uCase) fail(t *testing.T) storage.UnplaceableResult {
	t.Helper()
	res, err := u.h.Repo.(storage.UnplaceableRepository).FailUnplaceable(context.Background(), u.p)
	if err != nil {
		t.Fatalf("FailUnplaceable: %v", err)
	}
	return res
}

func (u uCase) tick(t *testing.T) { u.mark(t); u.fail(t) }

func (u uCase) job(t *testing.T, id string) *domain.Job {
	t.Helper()
	return AssignJob(t, u.h.AssignmentHarness, id)
}

func (u uCase) events(t *testing.T, id string, ty domain.JobEventType) []*domain.JobEvent {
	t.Helper()
	var out []*domain.JobEvent
	for _, e := range admEvents(t, u.h, id) {
		if e.EventType == ty {
			out = append(out, e)
		}
	}
	return out
}

func (u uCase) expectEvents(t *testing.T, id string, ty domain.JobEventType, n int) []*domain.JobEvent {
	t.Helper()
	ev := u.events(t, id, ty)
	if len(ev) != n {
		t.Fatalf("%d %s events for %s, want %d", len(ev), ty, id, n)
	}
	return ev
}

func expectMarked(t *testing.T, j *domain.Job, reason domain.UnplaceableReason, episode bool) {
	t.Helper()
	if j.UnplaceableSince == nil || j.UnplaceableReason == nil || *j.UnplaceableReason != reason || j.UnplaceableDetail == nil || *j.UnplaceableDetail == "" {
		t.Fatalf("job %s: since %v reason %v detail %v, want marked %s", j.ID, j.UnplaceableSince, j.UnplaceableReason, j.UnplaceableDetail, reason)
	}
	if (j.UnplaceableEpisodeAt != nil) != episode {
		t.Fatalf("job %s: episode_at %v, want set %v", j.ID, j.UnplaceableEpisodeAt, episode)
	}
}

func expectUnmarked(t *testing.T, j *domain.Job) {
	t.Helper()
	if j.UnplaceableSince != nil || j.UnplaceableReason != nil || j.UnplaceableDetail != nil || j.UnplaceableEpisodeAt != nil {
		t.Fatalf("job %s: unplaceable columns %v %v %v %v, want all NULL", j.ID, j.UnplaceableSince, j.UnplaceableReason, j.UnplaceableDetail, j.UnplaceableEpisodeAt)
	}
}

func timeNear(a, b time.Time) bool { d := a.Sub(b); return d > -time.Second && d < time.Second }

// expectFailed checks the FAILED write (Section 6.1.5) and the JOB_FAILED detail shape.
func (u uCase) expectFailed(t *testing.T, id string, reason domain.PlacementFailureReason, ureason domain.UnplaceableReason, from domain.JobState) {
	t.Helper()
	j := u.job(t, id)
	if j.State != domain.StateFailed {
		t.Fatalf("job %s state %s, want FAILED", id, j.State)
	}
	if j.AssignedWorkerID != nil || j.AssignedNodeID != nil || j.AssignedAt != nil || j.AssignmentExpiresAt != nil || j.NotBefore != nil {
		t.Fatalf("FAILED job keeps assignment columns: worker %v node %v at %v expires %v not_before %v",
			j.AssignedWorkerID, j.AssignedNodeID, j.AssignedAt, j.AssignmentExpiresAt, j.NotBefore)
	}
	if j.UnplaceableSince == nil || j.UnplaceableReason == nil || *j.UnplaceableReason != ureason || j.UnplaceableDetail == nil {
		t.Fatalf("FAILED job unplaceable columns %v %v %v, want kept with reason %s", j.UnplaceableSince, j.UnplaceableReason, j.UnplaceableDetail, ureason)
	}
	ev := u.expectEvents(t, id, domain.JobEventFailed, 1)[0]
	if ev.FromState == nil || *ev.FromState != from || ev.ToState == nil || *ev.ToState != domain.StateFailed {
		t.Fatalf("JOB_FAILED states %v -> %v, want %s -> FAILED", ev.FromState, ev.ToState, from)
	}
	d := ev.Details
	if len(d) != 5 || d["reason"] != string(reason) || d["unplaceable_reason"] != string(ureason) || d["detail"] != *j.UnplaceableDetail ||
		fmt.Sprint(d["timeout_s"]) != fmt.Sprint(int64(uLimit/time.Second)) || d["unplaceable_since"] == nil {
		t.Fatalf("JOB_FAILED details %v, want {reason %s, unplaceable_reason %s, detail, unplaceable_since, timeout_s}", d, reason, ureason)
	}
}

// CoreUnplaceableCases are the TestConformance_Unplaceable_Core_* cases of ADR-0023 Section 13.
var CoreUnplaceableCases = []UnplaceableCase{
	{"SubmitMarksNoEvent", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		expectMarked(t, u.job(t, "job_1"), domain.UnplaceableOS, false)
		u.expectEvents(t, "job_1", domain.JobEventUnplaceable, 0)
	}},
	{"EpisodeAfterWorkerTimeout", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout-2*time.Second)
		if res := u.mark(t); res.Episodes != 0 {
			t.Fatalf("episode before the delay: %+v", res)
		}
		u.expectEvents(t, "job_1", domain.JobEventUnplaceable, 0)
		u.advance(t, 2*time.Second)
		if res := u.mark(t); res.Episodes != 1 {
			t.Fatalf("no episode after the delay: %+v", res)
		}
		expectMarked(t, u.job(t, "job_1"), domain.UnplaceableOS, true)
		u.advance(t, time.Second)
		u.mark(t)
		ev := u.expectEvents(t, "job_1", domain.JobEventUnplaceable, 1)[0]
		if ev.Details["reason"] != "os" || ev.Details["timeout_s"] == nil {
			t.Fatalf("JOB_UNPLACEABLE details %v", ev.Details)
		}
	}},
	{"HoldableBeforeDelayWritesNoEvent", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout/2)
		u.windows(t)
		if res := u.mark(t); res.Cleared != 1 {
			t.Fatalf("mark with a fitting node: %+v, want Cleared 1", res)
		}
		expectUnmarked(t, u.job(t, "job_1"))
		u.advance(t, u.p.WorkerTimeout, "w_linux", "w_win")
		u.mark(t)
		u.expectEvents(t, "job_1", domain.JobEventUnplaceable, 0)
	}},
	{"ReasonChangeWritesNoEvent", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout)
		u.mark(t)
		u.advance(t, u.p.WorkerTimeout+time.Second, "") // w_linux leaves: reason os -> no_node
		res := u.mark(t)
		if res.Refreshed != 1 || res.Episodes != 0 {
			t.Fatalf("reason change: %+v, want Refreshed 1, Episodes 0", res)
		}
		expectMarked(t, u.job(t, "job_1"), domain.UnplaceableNoNode, true)
		u.expectEvents(t, "job_1", domain.JobEventUnplaceable, 1)
	}},
	{"FailsAtIsFirstObservationPlusLimit", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout)
		u.mark(t)
		ev := u.expectEvents(t, "job_1", domain.JobEventUnplaceable, 1)[0]
		since := *u.job(t, "job_1").UnplaceableSince // read after the clock moves (PostgreSQL shifts it)
		at, ok := ev.Details["fails_at"].(time.Time)
		if !ok {
			parsed, err := time.Parse(time.RFC3339Nano, fmt.Sprint(ev.Details["fails_at"]))
			if err != nil {
				t.Fatalf("fails_at %v: %v", ev.Details["fails_at"], err)
			}
			at = parsed
		}
		if !at.Equal(since.Add(uLimit)) {
			t.Fatalf("fails_at %v, want unplaceable_since %v + %v", at, since, uLimit)
		}
	}},
	{"LimitShorterThanDelayFailsRightAfterEvent", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.p.Timeout = u.p.WorkerTimeout / 2
		u.submit(t, "job_1")
		u.advance(t, u.p.Timeout)
		if res := u.fail(t); res.Failed != 0 {
			t.Fatalf("failed before the episode started: %+v", res)
		}
		u.advance(t, u.p.WorkerTimeout-u.p.Timeout)
		u.tick(t)
		u.expectEvents(t, "job_1", domain.JobEventUnplaceable, 1)
		if j := u.job(t, "job_1"); j.State != domain.StateFailed {
			t.Fatalf("state %s, want FAILED in the tick that started the episode", j.State)
		}
	}},
	{"ZeroRequirementNeverMarked", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		placeSubmit(t, u.h, "job_zero", nil)
		u.advance(t, u.p.WorkerTimeout+uLimit, "")
		u.tick(t)
		j := u.job(t, "job_zero")
		expectUnmarked(t, j)
		if j.State != domain.StateQueued || j.WaitingSince != nil {
			t.Fatalf("zero-requirement job: state %s waiting_since %v", j.State, j.WaitingSince)
		}
	}},
	{"NodeJoinClearsAndJobRuns", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout)
		u.mark(t)
		u.windows(t)
		u.mark(t)
		expectUnmarked(t, u.job(t, "job_1"))
		if job, _, err := u.h.Repo.DispatchNextJob(context.Background(), "w_win"); err != nil || job.ID != "job_1" {
			t.Fatalf("the joined node did not run the job: %v %v", job, err)
		}
	}},
	{"DeadlineFailsFromQueued", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout)
		u.mark(t)
		u.advance(t, uLimit-u.p.WorkerTimeout-time.Second)
		if res := u.fail(t); res.Failed != 0 {
			t.Fatalf("failed one second early: %+v", res)
		}
		u.advance(t, time.Second)
		if res := u.fail(t); res.Failed != 1 {
			t.Fatalf("deadline: %+v, want Failed 1", res)
		}
		u.expectFailed(t, "job_1", domain.FailureUnplaceable, domain.UnplaceableOS, domain.StateQueued)
		if !u.job(t, "job_1").UnplaceableEpisodeAt.After(time.Time{}) {
			t.Fatal("unplaceable failure cleared the episode")
		}
	}},
	{"DeadlineFailsFromRetrying", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.h.ForceJobState(t, "job_1", domain.StateRetrying)
		u.advance(t, u.p.WorkerTimeout)
		u.mark(t)
		u.advance(t, uLimit)
		u.fail(t)
		u.expectFailed(t, "job_1", domain.FailureUnplaceable, domain.UnplaceableOS, domain.StateRetrying)
	}},
	{"NodePresentAtDeadlineSavesJob", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout)
		u.mark(t)
		u.advance(t, uLimit)
		u.windows(t) // joins just before the deadline step, after the last marking
		if res := u.fail(t); res.Failed != 0 {
			t.Fatalf("a holdable job failed at the deadline: %+v", res)
		}
		if j := u.job(t, "job_1"); j.State != domain.StateQueued {
			t.Fatalf("state %s, want QUEUED", j.State)
		}
		// The next tick clears the mark and restarts waiting_since: the joined machine gets a full
		// limit to admit the job before not_admitted can fire.
		u.advance(t, time.Second, "w_linux", "w_win")
		u.tick(t)
		if j := u.job(t, "job_1"); j.State != domain.StateQueued || j.WaitingSince == nil {
			t.Fatalf("after the clearing tick: state %s waiting_since %v", j.State, j.WaitingSince)
		}
	}},
	{"LeaveAndReturnStartsNewEpisode", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout)
		u.mark(t)
		u.windows(t)
		u.mark(t)
		u.advance(t, u.p.WorkerTimeout+time.Second) // w_win leaves again
		u.mark(t)
		j := u.job(t, "job_1")
		expectMarked(t, j, domain.UnplaceableOS, false)
		u.advance(t, uLimit-u.p.WorkerTimeout)
		u.tick(t) // the new episode starts; its limit counts from the new first observation
		u.expectEvents(t, "job_1", domain.JobEventUnplaceable, 2)
		if j := u.job(t, "job_1"); j.State != domain.StateQueued {
			t.Fatalf("state %s: the old episode's clock was kept", j.State)
		}
	}},
	{"LimitZeroMarksButNeverFails", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.p.Timeout = 0
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout)
		u.tick(t)
		u.advance(t, 24*time.Hour)
		u.tick(t)
		ev := u.expectEvents(t, "job_1", domain.JobEventUnplaceable, 1)[0]
		if _, ok := ev.Details["fails_at"]; ok || fmt.Sprint(ev.Details["timeout_s"]) != "0" {
			t.Fatalf("limit 0 event details %v, want timeout_s 0 and no fails_at", ev.Details)
		}
		if j := u.job(t, "job_1"); j.State != domain.StateQueued {
			t.Fatalf("state %s with limit 0", j.State)
		}
	}},
	{"CancelWins", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout)
		u.mark(t)
		u.advance(t, uLimit)
		if _, err := u.h.Repo.CancelJob(context.Background(), "job_1"); err != nil {
			t.Fatalf("CancelJob: %v", err)
		}
		u.tick(t)
		if j := u.job(t, "job_1"); j.State != domain.StateCancelled {
			t.Fatalf("state %s, want CANCELLED", j.State)
		}
		u.expectEvents(t, "job_1", domain.JobEventFailed, 0)
	}},
	{"ClaimClearsColumns", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout)
		u.mark(t)
		u.windows(t)
		if job, _, err := u.h.Repo.DispatchNextJob(context.Background(), "w_win"); err != nil || job.ID != "job_1" {
			t.Fatalf("claim: %v %v", job, err)
		}
		expectUnmarked(t, u.job(t, "job_1"))
	}},
}

// UnplaceableCases are the TestConformance_Unplaceable_* cases of ADR-0023 Section 13 outside the
// core list, and the extra cases of the V2-3c task.
var UnplaceableCases = []UnplaceableCase{
	{"NeverAdmittedFailsNotAdmitted", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		// Holdable (4096 MiB total) but never admitted: the node sends no telemetry (rule 4).
		placeSubmit(t, u.h, "job_1", admReq(512, "", ""))
		expectUnmarked(t, u.job(t, "job_1"))
		u.advance(t, uLimit-time.Second)
		u.tick(t)
		if j := u.job(t, "job_1"); j.State != domain.StateQueued {
			t.Fatalf("failed early: %s", j.State)
		}
		u.advance(t, time.Second)
		waiting := *u.job(t, "job_1").WaitingSince
		if res := u.fail(t); res.Failed != 1 {
			t.Fatalf("not_admitted deadline: %+v", res)
		}
		u.expectFailed(t, "job_1", domain.FailureNotAdmitted, domain.UnplaceableNotAdmitted, domain.StateQueued)
		j := u.job(t, "job_1")
		if !j.UnplaceableSince.Equal(waiting) || j.UnplaceableEpisodeAt != nil || *j.UnplaceableDetail != storage.NotAdmittedDetail(uLimit) {
			t.Fatalf("not_admitted columns: since %v (waiting_since %v) episode %v detail %q", j.UnplaceableSince, waiting, j.UnplaceableEpisodeAt, *j.UnplaceableDetail)
		}
		u.expectEvents(t, "job_1", domain.JobEventUnplaceable, 0)
	}},
	{"DeadlineClearsStaleReservation", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		u := uSetup(t, nh)
		u.submit(t, "job_1")
		u.advance(t, u.p.WorkerTimeout)
		u.mark(t)
		u.advance(t, uLimit)
		u.h.SetReservation(t, "job_1", "w_linux", time.Hour) // e.g. left behind by a switch to fifo_pull
		u.fail(t)
		u.expectFailed(t, "job_1", domain.FailureUnplaceable, domain.UnplaceableOS, domain.StateQueued)
	}},
}

// RunWaitingSinceSitesConformance (decision D4): every write of waiting_since, one subtest each. A
// site moves waiting_since of a job with requirements to now; none touches a job without them.
func RunWaitingSinceSitesConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	type site struct {
		name string
		do   func(t *testing.T, u uCase, jobID string)
	}
	setup := func(t *testing.T) uCase {
		u := uSetup(t, newHarness)
		a := admNode(t, u.h, 3, "linux", "amd64", 4096, 4096)
		admWorker(t, u.h, "w_1", &a, true, 1, true)
		return u
	}
	sites := []site{
		{"Submit", nil},
		{"PassReservation", func(t *testing.T, u uCase, id string) { placePass(t, u.h) }},
		{"OwnArmClaim", func(t *testing.T, u uCase, id string) {
			placePass(t, u.h)
			admRefresh(t, u.h, "w_1", 4096)
			placeClaim(t, u.h, "w_1", false)
		}},
		{"LapsesArmClaim", func(t *testing.T, u uCase, id string) {
			u.h.SetLapses(t, id, AssignTestMaxLapses)
			placeClaim(t, u.h, "w_1", false)
		}},
		{"AgeArmClaim", func(t *testing.T, u uCase, id string) {
			u.advance(t, AssignTestFallbackAge+time.Minute, "w_1", "w_linux")
			admRefresh(t, u.h, "w_1", 4096)
			placeClaim(t, u.h, "w_1", true)
		}},
		{"FifoPull", func(t *testing.T, u uCase, id string) {
			if _, _, err := u.h.Repo.DispatchNextJob(ctx, "w_1"); err != nil {
				t.Fatalf("DispatchNextJob: %v", err)
			}
		}},
		{"DispatchJob", func(t *testing.T, u uCase, id string) { placeDispatch(t, u.h, id, "w_1") }},
		{"MarkStepClears", func(t *testing.T, u uCase, id string) {
			u.h.ForceJobState(t, id, domain.StateQueued)
			u.submit(t, "job_win") // unplaceable (os windows), so marked at submit
			u.advance(t, time.Second, "w_1", "w_linux")
			was := *u.job(t, "job_win").WaitingSince
			u.windows(t)
			u.mark(t)
			if after := u.job(t, "job_win").WaitingSince; after == nil || !after.After(was) {
				t.Fatalf("the clearing step did not move waiting_since: %v -> %v", was, after)
			}
			placePass(t, u.h) // and job_req moves as usual, to keep the shared check below
		}},
		{"RetryCommit", func(t *testing.T, u uCase, id string) {
			att := placeDispatch(t, u.h, id, "w_1")
			u.advance(t, time.Second, "w_1")
			claimed := *u.job(t, id).WaitingSince // the claim moved it; the retry must move it again
			defer func() {
				if after := u.job(t, id).WaitingSince; after == nil || !after.After(claimed) {
					t.Errorf("the retry did not move waiting_since past the claim's value: %v -> %v", claimed, after)
				}
			}()
			if _, err := u.h.Repo.CommitAttempt(ctx, id, att.ID, att.LeaseToken, "w_1",
				domain.AttemptOutcome{ExitCode: 1, Error: "transient", ErrorClassification: domain.ClassTransient},
				func(int) time.Duration { return 0 }); err != nil {
				t.Fatalf("CommitAttempt: %v", err)
			}
		}},
		{"DeclineRequeue", func(t *testing.T, u uCase, id string) {
			att := placeDispatch(t, u.h, id, "w_1")
			u.advance(t, time.Second, "w_1")
			claimed := *u.job(t, id).WaitingSince // the claim moved it; the requeue must move it again
			defer func() {
				if after := u.job(t, id).WaitingSince; after == nil || !after.After(claimed) {
					t.Errorf("the decline requeue did not move waiting_since past the claim's value: %v -> %v", claimed, after)
				}
			}()
			if _, err := u.h.Repo.DeclineAttempt(ctx, id, att.ID, att.LeaseToken, "w_1", domain.DeclineMemory,
				storage.DeclineParams{MaxDeclines: 5, Cooldown: declCooldown}); err != nil {
				t.Fatalf("DeclineAttempt: %v", err)
			}
		}},
		{"SweeperRetry", func(t *testing.T, u uCase, id string) {
			placeDispatch(t, u.h, id, "w_1")
			u.advance(t, 24*time.Hour, "w_1")
			if _, err := u.h.Repo.SweepExpiredLeases(ctx, domain.SweepParams{Limit: 10, Backoff: func(int) time.Duration { return 0 }}); err != nil {
				t.Fatalf("SweepExpiredLeases: %v", err)
			}
		}},
	}
	for _, s := range sites {
		t.Run(s.name, func(t *testing.T) {
			u := setup(t)
			placeSubmit(t, u.h, "job_req", admReq(512, "", ""))
			placeSubmit(t, u.h, "job_zero", nil)
			before := u.job(t, "job_req").WaitingSince
			if before == nil {
				t.Fatal("submit left waiting_since NULL on a job with requirements")
			}
			if u.job(t, "job_zero").WaitingSince != nil {
				t.Fatal("submit set waiting_since on a job without requirements")
			}
			if s.do == nil {
				return
			}
			u.advance(t, time.Second, "w_1", "w_linux")
			admRefresh(t, u.h, "w_1", 4096)
			was := *u.job(t, "job_req").WaitingSince
			s.do(t, u, "job_req")
			after := u.job(t, "job_req").WaitingSince
			if after == nil || !after.After(was) {
				t.Fatalf("%s did not move waiting_since: %v -> %v", s.name, was, after)
			}
			if u.job(t, "job_zero").WaitingSince != nil {
				t.Fatalf("%s set waiting_since on a job without requirements", s.name)
			}
		})
	}
}

// RunUnplaceableColumnSitesConformance (decision D4): every claim path clears the four unplaceable
// columns (Section 6.1.3, "A claim ... also clears the four columns"). Submit, the marking step and
// the FAILED write are covered by the core cases.
func RunUnplaceableColumnSitesConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	claims := []struct {
		name string
		do   func(t *testing.T, u uCase)
	}{
		{"OwnArmClaim", func(t *testing.T, u uCase) {
			placePass(t, u.h)
			admRefresh(t, u.h, "w_win", -1)
			placeClaim(t, u.h, "w_win", false)
		}},
		{"LapsesArmClaim", func(t *testing.T, u uCase) {
			u.h.SetLapses(t, "job_1", AssignTestMaxLapses)
			placeClaim(t, u.h, "w_win", false)
		}},
		{"AgeArmClaim", func(t *testing.T, u uCase) {
			u.advance(t, AssignTestFallbackAge+time.Minute, "w_linux", "w_win")
			admRefresh(t, u.h, "w_win", -1)
			placeClaim(t, u.h, "w_win", true)
		}},
		{"FifoPull", func(t *testing.T, u uCase) {
			if _, _, err := u.h.Repo.DispatchNextJob(ctx, "w_win"); err != nil {
				t.Fatalf("DispatchNextJob: %v", err)
			}
		}},
		{"DispatchJob", func(t *testing.T, u uCase) { placeDispatch(t, u.h, "job_1", "w_win") }},
	}
	for _, c := range claims {
		t.Run(c.name, func(t *testing.T) {
			u := uSetup(t, newHarness)
			u.submit(t, "job_1")
			u.advance(t, u.p.WorkerTimeout)
			u.mark(t)
			expectMarked(t, u.job(t, "job_1"), domain.UnplaceableOS, true)
			u.windows(t) // no marking step runs between the join and the claim
			c.do(t, u)
			j := u.job(t, "job_1")
			if j.State != domain.StateRunning {
				t.Fatalf("%s: job not claimed (state %s)", c.name, j.State)
			}
			expectUnmarked(t, j)
		})
	}
}
