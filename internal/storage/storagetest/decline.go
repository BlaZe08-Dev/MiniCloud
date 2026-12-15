package storagetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Shared decline cases of ADR-0023 slice V2-3d1 (Sections 7.1 to 7.4): DeclineAttempt through the
// real write path, in both repositories. Each backend registers one test per DeclineCase
// (TestConformance_Decline_<Name>), plus RunUsedAttemptsBudgetAndBackoffConformance.

const declCooldown = time.Minute

// DeclineCase is one named case.
type DeclineCase struct {
	Name string
	Run  func(t *testing.T, newHarness func(t *testing.T) PlacementHarness)
}

type dCase struct {
	h     PlacementHarness
	nodeA string
}

// dSetup: node A (4096 MiB, all available) with workers w_a1 and w_a2 (one slot each, not polling).
func dSetup(t *testing.T, nh func(t *testing.T) PlacementHarness) dCase {
	t.Helper()
	h := nh(t)
	admUse(t, h, admSettings())
	a := admNode(t, h, 1, "linux", "amd64", 4096, 4096)
	admWorker(t, h, "w_a1", &a, true, 1, false)
	admWorker(t, h, "w_a2", &a, true, 1, false)
	return dCase{h, a}
}

// submit adds a 512 MiB job with maxAttempts.
func (d dCase) submit(t *testing.T, id string, maxAttempts int) {
	t.Helper()
	err := d.h.Repo.SubmitJob(context.Background(), &domain.Job{
		ID: id, TaskType: placeTask, Payload: []byte("{}"), State: domain.StateQueued, MaxAttempts: maxAttempts, TimeoutSeconds: 30,
		Requirements: admReq(512, "", ""),
	})
	if err != nil {
		t.Fatalf("SubmitJob(%s): %v", id, err)
	}
}

func (d dCase) decline(att *domain.Attempt, reason domain.DeclineReason, max int) (*domain.Job, error) {
	return d.h.Repo.DeclineAttempt(context.Background(), att.JobID, att.ID, att.LeaseToken, att.WorkerID, reason, storage.DeclineParams{MaxDeclines: max, Cooldown: declCooldown})
}

// mustDecline claims jobID for w and declines it with reason; it returns the declined attempt and the job.
func (d dCase) mustDecline(t *testing.T, jobID, w string, reason domain.DeclineReason, max int) (*domain.Attempt, *domain.Job) {
	t.Helper()
	att := placeDispatch(t, d.h, jobID, w)
	j, err := d.decline(att, reason, max)
	if err != nil {
		t.Fatalf("DeclineAttempt(%s, %s): %v", jobID, att.ID, err)
	}
	return att, j
}

func (d dCase) job(t *testing.T, id string) *domain.Job {
	t.Helper()
	j, err := d.h.Repo.GetJob(context.Background(), id)
	if err != nil {
		t.Fatalf("GetJob(%s): %v", id, err)
	}
	return j
}

// events returns the event types of a job, oldest first.
func (d dCase) events(t *testing.T, id string) []domain.JobEventType {
	t.Helper()
	var out []domain.JobEventType
	for _, e := range admEvents(t, d.h, id) {
		out = append(out, e.EventType)
	}
	return out
}

func (d dCase) lastEvents(t *testing.T, id string, n int) []*domain.JobEvent {
	t.Helper()
	ev := admEvents(t, d.h, id)
	if len(ev) < n {
		t.Fatalf("job %s has %d events, want at least %d", id, len(ev), n)
	}
	return ev[len(ev)-n:]
}

func (d dCase) expectWritesNothing(t *testing.T, step, jobID string, attemptIDs []string, fn func()) {
	t.Helper()
	ctx := context.Background()
	jb := d.job(t, jobID)
	evBefore := d.events(t, jobID)
	var attBefore []domain.AttemptState
	for _, id := range attemptIDs {
		attBefore = append(attBefore, placeAttempt(t, d.h, id).State)
	}
	fn()
	ja := d.job(t, jobID)
	if ja.State != jb.State || !ja.UpdatedAt.Equal(jb.UpdatedAt) || ja.CurrentAttemptID != jb.CurrentAttemptID {
		t.Fatalf("%s: the job changed: %s/%s -> %s/%s", step, jb.State, jb.UpdatedAt, ja.State, ja.UpdatedAt)
	}
	if got := d.events(t, jobID); !reflect.DeepEqual(got, evBefore) {
		t.Fatalf("%s: events changed: %v -> %v", step, evBefore, got)
	}
	for i, id := range attemptIDs {
		if a := placeAttempt(t, d.h, id); a.State != attBefore[i] {
			t.Fatalf("%s: attempt %s changed: %s -> %s", step, id, attBefore[i], a.State)
		}
	}
	_ = ctx
}

