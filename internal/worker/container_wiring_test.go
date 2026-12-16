package worker_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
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

const (
	wiringImage    = "docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"
	selfCheckFails = "container self-check failed"
	notMTLS        = "the container task is not built"
)

// containerSettings turns the container task on in cfg with a docker binary that does not exist, so
// a built task always fails its self-check (no Docker is touched).
func containerSettings(t *testing.T, cfg *config.WorkerConfig, enabled bool) {
	cfg.ContainerEnabled = enabled
	cfg.DockerPath = filepath.Join(t.TempDir(), "no-docker")
	cfg.DockerHost = "unix:///nonexistent/docker.sock"
	cfg.ContainerImages = []string{wiringImage}
}

// runUntilRegistered runs the agent until worker w1 is registered, stops it, and returns the
// registered task list and the log.
func runUntilRegistered(t *testing.T, cfg *config.WorkerConfig, repo *storage.InMemoryRepository) ([]string, string) {
	t.Helper()
	logs := logCapture(t)
	reg := executor.NewRegistry()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.NewAgent(cfg, reg).Run(ctx) }()
	var tasks []string
	waitUntil(t, "registration", func() bool {
		got, err := repo.GetWorker(context.Background(), cfg.WorkerID)
		if err == nil {
			tasks = got.SupportedTasks
		}
		return err == nil
	})
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
	if _, err := reg.Get("container"); err == nil {
		t.Fatal("container joined the registry although its self-check cannot pass")
	}
	return tasks, logs()
}

// TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting (ADR-0025 Section 7.4): Run builds the
// container task (and so runs its self-check) only with mTLS (https and a node certificate) and
// MINICLOUD_WORKER_CONTAINER_ENABLED=true. The task here can never pass the self-check (no docker
// binary), so "self-check failed" in the log proves the task was built, and its absence proves it was
// not. A task that fails the self-check is neither registered nor advertised; the in-process tasks are.
func TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting(t *testing.T) {
	base := []string{"echo", "sleep", "sha256_loop"}
	t.Run("mtls_and_setting_builds", func(t *testing.T) {
		srv, repo, caFile, iss := authCoordinator(t)
		cfg, _ := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 0)
		containerSettings(t, cfg, true)
		tasks, logs := runUntilRegistered(t, cfg, repo)
		if !strings.Contains(logs, selfCheckFails) || strings.Contains(logs, notMTLS) {
			t.Fatalf("built task: want the self-check failure in the log:\n%s", logs)
		}
		if !slices.Equal(tasks, base) {
			t.Fatalf("supported tasks %v, want %v (self-check failed)", tasks, base)
		}
	})
	t.Run("mtls_setting_false_not_built", func(t *testing.T) {
		srv, repo, caFile, iss := authCoordinator(t)
		cfg, _ := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 0)
		containerSettings(t, cfg, false)
		tasks, logs := runUntilRegistered(t, cfg, repo)
		if strings.Contains(logs, selfCheckFails) || strings.Contains(logs, notMTLS) {
			t.Fatalf("setting false: the task was built or warned about:\n%s", logs)
		}
		if !slices.Equal(tasks, base) {
			t.Fatalf("supported tasks %v, want %v", tasks, base)
		}
	})
	t.Run("plain_http_setting_true_not_built", func(t *testing.T) {
		repo := storage.NewInMemoryRepository()
		svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
		srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
		t.Cleanup(srv.Close)
		cfg := &config.WorkerConfig{WorkerID: "w1", CoordinatorURL: srv.URL, TotalSlots: 1, HeartbeatInterval: time.Second}
		containerSettings(t, cfg, true)
		tasks, logs := runUntilRegistered(t, cfg, repo)
		if strings.Contains(logs, selfCheckFails) || !strings.Contains(logs, notMTLS) {
			t.Fatalf("plain http: want the not-built warning and no self-check:\n%s", logs)
		}
		if !slices.Equal(tasks, base) {
			t.Fatalf("supported tasks %v, want %v", tasks, base)
		}
	})
}

// TestWorker_RunCancelledDuringRegistrationReturnsNil (FLAKY-6): a stop that lands while the worker
// registration is in flight is a clean shutdown, as during waitApproved and the poll loop: Run returns
// nil, not the registration's "context canceled". The coordinator holds the registration open until
// the request is cancelled, so the stop always lands there.
func TestWorker_RunCancelledDuringRegistrationReturnsNil(t *testing.T) {
	entered, stop := make(chan struct{}, 1), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/workers/register" {
			select {
			case entered <- struct{}{}:
			default:
			}
			select { // held until the client gives up, or the test ends
			case <-r.Context().Done():
			case <-stop:
			}
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(stop) }) // runs before srv.Close
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- worker.NewAgent(&config.WorkerConfig{WorkerID: "w1", CoordinatorURL: srv.URL, TotalSlots: 1,
			HeartbeatInterval: time.Second}, executor.NewRegistry()).Run(ctx)
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker never sent its registration")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run stopped during registration = %v, want nil", err)
	}
}
