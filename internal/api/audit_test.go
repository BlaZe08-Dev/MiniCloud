package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

type auditRow struct {
	ActorKind string         `json:"actor_kind"`
	ActorID   string         `json:"actor_id"`
	Event     string         `json:"event"`
	Target    string         `json:"target"`
	Details   map[string]any `json:"details"`
}

// auditTrail reads GET /v1/admin/audit as the admin and returns "event actor_kind:actor_id target",
// oldest first.
func (e *mtlsEnv) auditTrail() []string {
	e.t.Helper()
	r := e.call(nil, e.admin, "GET", "/v1/admin/audit?limit=1000", "")
	if r.status != http.StatusOK {
		e.t.Fatalf("GET /v1/admin/audit: %d %s", r.status, r.body)
	}
	var out struct{ Events []auditRow }
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		e.t.Fatal(err)
	}
	trail := make([]string, len(out.Events))
	for i, ev := range out.Events {
		trail[len(out.Events)-1-i] = ev.Event + " " + ev.ActorKind + ":" + ev.ActorID + " " + ev.Target
	}
	return trail
}

// TestAudit_EveryActionThroughTheAPI (ADR-0025 Section 9.1): each audited action done through its
// route leaves exactly one audit row naming the authenticated actor (client, node, or the enrollment
// token for POST /v1/enroll), read back through GET /v1/admin/audit; job submit and cancel record the
// acting client in job_events, not in audit_events.
func TestAudit_EveryActionThroughTheAPI(t *testing.T) {
	e := newMTLSEnv(t)
	must := func(r nresp, status int) nresp {
		t.Helper()
		if r.status != status {
			t.Fatalf("status %d, want %d: %s", r.status, status, r.body)
		}
		return r
	}
	idOf := func(r nresp) string {
		var v struct{ ID string }
		_ = json.Unmarshal([]byte(r.body), &v)
		return v.ID
	}
	ci := idOf(must(e.call(nil, e.admin, "POST", "/v1/admin/clients", `{"name":"ci"}`), 201))
	tr := must(e.call(nil, e.admin, "POST", "/v1/admin/tokens", `{"client":"ci"}`), 201)
	var tok struct{ ID, Token string }
	_ = json.Unmarshal([]byte(tr.body), &tok)
	job := idOf(must(e.call(nil, tok.Token, "POST", "/v1/jobs", echoJob), 201))
	must(e.call(nil, tok.Token, "POST", "/v1/jobs/"+job+"/cancel", ""), 200)
	must(e.call(nil, e.admin, "POST", "/v1/admin/tokens/"+tok.ID+"/revoke", ""), 200)
	must(e.call(nil, e.admin, "POST", "/v1/admin/clients/"+ci+"/disable", ""), 200)

	n := nid(1)
	raw, et := e.enrollToken("", "")
	p := e.enroll(raw, n)
	must(e.approve(n, p.fingerprint), 200)
	_, csr, _ := pki.NewNodeKey(n)
	must(e.call(p.cert, "", "POST", "/v1/enroll/renew", `{"csr":`+jsonString(string(csr))+`}`), 200)
	_, et2 := e.enrollToken(n, "")
	must(e.call(nil, e.admin, "POST", "/v1/admin/enroll-tokens/"+et2+"/revoke", ""), 200)
	must(e.call(nil, e.admin, "POST", "/v1/admin/nodes/"+n+"/revoke", ""), 200)

	want := []string{
		"admin.bootstrap cli:coordinator admin bootstrap cl_admin",
		"client.created client:cl_admin " + ci,
		"token.created client:cl_admin " + tok.ID,
		"token.revoked client:cl_admin " + tok.ID,
		"client.disabled client:cl_admin " + ci,
		"enroll_token.created client:cl_admin " + et,
		"node.enrolled enroll_token:" + et + " " + n,
		"node.approved client:cl_admin " + n,
		"node.renewed node:" + n + " " + n,
		"enroll_token.created client:cl_admin " + et2,
		"enroll_token.revoked client:cl_admin " + et2,
		"node.revoked client:cl_admin " + n,
	}
	if got := e.auditTrail(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("audit trail:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	evs, err := e.repo.ListEventsByJob(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	actors := 0
	for _, ev := range evs {
		if ev.Details[storage.JobEventActorClientDetail] == ci {
			actors++
		}
	}
	if actors != 2 { // JOB_SUBMITTED and JOB_CANCELLED
		t.Fatalf("job_events with actor_client_id %s: %d, want 2 (%+v)", ci, actors, evs)
	}
}

// TestAudit_ReadRoute: GET /v1/admin/audit is admin only (a client without admin gets 403 and the
// response holds no event), since and limit are checked, limit and since bound the answer.
func TestAudit_ReadRoute(t *testing.T) {
	e := newMTLSEnv(t)
	for _, name := range []string{"a", "b", "c"} {
		e.call(nil, e.admin, "POST", "/v1/admin/clients", `{"name":"`+name+`","scopes":["jobs:read_all","cluster:read"]}`)
	}
	tr := e.call(nil, e.admin, "POST", "/v1/admin/tokens", `{"client":"a"}`)
	var tok struct{ Token string }
	_ = json.Unmarshal([]byte(tr.body), &tok)
	if r := e.call(nil, tok.Token, "GET", "/v1/admin/audit", ""); r.status != http.StatusForbidden || strings.Contains(r.body, "client.created") {
		t.Fatalf("non-admin read: %d %s", r.status, r.body)
	}
	if r := e.call(nil, "", "GET", "/v1/admin/audit", ""); r.status != http.StatusUnauthorized {
		t.Fatalf("no token: %d", r.status)
	}
	for _, q := range []string{"since=-1h", "since=abc", "limit=0", "limit=1001", "limit=x"} {
		if r := e.call(nil, e.admin, "GET", "/v1/admin/audit?"+q, ""); r.status != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", q, r.status, r.body)
		}
	}
	r := e.call(nil, e.admin, "GET", "/v1/admin/audit?limit=2&since=1h", "")
	var out struct{ Events []auditRow }
	_ = json.Unmarshal([]byte(r.body), &out)
	if r.status != http.StatusOK || len(out.Events) != 2 || out.Events[0].Event != "token.created" || out.Events[1].Details["name"] != "c" {
		t.Fatalf("limit 2 newest first: %d %s", r.status, r.body)
	}
	if got := e.auditTrail(); len(got) != 5 { // bootstrap, three clients, one token
		t.Fatalf("all events: %v", got)
	}
}

// TestAudit_AuthFailureLogSampled (Section 9.1, OD-43 A): a burst of failures of one cause logs one
// line (with its count), every request still gets the 401, another cause gets its own line, and no
// failure becomes an audit row.
func TestAudit_AuthFailureLogSampled(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(lockedWriter{&buf, &mu}, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newMTLSEnv(t)
	unknown, _, _ := storage.NewAPIToken()
	for range 20 {
		if r := e.call(nil, unknown, "GET", "/v1/workers", ""); r.status != http.StatusUnauthorized {
			t.Fatalf("unknown token: %d", r.status)
		}
	}
	for range 5 {
		if r := e.call(nil, "", "GET", "/v1/workers", ""); r.status != http.StatusUnauthorized {
			t.Fatalf("no token: %d", r.status)
		}
	}
	mu.Lock()
	logged := buf.String()
	mu.Unlock()
	if c := strings.Count(logged, `"cause":"token unknown","count":1`); c != 1 || strings.Count(logged, `"cause":"token unknown"`) != 1 {
		t.Fatalf("token unknown lines: %d\n%s", c, logged)
	}
	if strings.Count(logged, `"cause":"missing"`) != 1 {
		t.Fatalf("missing lines:\n%s", logged)
	}
	if strings.Contains(logged, unknown) {
		t.Fatal("the presented token reached the log")
	}
	if got := e.auditTrail(); len(got) != 1 { // only the bootstrap
		t.Fatalf("authentication failures reached audit_events: %v", got)
	}
}
