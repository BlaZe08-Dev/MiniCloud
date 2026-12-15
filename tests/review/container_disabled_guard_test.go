package review_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// guardImage is the allowlisted image of every registry built here (a well-formed digest).
const guardImage = "docker.io/library/busybox@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type guardClock struct {
	now time.Time
}

func (c *guardClock) Now() time.Time { return c.now }

// TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs enforces ADR-0024 Section 4.4 (OD-30 C)
// as ADR-0025 Section 7.4 keeps it: every coordinator configuration in MINICLOUD_AUTH_MODE=off (with
// the container setting false, and with it true, which config refuses at startup but the registry
// ignores anyway), and every one in on with the container setting false, rejects task_type
// "container" with HTTP 400 UNKNOWN_TASK_TYPE, even for a valid payload and requirements and, in on,
// for a client that holds container:submit. The registry is built as cmd/coordinator builds it
// (coordinator.NewTaskRegistry). Positive control: on with the setting true accepts the same request.
func TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs(t *testing.T) {
	const validContainerJob = `{
		"task_type": "container",
		"payload": {
			"image": "` + guardImage + `",
			"command": ["sh", "-c", "echo hello"],
			"env": {"GREETING": "hello"},
			"limits": {"cpus_milli": 1000, "pids": 256, "tmpfs_mb": 16}
		},
		"requirements": {"memory_mb": 256},
		"timeout_seconds": 60,
		"max_attempts": 1
	}`

	memHeadroom := domain.MemoryHeadroom{
		Configured:       true,
		ReservePercent:   10,
		MinFreeReserveMB: 256,
	}

	configs := []struct {
		name           string
		policy         string
		fallbackActive bool
		admission      bool
		localOnly      bool
	}{
		{name: "default_fifo_pull_admission_off", policy: "", admission: false, localOnly: true},
		{name: "default_fifo_pull_admission_on", policy: "", admission: true, localOnly: true},
		{name: "explicit_fifo_pull_admission_off", policy: domain.DispatchPolicyFifoPull, admission: false, localOnly: true},
		{name: "explicit_fifo_pull_admission_on", policy: domain.DispatchPolicyFifoPull, admission: true, localOnly: true},
		{name: "explicit_fifo_pull_admission_on_local_only_false", policy: domain.DispatchPolicyFifoPull, admission: true, localOnly: false},
		{name: "fifo_pull_admission_off_local_only_false", policy: domain.DispatchPolicyFifoPull, admission: false, localOnly: false},
		{name: "round_robin_admission_off", policy: domain.DispatchPolicyRoundRobin, admission: false, localOnly: true},
		{name: "round_robin_admission_on", policy: domain.DispatchPolicyRoundRobin, admission: true, localOnly: true},
		{name: "round_robin_admission_off_local_only_false", policy: domain.DispatchPolicyRoundRobin, admission: false, localOnly: false},
		{name: "round_robin_admission_on_local_only_false", policy: domain.DispatchPolicyRoundRobin, admission: true, localOnly: false},
		{name: "round_robin_fallback_admission_off", policy: domain.DispatchPolicyRoundRobin, fallbackActive: true, admission: false, localOnly: true},
		{name: "round_robin_fallback_admission_on", policy: domain.DispatchPolicyRoundRobin, fallbackActive: true, admission: true, localOnly: true},
		{name: "round_robin_fallback_admission_on_local_only_false", policy: domain.DispatchPolicyRoundRobin, fallbackActive: true, admission: true, localOnly: false},
	}

	modes := []struct {
		name            string
		authOn, enabled bool
		wantStatus      int
		wantCode        string
		positiveControl bool
	}{
		{"off_setting_false", false, false, http.StatusBadRequest, "UNKNOWN_TASK_TYPE", false},
		{"off_setting_true", false, true, http.StatusBadRequest, "UNKNOWN_TASK_TYPE", false},
		{"on_setting_false", true, false, http.StatusBadRequest, "UNKNOWN_TASK_TYPE", false},
		{"on_setting_true_positive_control", true, true, http.StatusCreated, "", true},
	}

	for _, mode := range modes {
		for _, cfg := range configs {
			if !cfg.admission && mode.positiveControl {
				continue // container jobs need memory_mb, which needs the memory settings (ADR-0024 Section 4.3)
			}
			t.Run(mode.name+"/"+cfg.name, func(t *testing.T) {
				clk := &guardClock{now: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)}
				repo := storage.NewInMemoryRepository(storage.WithClock(clk))
				reg := coordinator.NewTaskRegistry(mode.authOn, mode.enabled, []string{guardImage})
				svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), reg, 10*time.Second)
				svc.SetClock(clk)
				if cfg.policy != "" {
					if err := svc.SetDispatchPolicy(cfg.policy); err != nil {
						t.Fatalf("SetDispatchPolicy(%q): %v", cfg.policy, err)
					}
				}
				if cfg.fallbackActive {
					// Advance past default FallbackAge with no assignment pass so round_robin is in fallback state.
					clk.now = clk.now.Add(10 * time.Minute)
				}
				if cfg.admission {
					svc.SetPlacementSettings(memHeadroom, time.Minute, time.Hour)
				}

				opts := []api.Option{api.WithLocalOnly(cfg.localOnly)}
				if mode.authOn {
					opts = append(opts, api.WithAuth(repo))
				}
				ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, opts...).Handler())
				defer ts.Close()

				for _, scopes := range guardScopes(mode.authOn) {
					req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/jobs", strings.NewReader(validContainerJob))
					if mode.authOn {
						req.Header.Set("Authorization", "Bearer "+guardToken(t, repo, scopes))
					}
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						t.Fatalf("POST /v1/jobs: %v", err)
					}
					checkGuardResponse(t, resp, scopes, mode.wantStatus, mode.wantCode)
				}
			})
		}
	}

	// Confirm round_robin_fallback is a runtime fallback state, not a directly settable policy.
	t.Run("round_robin_fallback_not_directly_settable", func(t *testing.T) {
		svc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
		if err := svc.SetDispatchPolicy(domain.DispatchPolicyRoundRobinFallback); !errors.Is(err, domain.ErrInvalidRequest) {
			t.Fatalf("SetDispatchPolicy(%q) = %v, want ErrInvalidRequest", domain.DispatchPolicyRoundRobinFallback, err)
		}
	})
}

