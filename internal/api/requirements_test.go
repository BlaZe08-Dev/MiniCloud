package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

// submitSpyRepo counts SubmitJob calls, so "no job created" is checked at the repository.
type submitSpyRepo struct {
	storage.Repository
	submits atomic.Int64
}

// SetPlacementSettings forwards, so the service's placement settings reach the wrapped repository.
func (r *submitSpyRepo) SetPlacementSettings(s storage.PlacementSettings) {
	r.Repository.(storage.PlacementConfigurable).SetPlacementSettings(s)
}

func (r *submitSpyRepo) SubmitJob(ctx context.Context, job *domain.Job) error {
	r.submits.Add(1)
	return r.Repository.SubmitJob(ctx, job)
}

type reqEnv struct {
	ts   *httptest.Server
	repo *submitSpyRepo
	svc  *coordinator.Service
}

func newReqEnv(t *testing.T, memoryConfigured bool) *reqEnv {
	t.Helper()
	repo := &submitSpyRepo{Repository: storage.NewInMemoryRepository()}
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	if memoryConfigured {
		svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)
	}
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	t.Cleanup(ts.Close)
	return &reqEnv{ts: ts, repo: repo, svc: svc}
}

func (e *reqEnv) post(t *testing.T, path, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(e.ts.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, sb.String()
}

func submitBody(requirements string) string {
	return `{"task_type":"echo","payload":{"message":"x"},"requirements":` + requirements + `}`
}

// TestAPI_Submit_Requirements_Accepted: absent, null and {} are no requirement (no requirements member
// in the 201 reply); a full object is echoed with only the fields set; names match case-insensitively
// and unknown members at the top level stay tolerated (OD-27).
func TestAPI_Submit_Requirements_Accepted(t *testing.T) {
	e := newReqEnv(t, true)
	for _, tc := range []struct{ name, body, want string }{
		{"absent", `{"task_type":"echo","payload":{"message":"x"}}`, ""},
		{"null", submitBody(`null`), ""},
		{"empty object", submitBody(`{}`), ""},
		{"all null members", submitBody(`{"memory_mb":null,"os":null,"arch":null}`), ""},
		{"os only", submitBody(`{"os":"linux"}`), `"requirements":{"os":"linux"}`},
		{"full", submitBody(`{"memory_mb":512,"os":"linux","arch":"amd64"}`), `"requirements":{"memory_mb":512,"os":"linux","arch":"amd64"}`},
		{"case-insensitive names", submitBody(`{"Memory_MB":256,"OS":"linux"}`), `"requirements":{"memory_mb":256,"os":"linux"}`},
		{"top-level unknown member", `{"task_type":"echo","payload":{"message":"x"},"future_field":{"a":1},"requirements":{"memory_mb":1}}`, `"requirements":{"memory_mb":1}`},
		{"upper bound", submitBody(`{"memory_mb":2147483647}`), `"requirements":{"memory_mb":2147483647}`},
	} {
		st, body := e.post(t, "/v1/jobs", tc.body)
		if st != 201 {
			t.Fatalf("%s: %d %s", tc.name, st, body)
		}
		if tc.want == "" && strings.Contains(body, `"requirements"`) {
			t.Fatalf("%s: unexpected requirements member: %s", tc.name, body)
		}
		if tc.want != "" && !strings.Contains(body, tc.want) {
			t.Fatalf("%s: %s lacks %s", tc.name, body, tc.want)
		}
	}
}

// TestAPI_Submit_Requirements_Rejected: each rejection has its status and code, creates no job, and
// leaks no decoder text or stack trace.
func TestAPI_Submit_Requirements_Rejected(t *testing.T) {
	e := newReqEnv(t, true)
	big := strings.Repeat("a", 64<<10)
	deep := strings.Repeat("[", 5000) + strings.Repeat("]", 5000)
	for _, tc := range []struct {
		name, body string
		code       string
	}{
		{"unknown key typo", submitBody(`{"memroy_mb":512}`), "INVALID_REQUEST"},
		{"unknown key cpu_cores", submitBody(`{"cpu_cores":4}`), "INVALID_REQUEST"},
		{"unknown key next to a valid one", submitBody(`{"memory_mb":512,"gpu":1}`), "INVALID_REQUEST"},
		{"unknown key with deep value", submitBody(`{"x":` + deep + `}`), "INVALID_REQUEST"},
		{"string memory", submitBody(`{"memory_mb":"x"}`), "MALFORMED_JSON"},
		{"fractional memory", submitBody(`{"memory_mb":1.5}`), "MALFORMED_JSON"},
		{"bool memory", submitBody(`{"memory_mb":true}`), "MALFORMED_JSON"},
		{"array instead of object", submitBody(`[1]`), "MALFORMED_JSON"},
		{"string instead of object", submitBody(`"x"`), "MALFORMED_JSON"},
		{"number os", submitBody(`{"os":5}`), "MALFORMED_JSON"},
		{"duplicate names", submitBody(`{"memory_mb":1,"memory_mb":2}`), "MALFORMED_JSON"},
		{"duplicate names, other case", submitBody(`{"memory_mb":1,"Memory_MB":2}`), "MALFORMED_JSON"},
		{"memory zero", submitBody(`{"memory_mb":0}`), "INVALID_REQUEST"},
		{"memory negative", submitBody(`{"memory_mb":-1}`), "INVALID_REQUEST"},
		{"memory above 2^31-1", submitBody(`{"memory_mb":2147483648}`), "INVALID_REQUEST"},
		{"memory beyond int64", submitBody(`{"memory_mb":99999999999999999999999}`), "MALFORMED_JSON"},
		{"memory float exponent", submitBody(`{"memory_mb":1e999}`), "MALFORMED_JSON"},
		{"bad os", submitBody(`{"os":"Linux!"}`), "INVALID_REQUEST"},
		{"empty os", submitBody(`{"os":""}`), "INVALID_REQUEST"},
		{"bad arch", submitBody(`{"arch":"x 86"}`), "INVALID_REQUEST"},
		{"64 KiB os", submitBody(`{"os":"` + big + `"}`), "INVALID_REQUEST"},
		{"NUL in os", submitBody(`{"os":"li\u0000nux"}`), "INVALID_REQUEST"},
		{"invalid UTF-8", "{\"task_type\":\"echo\",\"payload\":{\"message\":\"x\"},\"requirements\":{\"os\":\"\xff\"}}", "MALFORMED_JSON"},
		{"deep nesting", submitBody(deep), "MALFORMED_JSON"},
		{"truncated", `{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":`, "MALFORMED_JSON"},
	} {
		st, body := e.post(t, "/v1/jobs", tc.body)
		if st != 400 || !strings.Contains(body, `"code":"`+tc.code+`"`) {
			t.Errorf("%s: %d %.200s, want 400 %s", tc.name, st, body, tc.code)
		}
		for _, leak := range []string{"json:", "cannot unmarshal", "goroutine", "unknown field", "Go struct", "domain.", ".go:", "invalid UTF-8"} {
			if strings.Contains(body, leak) {
				t.Errorf("%s: body leaks %q: %.300s", tc.name, leak, body)
			}
		}
	}
	if n := e.repo.submits.Load(); n != 0 {
		t.Fatalf("%d jobs reached the repository, want 0", n)
	}
}

// TestAPI_Submit_Requirements_DemandNeedsMemorySettings: memory_mb while the memory settings are not
// configured is 400 INVALID_REQUEST naming the dimension, and writes nothing; os and arch need no
// setting.
func TestAPI_Submit_Requirements_DemandNeedsMemorySettings(t *testing.T) {
	e := newReqEnv(t, false)
	st, body := e.post(t, "/v1/jobs", submitBody(`{"memory_mb":512}`))
	if st != 400 || !strings.Contains(body, `"code":"INVALID_REQUEST"`) || !strings.Contains(body, "memory_mb") {
		t.Fatalf("%d %s", st, body)
	}
	if n := e.repo.submits.Load(); n != 0 {
		t.Fatalf("%d jobs written", n)
	}
	for _, r := range []string{`{"os":"linux"}`, `{"arch":"amd64"}`, `{"os":"linux","arch":"amd64"}`} {
		if st, body := e.post(t, "/v1/jobs", submitBody(r)); st != 201 {
			t.Fatalf("%s: %d %s", r, st, body)
		}
	}
}

// TestAPI_Register_ChecksResources_StoredAndListed: checks_resources is accepted, stored as sent
// (with or without a node) and always listed, false when never sent, in both worker shapes.
func TestAPI_Register_ChecksResources_StoredAndListed(t *testing.T) {
	for _, localOnly := range []bool{true, false} {
		t.Run(fmt.Sprintf("local_only_%v", localOnly), func(t *testing.T) {
			e := newNodeEnv(t, localOnly)
			node := nid(1)
			if localOnly {
				if st, _, b := e.post(t, "/v1/nodes/register", fmt.Sprintf(`{"node_id":%q,"display_name":"n","contract_version":1,"agent_version":"v","hardware":{"os":"linux","arch":"amd64"}}`, node)); st != 200 {
					t.Fatalf("register node: %d %s", st, b)
				}
			}
			for _, tc := range []struct {
				id, extra string
				want      bool
			}{
				{"w_true", `,"checks_resources":true`, true},
				{"w_false", `,"checks_resources":false`, false},
				{"w_absent", ``, false},
				{"w_null", `,"checks_resources":null`, false},
				{"w_true_node", `,"checks_resources":true,"node_id":"` + node + `"`, true},
			} {
				body := fmt.Sprintf(`{"id":%q,"version":"v","total_slots":1,"supported_tasks":["echo"]%s}`, tc.id, tc.extra)
				if st, _, b := e.post(t, "/v1/workers/register", body); st != 200 {
					t.Fatalf("%s: %d %s", tc.id, st, b)
				}
				w, err := e.repo.Repository.GetWorker(context.Background(), tc.id)
				if err != nil || w.ChecksResources != tc.want {
					t.Fatalf("%s: stored %v (%v), want %v", tc.id, w, err, tc.want)
				}
				_, _, list := e.get(t, "/v1/workers")
				if !strings.Contains(list, fmt.Sprintf(`"id":%q`, tc.id)) || strings.Count(list, `"checks_resources"`) < 1 {
					t.Fatalf("list lacks the member: %s", list)
				}
			}
			_, _, list := e.get(t, "/v1/workers")
			if strings.Count(list, `"checks_resources"`) != 5 || strings.Count(list, `"checks_resources":true`) != 2 {
				t.Fatalf("list: %s", list)
			}
		})
	}
}

// TestAPI_Register_ChecksResources_NotBoolean_400: a non-boolean value is 400 MALFORMED_JSON and
// registers nothing.
func TestAPI_Register_ChecksResources_NotBoolean_400(t *testing.T) {
	e := newNodeEnv(t, false)
	for _, v := range []string{`"true"`, `1`, `0`, `[true]`, `{"a":true}`, `"yes"`} {
		body := `{"id":"w_x","version":"v","total_slots":1,"supported_tasks":["echo"],"checks_resources":` + v + `}`
		st, _, b := e.post(t, "/v1/workers/register", body)
		if st != 400 || !strings.Contains(b, `"code":"MALFORMED_JSON"`) {
			t.Fatalf("checks_resources=%s: %d %s", v, st, b)
		}
	}
	if _, err := e.repo.Repository.GetWorker(context.Background(), "w_x"); err == nil {
		t.Fatal("a rejected registration stored a worker")
	}
}

// getNodeRepo lets a test break the node read the poll makes after a claim.
type getNodeRepo struct {
	storage.Repository
	fn func(ctx context.Context, id string) (*domain.NodeView, error)
}

func (r *getNodeRepo) SetPlacementSettings(s storage.PlacementSettings) {
	r.Repository.(storage.PlacementConfigurable).SetPlacementSettings(s)
}

func (r *getNodeRepo) GetNode(ctx context.Context, id string) (*domain.NodeView, error) {
	if r.fn != nil {
		return r.fn(ctx, id)
	}
	return r.Repository.GetNode(ctx, id)
}

// TestAPI_Poll_ResourceCheck_NodeReadFails: if the node cannot be read, or reports no memory total,
// after the claim committed, the poll returns an error (500, nothing invented: no default reserve) and
// the attempt stays claimed; the lease sweeper reclaims it like any lost response.
func TestAPI_Poll_ResourceCheck_NodeReadFails(t *testing.T) {
	for name, fn := range map[string]func(context.Context, string) (*domain.NodeView, error){
		"database error": func(context.Context, string) (*domain.NodeView, error) { return nil, fmt.Errorf("boom") },
		"node gone":      func(context.Context, string) (*domain.NodeView, error) { return nil, domain.ErrNodeNotFound },
		"no hardware":    func(context.Context, string) (*domain.NodeView, error) { return &domain.NodeView{}, nil },
		"no memory total": func(context.Context, string) (*domain.NodeView, error) {
			return &domain.NodeView{Hardware: &domain.NodeHardwareView{}}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo := &getNodeRepo{Repository: storage.NewInMemoryRepository()}
			svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), time.Hour)
			svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)
			ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
			defer ts.Close()
			e := &reqEnv{ts: ts, svc: svc}
			ctx := context.Background()
			node := nid(1)
			mem := int64(4096) * domain.MiB
			hw := domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: &mem}
			if _, err := repo.Repository.RegisterNode(ctx, domain.NodeRegistration{NodeID: node, ContractVersion: 1, Hardware: hw}, domain.HardwareChangePolicy{MaxChanges: 5, Window: time.Hour}, time.Second); err != nil {
				t.Fatal(err)
			}
			if err := repo.Repository.RecordNodeTelemetry(ctx, node, domain.NodeTelemetryReport{ContractVersion: 1, SessionID: nid(2), Seq: 1,
				NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: &mem}}, time.Second); err != nil {
				t.Fatal(err)
			}
			if st, b := e.post(t, "/v1/workers/register", `{"id":"w1","version":"v","total_slots":2,"executes_concurrently":true,"supported_tasks":["echo"],"checks_resources":true,"node_id":"`+node+`"}`); st != 200 {
				t.Fatalf("register: %d %s", st, b)
			}
			if st, b := e.post(t, "/v1/jobs", submitBody(`{"memory_mb":512}`)); st != 201 {
				t.Fatalf("submit: %d %s", st, b)
			}
			st, subB := e.post(t, "/v1/jobs", submitBody(`{"memory_mb":512}`)) // the second job is the one claimed in the failing poll
			if st != 201 {
				t.Fatalf("submit: %d %s", st, subB)
			}
			repo.fn = nil
			st0, b0 := e.post(t, "/v1/workers/w1/poll", `{}`) // proves the setup: the job is offered when the read works
			if st0 != 200 {
				t.Fatalf("setup: a poll with a healthy node offers the job, got %d %s", st0, b0)
			}
			repo.fn = fn
			st, b := e.post(t, "/v1/workers/w1/poll", `{}`)
			if st != 500 || !strings.Contains(b, `"code":"INTERNAL_ERROR"`) || strings.Contains(b, "boom") {
				t.Fatalf("poll: %d %s, want a bare 500", st, b)
			}
			repo.fn = nil
			// The claim committed: the job is RUNNING with one RUNNING attempt, undelivered.
			var created struct{ ID string }
			if err := json.Unmarshal([]byte(subB), &created); err != nil {
				t.Fatal(err)
			}
			job, _ := repo.Repository.GetJob(ctx, created.ID)
			atts, _ := repo.Repository.ListAttemptsByJob(ctx, created.ID)
			if job.State != domain.StateRunning || len(atts) != 1 || atts[0].State != domain.AttemptRunning {
				t.Fatalf("job %s, %d attempts: the claim did not commit", job.State, len(atts))
			}
		})
	}
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return sb.String()
}

