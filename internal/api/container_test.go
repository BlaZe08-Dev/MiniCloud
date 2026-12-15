package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

const ctrImage = "docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"

// ctrJob is a container job body; payload and requirements are spliced in as given.
func ctrJob(payload, requirements string) string {
	b := `{"task_type":"container","payload":` + payload
	if requirements != "" {
		b += `,"requirements":` + requirements
	}
	return b + `}`
}

var (
	ctrValid      = ctrJob(`{"image":"`+ctrImage+`","command":["echo","hi"]}`, `{"memory_mb":64}`)
	ctrNotAllowed = ctrJob(`{"image":"docker.io/library/busybox@sha256:`+strings.Repeat("0", 64)+`","command":["echo"]}`, `{"memory_mb":64}`)
	ctrNoMemory   = ctrJob(`{"image":"`+ctrImage+`","command":["echo"]}`, "")
	ctrTmpfsBig   = ctrJob(`{"image":"`+ctrImage+`","command":["echo"],"limits":{"tmpfs_mb":60}}`, `{"memory_mb":64}`)
	ctrUnknownFld = ctrJob(`{"image":"`+ctrImage+`","command":["echo"],"privileged":true}`, `{"memory_mb":64}`)
)

// newContainerEnv serves the real api.Server with auth on and the coordinator registry that
// cmd/coordinator builds (coordinator.NewTaskRegistry) for MINICLOUD_CONTAINER_JOBS_ENABLED=enabled,
// with the memory settings configured (container jobs need memory_mb, ADR-0024 Section 4.3).
func newContainerEnv(t *testing.T, enabled bool) *authEnv {
	t.Helper()
	clock := &authClock{t: time.Now().UTC()}
	repo := storage.NewInMemoryRepository(storage.WithClock(clock))
	reg := coordinator.NewTaskRegistry(true, enabled, []string{ctrImage})
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), reg, 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 256}, time.Minute, time.Hour)
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true), api.WithAuth(repo)).Handler())
	t.Cleanup(srv.Close)
	return &authEnv{t: t, repo: repo, clock: clock, srv: srv}
}

func errCode(t *testing.T, body string) string {
	t.Helper()
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &e); err != nil {
		t.Fatalf("error body %q: %v", body, err)
	}
	return e.Error.Code
}

func (e *authEnv) containerAudits() []*storage.AuditEvent {
	e.t.Helper()
	evs, err := e.repo.ListAuditEvents(context.Background(), 0, 100)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []*storage.AuditEvent
	for _, ev := range evs {
		if ev.Event == storage.AuditContainerSubmitted {
			out = append(out, ev)
		}
	}
	return out
}