// sameWaiting fails when the job's waiting_since differs from before: only a requeue sets it
// (F-V2-3d1-audit-2).
func (d dCase) sameWaiting(t *testing.T, step, id string, before *time.Time) {
	t.Helper()
	got := d.job(t, id).WaitingSince
	if (before == nil) != (got == nil) || (before != nil && !before.Equal(*got)) {
		t.Fatalf("%s: waiting_since changed from %v to %v; only a requeue sets it", step, before, got)
	}
}

func expectErr(t *testing.T, step string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("%s: error %v, want %v", step, got, want)
	}
}

func norm(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// DeclineCases lists every shared decline case.
var DeclineCases = []DeclineCase{
	{"Requeue", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		att, j := d.mustDecline(t, "job_1", "w_a1", domain.DeclineMemory, 5)
		if j.State != domain.StateQueued || j.NotBefore != nil || j.CurrentAttemptID != att.ID {
			t.Fatalf("returned job: state %s not_before %v current %s", j.State, j.NotBefore, j.CurrentAttemptID)
		}
		g := d.job(t, "job_1")
		if g.State != domain.StateQueued || g.NotBefore != nil || g.CurrentAttemptID != att.ID || g.Result != nil {
			t.Fatalf("stored job: state %s not_before %v current %s result %v", g.State, g.NotBefore, g.CurrentAttemptID, g.Result)
		}
		if g.AssignmentLapses != 0 || g.AssignedWorkerID != nil {
			t.Fatalf("lapses %d assigned %v, want 0 and none", g.AssignmentLapses, g.AssignedWorkerID)
		}
		if g.UnplaceableSince != nil || g.UnplaceableReason != nil || g.UnplaceableDetail != nil || g.UnplaceableEpisodeAt != nil {
			t.Fatalf("the unplaceable columns are set after a decline: %+v", g)
		}
		a := placeAttempt(t, d.h, att.ID)
		if g.WaitingSince == nil || a.FinishedAt == nil || g.WaitingSince.Before(*a.FinishedAt) {
			t.Fatalf("waiting_since %v after the requeue, want at or after the decline %v", g.WaitingSince, a.FinishedAt)
		}
		if a.State != domain.AttemptDeclined || a.DeclineReason == nil || *a.DeclineReason != domain.DeclineMemory ||
			a.FinishedAt == nil || a.Error != "declined: memory" || a.ErrorClass != "" || a.Output != "" {
			t.Fatalf("attempt after decline: %+v", a)
		}
		ev := d.lastEvents(t, "job_1", 1)
		if ev[0].EventType != domain.JobEventDeclined {
			t.Fatalf("last event %s, want JOB_DECLINED", ev[0].EventType)
		}
		for _, e := range d.events(t, "job_1") {
			if e == domain.JobEventFailed || e == domain.JobEventCancelled {
				t.Fatalf("a requeue wrote %s", e)
			}
		}
		// The attempt is terminal and not active: the job can be claimed again with the next attempt number.
		next := placeDispatch(t, d.h, "job_1", "w_a2")
		if next.AttemptNo != att.AttemptNo+1 {
			t.Fatalf("next attempt_no %d, want %d", next.AttemptNo, att.AttemptNo+1)
		}
	}},
	{"ReleasesDemandAndSlotInOneStep", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		expectReserved(t, d.h, "before", d.nodeA, 512, 0)
		w, _ := d.h.Repo.GetWorker(context.Background(), "w_a1")
		if w.AvailableSlots != 0 {
			t.Fatalf("before: slots %d, want 0", w.AvailableSlots)
		}
		if _, err := d.decline(att, domain.DeclineMemory, 5); err != nil {
			t.Fatal(err)
		}
		expectReserved(t, d.h, "after", d.nodeA, 0, 0)
		if s := placeSnapshot(t, d.h, d.nodeA); len(s.Active) != 0 {
			t.Fatalf("active demand after: %+v", s.Active)
		}
		if w, _ = d.h.Repo.GetWorker(context.Background(), "w_a1"); w.AvailableSlots != 1 {
			t.Fatalf("after: slots %d, want 1", w.AvailableSlots)
		}
	}},
	{"UsesNoRetry", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		d := dSetup(t, nh)
		d.submit(t, "job_1", 2)
		d.mustDecline(t, "job_1", "w_a1", domain.DeclineMemory, 5)
		d.mustDecline(t, "job_1", "w_a1", domain.DeclineMemory, 5)
		att := placeDispatch(t, d.h, "job_1", "w_a1") // attempt_no 3 with max_attempts 2
		j, err := d.h.Repo.CommitAttempt(context.Background(), "job_1", att.ID, att.LeaseToken, "w_a1",
			domain.AttemptOutcome{ExitCode: 1, Error: "boom", ErrorClassification: domain.ClassTransient}, func(int) time.Duration { return time.Second })
		if err != nil || j.State != domain.StateRetrying {
			t.Fatalf("first failure after two declines: %v, %v; want RETRYING (declines use no retry)", j, err)
		}
	}},
	{"CooldownMemoryBlocksEveryWorkerOfTheNode", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		declCooldownCase(t, nh, domain.DeclineMemory, []declTarget{{"w_a2", "A", false}, {"w_a1", "A", false}, {"w_b1", "B", true}})
	}},
	{"CooldownProbeUnknownBlocksOnlyTheWorker", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		declCooldownCase(t, nh, domain.DeclineProbeUnknown, []declTarget{{"w_a1", "A", false}, {"w_a2", "A", true}, {"w_b1", "B", true}})
	}},
	{"CooldownContainerUnavailableBlocksOnlyTheWorker", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		// ADR-0024 AM-1 (V3-1b): stored (migration 000012) and worker-scoped like probe_unknown.
		declCooldownCase(t, nh, domain.DeclineContainerUnavailable, []declTarget{{"w_a1", "A", false}, {"w_a2", "A", true}, {"w_b1", "B", true}})
	}},
	{"ContainerUnavailableOnlyForContainerAttempts", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		// ADR-0025 Section 7.4 (AM-4, V3-2g): container_unavailable for a non-container attempt is
		// ErrDeclineNotAllowed and writes nothing; the same decline of a container attempt is accepted.
		d := dSetup(t, nh)
		d.submit(t, "job_echo", 3)
		att := placeDispatch(t, d.h, "job_echo", "w_a1")
		if _, err := d.decline(att, domain.DeclineContainerUnavailable, 5); !errors.Is(err, domain.ErrDeclineNotAllowed) {
			t.Fatalf("container_unavailable on a %s attempt: %v, want ErrDeclineNotAllowed", placeTask, err)
		}
		if j := d.job(t, "job_echo"); j.State != domain.StateRunning {
			t.Fatalf("job after the refused decline: %s, want RUNNING (nothing written)", j.State)
		}
		atts, err := d.h.Repo.ListAttemptsByJob(context.Background(), "job_echo")
		if err != nil || len(atts) != 1 || atts[0].State != domain.AttemptRunning || atts[0].DeclineReason != nil {
			t.Fatalf("attempts after the refused decline: %+v, %v; want one RUNNING attempt without a decline reason", atts, err)
		}
		// Positive control: the same reason on a container attempt.
		placeSubmitTask(t, d.h, "job_ctr", domain.ContainerTaskType, admReq(512, "", ""))
		att = placeDispatch(t, d.h, "job_ctr", "w_a2")
		if j, err := d.decline(att, domain.DeclineContainerUnavailable, 5); err != nil || j.State != domain.StateQueued {
			t.Fatalf("container_unavailable on a container attempt: %v, %v; want QUEUED", j, err)
		}
	}},
	{"CooldownWindowBoundary", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		// The cool-down is live while finished_at > now - cooldown (V4): a decline exactly cooldown old is not
		// live, one second younger is. admSettings has a 10 minute cool-down; admRefresh moves the clock 1 s.
		cooldown := admSettings().Cooldown
		for _, p := range admPaths {
			for _, tc := range []struct {
				name     string
				age      time.Duration
				admitted bool
			}{{"exactly_cooldown_old", cooldown, true}, {"one_second_younger", cooldown - time.Second, false}} {
				t.Run(p.name+"/"+tc.name, func(t *testing.T) {
					h := nh(t)
					c := admUse(t, h, admSettings())
					a := admNode(t, h, 1, "linux", "amd64", 4096, 4096)
					placeSubmit(t, h, "job_1", admReq(512, "", ""))
					h.Advance(t, p.advance)
					admWorker(t, h, "w_a1", &a, true, 1, false)
					dCase{h, a}.mustDecline(t, "job_1", "w_a1", domain.DeclineMemory, 5)
					h.Advance(t, tc.age-time.Second)
					admRefresh(t, h, "w_a1", 4096)
					if got := p.take(t, h, c, "job_1", "w_a1"); got != tc.admitted {
						t.Fatalf("decline %v old: admitted %v, want %v", tc.age, got, tc.admitted)
					}
				})
			}
		}
	}},
	{"CapFailsTheJobAndNotOneEarlier", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		for _, max := range []int{1, 2, 5} {
			t.Run(fmt.Sprintf("cap_%d", max), func(t *testing.T) {
				d := dSetup(t, nh)
				d.submit(t, "job_1", 3)
				for i := 1; i < max; i++ {
					_, j := d.mustDecline(t, "job_1", "w_a1", domain.DeclineMemory, max)
					if j.State != domain.StateQueued {
						t.Fatalf("decline %d of cap %d: state %s, want QUEUED", i, max, j.State)
					}
				}
				att := placeDispatch(t, d.h, "job_1", "w_a1")
				d.h.Advance(t, time.Second) // time must pass, or a wrong write of waiting_since would store the same instant
				ws := d.job(t, "job_1").WaitingSince
				j, err := d.decline(att, domain.DeclineProbeUnknown, max)
				if err != nil {
					t.Fatal(err)
				}
				d.sameWaiting(t, "cap decline", "job_1", ws)
				if j.State != domain.StateFailed {
					t.Fatalf("decline %d of cap %d: state %s, want FAILED", max, max, j.State)
				}
				g := d.job(t, "job_1")
				if g.State != domain.StateFailed || g.Result != nil {
					t.Fatalf("stored job: %s result %v (the cap writes no results row)", g.State, g.Result)
				}
				ev := d.lastEvents(t, "job_1", 2)
				if ev[0].EventType != domain.JobEventDeclined || ev[1].EventType != domain.JobEventFailed {
					t.Fatalf("events %s, %s; want JOB_DECLINED then JOB_FAILED", ev[0].EventType, ev[1].EventType)
				}
				want := map[string]any{"reason": "declined_cap", "declines": float64(max), "last_reason": "probe_unknown"}
				if got := norm(t, ev[1].Details); !reflect.DeepEqual(got, want) {
					t.Fatalf("JOB_FAILED details %v, want %v", got, want)
				}
				if a := placeAttempt(t, d.h, att.ID); a.State != domain.AttemptDeclined {
					t.Fatalf("attempt %s", a.State)
				}
			})
		}
	}},
	{"RequeueClearsNotBefore", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		// F-V2-3d1-audit-3: a job that failed once is RETRYING with a not_before; after it is claimed
		// and declined, the requeue clears it.
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		backoff := func(int) time.Duration { return 10 * time.Second }
		if _, err := d.h.Repo.CommitAttempt(context.Background(), "job_1", att.ID, att.LeaseToken, "w_a1",
			domain.AttemptOutcome{ExitCode: 1, Error: "boom", ErrorClassification: domain.ClassTransient}, backoff); err != nil {
			t.Fatal(err)
		}
		if g := d.job(t, "job_1"); g.State != domain.StateRetrying || g.NotBefore == nil {
			t.Fatalf("setup: state %s not_before %v, want RETRYING with a not_before", g.State, g.NotBefore)
		}
		d.h.Advance(t, time.Minute)
		att2 := placeDispatch(t, d.h, "job_1", "w_a1")
		// Defence in depth: a claim clears not_before, so a non-NULL value at a decline is unreachable from
		// real states. The column is forced, so the requeue write is shown to clear whatever is there.
		d.h.SetNotBefore(t, "job_1", time.Hour)
		if g := d.job(t, "job_1"); g.NotBefore == nil {
			t.Fatal("setup: not_before is not set")
		}
		j, err := d.decline(att2, domain.DeclineMemory, 5)
		if err != nil {
			t.Fatal(err)
		}
		if j.State != domain.StateQueued || j.NotBefore != nil {
			t.Fatalf("returned job: state %s not_before %v, want QUEUED and none", j.State, j.NotBefore)
		}
		if g := d.job(t, "job_1"); g.State != domain.StateQueued || g.NotBefore != nil {
			t.Fatalf("stored job: state %s not_before %v, want QUEUED and none", g.State, g.NotBefore)
		}
	}},
	{"CancelRequestedCancels", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		if _, err := d.h.Repo.CancelJob(context.Background(), "job_1"); err != nil {
			t.Fatal(err)
		}
		d.h.Advance(t, time.Second) // time must pass, or a wrong write of waiting_since would store the same instant
		ws := d.job(t, "job_1").WaitingSince
		j, err := d.decline(att, domain.DeclineMemory, 5)
		if err != nil || j.State != domain.StateCancelled {
			t.Fatalf("decline of a CANCEL_REQUESTED job: %v, %v", j, err)
		}
		d.sameWaiting(t, "cancel decline", "job_1", ws)
		ev := d.lastEvents(t, "job_1", 2)
		if ev[0].EventType != domain.JobEventDeclined || ev[1].EventType != domain.JobEventCancelled {
			t.Fatalf("events %s, %s", ev[0].EventType, ev[1].EventType)
		}
		if got := norm(t, ev[1].Details); !reflect.DeepEqual(got, map[string]any{"resolved_by": "worker_declined"}) {
			t.Fatalf("JOB_CANCELLED details %v", got)
		}
		if a := placeAttempt(t, d.h, att.ID); a.State != domain.AttemptDeclined {
			t.Fatalf("attempt %s, want DECLINED", a.State)
		}
		if g := d.job(t, "job_1"); g.State != domain.StateCancelled || g.Result != nil {
			t.Fatalf("stored job %s result %v", g.State, g.Result)
		}
	}},
	{"CancelWinsOverTheCap", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		if _, err := d.h.Repo.CancelJob(context.Background(), "job_1"); err != nil {
			t.Fatal(err)
		}
		d.h.Advance(t, time.Second) // time must pass, or a wrong write of waiting_since would store the same instant
		ws := d.job(t, "job_1").WaitingSince
		j, err := d.decline(att, domain.DeclineMemory, 1) // this decline reaches the cap
		if err != nil || j.State != domain.StateCancelled {
			t.Fatalf("cap reached on a CANCEL_REQUESTED job: %v, %v; want CANCELLED", j, err)
		}
		d.sameWaiting(t, "cancel decline at the cap", "job_1", ws)
		for _, e := range d.events(t, "job_1") {
			if e == domain.JobEventFailed {
				t.Fatal("the cap wrote JOB_FAILED on a job whose cancel was requested")
			}
		}
	}},
	{"RepeatedDeclineWritesNothing", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		d.submit(t, "job_2", 3)
		att, _ := d.mustDecline(t, "job_1", "w_a1", domain.DeclineMemory, 5)
		d.expectWritesNothing(t, "repeat while queued", "job_1", []string{att.ID}, func() {
			_, err := d.decline(att, domain.DeclineMemory, 5)
			expectErr(t, "repeat while queued", err, domain.ErrStaleAttempt)
		})
		att2, _ := d.mustDecline(t, "job_2", "w_a1", domain.DeclineMemory, 1) // cap
		d.expectWritesNothing(t, "repeat after the cap", "job_2", []string{att2.ID}, func() {
			_, err := d.decline(att2, domain.DeclineMemory, 1)
			expectErr(t, "repeat after the cap", err, domain.ErrJobAlreadyTerminal)
		})
		d.submit(t, "job_3", 3)
		att3 := placeDispatch(t, d.h, "job_3", "w_a1")
		if _, err := d.h.Repo.CancelJob(context.Background(), "job_3"); err != nil {
			t.Fatal(err)
		}
		if _, err := d.decline(att3, domain.DeclineMemory, 5); err != nil {
			t.Fatal(err)
		}
		d.expectWritesNothing(t, "repeat after cancel", "job_3", []string{att3.ID}, func() {
			_, err := d.decline(att3, domain.DeclineMemory, 5)
			expectErr(t, "repeat after cancel", err, domain.ErrJobAlreadyTerminal)
		})
	}},
	{"NotALapse", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		d.h.SetLapses(t, "job_1", 2)
		if _, err := d.decline(att, domain.DeclineMemory, 5); err != nil {
			t.Fatal(err)
		}
		if g := d.job(t, "job_1"); g.AssignmentLapses != 2 {
			t.Fatalf("assignment_lapses %d after a decline, want 2 (unchanged)", g.AssignmentLapses)
		}
		for _, e := range d.events(t, "job_1") {
			if e == domain.JobEventAssignmentLapsed {
				t.Fatal("a decline wrote JOB_ASSIGNMENT_LAPSED")
			}
		}
	}},
	{"ErrorOrder", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		ctx := context.Background()
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		decl := func(attID, token, worker string) error {
			_, err := d.h.Repo.DeclineAttempt(ctx, "job_1", attID, token, worker, domain.DeclineMemory, storage.DeclineParams{MaxDeclines: 5, Cooldown: declCooldown})
			return err
		}
		d.expectWritesNothing(t, "rejections", "job_1", []string{att.ID}, func() {
			expectErr(t, "wrong token", decl(att.ID, "wrong", "w_a1"), domain.ErrStaleAttempt)
			expectErr(t, "wrong token and wrong worker: stale first", decl(att.ID, "wrong", "w_a2"), domain.ErrStaleAttempt)
			var wm *domain.WorkerMismatchError
			if err := decl(att.ID, att.LeaseToken, "w_a2"); !errors.As(err, &wm) || !errors.Is(err, domain.ErrWorkerMismatch) {
				t.Fatalf("wrong worker: %v, want WorkerMismatchError", err)
			}
			expectErr(t, "unknown attempt", decl("att_nope", att.LeaseToken, "w_a1"), domain.ErrStaleAttempt)
			if _, err := d.h.Repo.DeclineAttempt(ctx, "job_nope", att.ID, att.LeaseToken, "w_a1", domain.DeclineMemory, storage.DeclineParams{MaxDeclines: 5}); !errors.Is(err, domain.ErrJobNotFound) {
				t.Fatalf("unknown job: %v", err)
			}
		})
		// Superseded: a swept attempt, then a new one; the old ID is LOST (a wrong token is checked first, ADR-0025 Section 6.6).
		d.h.Advance(t, 24*time.Hour)
		if _, err := d.h.Repo.SweepExpiredLeases(ctx, domain.SweepParams{Limit: 10, Backoff: func(int) time.Duration { return 0 }}); err != nil {
			t.Fatal(err)
		}
		if a := placeAttempt(t, d.h, att.ID); a.State != domain.AttemptLost {
			t.Fatalf("setup: attempt %s, want LOST", a.State)
		}
		d.h.Advance(t, time.Minute)
		d.expectWritesNothing(t, "lost attempt", "job_1", []string{att.ID}, func() {
			// ADR-0025 Section 6.6 (V3-2d): the token is checked first, so a wrong token on a LOST
			// attempt is stale (was ErrLeaseExpired).
			expectErr(t, "lost, wrong token and worker", decl(att.ID, "wrong", "w_a2"), domain.ErrStaleAttempt)
			expectErr(t, "lost, right token", decl(att.ID, att.LeaseToken, "w_a1"), domain.ErrLeaseExpired)
		})
		att2 := placeDispatch(t, d.h, "job_1", "w_a2")
		d.expectWritesNothing(t, "superseded", "job_1", []string{att.ID, att2.ID}, func() {
			expectErr(t, "superseded (LOST) attempt", decl(att.ID, att.LeaseToken, "w_a1"), domain.ErrLeaseExpired)
		})
		// Superseded and not LOST: a declined attempt replaced by the next claim is stale.
		d.submit(t, "job_2", 3)
		old, _ := d.mustDecline(t, "job_2", "w_a1", domain.DeclineMemory, 5)
		cur := placeDispatch(t, d.h, "job_2", "w_a1")
		d.expectWritesNothing(t, "superseded declined", "job_2", []string{old.ID, cur.ID}, func() {
			_, err := d.decline(old, domain.DeclineMemory, 5)
			expectErr(t, "superseded declined attempt", err, domain.ErrStaleAttempt)
		})
	}},
	{"AcceptedPastLeaseExpiryUntilSwept", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		att := placeDispatch(t, d.h, "job_1", "w_a1")
		d.h.Advance(t, 24*time.Hour) // far past lease_expires_at; the sweeper has not run
		if a := placeAttempt(t, d.h, att.ID); a.State != domain.AttemptRunning || a.LeaseExpiresAt == nil || !a.LeaseExpiresAt.Before(d.h.Now(t)) {
			t.Fatalf("setup: attempt %+v, want RUNNING with an expired lease", a)
		}
		if j, err := d.decline(att, domain.DeclineMemory, 5); err != nil || j.State != domain.StateQueued {
			t.Fatalf("decline past lease expiry: %v, %v", j, err)
		}
	}},
	{"TerminalJobClosesStillRunningAttempt", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		for _, tc := range []struct {
			state domain.JobState
			want  domain.AttemptState
		}{{domain.StateCancelled, domain.AttemptCancelled}, {domain.StateFailed, domain.AttemptLost}} {
			t.Run(string(tc.state), func(t *testing.T) {
				d := dSetup(t, nh)
				d.submit(t, "job_1", 3)
				att := placeDispatch(t, d.h, "job_1", "w_a1")
				d.h.ForceJobState(t, "job_1", tc.state)
				_, err := d.decline(att, domain.DeclineMemory, 5)
				expectErr(t, "decline on a terminal job", err, domain.ErrJobAlreadyTerminal)
				if a := placeAttempt(t, d.h, att.ID); a.State != tc.want {
					t.Fatalf("attempt %s, want %s", a.State, tc.want)
				}
				late := func() int {
					n := 0
					for _, e := range d.events(t, "job_1") {
						if e == domain.JobEventDiagnosticLateResult {
							n++
						}
					}
					return n
				}
				if late() != 1 {
					t.Fatalf("DIAGNOSTIC_LATE_RESULT events: %d, want 1", late())
				}
				_, err = d.decline(att, domain.DeclineMemory, 5)
				expectErr(t, "repeat", err, domain.ErrJobAlreadyTerminal)
				if late() != 1 {
					t.Fatalf("a repeat wrote another DIAGNOSTIC_LATE_RESULT: %d", late())
				}
			})
		}
	}},
	{"NotAllowedWritesNothing", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		d := dSetup(t, nh)
		// A job without memory_mb (no requirements, and constraint-only): neither reason is allowed.
		for _, id := range []string{"job_zero", "job_os"} {
			req := (*domain.Requirements)(nil)
			if id == "job_os" {
				req = admReq(0, "linux", "")
			}
			placeSubmit(t, d.h, id, req)
			att := placeDispatch(t, d.h, id, "w_a1")
			d.expectWritesNothing(t, id, id, []string{att.ID}, func() {
				for _, r := range []domain.DeclineReason{domain.DeclineMemory, domain.DeclineProbeUnknown} {
					_, err := d.decline(att, r, 5)
					expectErr(t, id+" "+string(r), err, domain.ErrDeclineNotAllowed)
				}
			})
			if _, err := d.h.Repo.CommitAttempt(context.Background(), id, att.ID, att.LeaseToken, "w_a1", domain.AttemptOutcome{}, nil); err != nil {
				t.Fatal(err)
			}
		}
		// A memory decline by an attempt with no node: a legacy worker claimed a demand job.
		placeWorker(t, d.h, "w_legacy", nil)
		d.submit(t, "job_1", 3)
		att := placeDispatch(t, d.h, "job_1", "w_legacy")
		if att.NodeID != nil {
			t.Fatalf("setup: attempt has node %v", *att.NodeID)
		}
		d.expectWritesNothing(t, "memory without node", "job_1", []string{att.ID}, func() {
			_, err := d.decline(att, domain.DeclineMemory, 5)
			expectErr(t, "memory decline, no node", err, domain.ErrDeclineNotAllowed)
			_, err = d.decline(att, domain.DeclineReason("bogus"), 5)
			expectErr(t, "unknown reason", err, domain.ErrInvalidRequest)
		})
		if j, err := d.decline(att, domain.DeclineProbeUnknown, 5); err != nil || j.State != domain.StateQueued {
			t.Fatalf("probe_unknown decline without a node: %v, %v", j, err)
		}
	}},
	{"EventDetailShapes", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		d := dSetup(t, nh)
		d.submit(t, "job_1", 3)
		d.submit(t, "job_2", 3)
		check := func(step, job string, att *domain.Attempt, reason domain.DeclineReason, scope string, declines int, from, to domain.JobState, ev *domain.JobEvent) {
			t.Helper()
			if ev.EventType != domain.JobEventDeclined || ev.AttemptID == nil || *ev.AttemptID != att.ID {
				t.Fatalf("%s: event %+v", step, ev)
			}
			got := norm(t, ev.Details)
			fin := placeAttempt(t, d.h, att.ID).FinishedAt
			until, err := time.Parse(time.RFC3339Nano, fmt.Sprint(got["cooldown_until"]))
			if err != nil || math.Abs(float64(until.Sub(fin.Add(declCooldown)))) > float64(time.Millisecond) {
				t.Fatalf("%s: cooldown_until %v, want %v", step, got["cooldown_until"], fin.Add(declCooldown))
			}
			delete(got, "cooldown_until")
			want := map[string]any{"attempt_id": att.ID, "attempt_no": float64(att.AttemptNo), "worker_id": att.WorkerID, "node_id": d.nodeA,
				"reason": string(reason), "cooldown_scope": scope, "declines": float64(declines), "from_state": string(from), "to_state": string(to)}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: details %v, want %v", step, got, want)
			}
		}
		a1, _ := d.mustDecline(t, "job_1", "w_a1", domain.DeclineMemory, 2)
		check("requeue", "job_1", a1, domain.DeclineMemory, "node", 1, domain.StateRunning, domain.StateQueued, d.lastEvents(t, "job_1", 1)[0])
		a2, _ := d.mustDecline(t, "job_1", "w_a2", domain.DeclineProbeUnknown, 2)
		ev := d.lastEvents(t, "job_1", 2)
		check("cap", "job_1", a2, domain.DeclineProbeUnknown, "worker", 2, domain.StateRunning, domain.StateFailed, ev[0])
		if ev[1].EventType != domain.JobEventFailed {
			t.Fatalf("second event %s", ev[1].EventType)
		}
		att := placeDispatch(t, d.h, "job_2", "w_a1")
		if _, err := d.h.Repo.CancelJob(context.Background(), "job_2"); err != nil {
			t.Fatal(err)
		}
		if _, err := d.decline(att, domain.DeclineMemory, 5); err != nil {
			t.Fatal(err)
		}
		check("cancel", "job_2", att, domain.DeclineMemory, "node", 1, domain.StateCancelRequested, domain.StateCancelled, d.lastEvents(t, "job_2", 2)[0])
	}},
}