// TestAPI_Compat_V120Wire: a v1.2.0 worker and client still work unchanged: a register body without
// checks_resources, a submit body without requirements, a poll assignment without requirements or
// resource_check, and a v1.2.0 result report. The job view has neither new member.
func TestAPI_Compat_V120Wire(t *testing.T) {
	e := newReqEnv(t, false)
	if st, b := e.post(t, "/v1/workers/register", `{"id":"w120","version":"v1.2.0","total_slots":1,"available_slots":1,"executes_concurrently":true,"supported_tasks":["echo","sleep","sha256_loop"]}`); st != 200 {
		t.Fatalf("register: %d %s", st, b)
	}
	st, b := e.post(t, "/v1/jobs", `{"task_type":"echo","payload":{"message":"hi"},"timeout_seconds":30,"max_attempts":2}`)
	if st != 201 || strings.Contains(b, `"requirements"`) || strings.Contains(b, `"unplaceable"`) {
		t.Fatalf("submit: %d %s", st, b)
	}
	st, b = e.post(t, "/v1/workers/w120/poll", `{}`)
	if st != 200 || strings.Contains(b, `"requirements"`) || strings.Contains(b, `"resource_check"`) {
		t.Fatalf("poll: %d %s", st, b)
	}
	var as struct {
		Assignment struct {
			JobID      string `json:"job_id"`
			AttemptID  string `json:"attempt_id"`
			LeaseToken string `json:"lease_token"`
		}
	}
	if err := json.Unmarshal([]byte(b), &as); err != nil {
		t.Fatal(err)
	}
	a := as.Assignment
	st, b = e.post(t, "/v1/jobs/"+a.JobID+"/attempts/"+a.AttemptID+"/result", `{"lease_token":`+fmt.Sprintf("%q", a.LeaseToken)+`,"worker_id":"w120","exit_code":0,"output":"hi"}`)
	if st != 200 || !strings.Contains(b, `"job_state":"SUCCEEDED"`) {
		t.Fatalf("result: %d %s", st, b)
	}
	resp, err := http.Get(e.ts.URL + "/v1/jobs/" + a.JobID)
	if err != nil {
		t.Fatal(err)
	}
	view := readAll(t, resp)
	if !strings.Contains(view, `"state":"SUCCEEDED"`) || strings.Contains(view, `"requirements"`) || strings.Contains(view, `"unplaceable"`) {
		t.Fatalf("job view: %s", view)
	}
}