// TestContainer_SubmitScope (ADR-0025 Section 7.4, OD-41 B; Section 11 row "missing scope
// (container)"): with auth on and the container setting true, task_type container needs
// container:submit, checked after authentication and before validation (an invalid payload without
// the scope is 403, not 400); no default client holds it. With the scope a valid job is 201 and
// writes one container.submitted audit row; an invalid one is 400 INVALID_REQUEST.
func TestContainer_SubmitScope(t *testing.T) {
	e := newContainerEnv(t, true)
	plain := e.client("plain", storage.DefaultClientScopes...)
	granted := e.client("granted", storage.ScopeJobsSubmit, storage.ScopeContainerSubmit)
	onlyCtr := e.client("only_ctr", storage.ScopeContainerSubmit)
	admin := e.client("adm", storage.ScopeAdmin)

	for _, tc := range []struct {
		name, tok, body string
		status          int
		code            string
	}{
		// No scope: 403 FORBIDDEN whatever the payload, so validation never runs.
		{"no_scope_valid", plain, ctrValid, 403, "FORBIDDEN"},
		{"no_scope_not_allowlisted", plain, ctrNotAllowed, 403, "FORBIDDEN"},
		{"no_scope_no_memory", plain, ctrNoMemory, 403, "FORBIDDEN"},
		{"no_scope_unknown_field", plain, ctrUnknownFld, 403, "FORBIDDEN"},
		{"no_scope_bad_types", plain, `{"task_type":"container","payload":7,"max_attempts":99}`, 403, "FORBIDDEN"},
		// container:submit alone does not allow POST /v1/jobs (it is additional to jobs:submit).
		{"container_scope_without_jobs_submit", onlyCtr, ctrValid, 403, "FORBIDDEN"},
		// With the scope: validation runs.
		{"scope_not_allowlisted", granted, ctrNotAllowed, 400, "INVALID_REQUEST"},
		{"scope_no_memory", granted, ctrNoMemory, 400, "INVALID_REQUEST"},
		{"scope_tmpfs_over_memory", granted, ctrTmpfsBig, 400, "INVALID_REQUEST"},
		{"scope_unknown_field", granted, ctrUnknownFld, 400, "INVALID_REQUEST"},
		// Positive controls.
		{"no_scope_echo_still_allowed", plain, echoJob, 201, ""},
	} {
		r := e.do("POST", "/v1/jobs", tc.body, bearer(tc.tok)...)
		if r.status != tc.status || (tc.code != "" && errCode(t, r.body) != tc.code) {
			t.Errorf("%s: %d %s, want %d %s", tc.name, r.status, r.body, tc.status, tc.code)
		}
	}
	if n := len(e.containerAudits()); n != 0 {
		t.Fatalf("container.submitted rows after refused submits: %d, want 0", n)
	}

	for _, tc := range []struct{ name, tok, client string }{{"granted", granted, "cl_granted"}, {"admin", admin, "cl_adm"}} {
		r := e.do("POST", "/v1/jobs", ctrValid, bearer(tc.tok)...)
		if r.status != http.StatusCreated {
			t.Fatalf("%s: valid container job: %d %s, want 201", tc.name, r.status, r.body)
		}
		var j struct {
			ID       string `json:"id"`
			TaskType string `json:"task_type"`
			State    string `json:"state"`
		}
		_ = json.Unmarshal([]byte(r.body), &j)
		if j.TaskType != "container" || j.State != "QUEUED" {
			t.Fatalf("%s: job %+v", tc.name, j)
		}
		var found *storage.AuditEvent
		for _, ev := range e.containerAudits() {
			if ev.Target == j.ID {
				found = ev
			}
		}
		if found == nil || found.ActorID != tc.client || found.Details["image"] != ctrImage {
			t.Fatalf("%s: container.submitted audit for %s: %+v, want actor %s and image", tc.name, j.ID, found, tc.client)
		}
	}
}

// TestContainer_SettingFalse_UnknownTaskType (ADR-0025 Section 7.4): with auth on and the container
// setting false, task_type container is 400 UNKNOWN_TASK_TYPE even for a client that holds
// container:submit (and for admin); nothing is stored or audited. A client without the scope gets the
// scope answer first (403), as with the setting true. Positive control: echo is 201.
func TestContainer_SettingFalse_UnknownTaskType(t *testing.T) {
	e := newContainerEnv(t, false)
	granted := e.client("granted", storage.ScopeJobsSubmit, storage.ScopeContainerSubmit)
	admin := e.client("adm", storage.ScopeAdmin)
	plain := e.client("plain", storage.DefaultClientScopes...)
	for _, tok := range []string{granted, admin} {
		r := e.do("POST", "/v1/jobs", ctrValid, bearer(tok)...)
		if r.status != 400 || errCode(t, r.body) != "UNKNOWN_TASK_TYPE" {
			t.Fatalf("setting false: %d %s, want 400 UNKNOWN_TASK_TYPE", r.status, r.body)
		}
	}
	if r := e.do("POST", "/v1/jobs", ctrValid, bearer(plain)...); r.status != 403 {
		t.Fatalf("setting false, no scope: %d %s, want 403", r.status, r.body)
	}
	if n := len(e.containerAudits()); n != 0 {
		t.Fatalf("container.submitted rows: %d, want 0", n)
	}
	if r := e.do("POST", "/v1/jobs", echoJob, bearer(granted)...); r.status != 201 {
		t.Fatalf("echo: %d %s", r.status, r.body)
	}
}
