package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// authClock is a settable clock for the in-memory repository, so token expiry needs no sleep.
type authClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *authClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *authClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type authEnv struct {
	t     *testing.T
	repo  *storage.InMemoryRepository
	clock *authClock
	srv   *httptest.Server
}

// newAuthEnv serves the real api.Server with auth on (WithAuth) and the node routes on, as
// MINICLOUD_AUTH_MODE=on on loopback does after V3-2b.
func newAuthEnv(t *testing.T, store func(*storage.InMemoryRepository) storage.AuthRepository) *authEnv {
	t.Helper()
	clock := &authClock{t: time.Now().UTC()}
	repo := storage.NewInMemoryRepository(storage.WithClock(clock))
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	var as storage.AuthRepository = repo
	if store != nil {
		as = store(repo)
	}
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true), api.WithAuth(as)).Handler())
	t.Cleanup(srv.Close)
	return &authEnv{t: t, repo: repo, clock: clock, srv: srv}
}

// client creates a client with scopes and returns a raw token for it (expiry one hour).
func (e *authEnv) client(name string, scopes ...string) string {
	e.t.Helper()
	if scopes == nil {
		scopes = []string{}
	}
	if err := e.repo.CreateClient(context.Background(), &storage.APIClient{ID: "cl_" + name, Name: name, Scopes: scopes}); err != nil {
		e.t.Fatal(err)
	}
	raw, _ := e.token(name, time.Hour)
	return raw
}

// token stores a token for client name and returns the raw token and its ID.
func (e *authEnv) token(name string, expiry time.Duration) (raw, id string) {
	e.t.Helper()
	raw, hash, _ := storage.NewAPIToken()
	id, _ = storage.NewAuthID("tok")
	if err := e.repo.CreateToken(context.Background(), name, &storage.APIToken{ID: id, Hash: hash}, expiry); err != nil {
		e.t.Fatal(err)
	}
	return raw, id
}

type authResp struct {
	status int
	body   string
	header http.Header
}

// do sends one request; headers are given as name, value pairs (a name may repeat).
func (e *authEnv) do(method, path, body string, headers ...string) authResp {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Add(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return authResp{resp.StatusCode, string(b), resp.Header}
}

func bearer(tok string) []string { return []string{"Authorization", "Bearer " + tok} }

const echoJob = `{"task_type":"echo","payload":{"message":"hi"}}`

func (e *authEnv) submit(tok string) string {
	e.t.Helper()
	r := e.do("POST", "/v1/jobs", echoJob, bearer(tok)...)
	if r.status != http.StatusCreated {
		e.t.Fatalf("submit: %d %s", r.status, r.body)
	}
	var j struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(r.body), &j)
	return j.ID
}

const unauthBody = `{"error":{"code":"UNAUTHENTICATED","message":"authentication required"}}` + "\n"