// declineSpyRepo counts DeclineAttempt and CommitAttempt calls: a request the handler refuses must
// never reach either.
type declineSpyRepo struct {
	storage.Repository
	calls atomic.Int64
}

func (r *declineSpyRepo) CommitAttempt(ctx context.Context, jobID, attemptID, token, workerID string, o domain.AttemptOutcome, b domain.BackoffFunc) (*domain.Job, error) {
	r.calls.Add(1)
	return r.Repository.CommitAttempt(ctx, jobID, attemptID, token, workerID, o, b)
}

func (r *declineSpyRepo) DeclineAttempt(ctx context.Context, jobID, attemptID, token, workerID string, reason domain.DeclineReason, p storage.DeclineParams) (*domain.Job, error) {
	r.calls.Add(1)
	return r.Repository.DeclineAttempt(ctx, jobID, attemptID, token, workerID, reason, p)
}

// TestAPI_Decline_RefusedBeforeTheRepository: an empty or unknown reason, a bad identifier, a NUL byte
// and a malformed body are 400 and never reach the repository; a valid body does.
func TestAPI_Decline_RefusedBeforeTheRepository(t *testing.T) {
	repo := &declineSpyRepo{Repository: storage.NewInMemoryRepository()}
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), time.Hour)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc).Handler())
	defer ts.Close()
	e := &reqEnv{ts: ts, svc: svc}
	path := "/v1/jobs/job_1/attempts/att_1/decline"
	for name, tc := range map[string]struct{ path, body string }{
		"empty reason":     {path, `{"lease_token":"t","worker_id":"w1","reason":""}`},
		"absent reason":    {path, `{"lease_token":"t","worker_id":"w1"}`},
		"unknown reason":   {path, `{"lease_token":"t","worker_id":"w1","reason":"disk"}`},
		"upper case":       {path, `{"lease_token":"t","worker_id":"w1","reason":"Memory"}`},
		"bad worker id":    {path, `{"lease_token":"t","worker_id":"w 1","reason":"memory"}`},
		"empty worker id":  {path, `{"lease_token":"t","reason":"memory"}`},
		"bad job id":       {"/v1/jobs/j%20x/attempts/att_1/decline", `{"lease_token":"t","worker_id":"w1","reason":"memory"}`},
		"bad attempt id":   {"/v1/jobs/job_1/attempts/a%20x/decline", `{"lease_token":"t","worker_id":"w1","reason":"memory"}`},
		"NUL in token":     {path, `{"lease_token":"t\u0000","worker_id":"w1","reason":"memory"}`},
		"malformed":        {path, `{"lease_token":`},
		"duplicate member": {path, `{"lease_token":"t","lease_token":"u","worker_id":"w1","reason":"memory"}`},
	} {
		if st, b := e.post(t, tc.path, tc.body); st != 400 {
			t.Errorf("%s: %d %s, want 400", name, st, b)
		}
	}
	if n := repo.calls.Load(); n != 0 {
		t.Fatalf("%d refused requests reached the repository", n)
	}
	if st, _ := e.post(t, path, `{"lease_token":"t","worker_id":"w1","reason":"memory"}`); st != 404 || repo.calls.Load() != 1 {
		t.Fatalf("a valid body: status %d, repository calls %d, want 404 (unknown job) and 1", st, repo.calls.Load())
	}
}

