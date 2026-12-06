package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// Attack 8: Locks and Part 0 on PostgreSQL.
func TestPostgresAudit_V23d2b_Attack8_Part0AndLocks(t *testing.T) {
	if os.Getenv("MINICLOUD_TEST_DATABASE_URL") == "" {
		t.Skip("skipping postgres integration test: MINICLOUD_TEST_DATABASE_URL is unset")
	}
	_, pool, _ := setupPostgresTestSchema(t)
	svc := coordinator.NewPostgresService(postgres.NewRepository(pool), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), time.Hour)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512}, time.Minute, time.Hour)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	defer ts.Close()

	// Concurrent workload: submit, job reads, settings writers, poll, renew, decline, commit, cancel.
	dur := 2 * time.Second
	if os.Getenv("MINICLOUD_AUDIT_60S") == "1" {
		dur = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()

	// Deadlock watchdog.
	var lastProgress atomic.Int64
	lastProgress.Store(time.Now().UnixNano())
	watchdogDone := make(chan struct{})
	go func() {
		defer close(watchdogDone)
		tk := time.NewTicker(200 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				if time.Since(time.Unix(0, lastProgress.Load())) > 5*time.Second {
					t.Errorf("deadlock watchdog: no progress for 5s")
					cancel()
					return
				}
			}
		}
	}()

	var wg sync.WaitGroup
	// Submitter + job reader.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			resp, err := http.Post(ts.URL+"/v1/jobs", "application/json", strings.NewReader(`{"task_type":"echo","payload":{"message":"a8"}}`))
			if err == nil {
				var j struct {
					ID string `json:"id"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&j)
				resp.Body.Close()
				if j.ID != "" {
					if g, gerr := http.Get(ts.URL + "/v1/jobs/" + j.ID); gerr == nil {
						g.Body.Close()
					}
				}
				lastProgress.Store(time.Now().UnixNano())
			}
		}
	}()

	// Settings writer.
	wg.Add(1)
	go func() {
		defer wg.Done()
		n := 2
		for ctx.Err() == nil {
			_ = svc.SetDefaultMaxAttempts(n)
			n = 2 + (n-1)%3
			lastProgress.Store(time.Now().UnixNano())
			time.Sleep(5 * time.Millisecond)
		}
	}()

	// Poller + cancel/commit.
	_, _ = http.Post(ts.URL+"/v1/workers/register", "application/json", strings.NewReader(`{"id":"w-a8","total_slots":4,"supported_tasks":["echo"]}`))
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			resp, err := http.Post(ts.URL+"/v1/workers/w-a8/poll", "application/json", nil)
			if err == nil {
				var p struct {
					Assignment *coordinator.WorkAssignment `json:"assignment"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&p)
				resp.Body.Close()
				if p.Assignment != nil {
					a := p.Assignment
					_, _ = http.Post(fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/renew", ts.URL, a.JobID, a.AttemptID),
						"application/json", strings.NewReader(fmt.Sprintf(`{"worker_id":"w-a8","lease_token":%q}`, a.LeaseToken)))
					_, _ = http.Post(fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/result", ts.URL, a.JobID, a.AttemptID),
						"application/json", strings.NewReader(fmt.Sprintf(`{"worker_id":"w-a8","lease_token":%q,"exit_code":0,"output":"ok"}`, a.LeaseToken)))
				}
				lastProgress.Store(time.Now().UnixNano())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	wg.Wait()
	<-watchdogDone
}