// guardScopes are the clients each request is sent as: none in off; in on, the clients the setting
// must not help, all able to submit containers if the task were registered.
func guardScopes(authOn bool) [][]string {
	if !authOn {
		return [][]string{nil}
	}
	return [][]string{{storage.ScopeJobsSubmit, storage.ScopeContainerSubmit}, {storage.ScopeAdmin}}
}

// guardToken creates a client with scopes and returns a raw token for it.
func guardToken(t *testing.T, repo *storage.InMemoryRepository, scopes []string) string {
	t.Helper()
	id, _ := storage.NewAuthID("cl")
	if err := repo.CreateClient(context.Background(), &storage.APIClient{ID: id, Name: id, Scopes: scopes}); err != nil {
		t.Fatal(err)
	}
	raw, hash, _ := storage.NewAPIToken()
	tokID, _ := storage.NewAuthID("tok")
	if err := repo.CreateToken(context.Background(), id, &storage.APIToken{ID: tokID, Hash: hash}, time.Hour); err != nil {
		t.Fatal(err)
	}
	return raw
}

func checkGuardResponse(t *testing.T, resp *http.Response, scopes []string, wantStatus int, wantCode string) {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		t.Fatalf("scopes %v: status = %d, want %d", scopes, resp.StatusCode, wantStatus)
	}
	if wantCode == "" {
		return
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if body.Error.Code != wantCode {
		t.Fatalf("scopes %v: error.code = %q, want %q (message=%q)", scopes, body.Error.Code, wantCode, body.Error.Message)
	}
}

// TestGuard_OD30C_WorkerBuildsContainerTaskOnlyWithMTLSAndSetting replaces
// TestGuard_OD30C_BinariesDoNotImportContainerPackage (ADR-0025 Section 7.4, AM-4): cmd/worker now
// imports the container package to build the task, so the guard is on the decision itself. The
// worker builds the task (worker.ContainerTask, the only builder; Agent.Run calls it) only with
// MINICLOUD_WORKER_CONTAINER_ENABLED=true AND mTLS (an https coordinator URL AND a loaded node
// certificate). Every other combination returns nil. Positive control: all three give a task that
// carries the worker's settings.
func TestGuard_OD30C_WorkerBuildsContainerTaskOnlyWithMTLSAndSetting(t *testing.T) {
	built := 0
	for _, enabled := range []bool{false, true} {
		for _, url := range []string{"http://127.0.0.1:8080", "https://127.0.0.1:8443", "HTTPS://127.0.0.1:8443", "", "127.0.0.1:8443", "httpss://x"} {
			for _, nodeCert := range []bool{false, true} {
				cfg := &config.WorkerConfig{
					WorkerID: "w1", CoordinatorURL: url, ContainerEnabled: enabled,
					DockerPath: "/usr/bin/docker", DockerHost: "unix:///run/user/997/docker.sock", ContainerImages: []string{guardImage},
				}
				task := worker.ContainerTask(cfg, nodeCert)
				want := enabled && nodeCert && url == "https://127.0.0.1:8443"
				if (task != nil) != want {
					t.Errorf("enabled=%v url=%q nodeCert=%v: built=%v, want %v", enabled, url, nodeCert, task != nil, want)
				}
				if task == nil {
					continue
				}
				built++
				c := task.Config
				if c.DockerPath != cfg.DockerPath || c.DockerHost != cfg.DockerHost || c.WorkerID != "w1" ||
					len(c.AllowedImages) != 1 || c.AllowedImages[0] != guardImage || c.TestRun != "" {
					t.Errorf("built task config %+v does not carry the worker settings", c)
				}
			}
		}
	}
	if built != 1 {
		t.Fatalf("positive control: built %d tasks over the matrix, want exactly 1", built)
	}
}