// TestAPI_DeclineAndResult_InvalidWorkerID (audit F-2): every worker_id isValidIdentifier refuses is
// 400 INVALID_REQUEST on /decline and on /result, with the real job, attempt and lease token, before
// the repository is called and without an event.
func TestAPI_DeclineAndResult_InvalidWorkerID(t *testing.T) {
	repo := &declineSpyRepo{Repository: storage.NewInMemoryRepository()}
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), time.Hour)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc).Handler())
	defer ts.Close()
	e := &reqEnv{ts: ts, svc: svc}
	if st, b := e.post(t, "/v1/workers/register", `{"id":"w1","version":"v1.2.0","total_slots":1,"available_slots":1,"supported_tasks":["echo"]}`); st != 200 {
		t.Fatalf("register: %d %s", st, b)
	}
	if st, b := e.post(t, "/v1/jobs", `{"task_type":"echo","payload":{"message":"hi"},"timeout_seconds":30,"max_attempts":2}`); st != 201 {
		t.Fatalf("submit: %d %s", st, b)
	}
	st, b := e.post(t, "/v1/workers/w1/poll", `{}`)
	var as struct {
		Assignment struct {
			JobID      string `json:"job_id"`
			AttemptID  string `json:"attempt_id"`
			LeaseToken string `json:"lease_token"`
		}
	}
	if err := json.Unmarshal([]byte(b), &as); st != 200 || err != nil {
		t.Fatalf("poll: %d %s %v", st, b, err)
	}
	a := as.Assignment
	evs, _ := repo.Repository.ListEventsByJob(context.Background(), a.JobID)
	before := len(evs)
	for name, id := range map[string]string{
		"empty":            `""`,
		"one byte over":    fmt.Sprintf("%q", strings.Repeat("a", 129)),
		"slash":            `"w/1"`,
		"space":            `"w 1"`,
		"control":          `"w\u0001"`,
		"invalid utf-8":    "\"w\xff\"",
		"non-ASCII letter": `"w\u00e9"`,
	} {
		for _, route := range []struct{ path, rest string }{
			{"decline", `"reason":"memory"`},
			{"result", `"exit_code":0,"output":"hi"`},
		} {
			body := fmt.Sprintf(`{"lease_token":%q,"worker_id":%s,%s}`, a.LeaseToken, id, route.rest)
			st, b := e.post(t, "/v1/jobs/"+a.JobID+"/attempts/"+a.AttemptID+"/"+route.path, body)
			if st != 400 || !strings.Contains(b, `"code":"INVALID_REQUEST"`) {
				t.Errorf("%s on /%s: %d %s, want 400 INVALID_REQUEST", name, route.path, st, b)
			}
		}
	}
	if n := repo.calls.Load(); n != 0 {
		t.Fatalf("%d refused requests reached the repository", n)
	}
	if evs, _ := repo.Repository.ListEventsByJob(context.Background(), a.JobID); len(evs) != before {
		t.Fatalf("refused requests wrote events: %d -> %d", before, len(evs))
	}
	// Control: the 128-byte limit itself is a valid identifier and reaches the repository.
	body := fmt.Sprintf(`{"lease_token":%q,"worker_id":%q,"reason":"memory"}`, a.LeaseToken, strings.Repeat("a", 128))
	if st, b := e.post(t, "/v1/jobs/"+a.JobID+"/attempts/"+a.AttemptID+"/decline", body); st != 403 || repo.calls.Load() != 1 {
		t.Fatalf("128-byte worker id: %d %s, repository calls %d, want 403 and 1", st, b, repo.calls.Load())
	}
}