// Attack 9: Two workers, one node, same instant.
func TestPostgresAudit_V23d2b_Attack9_TwoWorkersOneNodeSameInstant(t *testing.T) {
	if os.Getenv("MINICLOUD_TEST_DATABASE_URL") == "" {
		t.Skip("skipping postgres integration test: MINICLOUD_TEST_DATABASE_URL is unset")
	}
	iters := 3
	if os.Getenv("MINICLOUD_AUDIT_200") == "1" {
		iters = 200
	}
	overcommitted := 0
	for iter := 0; iter < iters; iter++ {
		func() {
			_, pool, _ := setupPostgresTestSchema(t)
			defer pool.Close()
			reg := executor.NewRegistry()
			var active, maxActive atomic.Int64
			reg.Register(&pgBlockTask{onExec: func() {
				cur := active.Add(1)
				for {
					old := maxActive.Load()
					if cur <= old || maxActive.CompareAndSwap(old, cur) {
						break
					}
				}
				time.Sleep(50 * time.Millisecond)
				active.Add(-1)
			}})
			svc := coordinator.NewPostgresService(postgres.NewRepository(pool), scheduler.NewRoundRobinScheduler(), reg, time.Hour)
			svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512}, 10*time.Minute, time.Hour)
			ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
			defer ts.Close()
			h := &wdHTTP{t: t, url: ts.URL}

			dir := filepath.Join(t.TempDir(), "shared-node")
			// 1500 MiB available - 512 MiB reserve = 988 MiB usable. Two jobs of 600 MiB each exceed it (1200 > 988).
			stop1 := wdStartBlockAgent(t, ts.URL, "w1", dir, reg, newWDProbe(wdBytes(1500)), newWDProbe(wdBytes(1500)))
			defer stop1()
			stop2 := wdStartBlockAgent(t, ts.URL, "w2", dir, reg, newWDProbe(wdBytes(1500)), newWDProbe(wdBytes(1500)))
			defer stop2()
			n1 := h.waitWorkerNode("w1")
			h.waitTelemetry(n1)

			j1 := h.must(201, "POST", "/v1/jobs", `{"task_type":"sleep","payload":{},"requirements":{"memory_mb":600}}`)["id"].(string)
			j2 := h.must(201, "POST", "/v1/jobs", `{"task_type":"sleep","payload":{},"requirements":{"memory_mb":600}}`)["id"].(string)

			nrWait(t, "both jobs finish sequentially", func() bool {
				s1 := h.must(200, "GET", "/v1/jobs/"+j1, "")["state"]
				s2 := h.must(200, "GET", "/v1/jobs/"+j2, "")["state"]
				return s1 == "SUCCEEDED" && s2 == "SUCCEEDED"
			})
			if maxActive.Load() > 1 {
				overcommitted++
			}
		}()
	}
	t.Logf("Attack 9 (%d iters): overcommitted=%d (maxActive>1)", iters, overcommitted)
	if overcommitted > 0 {
		t.Fatalf("Attack 9: %d/%d iterations ran both 600 MiB jobs concurrently on 988 MiB usable", overcommitted, iters)
	}
}

type pgBlockTask struct{ onExec func() }

func (p *pgBlockTask) Name() string            { return "sleep" }
func (p *pgBlockTask) Validate(_ []byte) error { return nil }
func (p *pgBlockTask) Execute(context.Context, []byte) (string, error) {
	p.onExec()
	return "ok", nil
}

