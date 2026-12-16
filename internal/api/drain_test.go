package api_test

import (
	"bytes"
	"crypto/tls"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// v1HeartbeatBody is the heartbeat answer of every release before V3-3 (writeJSON adds the newline).
const v1HeartbeatBody = `{"status":"ACK"}` + "\n"

// TestDrain_AdminRoutes (ADR-0026 Sections 5.2, 7.2 and 9, OD-49 A, OD-50 B): with auth on, drain and
// undrain need the admin scope (a client without it and a node certificate get 403), an unknown worker
// is 404 WORKER_NOT_FOUND, a repeated call is 200 with one audit row. While drained the worker's poll is
// 204 although a job is queued, its heartbeat carries "draining":true, and re-registration keeps the
// drain. Control: the heartbeat body of a non-drained worker is byte-identical to the V1 body, and after
// undrain the same poll gets the job.
func TestDrain_AdminRoutes(t *testing.T) {
	e := newMTLSEnv(t)
	n := nid(1)
	node := e.approvedNode(n)
	reader := e.clientToken("reader", "cluster:read", "jobs:submit")
	if r := e.call(node.cert, "", "POST", "/v1/workers/register", regBody("w1", "")); r.status != http.StatusOK {
		t.Fatalf("register: %d %s", r.status, r.body)
	}
	heartbeat := func() string {
		t.Helper()
		r := e.call(node.cert, "", "POST", "/v1/workers/w1/heartbeat", `{"available_slots":1}`)
		if r.status != http.StatusOK {
			t.Fatalf("heartbeat: %d %s", r.status, r.body)
		}
		return r.body
	}
	if b := heartbeat(); b != v1HeartbeatBody {
		t.Fatalf("control: non-drained heartbeat body %q, want %q", b, v1HeartbeatBody)
	}
	if r := e.call(nil, e.admin, "POST", "/v1/jobs", `{"task_type":"echo","payload":{"message":"hi"}}`); r.status != http.StatusCreated {
		t.Fatalf("submit: %d %s", r.status, r.body)
	}

	for name, caller := range map[string]struct {
		cert *tls.Certificate
		tok  string
	}{"client without admin": {nil, reader}, "node certificate": {node.cert, ""}} {
		for _, op := range []string{"drain", "undrain"} {
			if r := e.call(caller.cert, caller.tok, "POST", "/v1/admin/workers/w1/"+op, ""); r.status != http.StatusForbidden || r.code != "FORBIDDEN" {
				t.Errorf("%s %s: %d %s", name, op, r.status, r.body)
			}
		}
	}
	for _, op := range []string{"drain", "undrain"} {
		if r := e.call(nil, e.admin, "POST", "/v1/admin/workers/w_nope/"+op, ""); r.status != http.StatusNotFound || r.code != "WORKER_NOT_FOUND" {
			t.Errorf("unknown worker %s: %d %s", op, r.status, r.body)
		}
	}
	if got := e.auditTrail(); strings.Contains(strings.Join(got, " "), "worker.") {
		t.Fatalf("refused calls wrote audit rows: %v", got)
	}

	for range 2 {
		if r := e.call(nil, e.admin, "POST", "/v1/admin/workers/w1/drain", ""); r.status != http.StatusOK || r.body != `{"draining":true,"worker_id":"w1"}`+"\n" {
			t.Fatalf("drain: %d %s", r.status, r.body)
		}
	}
	if c := strings.Count(strings.Join(e.auditTrail(), " "), "worker.drained"); c != 1 {
		t.Fatalf("two drains wrote %d worker.drained rows, want 1: %v", c, e.auditTrail())
	}
	if b := heartbeat(); b != `{"draining":true,"status":"ACK"}`+"\n" {
		t.Fatalf("drained heartbeat body %q", b)
	}
	if r := e.call(node.cert, "", "POST", "/v1/workers/w1/poll", ""); r.status != http.StatusNoContent || r.body != "" {
		t.Fatalf("drained poll with a queued job: %d %q, want 204", r.status, r.body)
	}
	if r := e.call(node.cert, "", "POST", "/v1/workers/register", regBody("w1", "")); r.status != http.StatusOK {
		t.Fatalf("re-register: %d %s", r.status, r.body)
	}
	if b := heartbeat(); !strings.Contains(b, `"draining":true`) {
		t.Fatalf("re-registration cleared the drain (OD-50 B): %q", b)
	}

	for range 2 {
		if r := e.call(nil, e.admin, "POST", "/v1/admin/workers/w1/undrain", ""); r.status != http.StatusOK || r.body != `{"draining":false,"worker_id":"w1"}`+"\n" {
			t.Fatalf("undrain: %d %s", r.status, r.body)
		}
	}
	if c := strings.Count(strings.Join(e.auditTrail(), " "), "worker.undrained"); c != 1 {
		t.Fatalf("two undrains wrote %d worker.undrained rows, want 1: %v", c, e.auditTrail())
	}
	if b := heartbeat(); b != v1HeartbeatBody {
		t.Fatalf("heartbeat after undrain %q, want the V1 body", b)
	}
	if r := e.call(node.cert, "", "POST", "/v1/workers/w1/poll", ""); r.status != http.StatusOK || !strings.Contains(r.body, `"assignment"`) {
		t.Fatalf("control: undrained poll: %d %s", r.status, r.body)
	}
}

// TestDrain_RoutesAbsentWhenAuthOff (OD-49 A): with auth off the drain routes do not exist (the
// router's 404), and the heartbeat body is the V1 body.
func TestDrain_RoutesAbsentWhenAuthOff(t *testing.T) {
	ts, _ := setupTestServer()
	defer ts.Close()
	post := func(path, body string) (int, string) {
		t.Helper()
		resp, err := http.Post(ts.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if s, b := post("/v1/workers/register", regBody("w1", "")); s != http.StatusOK {
		t.Fatalf("register: %d %s", s, b)
	}
	for _, op := range []string{"drain", "undrain"} {
		if s, _ := post("/v1/admin/workers/w1/"+op, ""); s != http.StatusNotFound {
			t.Errorf("%s with auth off: %d, want 404", op, s)
		}
	}
	if s, b := post("/v1/workers/w1/heartbeat", `{"available_slots":1}`); s != http.StatusOK || b != v1HeartbeatBody {
		t.Fatalf("off heartbeat: %d %q", s, b)
	}
}

// TestDrain_OldWorkerDiagnostic (ADR-0026 Section 9, OD-48 B): with auth on, a worker route called
// without a client certificate gets the unchanged 401 and logs "worker request without a node
// certificate (pre-V3-2 worker?)" once for a flood (sampled), with the route pattern and the remote
// address. Not logged: a 401 for a certificate that fails another check (a revoked node), and a 401
// without a certificate on a route that is not a worker route.
func TestDrain_OldWorkerDiagnostic(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(lockedWriter{&buf, &mu}, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	logged := func() string { mu.Lock(); defer mu.Unlock(); return buf.String() }
	const diag = "worker request without a node certificate (pre-V3-2 worker?)"

	e := newMTLSEnv(t)
	n := nid(1)
	node := e.approvedNode(n)
	if r := e.call(nil, e.admin, "POST", "/v1/admin/nodes/"+n+"/revoke", ""); r.status != http.StatusOK {
		t.Fatalf("revoke: %d %s", r.status, r.body)
	}
	if r := e.call(node.cert, "", "POST", "/v1/workers/w1/poll", ""); r.status != http.StatusUnauthorized || r.body != unauthBody {
		t.Fatalf("revoked certificate: %d %s", r.status, r.body)
	}
	if r := e.call(nil, "", "GET", "/v1/workers", ""); r.status != http.StatusUnauthorized || r.body != unauthBody {
		t.Fatalf("no credential on a client route: %d %s", r.status, r.body)
	}
	if strings.Contains(logged(), diag) {
		t.Fatalf("diagnostic logged for a certificate failure or a non-worker route:\n%s", logged())
	}

	for range 20 {
		for _, rt := range [][3]string{
			{"POST", "/v1/workers/register", regBody("w1", "")},
			{"POST", "/v1/workers/w1/heartbeat", `{"available_slots":1}`},
			{"POST", "/v1/workers/w1/poll", ""},
		} {
			if r := e.call(nil, "", rt[0], rt[1], rt[2]); r.status != http.StatusUnauthorized || r.body != unauthBody {
				t.Fatalf("old worker %s: %d %s", rt[1], r.status, r.body)
			}
		}
	}
	out := logged()
	if c := strings.Count(out, diag); c != 1 {
		t.Fatalf("diagnostic lines for a flood of 60: %d, want 1\n%s", c, out)
	}
	line := out[strings.Index(out, diag):]
	line = line[:strings.IndexByte(line, '\n')]
	if !strings.Contains(line, `"route":"POST /v1/workers/register"`) || !strings.Contains(line, `"remote":"127.0.0.1:`) || !strings.Contains(line, `"count":1`) {
		t.Fatalf("diagnostic line lacks route, remote or count: %s", line)
	}
}
