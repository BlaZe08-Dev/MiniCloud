package api_test

import (
	"context"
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
	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestAudit_V35c_SeriesAndTypes checks every non-DB series in ADR-0028 Section 5.2 against real
// /metrics output in both auth=off and auth=on modes.
func TestAudit_V35c_SeriesAndTypes(t *testing.T) {
	expectedTypes := map[string]string{
		"minicloud_build_info":                       "gauge",
		"minicloud_http_requests_total":              "counter",
		"minicloud_http_request_duration_seconds":    "histogram",
		"minicloud_auth_failures_total":              "counter",
		"minicloud_rate_limited_total":               "counter",
		"minicloud_address_limited_total":            "counter",
		"minicloud_limit_table_evictions_total":      "counter",
		"minicloud_jobs":                             "gauge",
		"minicloud_workers":                          "gauge",
		"minicloud_job_submissions_total":            "counter",
		"minicloud_attempts_finished_total":          "counter",
		"minicloud_leases_expired_total":             "counter",
		"minicloud_assignment_pass_duration_seconds": "histogram",
		"minicloud_db_ping_duration_seconds":         "gauge",
		"go_goroutines":                              "gauge",
		"go_memstats_heap_alloc_bytes":               "gauge",
		"process_start_time_seconds":                 "gauge",
	}

	off := newMetricsEnv(t, nil, false)
	on := newMetricsEnv(t, nil, true)
	prom := on.client("prom", storage.ScopeMetricsRead)

	for name, body := range map[string]string{
		"off": off.scrape(""),
		"on":  on.scrape(prom),
	} {
		for metric, wantType := range expectedTypes {
			wantLine := "# TYPE " + metric + " " + wantType + "\n"
			if !strings.Contains(body, wantLine) {
				t.Errorf("%s: missing %q", name, wantLine)
			}
		}
	}
}

// TestAudit_V35c_OddInputsNoLeaksOrGrowth probes odd HTTP methods, encoded/traversal paths,
// oversized/strange task types, worker names, and malformed/control-char tokens.
func TestAudit_V35c_OddInputsNoLeaksOrGrowth(t *testing.T) {
	on := newMetricsEnv(t, nil, true)
	subTok := on.client("sub", storage.ScopeJobsSubmit)
	promTok := on.client("prom", storage.ScopeMetricsRead)

	// Baseline scrape
	on.scrape(promTok)
	base := len(seriesLines(on.scrape(promTok)))

	oddMethods := []string{"DELETE", "PUT", "PATCH", "OPTIONS", "PROPFIND"}
	for _, m := range oddMethods {
		on.do(m, "/metrics", promTok, "")
		on.do(m, "/v1/jobs/audit_id_123", subTok, "")
	}

	strangePaths := []string{
		"/%2e%2e/etc/passwd",
		"/v1/jobs/job%2Fid_SENTINEL_A",
		"/v1/workers/w_SENTINEL_B/poll",
		"/" + strings.Repeat("a", 500),
	}
	for _, p := range strangePaths {
		on.do("GET", p, subTok, "")
	}

	// Huge and strange task types must be rejected before submission metric is recorded.
	hugeTask := strings.Repeat("x", 10000)
	on.must(on.do("POST", "/v1/jobs", subTok, `{"task_type":"`+hugeTask+`","payload":{"message":"hi"}}`), http.StatusBadRequest)
	on.must(on.do("POST", "/v1/jobs", subTok, `{"task_type":"bad\nquote\"type","payload":{"message":"hi"}}`), http.StatusBadRequest)

	// Bad tokens with strange characters
	req, _ := http.NewRequest("GET", on.srv.URL+"/v1/jobs", nil)
	req.Header.Set("Authorization", "Bearer bad_SENTINEL_TOKEN_999")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	body := on.scrape(promTok)
	for _, leak := range []string{"SENTINEL_A", "SENTINEL_B", "SENTINEL_TOKEN_999", hugeTask, "bad\\nquote", "passwd"} {
		if strings.Contains(body, leak) {
			t.Errorf("leak found in /metrics: %q", leak)
		}
	}
	// After hitting auth failures and 400/404/405 on "other" route, a second round of different IDs must not grow series.
	after1 := len(seriesLines(on.scrape(promTok)))
	on.do("GET", "/v1/jobs/job%2Fid_SENTINEL_C", subTok, "")
	on.do("PROPFIND", "/metrics", promTok, "")
	after2 := len(seriesLines(on.scrape(promTok)))
	if after2 != after1 {
		t.Errorf("series grew on second odd round: %d -> %d (base %d)", after1, after2, base)
	}
}

// TestAudit_V35c_RefreshTimeoutIsReal verifies that a hung database refresh times out at ~2s
// (metricsRefreshTimeout) rather than hanging forever.
func TestAudit_V35c_RefreshTimeoutIsReal(t *testing.T) {
	repo := &blockingRepo{
		InMemoryRepository: storage.NewInMemoryRepository(),
		entered:            make(chan struct{}, 1),
		release:            make(chan struct{}),
	}
	e := newMetricsEnv(t, repo, false)
	start := time.Now()
	r := e.must(e.do("GET", "/metrics", "", ""), http.StatusOK)
	elapsed := time.Since(start)
	if elapsed < 1800*time.Millisecond || elapsed > 3500*time.Millisecond {
		t.Errorf("hung DB scrape took %v, expected ~2s timeout", elapsed)
	}
	if !strings.Contains(r.body, "minicloud_build_info") {
		t.Errorf("expected valid metrics body after DB timeout")
	}
}

// TestAudit_V35c_PanicAndEarlyReturnCountOnce verifies that a panicking handler (caught by
// recoveryMiddleware) and early-return middleware paths are counted once in HTTP metrics.
func TestAudit_V35c_PanicAndEarlyReturnCountOnce(t *testing.T) {
	// Test early-return paths (401 auth failure, 429 rate limit)
	fixed := time.Now()
	e := newMetricsEnv(t, nil, true, api.WithRateLimiter(api.NewRateLimiter(1, 1, func() time.Time { return fixed })))
	c1 := e.client("c1", storage.ScopeJobsSubmit)
	prom := e.client("prom", storage.ScopeMetricsRead)

	e.must(e.do("POST", "/v1/jobs", c1, echoJob), http.StatusCreated)
	e.must(e.do("POST", "/v1/jobs", c1, echoJob), http.StatusTooManyRequests) // early return in HandleSubmitJob
	e.must(e.do("DELETE", "/v1/jobs", "", ""), http.StatusUnauthorized)       // no such route: early return in authMiddleware

	body := e.scrape(prom)
	if got := sample(t, body, `minicloud_http_requests_total{route="POST /v1/jobs",code="429"}`); got != "1" {
		t.Errorf("429 count = %s, want 1", got)
	}
	if got := sample(t, body, `minicloud_http_requests_total{route="other",code="401"}`); got != "1" {
		t.Errorf("401 count = %s, want 1", got)
	}

	// Test panic recovery path using a panicking repo on GET /readyz
	panicRepo := &panickingPingRepo{InMemoryRepository: storage.NewInMemoryRepository()}
	ep := newMetricsEnv(t, panicRepo, false)
	r := ep.do("GET", "/readyz", "", "")
	if r.status != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want 500", r.status)
	}
	pBody := ep.scrape("")
	if got := sample(t, pBody, `minicloud_http_requests_total{route="GET /readyz",code="500"}`); got != "1" {
		t.Errorf("panic 500 count = %s, want 1", got)
	}
}

