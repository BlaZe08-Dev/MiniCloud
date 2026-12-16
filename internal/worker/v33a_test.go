package worker_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

func TestWorker_WorkerIDLock_InRun(t *testing.T) {
	t.Run("same_id_fails_different_id_succeeds", func(t *testing.T) {
		repo := storage.NewInMemoryRepository()
		svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
		baseHandler := api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler()
		var hits atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			baseHandler.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)

		dir := filepath.Join(t.TempDir(), "state")
		cfg1 := &config.WorkerConfig{
			WorkerID:             "w-lock-1",
			CoordinatorURL:       srv.URL,
			TotalSlots:           1,
			HeartbeatInterval:    time.Hour,
			NodeReportingEnabled: true,
			NodeStateDir:         dir,
		}
		ctx1, cancel1 := context.WithCancel(context.Background())
		done1 := make(chan error, 1)
		go func() { done1 <- worker.NewAgent(cfg1, executor.NewRegistry()).Run(ctx1) }()
		t.Cleanup(func() {
			cancel1()
			if err := <-done1; err != nil {
				t.Errorf("first Run = %v", err)
			}
		})

		waitUntil(t, "first worker registered", func() bool {
			_, err := repo.GetWorker(context.Background(), "w-lock-1")
			return err == nil
		})

		// Same worker ID in the same state directory must be refused before node/worker registration.
		hits.Store(0)
		cfgDup := *cfg1
		dupCtx, dupCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer dupCancel()
		err := worker.NewAgent(&cfgDup, executor.NewRegistry()).Run(dupCtx)
		wantLock := filepath.Join(dir, "worker-w-lock-1.lock")
		if err == nil || !strings.Contains(err.Error(), "w-lock-1") || !strings.Contains(err.Error(), wantLock) {
			t.Fatalf("duplicate Run err = %v, want error naming w-lock-1 and %s", err, wantLock)
		}
		if got := hits.Load(); got != 0 {
			t.Fatalf("duplicate Run sent %d HTTP requests, want 0 (lock must run before registration)", got)
		}

		// Different worker ID in the same state directory succeeds.
		cfg2 := *cfg1
		cfg2.WorkerID = "w-lock-2"
		ctx2, cancel2 := context.WithCancel(context.Background())
		done2 := make(chan error, 1)
		go func() { done2 <- worker.NewAgent(&cfg2, executor.NewRegistry()).Run(ctx2) }()
		waitUntil(t, "second worker registered", func() bool {
			_, err := repo.GetWorker(context.Background(), "w-lock-2")
			return err == nil
		})
		cancel2()
		if err := <-done2; err != nil {
			t.Fatalf("second Run = %v", err)
		}
	})

	t.Run("plain_http_without_state_dir_does_not_lock", func(t *testing.T) {
		repo := storage.NewInMemoryRepository()
		svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
		baseHandler := api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler()
		var hits atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			baseHandler.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)

		cfg := &config.WorkerConfig{
			WorkerID:          "w-nolock",
			CoordinatorURL:    srv.URL,
			TotalSlots:        1,
			HeartbeatInterval: time.Hour,
		}
		ctx1, cancel1 := context.WithCancel(context.Background())
		done1 := make(chan error, 1)
		go func() { done1 <- worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx1) }()
		waitUntil(t, "first worker registered", func() bool {
			_, err := repo.GetWorker(context.Background(), "w-nolock")
			return err == nil
		})

		ctx2, cancel2 := context.WithCancel(context.Background())
		done2 := make(chan error, 1)
		go func() { done2 <- worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx2) }()
		t.Cleanup(func() {
			cancel1()
			cancel2()
			<-done1
			<-done2
		})
		// Give second agent a moment to start without returning a lock error.
		select {
		case err := <-done2:
			t.Fatalf("second plain-http Run exited early: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
	})

	t.Run("duplicate_refused_before_startContainer", func(t *testing.T) {
		srv, repo, caFile, iss := authCoordinator(t)
		cfg, _ := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 0)
		containerSettings(t, cfg, true)

		var hits atomic.Int64
		orig := srv.Config.Handler
		srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			orig.ServeHTTP(w, r)
		})

		ctx1, cancel1 := context.WithCancel(context.Background())
		done1 := make(chan error, 1)
		go func() { done1 <- worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx1) }()
		t.Cleanup(func() {
			cancel1()
			if err := <-done1; err != nil {
				t.Errorf("first Run = %v", err)
			}
		})
		waitUntil(t, "first mTLS worker registered", func() bool {
			_, err := repo.GetWorker(context.Background(), cfg.WorkerID)
			return err == nil
		})

		hits.Store(0)
		logs := logCapture(t)
		cfgDup := *cfg
		dupCtx, dupCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer dupCancel()
		err := worker.NewAgent(&cfgDup, executor.NewRegistry()).Run(dupCtx)
		wantLock := filepath.Join(cfg.NodeStateDir, "worker-"+cfg.WorkerID+".lock")
		if err == nil || !strings.Contains(err.Error(), cfg.WorkerID) || !strings.Contains(err.Error(), wantLock) {
			t.Fatalf("duplicate Run err = %v, want error naming %s and %s", err, cfg.WorkerID, wantLock)
		}
		if got := hits.Load(); got != 0 {
			t.Fatalf("duplicate Run sent %d HTTP requests, want 0", got)
		}
		if got := logs(); strings.Contains(got, selfCheckFails) {
			t.Fatalf("duplicate Run ran startContainer self-check before lock:\n%s", got)
		}
	})
}

