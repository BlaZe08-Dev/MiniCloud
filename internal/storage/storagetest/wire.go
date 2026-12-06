package storagetest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// The coordinator side of the V2-3d2a wire (job view, poll assignment, decline endpoint) through the
// real HTTP handler over a repository: the in-memory and the PostgreSQL repositories run the same cases
// (internal/api and internal/storage/postgres call them by name).

const (
	wireCooldown = 7 * time.Minute
	wireTimeout  = time.Hour
)

// harnessClock is the repository clock of the harness as the service clock, so the poll-time refresh
// rate limit moves with Advance.
// PostgreSQL's Advance moves stored times back and leaves its clock alone, so the clock adds the total
// advanced (extra) to the repository reading; on the in-memory repository that only makes it larger.
type harnessClock struct {
	t     *testing.T
	h     PlacementHarness
	extra *time.Duration
}

func (c harnessClock) Now() time.Time { return c.h.Now(c.t).Add(*c.extra) }

// nodeFailRepo is the Service's view of the repository, with a switch that fails the node read the poll
// makes after a claim. Only the Service sees it; the harness keeps the bare repository.
type nodeFailRepo struct {
	storage.Repository
	fail atomic.Bool
}

func (r *nodeFailRepo) GetNode(ctx context.Context, id string) (*domain.NodeView, error) {
	if r.fail.Load() {
		return nil, errors.New("simulated node read failure")
	}
	return r.Repository.GetNode(ctx, id)
}

// SetPlacementSettings forwards, so the Service's settings reach the repository.
func (r *nodeFailRepo) SetPlacementSettings(s storage.PlacementSettings) {
	r.Repository.(storage.PlacementConfigurable).SetPlacementSettings(s)
}

// The wrapper must keep every optional interface the Service asserts on its repository.
func (r *nodeFailRepo) RecordPoll(ctx context.Context, id string) error {
	return r.Repository.(storage.AssignmentRepository).RecordPoll(ctx, id)
}

func (r *nodeFailRepo) AssignQueuedJobs(ctx context.Context, p storage.AssignParams) (storage.AssignResult, error) {
	return r.Repository.(storage.AssignmentRepository).AssignQueuedJobs(ctx, p)
}

func (r *nodeFailRepo) ClaimForPoll(ctx context.Context, id string, o storage.ClaimOptions) (*storage.AssignedClaim, error) {
	return r.Repository.(storage.AssignmentRepository).ClaimForPoll(ctx, id, o)
}

func (r *nodeFailRepo) AssignmentPassState(ctx context.Context) (time.Time, error) {
	return r.Repository.(storage.AssignmentRepository).AssignmentPassState(ctx)
}

func (r *nodeFailRepo) AssignmentPassStale(ctx context.Context, d time.Duration) (bool, error) {
	return r.Repository.(storage.AssignmentPassStaleness).AssignmentPassStale(ctx, d)
}

func (r *nodeFailRepo) MarkUnplaceable(ctx context.Context, p storage.UnplaceableParams) (storage.UnplaceableResult, error) {
	return r.Repository.(storage.UnplaceableRepository).MarkUnplaceable(ctx, p)
}

func (r *nodeFailRepo) FailUnplaceable(ctx context.Context, p storage.UnplaceableParams) (storage.UnplaceableResult, error) {
	return r.Repository.(storage.UnplaceableRepository).FailUnplaceable(ctx, p)
}

type wire struct {
	t    *testing.T
	h    PlacementHarness
	svc  *coordinator.Service
	url  string
	node string
	// extra is the total advanced, read by the service clock.
	extra *time.Duration
	nf    *nodeFailRepo
}

// advance moves the repository clock and the service clock.
func (w *wire) advance(d time.Duration) {
	w.t.Helper()
	w.h.Advance(w.t, d)
	*w.extra += d
}

