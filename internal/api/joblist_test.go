package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

type jobPage struct {
	Jobs []map[string]any `json:"jobs"`
	Next *string          `json:"next_cursor"`
}

func (e *authEnv) list(tok, query string) jobPage {
	e.t.Helper()
	r := e.do("GET", "/v1/jobs"+query, "", bearer(tok)...)
	var p jobPage
	if err := json.Unmarshal([]byte(r.body), &p); r.status != 200 || err != nil || p.Jobs == nil {
		e.t.Fatalf("GET /v1/jobs%s: %d %s", query, r.status, r.body)
	}
	return p
}

func pageIDs(p jobPage) string {
	var ids []string
	for _, j := range p.Jobs {
		ids = append(ids, j["id"].(string))
	}
	return strings.Join(ids, " ")
}

// TestAPI_ListJobs_OnlyOwn: a client, and an admin that did not ask for all, sees only the jobs it
// submitted: not another client's, not one without an owner, in no page, filter, cursor or count.
// all=true is refused without jobs:read_all.
func TestAPI_ListJobs_OnlyOwn(t *testing.T) {
	e := newAuthEnv(t, nil)
	rw := []string{storage.ScopeJobsSubmit, storage.ScopeJobsRead}
	alice, bob := e.client("alice", rw...), e.client("bob", rw...)
	admin, auditor := e.client("root", storage.ScopeAdmin), e.client("auditor", storage.ScopeJobsReadAll)
	if err := e.repo.SubmitJob(context.Background(), &domain.Job{ID: "job_noowner", TaskType: "echo", Payload: []byte(`{}`),
		State: domain.StateQueued, MaxAttempts: 1, TimeoutSeconds: 30, CreatedAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	a1 := e.submit(alice)
	b1 := e.submit(bob)
	a2 := e.submit(alice)
	r1 := e.submit(admin)

	if got := pageIDs(e.list(alice, "")); got != a2+" "+a1 {
		t.Errorf("alice = %q, want %q", got, a2+" "+a1)
	}
	if got := pageIDs(e.list(admin, "")); got != r1 {
		t.Errorf("admin without all = %q, want only its own %q", got, r1)
	}
	if p := e.list(auditor, "?all=false"); len(p.Jobs) != 0 || p.Next != nil {
		t.Errorf("auditor's own jobs = %+v, want none", p)
	}
	for _, q := range []string{"?state=QUEUED", "?limit=200", "?after=9000000000000000000.zzz", "?after=9000000000000000000." + b1} {
		if r := e.do("GET", "/v1/jobs"+q, "", bearer(alice)...); r.status != 200 || strings.Contains(r.body, b1) || strings.Contains(r.body, "job_noowner") || strings.Contains(r.body, r1) {
			t.Errorf("alice %s: %d %s", q, r.status, r.body)
		}
	}
	// A page that is exactly full has a cursor; nothing else tells how many jobs exist.
	if p := e.list(alice, "?limit=2"); p.Next == nil || len(e.list(alice, "?limit=2&after="+*p.Next).Jobs) != 0 {
		t.Errorf("page after the last own job is not empty")
	}
	for _, tok := range []string{alice, bob} {
		if r := e.do("GET", "/v1/jobs?all=true", "", bearer(tok)...); r.status != 403 || strings.Contains(r.body, "job_") {
			t.Errorf("all=true without the scope: %d %s", r.status, r.body)
		}
	}
	for _, tok := range []string{admin, auditor} {
		if p := e.list(tok, "?all=true"); len(p.Jobs) != 5 {
			t.Errorf("all=true with the scope: %d jobs, want 5", len(p.Jobs))
		}
	}
	if r := e.do("GET", "/v1/jobs", "", bearer(e.client("submitonly", storage.ScopeJobsSubmit))...); r.status != 403 {
		t.Errorf("without jobs:read: %d, want 403", r.status)
	}
	for k := range e.list(alice, "").Jobs[0] {
		if !strings.Contains(" id task_type state created_at updated_at ", " "+k+" ") {
			t.Errorf("the list has the field %q", k)
		}
	}
}

// TestAPI_ListJobs_PageLimit: 50 by default, 1 to 200, and following next_cursor gives every job once.
func TestAPI_ListJobs_PageLimit(t *testing.T) {
	e := newAuthEnv(t, nil)
	tok := e.client("ci", storage.ScopeJobsRead)
	owner := "cl_ci"
	at := time.Now()
	for i := range 210 {
		if err := e.repo.SubmitJob(context.Background(), &domain.Job{ID: fmt.Sprintf("job_%03d", i), TaskType: "echo", Payload: []byte(`{}`),
			State: domain.StateQueued, MaxAttempts: 1, TimeoutSeconds: 30, CreatedAt: at, OwnerClientID: &owner}); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(e.list(tok, "").Jobs); n != 50 {
		t.Errorf("default page = %d, want 50", n)
	}
	seen, q := map[string]bool{}, "?limit=100"
	for {
		p := e.list(tok, q)
		for _, j := range p.Jobs {
			if id := j["id"].(string); seen[id] {
				t.Fatalf("%s twice", id)
			} else {
				seen[id] = true
			}
		}
		if p.Next == nil {
			break
		}
		q = "?limit=100&after=" + *p.Next
	}
	if len(seen) != 210 {
		t.Errorf("pages gave %d jobs, want 210", len(seen))
	}
	for _, q := range []string{"limit=0", "limit=201", "limit=-1", "limit=+5", "limit=x", "limit=", "state=queued", "state=", "state=X%27%20OR%201=1",
		"after=", "after=5", "after=x.job_1", "after=5.job%20or", "all=yes", "all=1"} {
		if r := e.do("GET", "/v1/jobs?"+q, "", bearer(tok)...); r.status != 400 || !strings.Contains(r.body, "INVALID_REQUEST") {
			t.Errorf("?%s: %d %s, want 400", q, r.status, r.body)
		}
	}
	if r := e.do("GET", "/v1/jobs?limit=201", "", bearer(tok)...); !strings.Contains(r.body, "between 1 and 200") {
		t.Errorf("limit=201 is not refused by the API itself: %s", r.body) // storage has its own limit
	}
}

// TestAPI_ListJobs_AuthOff: without authentication there is no client, so own means submitted without
// one. A client's job from an earlier auth-on time stays hidden, and all=true is refused.
func TestAPI_ListJobs_AuthOff(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	defer srv.Close()
	e := &authEnv{t: t, repo: repo, srv: srv}
	if err := repo.CreateClient(context.Background(), &storage.APIClient{ID: "cl_a", Name: "a"}); err != nil {
		t.Fatal(err)
	}
	owner := "cl_a"
	for id, o := range map[string]*string{"job_owned": &owner, "job_free": nil} {
		if err := repo.SubmitJob(context.Background(), &domain.Job{ID: id, TaskType: "echo", Payload: []byte(`{}`),
			State: domain.StateQueued, MaxAttempts: 1, TimeoutSeconds: 30, OwnerClientID: o}); err != nil {
			t.Fatal(err)
		}
	}
	if r := e.do("GET", "/v1/jobs", ""); r.status != 200 || !strings.Contains(r.body, "job_free") || strings.Contains(r.body, "job_owned") {
		t.Errorf("off: %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/v1/jobs?all=true", ""); r.status != 403 {
		t.Errorf("off all=true: %d %s, want 403", r.status, r.body)
	}
}