// TestAuth_TokenVectors is the ADR-0025 Section 11 row "no token, malformed, unknown, expired,
// revoked token, disabled client": each gets the same 401 body and WWW-Authenticate: Bearer, and
// the job store stays empty; the positive control (a valid token) submits.
func TestAuth_TokenVectors(t *testing.T) {
	e := newAuthEnv(t, nil)
	valid := e.client("ci", storage.ScopeJobsSubmit)
	expired, _ := e.token("ci", time.Minute)
	revoked, revokedID := e.token("ci", time.Hour)
	disabledTok := e.client("gone", storage.ScopeJobsSubmit)
	unknown, _, _ := storage.NewAPIToken()

	if id := e.submit(valid); id == "" {
		t.Fatal("positive control: no job id")
	}
	for _, tok := range []string{expired, revoked, disabledTok} { // each worked before it was refused
		e.submit(tok)
	}
	e.clock.Advance(2 * time.Minute)
	if _, err := e.repo.RevokeToken(context.Background(), revokedID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.repo.DisableClient(context.Background(), "cl_gone"); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		headers []string
	}{
		{"no token", nil},
		{"empty bearer", []string{"Authorization", "Bearer "}},
		{"wrong scheme", []string{"Authorization", "Basic " + valid}},
		{"lower-case scheme", []string{"Authorization", "bearer " + valid}},
		{"no prefix", []string{"Authorization", "Bearer " + strings.TrimPrefix(valid, "mct_")}},
		{"truncated", []string{"Authorization", "Bearer " + valid[:len(valid)-1]}},
		{"bad characters", []string{"Authorization", "Bearer mct_" + strings.Repeat("!", 43)}},
		{"two headers", []string{"Authorization", "Bearer " + valid, "Authorization", "Bearer " + valid}},
		{"unknown", bearer(unknown)},
		{"expired", bearer(expired)},
		{"revoked", bearer(revoked)},
		{"disabled client", bearer(disabledTok)},
	}
	for _, c := range cases {
		r := e.do("POST", "/v1/jobs", echoJob, c.headers...)
		if r.status != http.StatusUnauthorized || r.body != unauthBody || r.header.Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%s: %d %q WWW-Authenticate=%q; want 401 %q Bearer", c.name, r.status, r.body, r.header.Get("WWW-Authenticate"), unauthBody)
		}
	}
	if jobs, _ := e.repo.ListQueuedJobs(context.Background()); len(jobs) != 4 {
		t.Fatalf("%d queued jobs, want only the 4 positive controls'", len(jobs))
	}
	if id := e.submit(valid); id == "" { // positive control after the refusals
		t.Fatal("valid token refused after the vectors")
	}
}

// TestAuth_RevocationImmediate: a token works, is revoked through the admin route, and the very
// next request is 401; disabling its client through the admin route does the same for its other token.
func TestAuth_RevocationImmediate(t *testing.T) {
	e := newAuthEnv(t, nil)
	admin := e.client("root", storage.ScopeAdmin)
	r := e.do("POST", "/v1/admin/clients", `{"name":"ci"}`, bearer(admin)...)
	if r.status != http.StatusCreated {
		t.Fatalf("create client: %d %s", r.status, r.body)
	}
	var tok struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	mk := func() {
		r := e.do("POST", "/v1/admin/tokens", `{"client":"ci"}`, bearer(admin)...)
		if r.status != http.StatusCreated || json.Unmarshal([]byte(r.body), &tok) != nil {
			t.Fatalf("create token: %d %s", r.status, r.body)
		}
	}
	mk()
	first := tok
	mk()
	e.submit(first.Token)
	if r := e.do("POST", "/v1/admin/tokens/"+first.ID+"/revoke", "", bearer(admin)...); r.status != http.StatusOK {
		t.Fatalf("revoke: %d %s", r.status, r.body)
	}
	if r := e.do("POST", "/v1/jobs", echoJob, bearer(first.Token)...); r.status != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d, want 401", r.status)
	}
	e.submit(tok.Token) // the client's other token still works (rotation keeps the client)
	if r := e.do("POST", "/v1/admin/clients/cl_missing/disable", "", bearer(admin)...); r.status != http.StatusNotFound {
		t.Fatalf("disable unknown: %d", r.status)
	}
	var cl struct {
		Clients []storage.APIClient `json:"clients"`
	}
	_ = json.Unmarshal([]byte(e.do("GET", "/v1/admin/clients", "", bearer(admin)...).body), &cl)
	id := ""
	for _, c := range cl.Clients {
		if c.Name == "ci" {
			id = c.ID
		}
	}
	if r := e.do("POST", "/v1/admin/clients/"+id+"/disable", "", bearer(admin)...); r.status != http.StatusOK {
		t.Fatalf("disable: %d %s", r.status, r.body)
	}
	if r := e.do("POST", "/v1/jobs", echoJob, bearer(tok.Token)...); r.status != http.StatusUnauthorized {
		t.Fatalf("token of a disabled client: %d, want 401", r.status)
	}
}

