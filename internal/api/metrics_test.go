package api_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// metricsEnv is the real api.Server with a metrics registry, as cmd/coordinator wires it.
type metricsEnv struct {
	t    *testing.T
	repo *storage.InMemoryRepository
	svc  *coordinator.Service
	srv  *httptest.Server
}

// newMetricsEnv serves the API over repo (nil: a new in-memory repository) with metrics; authOn adds
// WithAuth, as MINICLOUD_AUTH_MODE=on.
func newMetricsEnv(t *testing.T, repo storage.Repository, authOn bool, opts ...api.Option) *metricsEnv {
	t.Helper()
	mem := storage.NewInMemoryRepository()
	if repo == nil {
		repo = mem
	} else if m, ok := repo.(interface {
		Mem() *storage.InMemoryRepository
	}); ok {
		mem = m.Mem()
	}
	reg := metrics.NewRegistry()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetMetrics(reg)
	opts = append(opts, api.WithLocalOnly(true), api.WithMetrics(reg))
	if authOn {
		opts = append(opts, api.WithAuth(mem))
	}
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, opts...).Handler())
	t.Cleanup(srv.Close)
	return &metricsEnv{t: t, repo: mem, svc: svc, srv: srv}
}

type mresp struct {
	status int
	body   string
	header http.Header
}

func (e *metricsEnv) do(method, path, tok, body string) mresp {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return mresp{resp.StatusCode, string(b), resp.Header}
}

func (e *metricsEnv) must(r mresp, status int) mresp {
	e.t.Helper()
	if r.status != status {
		e.t.Fatalf("status %d, want %d: %s", r.status, status, r.body)
	}
	return r
}

func (e *metricsEnv) scrape(tok string) string {
	e.t.Helper()
	return e.must(e.do("GET", "/metrics", tok, ""), http.StatusOK).body
}

// client creates an API client with scopes and returns a raw token for it.
func (e *metricsEnv) client(name string, scopes ...string) string {
	e.t.Helper()
	if scopes == nil {
		scopes = []string{}
	}
	if err := e.repo.CreateClient(context.Background(), &storage.APIClient{ID: "cl_" + name, Name: name, Scopes: scopes}); err != nil {
		e.t.Fatal(err)
	}
	raw, hash, _ := storage.NewAPIToken()
	id, _ := storage.NewAuthID("tok")
	if err := e.repo.CreateToken(context.Background(), name, &storage.APIToken{ID: id, Hash: hash}, time.Hour); err != nil {
		e.t.Fatal(err)
	}
	return raw
}

func idOfBody(body string) string {
	var v struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(body), &v)
	return v.ID
}

// runJob registers worker w, submits a job with payload message msg, polls it and reports a result
// (exit code, output, error summary), through the off-mode worker routes. It returns the job ID,
// attempt ID and lease token.
func (e *metricsEnv) runJob(w, msg string, exit int, output, errSummary string) (jobID, attemptID, lease string) {
	e.t.Helper()
	e.must(e.do("POST", "/v1/workers/register", "", `{"id":"`+w+`","version":"v0.1.0","total_slots":1,"supported_tasks":["echo"]}`), http.StatusOK)
	jobID = idOfBody(e.must(e.do("POST", "/v1/jobs", "", `{"task_type":"echo","payload":{"message":"`+msg+`"},"max_attempts":1}`), http.StatusCreated).body)
	var poll struct {
		Assignment coordinator.WorkAssignment `json:"assignment"`
	}
	_ = json.Unmarshal([]byte(e.must(e.do("POST", "/v1/workers/"+w+"/poll", "", ""), http.StatusOK).body), &poll)
	if poll.Assignment.JobID != jobID {
		e.t.Fatalf("worker %s got job %q, want %s", w, poll.Assignment.JobID, jobID)
	}
	res := fmt.Sprintf(`{"lease_token":%q,"worker_id":%q,"exit_code":%d,"output":%q,"error":%q}`, poll.Assignment.LeaseToken, w, exit, output, errSummary)
	e.must(e.do("POST", "/v1/jobs/"+jobID+"/attempts/"+poll.Assignment.AttemptID+"/result", "", res), http.StatusOK)
	return jobID, poll.Assignment.AttemptID, poll.Assignment.LeaseToken
}