type panickingPingRepo struct {
	*storage.InMemoryRepository
	panics atomic.Int32
}

func (p *panickingPingRepo) Mem() *storage.InMemoryRepository { return p.InMemoryRepository }
func (p *panickingPingRepo) Ping(ctx context.Context) error {
	if p.panics.Add(1) == 1 {
		panic("audit simulated panic")
	}
	return nil
}

// BenchmarkSubmitJob compares POST /v1/jobs without and with metrics enabled.
func BenchmarkSubmitJob(b *testing.B) {
	for _, withMetrics := range []bool{false, true} {
		name := "no_metrics"
		if withMetrics {
			name = "with_metrics"
		}
		b.Run(name, func(b *testing.B) {
			repo := storage.NewInMemoryRepository()
			svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
			opts := []api.Option{api.WithLocalOnly(true)}
			if withMetrics {
				reg := metrics.NewRegistry()
				svc.SetMetrics(reg)
				opts = append(opts, api.WithMetrics(reg))
			}
			srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, opts...).Handler())
			defer srv.Close()

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				resp, err := http.Post(srv.URL+"/v1/jobs", "application/json", strings.NewReader(echoJob))
				if err != nil {
					b.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusCreated {
					b.Fatalf("status %d", resp.StatusCode)
				}
			}
		})
	}
}

// BenchmarkHeartbeat compares POST /v1/workers/{id}/heartbeat without and with metrics enabled.
func BenchmarkHeartbeat(b *testing.B) {
	for _, withMetrics := range []bool{false, true} {
		name := "no_metrics"
		if withMetrics {
			name = "with_metrics"
		}
		b.Run(name, func(b *testing.B) {
			repo := storage.NewInMemoryRepository()
			svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
			opts := []api.Option{api.WithLocalOnly(true)}
			if withMetrics {
				reg := metrics.NewRegistry()
				svc.SetMetrics(reg)
				opts = append(opts, api.WithMetrics(reg))
			}
			srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, opts...).Handler())
			defer srv.Close()

			if err := svc.RegisterWorker(context.Background(), &domain.Worker{
				ID: "w_bench", Version: "v1", TotalSlots: 4, SupportedTasks: []string{"echo"},
			}); err != nil {
				b.Fatal(err)
			}

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				resp, err := http.Post(srv.URL+"/v1/workers/w_bench/heartbeat", "application/json", strings.NewReader(`{"available_slots":4}`))
				if err != nil {
					b.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					b.Fatalf("status %d", resp.StatusCode)
				}
			}
		})
	}
}

// BenchmarkMetricsScrape measures GET /metrics scrape latency.
func BenchmarkMetricsScrape(b *testing.B) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	reg := metrics.NewRegistry()
	svc.SetMetrics(reg)
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true), api.WithMetrics(reg)).Handler())
	defer srv.Close()

	// Warm the 15s cache once.
	resp, err := http.Get(srv.URL + "/metrics")
	if err != nil {
		b.Fatal(err)
	}
	resp.Body.Close()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp, err := http.Get(srv.URL + "/metrics")
		if err != nil {
			b.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b.Fatalf("status %d", resp.StatusCode)
		}
	}
}