func TestWorker_StateDirScopeAndError(t *testing.T) {
	t.Run("http_container_enabled_without_home_or_state_dir_runs", func(t *testing.T) {
		t.Setenv("HOME", "")
		repo := storage.NewInMemoryRepository()
		svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
		srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
		t.Cleanup(srv.Close)

		cfg := &config.WorkerConfig{
			WorkerID:          "w-http-container",
			CoordinatorURL:    srv.URL,
			TotalSlots:        1,
			HeartbeatInterval: time.Hour,
		}
		containerSettings(t, cfg, true)

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx) }()
		waitUntil(t, "http+container worker registered", func() bool {
			_, err := repo.GetWorker(context.Background(), cfg.WorkerID)
			return err == nil
		})
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
	})

	for _, tc := range []struct {
		name      string
		url       string
		reporting bool
		wantCause string
	}{
		{
			name:      "https_missing_home_names_cause_once",
			url:       "https://127.0.0.1:1",
			reporting: false,
			wantCause: "MINICLOUD_COORDINATOR_URL uses https",
		},
		{
			name:      "node_reporting_missing_home_names_cause_once",
			url:       "http://127.0.0.1:1",
			reporting: true,
			wantCause: "MINICLOUD_NODE_REPORTING_ENABLED is true",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", "")
			cfg := &config.WorkerConfig{
				WorkerID:             "w-err",
				CoordinatorURL:       tc.url,
				TotalSlots:           1,
				HeartbeatInterval:    time.Hour,
				NodeReportingEnabled: tc.reporting,
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err := worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx)
			if err == nil {
				t.Fatal("Run = nil, want error")
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.wantCause) {
				t.Fatalf("err = %q, want %q", msg, tc.wantCause)
			}
			if n := strings.Count(msg, "set MINICLOUD_NODE_STATE_DIR"); n != 1 {
				t.Fatalf("err = %q, 'set MINICLOUD_NODE_STATE_DIR' count = %d, want 1", msg, n)
			}
		})
	}
}

// TestWorker_StartNodeCancelledDuringRegistrationReturnsNil (ADR-0026 Section 2.3 / 11):
// a cancelled context during startNode gives a nil error and Run returns nil.
func TestWorker_StartNodeCancelledDuringRegistrationReturnsNil(t *testing.T) {
	entered, stop := make(chan struct{}, 1), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/nodes/register" {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-stop
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(func() { close(stop); srv.Close() })

	cfg := &config.WorkerConfig{
		WorkerID:             "w-startnode-cancel",
		CoordinatorURL:       srv.URL,
		TotalSlots:           1,
		HeartbeatInterval:    time.Hour,
		NodeReportingEnabled: true,
		NodeStateDir:         filepath.Join(t.TempDir(), "state"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx) }()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not reach /v1/nodes/register")
	}
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v, want nil on stop during startNode", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel during startNode")
	}
}

// TestWorker_G9_CancelledStartDoesNotLogSelfCheckFailure (ADR-0026 Section 2.3):
// a stop during startup must not log "container self-check failed; not advertising the container task",
// whereas a real self-check failure on a live start must log it.
func TestWorker_G9_CancelledStartDoesNotLogSelfCheckFailure(t *testing.T) {
	const wantLine = "container self-check failed; not advertising the container task"

	t.Run("cancelled_start_absent", func(t *testing.T) {
		srv, repo, caFile, iss := authCoordinator(t)
		cfg, _ := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 0)
		cfg.NodeReportingEnabled = true
		containerSettings(t, cfg, true)

		entered, stop := make(chan struct{}, 1), make(chan struct{})
		orig := srv.Config.Handler
		srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/nodes/register" {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-stop
				return
			}
			orig.ServeHTTP(w, r)
		})
		t.Cleanup(func() { close(stop) })

		logs := logCapture(t)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx) }()

		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("worker did not reach /v1/nodes/register")
		}
		cancel()

		if err := <-done; err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
		if got := logs(); strings.Contains(got, wantLine) {
			t.Fatalf("cancelled start logged %q:\n%s", wantLine, got)
		}
	})

	t.Run("real_self_check_failure_present", func(t *testing.T) {
		srv, repo, caFile, iss := authCoordinator(t)
		cfg, _ := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 0)
		containerSettings(t, cfg, true)

		_, got := runUntilRegistered(t, cfg, repo)
		if !strings.Contains(got, wantLine) {
			t.Fatalf("real self-check failure missing %q:\n%s", wantLine, got)
		}
	})
}