func randHex(t *testing.T) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// seriesLines returns the sample lines of a scrape (every line that is not a comment).
func seriesLines(body string) []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		if l := sc.Text(); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

// sample returns the value of the sample line that starts with series followed by a space.
func sample(t *testing.T, body, series string) string {
	t.Helper()
	for _, l := range seriesLines(body) {
		if v, ok := strings.CutPrefix(l, series+" "); ok {
			return v
		}
	}
	t.Fatalf("no sample %s in:\n%s", series, body)
	return ""
}

// TestMetrics_AuthOffIsOpen (ADR-0028 Section 5.3, mode off): GET /metrics answers 200 without a
// credential, in text format 0.0.4, not cacheable.
func TestMetrics_AuthOffIsOpen(t *testing.T) {
	e := newMetricsEnv(t, nil, false)
	r := e.must(e.do("GET", "/metrics", "", ""), http.StatusOK)
	if ct := r.header.Get("Content-Type"); ct != metrics.ContentType {
		t.Errorf("Content-Type %q, want %q", ct, metrics.ContentType)
	}
	if cc := r.header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q", cc)
	}
	if !strings.Contains(r.body, "# TYPE minicloud_build_info gauge\n") {
		t.Errorf("no build info:\n%s", r.body)
	}
}

// TestMetrics_AuthOnNeedsMetricsRead (Section 5.3, mode on): no credential 401, a token without
// metrics:read 403 (whatever other scopes it has, audit:read included), metrics:read and admin 200.
// The node-certificate case is TestMetrics_NodeCertificateForbidden.
func TestMetrics_AuthOnNeedsMetricsRead(t *testing.T) {
	e := newMetricsEnv(t, nil, true)
	if r := e.do("GET", "/metrics", "", ""); r.status != http.StatusUnauthorized {
		t.Errorf("no token: %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/metrics", "mct_"+strings.Repeat("A", 43), ""); r.status != http.StatusUnauthorized {
		t.Errorf("unknown token: %d %s", r.status, r.body)
	}
	others := []string{storage.ScopeJobsSubmit, storage.ScopeJobsRead, storage.ScopeJobsCancel, storage.ScopeJobsReadAll,
		storage.ScopeJobsCancelAll, storage.ScopeClusterRead, storage.ScopeContainerSubmit, storage.ScopeAuditRead}
	if r := e.do("GET", "/metrics", e.client("everything_else", others...), ""); r.status != http.StatusForbidden {
		t.Errorf("every scope but metrics:read: %d %s", r.status, r.body)
	}
	for _, scope := range []string{storage.ScopeMetricsRead, storage.ScopeAdmin} {
		body := e.scrape(e.client(strings.ReplaceAll(scope, ":", "_"), scope))
		if !strings.Contains(body, "minicloud_build_info") {
			t.Errorf("%s: no build info", scope)
		}
	}
	// A metrics:read token is read-only: it reaches nothing else.
	tok := e.client("prometheus", storage.ScopeMetricsRead)
	for _, c := range [][2]string{{"POST", "/v1/jobs"}, {"GET", "/v1/workers"}, {"GET", "/v1/admin/audit"}, {"GET", "/v1/admin/clients"}} {
		if r := e.do(c[0], c[1], tok, echoJob); r.status != http.StatusForbidden {
			t.Errorf("metrics:read on %s %s: %d", c[0], c[1], r.status)
		}
	}
}

// TestMetrics_NodeCertificateForbidden (Section 5.3): an approved node certificate gets 403 on
// GET /metrics, over the production mTLS listener.
func TestMetrics_NodeCertificateForbidden(t *testing.T) {
	e := newMTLSEnv(t, api.WithMetrics(metrics.NewRegistry()))
	p := e.approvedNode(nid(1))
	if r := e.call(p.cert, "", "GET", "/metrics", ""); r.status != http.StatusForbidden || r.code != "FORBIDDEN" {
		t.Errorf("node certificate: %d %s", r.status, r.body)
	}
	if r := e.call(nil, e.admin, "GET", "/metrics", ""); r.status != http.StatusOK {
		t.Errorf("admin over mTLS: %d", r.status)
	}
}

// TestMetrics_CountsRequestsJobsAttemptsAndLimits checks the counters against requests whose
// outcome is known: route and code, submissions by task type, attempt outcomes, every rate limit
// of ADR-0025 Section 8 and the auth-failure causes.
func TestMetrics_CountsRequestsJobsAttemptsAndLimits(t *testing.T) {
	fixed := time.Now()
	e := newMetricsEnv(t, nil, true, api.WithRateLimiter(api.NewRateLimiter(1, 2, func() time.Time { return fixed })))
	if err := e.svc.SetOpenJobLimits(1, 2); err != nil {
		t.Fatal(err)
	}
	c1, c2, c3 := e.client("c1", storage.ScopeJobsSubmit), e.client("c2", storage.ScopeJobsSubmit), e.client("c3", storage.ScopeJobsSubmit)
	e.must(e.do("POST", "/v1/jobs", c1, echoJob), http.StatusCreated)
	e.must(e.do("POST", "/v1/jobs", c1, echoJob), http.StatusTooManyRequests) // client open jobs (1)
	e.must(e.do("POST", "/v1/jobs", c2, echoJob), http.StatusCreated)
	e.must(e.do("POST", "/v1/jobs", c3, echoJob), http.StatusServiceUnavailable) // global open jobs (2)
	e.must(e.do("POST", "/v1/jobs", c1, echoJob), http.StatusTooManyRequests)    // rate: burst 2 used
	e.do("DELETE", "/v1/jobs", "", "")                                           // missing; no such route
	e.do("GET", "/v1/workers", "Bearer-less", "")                                // malformed
	e.do("GET", "/v1/workers", "mct_"+strings.Repeat("B", 43), "")               // token unknown

	off := newMetricsEnv(t, nil, false)
	off.runJob("w1", "a", 0, "ok", "")
	off.runJob("w2", "b", 1, "", "boom")

	body := e.scrape(e.client("prom", storage.ScopeMetricsRead))
	for series, want := range map[string]string{
		`minicloud_http_requests_total{route="POST /v1/jobs",code="201"}`:                                   "2",
		`minicloud_http_requests_total{route="POST /v1/jobs",code="429"}`:                                   "2",
		`minicloud_http_requests_total{route="POST /v1/jobs",code="503"}`:                                   "1",
		`minicloud_job_submissions_total{task_type="echo"}`:                                                 "2",
		`minicloud_rate_limited_total{limit="submit_rate"}`:                                                 "1",
		`minicloud_rate_limited_total{limit="client_open_jobs"}`:                                            "1",
		`minicloud_rate_limited_total{limit="global_open_jobs"}`:                                            "1",
		`minicloud_auth_failures_total{kind="token",reason="missing"}`:                                      "1",
		`minicloud_auth_failures_total{kind="token",reason="malformed"}`:                                    "1",
		`minicloud_auth_failures_total{kind="token",reason="token unknown"}`:                                "1",
		`minicloud_http_request_duration_seconds_count{route="POST /v1/jobs"}`:                              "5",
		`minicloud_address_limited_total{reason="banned"}`:                                                  "0",
		`minicloud_address_limited_total{reason="cap"}`:                                                     "0",
		`minicloud_address_limited_total{reason="conns"}`:                                                   "0",
		`minicloud_limit_table_evictions_total{kind="active_ban"}`:                                          "0",
		`minicloud_http_requests_total{route="other",code="401"}`:                                           "1",
		`minicloud_http_requests_total{route="GET /v1/workers",code="401"}`:                                 "2",
		`minicloud_attempts_finished_total{outcome="LOST"}`:                                                 "0",
		`minicloud_leases_expired_total`:                                                                    "0",
		`minicloud_http_request_duration_seconds_bucket{route="POST /v1/jobs",le="+Inf"}`:                   "5",
		`minicloud_jobs{state="QUEUED"}`:                                                                    "2",
		`minicloud_workers{status="HEALTHY"}`:                                                               "0",
		`minicloud_db_ping_duration_seconds`:                                                                "",
		`minicloud_assignment_pass_duration_seconds_count`:                                                  "",
		`process_start_time_seconds`:                                                                        "",
		`minicloud_http_requests_total{route="GET /v1/admin/clients",code="200"}`:                           "-",
		`minicloud_http_requests_total{route="POST /v1/jobs/{id}/attempts/{attempt_id}/result",code="200"}`: "-",
	} {
		switch want {
		case "-": // must not exist on this server
			for _, l := range seriesLines(body) {
				if strings.HasPrefix(l, series+" ") {
					t.Errorf("unexpected %s", l)
				}
			}
		case "": // must exist, any value
			sample(t, body, series)
		default:
			if got := sample(t, body, series); got != want {
				t.Errorf("%s = %s, want %s", series, got, want)
			}
		}
	}
	// GET /metrics is counted after it is answered, so the scrape above saw 0; a second one sees 1.
	if got := sample(t, e.scrape(e.client("prom2", storage.ScopeMetricsRead)), `minicloud_http_requests_total{route="GET /metrics",code="200"}`); got != "1" {
		t.Errorf("GET /metrics count %s, want 1", got)
	}
	offBody := off.scrape("")
	for series, want := range map[string]string{
		`minicloud_attempts_finished_total{outcome="COMPLETED"}`:                                            "1",
		`minicloud_attempts_finished_total{outcome="FAILED"}`:                                               "1",
		`minicloud_http_requests_total{route="POST /v1/jobs/{id}/attempts/{attempt_id}/result",code="200"}`: "2",
		`minicloud_http_requests_total{route="POST /v1/workers/{id}/poll",code="200"}`:                      "2",
		`minicloud_job_submissions_total{task_type="echo"}`:                                                 "2",
		`minicloud_jobs{state="SUCCEEDED"}`:                                                                 "1",
		`minicloud_jobs{state="FAILED"}`:                                                                    "1",
		`minicloud_workers{status="HEALTHY"}`:                                                               "2",
	} {
		if got := sample(t, offBody, series); got != want {
			t.Errorf("off: %s = %s, want %s", series, got, want)
		}
	}
}

// metricsRound drives one round of traffic with fresh IDs: a new worker, job, client and token, the
// job run to a result, reads of an existing and a missing job, refused credentials, and paths full
// of IDs. Every round hits the same routes and status codes, whatever the IDs.
func metricsRound(t *testing.T, off, on *metricsEnv, i int) (ids []string) {
	t.Helper()
	x := randHex(t)
	w := fmt.Sprintf("w%d_%s", i, x)
	jobID, attemptID, lease := off.runJob(w, "m"+x, 0, "o"+x, "")
	off.must(off.do("GET", "/v1/jobs/"+jobID, "", ""), http.StatusOK)
	off.must(off.do("GET", "/v1/jobs/job_missing_"+x, "", ""), http.StatusNotFound)
	off.do("GET", "/nothing/"+x, "", "")
	off.do("POST", "/v1/workers/"+w+"/heartbeat", "", `{"available_slots":1}`)

	name := fmt.Sprintf("c%d_%s", i, x)
	tok := on.client(name, storage.ScopeJobsSubmit, storage.ScopeJobsRead)
	job2 := idOfBody(on.must(on.do("POST", "/v1/jobs", tok, echoJob), http.StatusCreated).body)
	on.must(on.do("GET", "/v1/jobs/"+job2, tok, ""), http.StatusOK)
	bad := "mct_" + strings.Repeat("C", 27) + x
	on.do("GET", "/v1/jobs/"+job2, bad, "")
	on.do("GET", "/v1/jobs/"+job2+"/attempts", "garbage-"+x, "")
	on.do("POST", "/v1/admin/clients/cl_"+name+"/disable", tok, "")
	return []string{w, jobID, attemptID, lease, x, name, "cl_" + name, job2, tok, bad}
}

// TestMetrics_SeriesBoundedUnderManyIDs (ADR-0028 Section 5.2, planned test V3-5c): after 300
// rounds of distinct worker, job, attempt, client and token IDs the scrape has exactly as many
// series as after 3, stays under a fixed bound, and names none of the IDs.
func TestMetrics_SeriesBoundedUnderManyIDs(t *testing.T) {
	off := newMetricsEnv(t, nil, false)
	on := newMetricsEnv(t, nil, true)
	promTok := on.client("prom", storage.ScopeMetricsRead)
	count := func() (int, int, string) {
		a, b := off.scrape(""), on.scrape(promTok)
		return len(seriesLines(a)), len(seriesLines(b)), a + b
	}
	for i := 0; i < 3; i++ {
		metricsRound(t, off, on, i)
	}
	off.scrape("") // count GET /metrics itself once in each, so the baseline includes it
	on.scrape(promTok)
	offBase, onBase, _ := count()
	var ids []string
	for i := 3; i < 303; i++ {
		ids = append(ids, metricsRound(t, off, on, i)...)
	}
	offN, onN, body := count()
	if offN != offBase || onN != onBase {
		t.Errorf("series grew with IDs: off %d -> %d, on %d -> %d", offBase, offN, onBase, onN)
	}
	const bound = 1000 // [placeholder] above today's counts (362 off, 585 on); one per-ID label passes it in 303 rounds
	if offN > bound || onN > bound {
		t.Errorf("series off %d, on %d: above the bound %d", offN, onN, bound)
	}
	for _, id := range ids {
		if strings.Contains(body, id) {
			t.Fatalf("scrape contains the ID %q", id)
		}
	}
	t.Logf("series: off %d, on %d (after 303 rounds)", offN, onN)
}

// TestMetrics_NoPayloadTokenSecretOrPathLeaks (ADR-0028 Section 5.2, planned test V3-5c): a job whose
// payload, output and error carry sentinels, a valid and a refused token, an enrollment token and
// request paths with IDs leave no trace in /metrics: no sentinel, no token, no "mct_"/"mce_" prefix,
// and no "/" anywhere except inside a route label that is a registered route pattern.
func TestMetrics_NoPayloadTokenSecretOrPathLeaks(t *testing.T) {
	const sentinel = "SENTINEL7f3a"
	off := newMetricsEnv(t, nil, false)
	jobID, attemptID, lease := off.runJob("w_"+strings.ToLower(sentinel), "pay-"+sentinel, 1, "out-"+sentinel, "err-"+sentinel)
	off.do("GET", "/v1/jobs/"+jobID+"/"+sentinel, "", "")
	off.do("GET", "/"+sentinel+"/../etc/passwd?token="+sentinel, "", "")

	on := newMetricsEnv(t, nil, true)
	good := on.client("c_"+strings.ToLower(sentinel), storage.ScopeJobsSubmit)
	on.must(on.do("POST", "/v1/jobs", good, `{"task_type":"echo","payload":{"message":"`+sentinel+`"}}`), http.StatusCreated)
	refused := "mct_" + strings.Repeat("D", 31) + sentinel
	on.do("GET", "/v1/jobs/"+sentinel, refused, "")
	enrollRaw, _, _ := storage.NewEnrollToken()
	on.do("POST", "/v1/enroll", "", `{"token":"`+enrollRaw+`","node_id":"n1","csr":"x"}`)
	prom := on.client("prom", storage.ScopeMetricsRead)

	body := off.scrape("") + on.scrape(prom)
	for _, secret := range []string{sentinel, strings.ToLower(sentinel), good, refused, enrollRaw, prom, lease, jobID, attemptID, "mct_", "mce_", "Bearer", "passwd"} {
		if strings.Contains(body, secret) {
			t.Errorf("scrape contains %q", secret)
		}
	}
	// A route label is "other" or a route pattern: a method and segments from the route table's own
	// words or {placeholders}; an ID, a sentinel or a raw path cannot pass.
	words := map[string]bool{}
	for _, w := range strings.Fields("v1 jobs attempts result renew decline cancel workers register heartbeat poll nodes telemetry " +
		"admin clients disable tokens revoke enroll-tokens credentials approve audit drain undrain enroll status healthz readyz metrics") {
		words[w] = true
	}
	routeLabel := regexp.MustCompile(`route="([^"]*)"`)
	for _, l := range strings.Split(body, "\n") {
		for _, m := range routeLabel.FindAllStringSubmatch(l, -1) {
			if m[1] == metrics.Other {
				continue
			}
			method, path, _ := strings.Cut(m[1], " ")
			ok := (method == "GET" || method == "POST") && strings.HasPrefix(path, "/")
			for _, seg := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
				ok = ok && (words[seg] || (strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}")))
			}
			if !ok {
				t.Errorf("route label %q is not a route pattern", m[1])
			}
		}
		if rest := routeLabel.ReplaceAllString(l, ""); strings.Contains(rest, "/") {
			t.Errorf("'/' outside a route label: %q", l)
		}
	}
}

// blockingRepo is an in-memory repository whose job count, used only by the metrics refresh, blocks
// until released (a slow or hung database).
type blockingRepo struct {
	*storage.InMemoryRepository
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (b *blockingRepo) Mem() *storage.InMemoryRepository { return b.InMemoryRepository }

func (b *blockingRepo) CountJobsByState(ctx context.Context) (map[domain.JobState]int, error) {
	b.calls.Add(1)
	select {
	case b.entered <- struct{}{}:
	default:
	}
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return b.InMemoryRepository.CountJobsByState(ctx)
}

// TestMetrics_ScrapeNeverBlocksTheAPI (ADR-0028 Section 5.2): while one scrape's database refresh
// hangs, 50 more scrapes, 50 health checks and 50 submissions all answer at once from memory; the
// repository is asked once, and a scrape storm right after the refresh asks it no more.
func TestMetrics_ScrapeNeverBlocksTheAPI(t *testing.T) {
	repo := &blockingRepo{InMemoryRepository: storage.NewInMemoryRepository(), entered: make(chan struct{}, 1), release: make(chan struct{})}
	e := newMetricsEnv(t, repo, false)
	first := make(chan string, 1)
	go func() {
		resp, err := http.Get(e.srv.URL + "/metrics")
		if err != nil {
			first <- err.Error()
			return
		}
		resp.Body.Close()
		first <- resp.Status
	}()
	select {
	case <-repo.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the first scrape never refreshed")
	}

	start := time.Now()
	var wg sync.WaitGroup
	errs := make(chan string, 150)
	for i := 0; i < 50; i++ {
		for _, c := range [][3]string{{"GET", "/metrics", ""}, {"GET", "/healthz", ""}, {"POST", "/v1/jobs", echoJob}} {
			wg.Add(1)
			go func(c [3]string) {
				defer wg.Done()
				req, _ := http.NewRequest(c[0], e.srv.URL+c[1], strings.NewReader(c[2]))
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					errs <- err.Error()
					return
				}
				resp.Body.Close()
				if resp.StatusCode >= 300 {
					errs <- c[1] + ": " + resp.Status
				}
			}(c)
		}
	}
	wg.Wait()
	elapsed := time.Since(start)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if elapsed > time.Second {
		t.Errorf("150 requests took %v while one refresh hung; they waited on it", elapsed)
	}
	if n := repo.calls.Load(); n != 1 {
		t.Errorf("repository asked %d times during the hang, want 1", n)
	}
	close(repo.release)
	if s := <-first; s != "200 OK" {
		t.Errorf("first scrape: %s", s)
	}
	for i := 0; i < 50; i++ {
		e.scrape("")
	}
	if n := repo.calls.Load(); n != 1 {
		t.Errorf("repository asked %d times by a scrape storm inside the refresh interval, want 1", n)
	}
}