// wireSetup builds a Service over a fresh repository and serves it (local-only, so node_id registers).
// withNode adds node A (4096 MiB, all available, linux/amd64) with workers w_a1 and w_a2 (one slot,
// checks_resources).
func wireSetup(t *testing.T, nh func(t *testing.T) PlacementHarness, policy string, timeout time.Duration, withNode bool) *wire {
	t.Helper()
	h := nh(t)
	nf := &nodeFailRepo{Repository: h.Repo}
	svc := coordinator.NewService(nf, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), AssignTestWorkerTimeout)
	extra := new(time.Duration)
	svc.SetClock(harnessClock{t, h, extra})
	svc.SetPlacementSettings(placeHeadroom, wireCooldown, timeout)
	if policy != "" {
		if err := svc.SetDispatchPolicy(policy); err != nil {
			t.Fatal(err)
		}
	}
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	t.Cleanup(ts.Close)
	w := &wire{t: t, h: h, svc: svc, url: ts.URL, extra: extra, nf: nf}
	if withNode {
		w.node = admNode(t, h, 1, "linux", "amd64", 4096, 4096)
		admWorker(t, h, "w_a1", &w.node, true, 1, true)
		admWorker(t, h, "w_a2", &w.node, true, 1, true)
	}
	return w
}

func (w *wire) do(method, path, body string) (int, map[string]any, string) {
	w.t.Helper()
	req, err := http.NewRequest(method, w.url+path, strings.NewReader(body))
	if err != nil {
		w.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return resp.StatusCode, m, string(raw)
}

func (w *wire) submit(requirements string) (int, map[string]any) {
	w.t.Helper()
	body := `{"task_type":"echo","payload":{"message":"x"},"max_attempts":5`
	if requirements != "" {
		body += `,"requirements":` + requirements
	}
	st, m, raw := w.do("POST", "/v1/jobs", body+`}`)
	if st != 201 {
		w.t.Fatalf("submit %s: %d %s", requirements, st, raw)
	}
	return st, m
}

func (w *wire) get(id string) map[string]any {
	w.t.Helper()
	st, m, raw := w.do("GET", "/v1/jobs/"+id, "")
	if st != 200 {
		w.t.Fatalf("GET job %s: %d %s", id, st, raw)
	}
	return m
}

// poll returns the assignment of worker, or nil on 204.
func (w *wire) poll(worker string) map[string]any {
	w.t.Helper()
	st, m, raw := w.do("POST", "/v1/workers/"+worker+"/poll", "{}")
	switch st {
	case 204:
		return nil
	case 200:
		return m["assignment"].(map[string]any)
	}
	w.t.Fatalf("poll %s: %d %s", worker, st, raw)
	return nil
}

// pollUntil polls up to three times (round_robin needs a pass before it has a reservation to hand out).
func (w *wire) pollUntil(worker string) map[string]any {
	w.t.Helper()
	for i := 0; i < 3; i++ {
		if a := w.poll(worker); a != nil {
			return a
		}
	}
	w.t.Fatalf("worker %s was offered nothing in three polls", worker)
	return nil
}

func (w *wire) decline(a map[string]any, worker, reason string) (int, map[string]any, string) {
	w.t.Helper()
	return w.declineRaw(a["job_id"].(string), a["attempt_id"].(string), `{"lease_token":`+q(a["lease_token"].(string))+`,"worker_id":`+q(worker)+`,"reason":`+q(reason)+`}`)
}

func (w *wire) declineRaw(job, att, body string) (int, map[string]any, string) {
	w.t.Helper()
	return w.do("POST", "/v1/jobs/"+job+"/attempts/"+att+"/decline", body)
}

func q(s string) string { b, _ := json.Marshal(s); return string(b) }

func (w *wire) events(job string) []domain.JobEventType {
	w.t.Helper()
	return (dCase{h: w.h}).events(w.t, job)
}

func (w *wire) unplaceableParams(timeout time.Duration, mem domain.MemoryHeadroom) storage.UnplaceableParams {
	return storage.UnplaceableParams{Memory: mem, WorkerTimeout: AssignTestWorkerTimeout, Timeout: timeout, Limit: domain.DefaultSweepBatchSize}
}

func (w *wire) mark(timeout time.Duration, mem domain.MemoryHeadroom) {
	w.t.Helper()
	if _, err := w.h.Repo.(storage.UnplaceableRepository).MarkUnplaceable(context.Background(), w.unplaceableParams(timeout, mem)); err != nil {
		w.t.Fatal(err)
	}
}

func (w *wire) failUnplaceable(timeout time.Duration) {
	w.t.Helper()
	if _, err := w.h.Repo.(storage.UnplaceableRepository).FailUnplaceable(context.Background(), w.unplaceableParams(timeout, placeHeadroom)); err != nil {
		w.t.Fatal(err)
	}
}

func sub(m map[string]any, k string) map[string]any {
	v, _ := m[k].(map[string]any)
	return v
}

func parseTime(t *testing.T, v any) time.Time {
	t.Helper()
	s, _ := v.(string)
	tm, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("not an RFC 3339 time: %#v", v)
	}
	return tm
}