// TestAuth_ScopeMatrix is the Section 11 row "missing scope": a valid token without the route's
// scope gets 403 FORBIDDEN, and the same request with the scope gets past the check. container:submit
// is not checked before V3-2g (no container task is registered).
func TestAuth_ScopeMatrix(t *testing.T) {
	e := newAuthEnv(t, nil)
	all := e.client("all", storage.ScopeJobsSubmit, storage.ScopeJobsRead, storage.ScopeJobsCancel, storage.ScopeClusterRead)
	none := e.client("none", storage.ScopeContainerSubmit)
	jobID := e.submit(all)
	e.client("victim")
	routes := []struct {
		name, method, path, body string
		scope                    string
		okStatus                 int
	}{
		{"submit", "POST", "/v1/jobs", echoJob, storage.ScopeJobsSubmit, 201},
		{"get", "GET", "/v1/jobs/" + jobID, "", storage.ScopeJobsRead, 200},
		{"attempts", "GET", "/v1/jobs/" + jobID + "/attempts", "", storage.ScopeJobsRead, 200},
		{"cancel", "POST", "/v1/jobs/" + jobID + "/cancel", "", storage.ScopeJobsCancel, 200},
		{"workers", "GET", "/v1/workers", "", storage.ScopeClusterRead, 200},
		{"nodes", "GET", "/v1/nodes", "", storage.ScopeClusterRead, 200},
		{"node", "GET", "/v1/nodes/3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23", "", storage.ScopeClusterRead, 404},
		{"admin clients", "GET", "/v1/admin/clients", "", storage.ScopeAdmin, 200},
		{"admin tokens", "GET", "/v1/admin/tokens", "", storage.ScopeAdmin, 200},
		{"admin create client", "POST", "/v1/admin/clients", `{"name":"x"}`, storage.ScopeAdmin, 201},
		{"admin create token", "POST", "/v1/admin/tokens", `{"client":"x"}`, storage.ScopeAdmin, 201},
		{"admin revoke token", "POST", "/v1/admin/tokens/tok_none/revoke", "", storage.ScopeAdmin, 404},
		{"admin disable client", "POST", "/v1/admin/clients/cl_victim/disable", "", storage.ScopeAdmin, 200},
	}
	admin := e.client("root", storage.ScopeAdmin)
	for _, rt := range routes {
		r := e.do(rt.method, rt.path, rt.body, bearer(none)...)
		if r.status != http.StatusForbidden || !strings.Contains(r.body, `"code":"FORBIDDEN"`) {
			t.Errorf("%s without %s: %d %s, want 403 FORBIDDEN", rt.name, rt.scope, r.status, r.body)
		}
		// The positive control owns the job it reads or cancels (ownership is TestAuth_CrossOwner).
		with := e.client("with_"+strings.ReplaceAll(rt.name, " ", "_"), rt.scope, storage.ScopeJobsSubmit)
		if rt.scope == storage.ScopeAdmin {
			with = admin
		}
		if strings.Contains(rt.path, jobID) {
			rt.path = strings.Replace(rt.path, jobID, e.submit(with), 1)
		}
		if r := e.do(rt.method, rt.path, rt.body, bearer(with)...); r.status != rt.okStatus {
			t.Errorf("%s with %s: %d %s, want %d", rt.name, rt.scope, r.status, r.body, rt.okStatus)
		}
	}
}

// missingJob is the 404 a client gets for a job ID that does not exist.
func (e *authEnv) missingJob(method, suffix, tok string) authResp {
	return e.do(method, "/v1/jobs/job_does_not_exist"+suffix, "", bearer(tok)...)
}

func sameAs404(t *testing.T, name string, got, want authResp) {
	t.Helper()
	if got.status != http.StatusNotFound || got.body != want.body {
		t.Errorf("%s: %d %q, want the missing-job answer %d %q", name, got.status, got.body, want.status, want.body)
	}
	for _, h := range []string{"Content-Type", "X-Content-Type-Options", "Www-Authenticate", "Retry-After"} {
		if got.header.Get(h) != want.header.Get(h) {
			t.Errorf("%s: header %s = %q, missing job %q", name, h, got.header.Get(h), want.header.Get(h))
		}
	}
}