func wdStartBlockAgent(t *testing.T, url, id, stateDir string, reg *executor.Registry, nodeProbe, checkProbe platform.Probe) func() {
	t.Helper()
	cfg := &config.WorkerConfig{WorkerID: id, CoordinatorURL: url, TotalSlots: 1, HeartbeatInterval: 200 * time.Millisecond,
		NodeReportingEnabled: true, NodeStateDir: stateDir}
	a := worker.NewAgent(cfg, reg)
	var mu sync.Mutex
	calls := 0
	a.SetProbeFactory(func(string) platform.Probe {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			return nodeProbe
		}
		return checkProbe
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}

// Attack 10: Real Linux probe (platform.NewProbe) against PostgreSQL coordinator.
func TestPostgresAudit_V23d2b_Attack10_RealLinuxProbe(t *testing.T) {
	if os.Getenv("MINICLOUD_TEST_DATABASE_URL") == "" {
		t.Skip("skipping postgres integration test: MINICLOUD_TEST_DATABASE_URL is unset")
	}
	_, pool, _ := setupPostgresTestSchema(t)
	svc := coordinator.NewPostgresService(postgres.NewRepository(pool), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), time.Hour)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 64}, 10*time.Minute, time.Hour)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	defer ts.Close()
	h := &wdHTTP{t: t, url: ts.URL}

	reg := executor.NewRegistry()
	reg.Register(&executor.EchoTask{})
	dir := filepath.Join(t.TempDir(), "real-node")
	cfg := &config.WorkerConfig{
		WorkerID:             "w-real",
		CoordinatorURL:       ts.URL,
		TotalSlots:           1,
		HeartbeatInterval:    200 * time.Millisecond,
		NodeReportingEnabled: true,
		NodeStateDir:         dir,
	}
	a := worker.NewAgent(cfg, reg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	nodeID := h.waitWorkerNode("w-real")
	h.waitTelemetry(nodeID)

	// Verify checks_resources=true in /v1/workers.
	workersResp := h.must(200, "GET", "/v1/workers", "")["workers"].([]any)
	w0 := workersResp[0].(map[string]any)
	if w0["checks_resources"] != true {
		t.Fatalf("checks_resources=%v, want true", w0["checks_resources"])
	}

	// Small job (1 MiB) runs to SUCCEEDED with real platform.NewProbe.
	jid := h.must(201, "POST", "/v1/jobs", `{"task_type":"echo","payload":{"message":"real-probe"},"requirements":{"memory_mb":1}}`)["id"].(string)
	nrWait(t, "small job succeeds", func() bool {
		return h.must(200, "GET", "/v1/jobs/"+jid, "")["state"] == "SUCCEEDED"
	})

	// Check real /proc/meminfo MemAvailable vs real platform.NewProbe decline log on an above-MemAvailable demand.
	memAvailMiB := readProcMemAvailableMiB(t)
	var logBuf bytes.Buffer
	var logMu sync.Mutex
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&pgSyncWriter{mu: &logMu, w: &logBuf}, nil)))
	defer slog.SetDefault(prev)

	var polledOnce atomic.Bool
	fakeDeclined := atomic.Bool{}
	overDemand := memAvailMiB + 512
	fakeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/nodes/register"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"telemetry_interval_ms":10000}`))
		case strings.HasSuffix(r.URL.Path, "/poll"):
			if polledOnce.CompareAndSwap(false, true) {
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"assignment": map[string]any{
						"job_id": "j-over", "attempt_id": "a-over", "attempt_no": 1,
						"lease_token": "tok", "task_type": "echo", "payload": map[string]string{"message": "x"},
						"timeout_seconds": 10,
						"requirements":    map[string]any{"memory_mb": overDemand},
						"resource_check":  map[string]any{"memory_reserve_mb": 64, "telemetry_interval_ms": 10000},
					},
				})
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/decline"):
			fakeDeclined.Store(true)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer fakeSrv.Close()

	a2 := worker.NewAgent(&config.WorkerConfig{
		WorkerID: "w-real-2", CoordinatorURL: fakeSrv.URL, TotalSlots: 1,
		HeartbeatInterval: time.Hour, NodeReportingEnabled: true, NodeStateDir: filepath.Join(t.TempDir(), "real-node-2"),
	}, reg)
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan error, 1)
	go func() { done2 <- a2.Run(ctx2) }()
	nrWait(t, "real probe declines over-demand", fakeDeclined.Load)
	cancel2()
	<-done2
	logMu.Lock()
	logs := logBuf.String()
	logMu.Unlock()
	if !strings.Contains(logs, `"reason":"memory"`) {
		t.Fatalf("expected reason=memory in decline log, got:\n%s", logs)
	}
	t.Logf("Attack 10: /proc/meminfo MemAvailable=%d MiB; decline log=%s", memAvailMiB, strings.TrimSpace(logs))
}

type pgSyncWriter struct {
	mu *sync.Mutex
	w  *bytes.Buffer
}

func (s *pgSyncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func readProcMemAvailableMiB(t *testing.T) int64 {
	t.Helper()
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		t.Skipf("cannot read /proc/meminfo: %v", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "MemAvailable:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, err := strconv.ParseInt(fields[1], 10, 64)
				if err == nil {
					return kb / 1024
				}
			}
		}
	}
	t.Skip("MemAvailable not found in /proc/meminfo")
	return 0
}