// WireCases lists every shared wire case.
var WireCases = []DeclineCase{
	{"JobView_Reasons", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		for _, tc := range []struct {
			reason, req string
			node        bool
		}{
			{"no_node", `{"memory_mb":512}`, false},
			{"os", `{"os":"windows"}`, true},
			{"arch", `{"arch":"arm64"}`, true},
			{"memory", `{"memory_mb":100000}`, true},
		} {
			t.Run(tc.reason, func(t *testing.T) {
				w := wireSetup(t, nh, "", wireTimeout, tc.node)
				_, created := w.submit(tc.req)
				for step, v := range []map[string]any{created, w.get(created["id"].(string))} {
					u := sub(v, "unplaceable")
					if u == nil || u["reason"] != tc.reason || u["detail"] == "" {
						t.Fatalf("view %d (0 = the 201 reply): unplaceable %v, want reason %s", step, u, tc.reason)
					}
					since := parseTime(t, u["since"])
					if got := parseTime(t, u["fails_at"]); !got.Equal(since.Add(wireTimeout)) {
						t.Fatalf("view %d: fails_at %v, want since %v + %v", step, got, since, wireTimeout)
					}
					if sub(v, "requirements") == nil {
						t.Fatalf("view %d: no requirements member", step)
					}
				}
			})
		}
		t.Run("not_configured", func(t *testing.T) {
			w := wireSetup(t, nh, "", wireTimeout, true)
			_, created := w.submit(`{"memory_mb":512}`)
			if created["unplaceable"] != nil {
				t.Fatalf("a holdable job shows unplaceable: %v", created["unplaceable"])
			}
			w.svc.SetPlacementSettings(domain.MemoryHeadroom{}, wireCooldown, wireTimeout)
			w.mark(wireTimeout, domain.MemoryHeadroom{})
			u := sub(w.get(created["id"].(string)), "unplaceable")
			if u == nil || u["reason"] != "not_configured" {
				t.Fatalf("unplaceable %v, want not_configured", u)
			}
		})
	}},
	{"JobView_NoUnplaceableWhenHoldableOrUnmarked", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		w := wireSetup(t, nh, "", wireTimeout, true)
		_, created := w.submit(`{"memory_mb":512,"os":"linux"}`)
		_, plain := w.submit("")
		for _, v := range []map[string]any{created, plain, w.get(plain["id"].(string))} {
			if v["unplaceable"] != nil {
				t.Fatalf("unplaceable shown: %v", v["unplaceable"])
			}
		}
		if _, ok := plain["requirements"]; ok {
			t.Fatal("a job without requirements has a requirements member")
		}
		req := sub(created, "requirements")
		if req["memory_mb"] != float64(512) || req["os"] != "linux" || len(req) != 2 {
			t.Fatalf("requirements %v, want only memory_mb 512 and os linux", req)
		}
	}},
	{"JobView_FailsAtFromSinceAndLimitZero", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		w := wireSetup(t, nh, "", 90*time.Minute, false)
		_, created := w.submit(`{"memory_mb":512}`)
		id := created["id"].(string)
		w.advance(10 * time.Minute) // PostgreSQL moves stored times back instead, so since is read after it
		u := sub(w.get(id), "unplaceable")
		if since, got := parseTime(t, u["since"]), parseTime(t, u["fails_at"]); !got.Equal(since.Add(90 * time.Minute)) {
			t.Fatalf("fails_at %v after 10 minutes, want since %v + 90m (not now + 90m)", got, since)
		}
		w.svc.SetPlacementSettings(placeHeadroom, wireCooldown, 0)
		u = sub(w.get(id), "unplaceable")
		if u == nil || u["reason"] != "no_node" {
			t.Fatalf("unplaceable %v with limit 0", u)
		}
		if _, ok := u["fails_at"]; ok {
			t.Fatalf("fails_at shown with limit 0: %v", u)
		}
	}},
	{"JobView_FailedUnplaceable", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		w := wireSetup(t, nh, "", wireTimeout, false)
		_, created := w.submit(`{"memory_mb":512}`)
		id := created["id"].(string)
		w.mark(wireTimeout, placeHeadroom)
		w.advance(AssignTestWorkerTimeout + time.Second)
		w.mark(wireTimeout, placeHeadroom) // episode start
		w.advance(2 * wireTimeout)
		w.failUnplaceable(wireTimeout)
		v := w.get(id)
		if v["state"] != "FAILED" {
			t.Fatalf("state %v, want FAILED", v["state"])
		}
		u := sub(v, "unplaceable")
		if u == nil || u["reason"] != "no_node" {
			t.Fatalf("a job failed by unplaceable shows %v, want the stored reason no_node", u)
		}
		if _, ok := u["fails_at"]; ok {
			t.Fatalf("fails_at shown on a FAILED job: %v", u)
		}
	}},
	{"JobView_FailedNotAdmitted", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		w := wireSetup(t, nh, "", wireTimeout, false)
		node := admNode(t, w.h, 1, "linux", "amd64", 4096, 256) // holdable, but 256 MiB free: refused
		admWorker(t, w.h, "w_a1", &node, true, 1, true)
		_, created := w.submit(`{"memory_mb":512}`)
		id := created["id"].(string)
		if created["unplaceable"] != nil {
			t.Fatalf("a holdable job shows unplaceable: %v", created["unplaceable"])
		}
		w.advance(2 * wireTimeout)
		admWorker(t, w.h, "w_a1", &node, true, 1, true) // fresh heartbeat: still present, so holdable
		w.failUnplaceable(wireTimeout)
		v := w.get(id)
		if v["state"] != "FAILED" {
			t.Fatalf("state %v, want FAILED", v["state"])
		}
		u := sub(v, "unplaceable")
		if u == nil || u["reason"] != "not_admitted" {
			t.Fatalf("unplaceable %v, want not_admitted", u)
		}
		stored, err := w.h.Repo.GetJob(context.Background(), id)
		if err != nil || stored.WaitingSince == nil || !parseTime(t, u["since"]).Equal(*stored.WaitingSince) {
			t.Fatalf("since %v, want waiting_since %v (%v)", u["since"], stored.WaitingSince, err)
		}
		if _, ok := u["fails_at"]; ok {
			t.Fatalf("fails_at shown on a FAILED job: %v", u)
		}
	}},
	{"JobView_CancelledAfterMarkedShowsNothing", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		w := wireSetup(t, nh, "", wireTimeout, false)
		_, created := w.submit(`{"memory_mb":512}`)
		id := created["id"].(string)
		w.mark(wireTimeout, placeHeadroom)
		stored, _ := w.h.Repo.GetJob(context.Background(), id)
		if stored.UnplaceableReason == nil {
			t.Fatal("setup: the job is not marked")
		}
		if st, _, raw := w.do("POST", "/v1/jobs/"+id+"/cancel", ""); st != 200 {
			t.Fatalf("cancel: %d %s", st, raw)
		}
		v := w.get(id)
		if v["state"] != "CANCELLED" || v["unplaceable"] != nil {
			t.Fatalf("cancelled job: state %v unplaceable %v", v["state"], v["unplaceable"])
		}
	}},
	{"Poll_ResourceCheck_fifo_pull", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		wirePoll(t, nh, domain.DispatchPolicyFifoPull)
	}},
	{"Poll_ResourceCheck_round_robin", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		wirePoll(t, nh, domain.DispatchPolicyRoundRobin)
	}},
	{"Poll_NodeReadFails_SweeperReclaimsTheUndeliveredAttempt", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		w := wireSetup(t, nh, "", wireTimeout, true)
		_, created := w.submit(`{"memory_mb":512}`)
		id := created["id"].(string)
		w.nf.fail.Store(true)
		st, m, raw := w.do("POST", "/v1/workers/w_a1/poll", "{}")
		w.nf.fail.Store(false)
		if st != 500 || sub(m, "error")["code"] != "INTERNAL_ERROR" || strings.Contains(raw, "simulated") {
			t.Fatalf("poll with a failing node read: %d %s, want a bare 500", st, raw)
		}
		// The claim committed: RUNNING with one RUNNING attempt nobody holds.
		atts, err := w.h.Repo.ListAttemptsByJob(context.Background(), id)
		if err != nil || len(atts) != 1 || atts[0].State != domain.AttemptRunning || w.get(id)["state"] != "RUNNING" {
			t.Fatalf("after the failed poll: %d attempts (%v), job %v; want one RUNNING attempt", len(atts), err, w.get(id)["state"])
		}
		// After the lease expires the sweep marks it LOST and the normal retry rules apply.
		w.advance(24 * time.Hour)
		backoff := func(int) time.Duration { return 10 * time.Second }
		if _, err := w.h.Repo.SweepExpiredLeases(context.Background(), domain.SweepParams{Limit: 10, Backoff: backoff}); err != nil {
			t.Fatal(err)
		}
		a := placeAttempt(t, w.h, atts[0].ID)
		if a.State != domain.AttemptLost || a.ErrorClass != domain.ClassLeaseExpired {
			t.Fatalf("attempt %s class %q, want LOST LEASE_EXPIRED", a.State, a.ErrorClass)
		}
		if got := w.get(id)["state"]; got != "RETRYING" {
			t.Fatalf("job %v after the sweep, want RETRYING (max_attempts 5)", got)
		}
		evs := w.events(id)
		want := []domain.JobEventType{domain.JobEventSubmitted, domain.JobEventQueued, domain.JobEventDispatched, domain.JobEventLeaseExpired, domain.JobEventRetrying}
		if !reflect.DeepEqual(evs, want) {
			t.Fatalf("events %v, want %v", evs, want)
		}
	}},
	{"Decline_Success", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		for _, reason := range []string{"memory", "probe_unknown"} {
			t.Run(reason, func(t *testing.T) {
				w := wireSetup(t, nh, "", wireTimeout, true)
				_, created := w.submit(`{"memory_mb":512}`)
				id := created["id"].(string)
				a := w.poll("w_a1")
				st, v, raw := w.decline(a, "w_a1", reason)
				if st != 200 || v["state"] != "QUEUED" || v["id"] != id || sub(v, "requirements")["memory_mb"] != float64(512) {
					t.Fatalf("decline: %d %s", st, raw)
				}
				if got := w.get(id); got["state"] != "QUEUED" {
					t.Fatalf("GET after decline: %v", got["state"])
				}
				// The attempt view pins DECLINED, "declined: <reason>", exit_code 0 and empty output.
				_, am, _ := w.do("GET", "/v1/jobs/"+id+"/attempts", "")
				atts := am["attempts"].([]any)
				at := atts[0].(map[string]any)
				if len(atts) != 1 || at["state"] != "DECLINED" || at["error"] != "declined: "+reason || at["exit_code"] != float64(0) || at["output"] != "" {
					t.Fatalf("attempt view %v", at)
				}
				if _, ok := at["error_class"]; ok {
					t.Fatalf("a declined attempt has an error_class: %v", at)
				}
				evs := w.events(id)
				if evs[len(evs)-1] != domain.JobEventDeclined {
					t.Fatalf("events %v, want JOB_DECLINED last", evs)
				}
				// The cool-down in force is the configured one (wireCooldown), not the default.
				all := admEvents(t, w.h, id)
				d := norm(t, all[len(all)-1].Details)
				fin := parseTime(t, at["finished_at"])
				if until := parseTime(t, d["cooldown_until"]); until.Sub(fin) != wireCooldown {
					t.Fatalf("cooldown_until %v, finished_at %v, want %v apart", until, fin, wireCooldown)
				}
				if d["reason"] != reason {
					t.Fatalf("details %v", d)
				}
			})
		}
	}},
	{"Decline_CooldownVisibleThroughPoll", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		for _, tc := range []struct {
			reason      string
			otherOffers bool
		}{{"memory", false}, {"probe_unknown", true}} {
			t.Run(tc.reason, func(t *testing.T) {
				w := wireSetup(t, nh, "", wireTimeout, true)
				w.submit(`{"memory_mb":512}`)
				a := w.poll("w_a1")
				if st, _, raw := w.decline(a, "w_a1", tc.reason); st != 200 {
					t.Fatalf("decline: %d %s", st, raw)
				}
				if got := w.poll("w_a1"); got != nil {
					t.Fatalf("the declining worker was offered the job again: %v", got["job_id"])
				}
				if got := w.poll("w_a2"); (got != nil) != tc.otherOffers {
					t.Fatalf("worker w_a2 on the same node offered = %v, want %v", got != nil, tc.otherOffers)
				}
			})
		}
	}},
	{"Decline_Rejections", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		w := wireSetup(t, nh, "", wireTimeout, true)
		_, created := w.submit(`{"memory_mb":512}`)
		id := created["id"].(string)
		a := w.poll("w_a1")
		att := a["attempt_id"].(string)
		tok := a["lease_token"].(string)
		unchanged := func(step string, fn func()) {
			t.Helper()
			before, after := w.events(id), []domain.JobEventType(nil)
			fn()
			after = w.events(id)
			if len(after) != len(before) {
				t.Fatalf("%s wrote events: %v -> %v", step, before, after)
			}
		}
		for _, tc := range []struct {
			name, body string
			status     int
			code       string
		}{
			{"wrong token", `{"lease_token":"nope","worker_id":"w_a1","reason":"memory"}`, 409, "STALE_ATTEMPT_REJECTED"},
			{"wrong worker", `{"lease_token":` + q(tok) + `,"worker_id":"w_a2","reason":"memory"}`, 403, "WORKER_MISMATCH"},
			{"empty reason", `{"lease_token":` + q(tok) + `,"worker_id":"w_a1","reason":""}`, 400, "INVALID_REQUEST"},
			{"unknown reason", `{"lease_token":` + q(tok) + `,"worker_id":"w_a1","reason":"disk"}`, 400, "INVALID_REQUEST"},
			{"upper case reason", `{"lease_token":` + q(tok) + `,"worker_id":"w_a1","reason":"MEMORY"}`, 400, "INVALID_REQUEST"},
			{"bad worker id", `{"lease_token":` + q(tok) + `,"worker_id":"w a1","reason":"memory"}`, 400, "INVALID_REQUEST"},
			{"NUL in reason", `{"lease_token":` + q(tok) + `,"worker_id":"w_a1","reason":"mem\u0000"}`, 400, "INVALID_REQUEST"},
			{"malformed", `{"lease_token":`, 400, "MALFORMED_JSON"},
			{"wrong type", `{"lease_token":5,"worker_id":"w_a1","reason":"memory"}`, 400, "MALFORMED_JSON"},
		} {
			unchanged(tc.name, func() {
				st, m, raw := w.declineRaw(id, att, tc.body)
				if st != tc.status || sub(m, "error")["code"] != tc.code {
					t.Fatalf("%s: %d %s, want %d %s", tc.name, st, raw, tc.status, tc.code)
				}
			})
		}
		unchanged("unknown attempt", func() {
			st, m, raw := w.declineRaw(id, "att_nope", `{"lease_token":"x","worker_id":"w_a1","reason":"memory"}`)
			// As on /result: the repository answers STALE for an attempt that is not the job's current one.
			if st != 409 || sub(m, "error")["code"] != "STALE_ATTEMPT_REJECTED" {
				t.Fatalf("unknown attempt: %d %s", st, raw)
			}
		})
		unchanged("unknown job", func() {
			st, m, raw := w.declineRaw("job_nope", att, `{"lease_token":"x","worker_id":"w_a1","reason":"memory"}`)
			if st != 404 || sub(m, "error")["code"] != "JOB_NOT_FOUND" {
				t.Fatalf("unknown job: %d %s", st, raw)
			}
		})
		// The real decline, then a replay after the lost response: 409 STALE_ATTEMPT_REJECTED, no event.
		if st, _, raw := w.decline(a, "w_a1", "probe_unknown"); st != 200 {
			t.Fatalf("decline: %d %s", st, raw)
		}
		unchanged("replay while queued", func() {
			st, m, raw := w.decline(a, "w_a1", "probe_unknown")
			if st != 409 || sub(m, "error")["code"] != "STALE_ATTEMPT_REJECTED" {
				t.Fatalf("replay: %d %s", st, raw)
			}
		})
		// A superseded attempt: w_a2 claims the job (probe_unknown only cools w_a1), then a late decline
		// of attempt 1 is stale.
		b := w.poll("w_a2")
		if b == nil {
			t.Fatal("w_a2 was offered nothing")
		}
		unchanged("superseded attempt", func() {
			st, m, raw := w.decline(a, "w_a1", "probe_unknown")
			if st != 409 || sub(m, "error")["code"] != "STALE_ATTEMPT_REJECTED" {
				t.Fatalf("superseded: %d %s", st, raw)
			}
		})
	}},
	{"Decline_ReplayAfterTerminal", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		// The cap: the first decline fails the job; a replay is JOB_ALREADY_TERMINAL and writes nothing.
		w := wireSetup(t, nh, "", wireTimeout, true)
		if err := w.svc.SetMaxDeclines(1); err != nil {
			t.Fatal(err)
		}
		_, created := w.submit(`{"memory_mb":512}`)
		id := created["id"].(string)
		a := w.poll("w_a1")
		st, v, raw := w.decline(a, "w_a1", "memory")
		if st != 200 || v["state"] != "FAILED" {
			t.Fatalf("decline at the cap: %d %s", st, raw)
		}
		all := admEvents(t, w.h, id)
		if last := all[len(all)-1]; last.EventType != domain.JobEventFailed || norm(t, last.Details)["reason"] != "declined_cap" {
			t.Fatalf("last event %v", last)
		}
		n := len(all)
		st, m, raw := w.decline(a, "w_a1", "memory")
		if st != 409 || sub(m, "error")["code"] != "JOB_ALREADY_TERMINAL" || len(admEvents(t, w.h, id)) != n {
			t.Fatalf("replay after the cap: %d %s", st, raw)
		}
		// A cancel requested while the attempt runs: the decline closes it as CANCELLED.
		w2 := wireSetup(t, nh, "", wireTimeout, true)
		_, c2 := w2.submit(`{"memory_mb":512}`)
		id2 := c2["id"].(string)
		a2 := w2.poll("w_a1")
		if st, _, raw := w2.do("POST", "/v1/jobs/"+id2+"/cancel", ""); st != 200 {
			t.Fatalf("cancel: %d %s", st, raw)
		}
		st, v, raw = w2.decline(a2, "w_a1", "memory")
		if st != 200 || v["state"] != "CANCELLED" {
			t.Fatalf("decline of a cancel-requested job: %d %s", st, raw)
		}
		n = len(admEvents(t, w2.h, id2))
		st, m, raw = w2.decline(a2, "w_a1", "memory")
		if st != 409 || sub(m, "error")["code"] != "JOB_ALREADY_TERMINAL" || len(admEvents(t, w2.h, id2)) != n {
			t.Fatalf("replay after the cancel: %d %s", st, raw)
		}
	}},
	{"Decline_ZeroDemandNotAllowed", func(t *testing.T, nh func(t *testing.T) PlacementHarness) {
		for name, req := range map[string]string{"no requirements": "", "os only": `{"os":"linux"}`} {
			t.Run(name, func(t *testing.T) {
				w := wireSetup(t, nh, "", wireTimeout, true)
				_, created := w.submit(req)
				id := created["id"].(string)
				a := w.poll("w_a1")
				before := len(w.events(id))
				st, m, raw := w.decline(a, "w_a1", "memory")
				if st != 409 || sub(m, "error")["code"] != "DECLINE_NOT_ALLOWED" {
					t.Fatalf("decline of a job without memory demand: %d %s", st, raw)
				}
				if len(w.events(id)) != before || w.get(id)["state"] != "RUNNING" {
					t.Fatalf("the rejected decline wrote something: events %v, state %v", w.events(id), w.get(id)["state"])
				}
			})
		}
	}},
}