type declTarget struct {
	worker, node string
	admitted     bool
}

// declCooldownCase (ADR-0023 Section 7.2, OV-8, rule 6; V4 and V13 against the real decline): w_a1 on
// node A declines job_1 with reason; then, on each admitting path, only the listed worker polls and
// is judged. A memory decline blocks the whole node, probe_unknown only the declining worker.
func declCooldownCase(t *testing.T, nh func(t *testing.T) PlacementHarness, reason domain.DeclineReason, targets []declTarget) {
	for _, p := range admPaths {
		for _, tg := range targets {
			t.Run(p.name+"/"+tg.worker, func(t *testing.T) {
				h := nh(t)
				c := admUse(t, h, admSettings())
				nodes := map[string]string{"A": admNode(t, h, 1, "linux", "amd64", 4096, 4096), "B": admNode(t, h, 2, "linux", "amd64", 4096, 4096)}
				a, b := nodes["A"], nodes["B"]
				taskType := placeTask
				if reason == domain.DeclineContainerUnavailable {
					taskType = domain.ContainerTaskType // allowed only on a container attempt (ADR-0025 Section 7.4)
				}
				placeSubmitTask(t, h, "job_1", taskType, admReq(512, "", ""))
				h.Advance(t, p.advance) // the age arm needs an old job; the decline comes after
				admWorker(t, h, "w_a1", &a, true, 1, false)
				admWorker(t, h, "w_a2", &a, true, 1, false)
				admWorker(t, h, "w_b1", &b, true, 1, false)
				d := dCase{h, a}
				d.mustDecline(t, "job_1", "w_a1", reason, 5)
				h.Advance(t, time.Second)
				admRefresh(t, h, tg.worker, 4096)
				if got := p.take(t, h, c, "job_1", tg.worker); got != tg.admitted {
					t.Fatalf("%s on node %s after a %s decline by w_a1: admitted %v, want %v", tg.worker, tg.node, reason, got, tg.admitted)
				}
			})
		}
	}
}