// TestAuth_CrossOwner is the Section 11 row "cross-owner get, attempts and cancel" (OD-46 A,
// SEC-069 part 2): client B gets exactly the missing-job 404 (status, body, headers) for client A's
// job and for a job with no owner; A (positive control), a jobs:read_all client and admin read it;
// only a jobs:cancel_all client or A cancels it.
func TestAuth_CrossOwner(t *testing.T) {
	e := newAuthEnv(t, nil)
	scopes := []string{storage.ScopeJobsSubmit, storage.ScopeJobsRead, storage.ScopeJobsCancel}
	a := e.client("a", scopes...)
	b := e.client("b", scopes...)
	readAll := e.client("reader", storage.ScopeJobsReadAll)
	cancelAll := e.client("canceller", storage.ScopeJobsCancelAll)
	admin := e.client("root", storage.ScopeAdmin)

	jobA := e.submit(a)
	// A job with no owner, as submitted with MINICLOUD_AUTH_MODE=off.
	unowned, err := coordinator.NewService(e.repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second).
		SubmitJob(context.Background(), "echo", []byte(`{"message":"off"}`), 60, 3)
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{jobA, unowned.ID} {
		for _, rt := range []struct{ method, suffix string }{{"GET", ""}, {"GET", "/attempts"}, {"POST", "/cancel"}} {
			want := e.missingJob(rt.method, rt.suffix, b)
			got := e.do(rt.method, "/v1/jobs/"+id+rt.suffix, "", bearer(b)...)
			sameAs404(t, "B "+rt.method+" "+rt.suffix+" on "+id, got, want)
		}
	}
	if r := e.do("GET", "/v1/jobs/"+jobA, "", bearer(a)...); r.status != 200 || !strings.Contains(r.body, jobA) {
		t.Fatalf("owner get: %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/v1/jobs/"+jobA+"/attempts", "", bearer(a)...); r.status != 200 {
		t.Fatalf("owner attempts: %d %s", r.status, r.body)
	}
	for _, tok := range []string{readAll, admin} {
		for _, id := range []string{jobA, unowned.ID} {
			if r := e.do("GET", "/v1/jobs/"+id, "", bearer(tok)...); r.status != 200 {
				t.Fatalf("read_all/admin get %s: %d %s", id, r.status, r.body)
			}
			if r := e.do("GET", "/v1/jobs/"+id+"/attempts", "", bearer(tok)...); r.status != 200 {
				t.Fatalf("read_all/admin attempts %s: %d %s", id, r.status, r.body)
			}
		}
	}
	if r := e.do("POST", "/v1/jobs/"+jobA+"/cancel", "", bearer(readAll)...); r.status != http.StatusForbidden {
		t.Fatalf("read_all cancel: %d, want 403 (no cancel scope)", r.status)
	}
	if r := e.do("POST", "/v1/jobs/"+unowned.ID+"/cancel", "", bearer(cancelAll)...); r.status != 200 {
		t.Fatalf("cancel_all cancel: %d %s", r.status, r.body)
	}
	if r := e.do("POST", "/v1/jobs/"+jobA+"/cancel", "", bearer(a)...); r.status != 200 {
		t.Fatalf("owner cancel: %d %s", r.status, r.body)
	}
	if j, _ := e.repo.GetJob(context.Background(), jobA); j.OwnerClientID == nil || *j.OwnerClientID != "cl_a" {
		t.Fatalf("job owner = %v, want cl_a", j.OwnerClientID)
	}
}

// TestAuth_AdminRoutes: client and token administration, OD-42 A expiry (default 90 days, 8760h
// accepted, above refused), listings without the token or its digest.
func TestAuth_AdminRoutes(t *testing.T) {
	e := newAuthEnv(t, nil)
	admin := e.client("root", storage.ScopeAdmin)
	do := func(method, path, body string) authResp { return e.do(method, path, body, bearer(admin)...) }

	r := do("POST", "/v1/admin/clients", `{"name":"ci"}`)
	if r.status != 201 || !strings.Contains(r.body, `"scopes":["jobs:submit","jobs:read","jobs:cancel"]`) {
		t.Fatalf("default scopes: %d %s", r.status, r.body)
	}
	for _, c := range []struct{ body, code string }{
		{`{"name":"ci"}`, "CLIENT_EXISTS"},
		{`{"name":"bad name"}`, "INVALID_REQUEST"},
		{`{"name":"x","scopes":["jobs:everything"]}`, "INVALID_REQUEST"},
	} {
		if r := do("POST", "/v1/admin/clients", c.body); !strings.Contains(r.body, c.code) {
			t.Errorf("%s: %d %s, want %s", c.body, r.status, r.body, c.code)
		}
	}
	if r := do("POST", "/v1/admin/clients", `{"name":"ops","scopes":["container:submit","jobs:read","jobs:read"]}`); r.status != 201 ||
		!strings.Contains(r.body, `"scopes":["jobs:read","container:submit"]`) {
		t.Fatalf("explicit scopes: %d %s", r.status, r.body)
	}

	var created struct {
		ID        string    `json:"id"`
		Token     string    `json:"token"`
		CreatedAt time.Time `json:"created_at"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	r = do("POST", "/v1/admin/tokens", `{"client":"ci"}`)
	if r.status != 201 || json.Unmarshal([]byte(r.body), &created) != nil || !storage.WellFormedAPIToken(created.Token) ||
		created.ExpiresAt.Sub(created.CreatedAt) != storage.DefaultTokenExpiry || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("create token: %d %s", r.status, r.body)
	}
	if r := do("POST", "/v1/admin/tokens", `{"client":"ci","expires":"8760h"}`); r.status != 201 {
		t.Fatalf("8760h refused: %d %s", r.status, r.body)
	}
	for _, exp := range []string{"8760h0m0.000000001s", "8761h", "0s", "-1h", "90d"} {
		if r := do("POST", "/v1/admin/tokens", `{"client":"ci","expires":"`+exp+`"}`); r.status != 400 {
			t.Errorf("expires %s: %d %s, want 400", exp, r.status, r.body)
		}
	}
	if r := do("POST", "/v1/admin/tokens", `{"client":"nobody"}`); r.status != 404 || !strings.Contains(r.body, "CLIENT_NOT_FOUND") {
		t.Fatalf("unknown client: %d %s", r.status, r.body)
	}
	r = do("GET", "/v1/admin/tokens", "")
	if r.status != 200 || strings.Contains(r.body, storage.APITokenPrefix) || strings.Contains(r.body, created.Token) ||
		strings.Contains(r.body, `"token"`) || strings.Contains(r.body, "hash") || !strings.Contains(r.body, created.ID) {
		t.Fatalf("token list leaks or misses: %s", r.body)
	}
}

// TestAuth_StoreFailureNeverPasses: when the token read fails (deadline or outage) the answer is
// 503 SERVICE_UNAVAILABLE and the handler never runs (ADR-0025 Section 5.3, fix F4).
func TestAuth_StoreFailureNeverPasses(t *testing.T) {
	var fail bool
	e := newAuthEnv(t, func(r *storage.InMemoryRepository) storage.AuthRepository {
		return failingAuth{r, &fail}
	})
	tok := e.client("ci", storage.ScopeJobsSubmit)
	e.submit(tok) // positive control
	fail = true
	r := e.do("POST", "/v1/jobs", echoJob, bearer(tok)...)
	if r.status != http.StatusServiceUnavailable || !strings.Contains(r.body, "SERVICE_UNAVAILABLE") {
		t.Fatalf("store failure: %d %s, want 503", r.status, r.body)
	}
	if jobs, _ := e.repo.ListQueuedJobs(context.Background()); len(jobs) != 1 {
		t.Fatalf("%d jobs, want 1: the handler ran after a failed token read", len(jobs))
	}
}

type failingAuth struct {
	*storage.InMemoryRepository
	fail *bool
}

func (f failingAuth) AuthenticateToken(ctx context.Context, hash []byte) (*storage.Principal, error) {
	if *f.fail {
		return nil, context.DeadlineExceeded
	}
	return f.InMemoryRepository.AuthenticateToken(ctx, hash)
}

// scanForTokens reports every mct_ token-shaped string and every given raw token found in log.
func scanForTokens(log string, raws ...string) []string {
	var hits []string
	for _, f := range strings.FieldsFunc(log, func(r rune) bool { return strings.ContainsRune(" \"\n=,:{}", r) }) {
		if strings.Contains(f, storage.APITokenPrefix) {
			hits = append(hits, f)
		}
	}
	for _, r := range raws {
		if strings.Contains(log, r) {
			hits = append(hits, "raw token")
		}
	}
	return hits
}

// TestAuth_TokenNeverLogged is the Section 11 row "tokens in logs" for V3-2b: every log line written
// while tokens are created, used, refused and revoked is scanned for the mct_ prefix and the raw
// tokens. Positive control: the same scanner finds a token planted in a log line.
func TestAuth_TokenNeverLogged(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(lockedWriter{&buf, &mu}, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newAuthEnv(t, nil)
	admin := e.client("root", storage.ScopeAdmin)
	r := e.do("POST", "/v1/admin/clients", `{"name":"ci"}`, bearer(admin)...)
	r = e.do("POST", "/v1/admin/tokens", `{"client":"ci"}`, bearer(admin)...)
	var created struct{ ID, Token string }
	_ = json.Unmarshal([]byte(r.body), &created)
	unknown, _, _ := storage.NewAPIToken()
	e.submit(created.Token)
	e.do("POST", "/v1/jobs", echoJob, bearer(unknown)...)
	e.do("POST", "/v1/jobs", echoJob, "Authorization", "Bearer "+unknown+"x")
	e.do("POST", "/v1/admin/tokens/"+created.ID+"/revoke", "", bearer(admin)...)
	e.do("POST", "/v1/jobs", echoJob, bearer(created.Token)...)

	mu.Lock()
	logged := buf.String()
	mu.Unlock()
	if !strings.Contains(logged, "authentication failed") {
		t.Fatalf("no authentication failure was logged; the scan would prove nothing:\n%s", logged)
	}
	if hits := scanForTokens(logged, admin, created.Token, unknown); len(hits) != 0 {
		t.Fatalf("token material in the log: %v\n%s", hits, logged)
	}

	var planted bytes.Buffer
	slog.New(slog.NewJSONHandler(&planted, nil)).Info("planted", "authorization", "Bearer "+unknown)
	if hits := scanForTokens(planted.String(), unknown); len(hits) == 0 {
		t.Fatal("positive control: the scanner missed a planted token")
	}
}

type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// TestAuth_OffUnchanged: without WithAuth (MINICLOUD_AUTH_MODE=off) no route asks for a token, a
// stray Authorization header is ignored, and the admin routes do not exist.
func TestAuth_OffUnchanged(t *testing.T) {
	ts, _ := setupTestServer()
	defer ts.Close()
	for _, h := range [][]string{nil, {"Authorization", "Bearer garbage"}} {
		req, _ := http.NewRequest("POST", ts.URL+"/v1/jobs", strings.NewReader(echoJob))
		if h != nil {
			req.Header.Set(h[0], h[1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("off submit with %v: %d", h, resp.StatusCode)
		}
	}
	resp, err := http.Get(ts.URL + "/v1/admin/clients")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("admin route with auth off: %d, want 404", resp.StatusCode)
	}
}