// lockSpyRepo blocks DispatchNextJob (PollWork holds the service lock across it) until released, and
// counts DeclineAttempt calls.
type lockSpyRepo struct {
	storage.Repository
	entered, release chan struct{}
	declines         atomic.Int64
}

func (r *lockSpyRepo) SetPlacementSettings(s storage.PlacementSettings) {
	r.Repository.(storage.PlacementConfigurable).SetPlacementSettings(s)
}

func (r *lockSpyRepo) DispatchNextJob(ctx context.Context, workerID string) (*domain.Job, *domain.Attempt, error) {
	close(r.entered)
	<-r.release
	return nil, nil, domain.ErrNoQueuedJobs
}

func (r *lockSpyRepo) DeclineAttempt(ctx context.Context, jobID, attemptID, token, workerID string, reason domain.DeclineReason, p storage.DeclineParams) (*domain.Job, error) {
	r.declines.Add(1)
	return r.Repository.DeclineAttempt(ctx, jobID, attemptID, token, workerID, reason, p)
}

// TestService_JobViewAndDecline_DoNotWaitOnTheServiceLock: while a poll holds s.mu inside a repository
// call, the job view (GET and the 201 reply), POST /v1/jobs and a decline still answer within a second. A path that did
// not take s.mu before V2-3d2a must not take it now.
func TestService_JobViewAndDecline_DoNotWaitOnTheServiceLock(t *testing.T) {
	repo := &lockSpyRepo{Repository: storage.NewInMemoryRepository(), entered: make(chan struct{}), release: make(chan struct{})}
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), time.Hour)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, 90*time.Minute)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc).Handler())
	defer ts.Close()
	e := &reqEnv{ts: ts, svc: svc}
	client := &http.Client{Timeout: time.Second}
	post := func(path, body string) (int, string) {
		resp, err := client.Post(ts.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST %s did not answer within 1s (waiting on the service lock?): %v", path, err)
		}
		return resp.StatusCode, readAll(t, resp)
	}
	if st, b := e.post(t, "/v1/workers/register", `{"id":"w1","version":"v","total_slots":1,"supported_tasks":["echo"]}`); st != 200 {
		t.Fatalf("register: %d %s", st, b)
	}
	st, b := e.post(t, "/v1/jobs", submitBody(`{"memory_mb":512}`))
	if st != 201 {
		t.Fatalf("submit: %d %s", st, b)
	}
	var job struct{ ID string }
	_ = json.Unmarshal([]byte(b), &job)

	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		resp, err := http.Post(ts.URL+"/v1/workers/w1/poll", "application/json", strings.NewReader(`{}`))
		if err == nil {
			resp.Body.Close()
		}
	}()
	<-repo.entered // the poll now holds s.mu inside the repository
	released := false
	release := func() {
		if !released {
			released = true
			close(repo.release)
			<-pollDone
		}
	}
	defer release()

	resp, err := client.Get(ts.URL + "/v1/jobs/" + job.ID)
	if err != nil {
		t.Fatalf("GET job did not answer within 1s: %v", err)
	}
	view := readAll(t, resp)
	var v struct {
		Unplaceable struct {
			Since   time.Time `json:"since"`
			FailsAt time.Time `json:"fails_at"`
		}
	}
	if err := json.Unmarshal([]byte(view), &v); err != nil || resp.StatusCode != 200 || !v.Unplaceable.FailsAt.Equal(v.Unplaceable.Since.Add(90*time.Minute)) {
		t.Fatalf("GET job: %d %s (fails_at must be since + 90m)", resp.StatusCode, view)
	}
	// The submit service path (memory check, repository write) and the view of its reply.
	type res struct {
		job *domain.Job
		err error
	}
	sub := make(chan res, 1)
	go func() {
		m := int64(512)
		j, err := svc.SubmitJobWithRequirements(context.Background(), "echo", []byte(`{"message":"x"}`), 60, 3, &domain.Requirements{MemoryMB: &m})
		sub <- res{j, err}
	}()
	select {
	case r := <-sub:
		if r.err != nil || r.job.UnplaceableReason == nil {
			t.Fatalf("submit during the blocked poll: %v %+v", r.err, r.job)
		}
	case <-time.After(time.Second):
		t.Fatal("SubmitJobWithRequirements did not return within 1s (waiting on the service lock?)")
	}
	if svc.UnplaceableTimeout() != 90*time.Minute { // the getter the 201 view calls
		t.Fatal("UnplaceableTimeout")
	}
	// POST /v1/jobs over HTTP: the handler reads DefaultMaxAttempts on every request, which since
	// V2-3d2b reads under settingsMu, not s.mu.
	if st, b := post("/v1/jobs", submitBody(`{"memory_mb":512}`)); st != 201 {
		t.Fatalf("HTTP submit during the blocked poll: %d %s", st, b)
	}
	// A decline reaches the repository (it rejects the unknown attempt) without waiting for the lock.
	post("/v1/jobs/"+job.ID+"/attempts/att_other/decline", `{"lease_token":"t","worker_id":"w1","reason":"memory"}`)
	if repo.declines.Load() != 1 {
		t.Fatalf("the decline did not reach the repository: %d calls", repo.declines.Load())
	}
	release()
}

// TestService_PlacementSettings_ConcurrentReadWrite: the settings the request paths read under
// settingsMu are written under it too; run with -race (a write without settingsMu is a data race).
func TestService_PlacementSettings_ConcurrentReadWrite(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), time.Hour)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 500; i++ {
			if err := svc.SetMaxDeclines(1 + i%20); err != nil {
				t.Error(err)
			}
			svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1}, time.Minute, time.Duration(1+i%5)*time.Hour)
		}
	}()
	m := int64(1)
	for i := 0; i < 500; i++ {
		_ = svc.UnplaceableTimeout()
		_, _ = svc.SubmitJobWithRequirements(context.Background(), "echo", []byte(`{"message":"x"}`), 60, 3, &domain.Requirements{MemoryMB: &m})
		_, _ = svc.DeclineAttempt(context.Background(), "job_x", "att_x", "t", "w", domain.DeclineMemory)
	}
	<-done
}