// RunUsedAttemptsBudgetAndBackoffConformance (ADR-0023 Section 7.2, V6): the retry budget and the
// backoff count used attempts (attempt_no minus declines) at CommitAttempt and at the lease sweeper.
// backoff(n) is n x 10 s, so the delay shows which count was used.
func RunUsedAttemptsBudgetAndBackoffConformance(t *testing.T, newHarness func(t *testing.T) PlacementHarness) {
	ctx := context.Background()
	backoff := func(n int) time.Duration { return time.Duration(n) * 10 * time.Second }
	// A step is a decline (D) or a failure (F) of the next claim; wants are checked after each F.
	type want struct {
		state domain.JobState
		delay time.Duration // backoff(used) when RETRYING
	}
	cases := []struct {
		name  string
		max   int
		steps string
		wants []want
	}{
		{"four_declines_then_failure_retries_as_on_attempt_1", 2, "DDDDF", []want{{domain.StateRetrying, backoff(1)}}},
		{"max_attempts_used_attempts_then_fails", 2, "DDDFDDF", []want{{domain.StateRetrying, backoff(1)}, {domain.StateFailed, 0}}},
		{"mix_of_declines_between_failures", 3, "DFDDFDF", []want{{domain.StateRetrying, backoff(1)}, {domain.StateRetrying, backoff(2)}, {domain.StateFailed, 0}}},
	}
	for _, site := range []string{"CommitAttempt", "LeaseSweeper"} {
		for _, tc := range cases {
			t.Run(site+"/"+tc.name, func(t *testing.T) {
				d := dSetup(t, newHarness)
				d.submit(t, "job_1", tc.max)
				wi := 0
				for _, s := range tc.steps {
					att := placeDispatch(t, d.h, "job_1", "w_a1")
					if s == 'D' {
						if _, err := d.decline(att, domain.DeclineMemory, 20); err != nil {
							t.Fatal(err)
						}
						continue
					}
					var j *domain.Job
					var err error
					if site == "CommitAttempt" {
						j, err = d.h.Repo.CommitAttempt(ctx, "job_1", att.ID, att.LeaseToken, "w_a1",
							domain.AttemptOutcome{ExitCode: 1, Error: "boom", ErrorClassification: domain.ClassTransient}, backoff)
					} else {
						d.h.Advance(t, 24*time.Hour)
						_, err = d.h.Repo.SweepExpiredLeases(ctx, domain.SweepParams{Limit: 10, Backoff: backoff})
						j = d.job(t, "job_1")
					}
					if err != nil {
						t.Fatalf("step %d (F): %v", wi, err)
					}
					w := tc.wants[wi]
					wi++
					if j.State != w.state {
						t.Fatalf("failure %d: job %s, want %s", wi, j.State, w.state)
					}
					if w.state == domain.StateRetrying {
						fin := placeAttempt(t, d.h, att.ID).FinishedAt
						if j.NotBefore == nil || j.NotBefore.Sub(*fin) != w.delay {
							t.Fatalf("failure %d: not_before %v, finished_at %v, want delay %v", wi, j.NotBefore, fin, w.delay)
						}
						d.h.Advance(t, time.Minute) // let the retry be claimed
					}
				}
				if wi != len(tc.wants) {
					t.Fatalf("setup: %d failures seen, want %d", wi, len(tc.wants))
				}
			})
		}
	}
}