// wirePoll: the poll assignment of a memory job carries requirements and resource_check (reserve of
// admission, node's telemetry interval); a job with only os or arch, or none, is byte-identical to
// before (neither member).
func wirePoll(t *testing.T, nh func(t *testing.T) PlacementHarness, policy string) {
	w := wireSetup(t, nh, policy, wireTimeout, false)
	// 25 percent of 4096 MiB (1024) beats the 100 MiB floor; an interval of 7 s differs from the default.
	mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 100, ReservePercent: 25}
	w.svc.SetPlacementSettings(mem, wireCooldown, wireTimeout)
	node := NodeTestID(1)
	hw := nodeHW(4096 * domain.MiB)
	hw.OS, hw.Arch = "linux", "amd64"
	if _, err := w.h.Repo.RegisterNode(context.Background(), domain.NodeRegistration{NodeID: node, DisplayName: "n", ContractVersion: domain.ContractVersion, AgentVersion: "v1.0.0", Hardware: hw}, NodeTestPolicy, 7*time.Second); err != nil {
		t.Fatal(err)
	}
	seq := int64(0)
	refresh := func() { // moves past the pass staleness (2 intervals), so a poll runs a pass, and keeps node and worker fresh
		w.advance(3 * time.Second)
		seq++
		if err := w.h.Repo.RecordNodeTelemetry(context.Background(), node, domain.NodeTelemetryReport{
			ContractVersion: domain.ContractVersion, SessionID: NodeTestID(98), Seq: seq,
			NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64(4096 * domain.MiB)},
		}, 7*time.Second); err != nil {
			t.Fatal(err)
		}
		admWorker(t, w.h, "w_a1", &node, true, 1, true)
	}
	refresh()

	for _, tc := range []struct {
		name, req string
		check     bool
	}{
		{"memory job", `{"memory_mb":512,"os":"linux","arch":"amd64"}`, true},
		{"os only", `{"os":"linux"}`, false},
		{"arch only", `{"arch":"amd64"}`, false},
		{"none", ``, false},
	} {
		w.submit(tc.req)
		refresh()
		a := w.pollUntil("w_a1")
		_, hasReq := a["requirements"]
		_, hasChk := a["resource_check"]
		if hasReq != tc.check || hasChk != tc.check {
			t.Fatalf("%s: requirements present %v, resource_check present %v, want both %v: %v", tc.name, hasReq, hasChk, tc.check, a)
		}
		if a["policy"] != policy && !(policy == domain.DispatchPolicyRoundRobin && strings.HasPrefix(a["policy"].(string), "round_robin")) {
			t.Fatalf("%s: policy %v", tc.name, a["policy"])
		}
		if tc.check {
			req := sub(a, "requirements")
			if req["memory_mb"] != float64(512) || req["os"] != "linux" || req["arch"] != "amd64" || len(req) != 3 {
				t.Fatalf("requirements %v, want the whole object", req)
			}
			rc := sub(a, "resource_check")
			if rc["memory_reserve_mb"] != float64(1024) || rc["telemetry_interval_ms"] != float64(7000) || len(rc) != 2 {
				t.Fatalf("resource_check %v, want memory_reserve_mb 1024 and telemetry_interval_ms 7000", rc)
			}
		}
		// Finish the attempt so the one slot is free for the next job.
		if st, _, raw := w.do("POST", "/v1/jobs/"+a["job_id"].(string)+"/attempts/"+a["attempt_id"].(string)+"/result",
			`{"lease_token":`+q(a["lease_token"].(string))+`,"worker_id":"w_a1","exit_code":0,"output":"ok"}`); st != 200 {
			t.Fatalf("result: %d %s", st, raw)
		}
	}
}

type wireClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *wireClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

// NewMemoryWireHarness is the harness of the wire cases for the in-memory repository: only what
// they use (the repository, its clock, Now and Advance).
func NewMemoryWireHarness(t *testing.T) PlacementHarness {
	t.Helper()
	clk := &wireClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	return PlacementHarness{AssignmentHarness: AssignmentHarness{
		Repo:    storage.NewInMemoryRepository(storage.WithClock(clk)),
		Now:     func(t *testing.T) time.Time { return clk.Now() },
		Advance: func(t *testing.T, d time.Duration) { clk.mu.Lock(); clk.now = clk.now.Add(d); clk.mu.Unlock() },
	}}
}

// RunWireCase runs the named wire case on a repository.
func RunWireCase(t *testing.T, name string, nh func(t *testing.T) PlacementHarness) {
	t.Helper()
	for _, c := range WireCases {
		if c.Name == name {
			c.Run(t, nh)
			return
		}
	}
	t.Fatalf("no wire case %q", name)
}
