package review_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

type guardClock struct {
	now time.Time
}

func (c *guardClock) Now() time.Time { return c.now }

// TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs enforces ADR-0024 Section 4.4 (OD-30 C):
// before V3-2, every documented coordinator configuration rejects task_type "container" with HTTP 400
// UNKNOWN_TASK_TYPE, even when the payload and requirements are valid.
func TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs(t *testing.T) {
	const validContainerJob = `{
		"task_type": "container",
		"payload": {
			"image": "docker.io/library/busybox@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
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

	for _, cfg := range configs {
		t.Run(cfg.name, func(t *testing.T) {
			clk := &guardClock{now: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)}
			repo := storage.NewInMemoryRepository(storage.WithClock(clk))
			svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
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

			ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(cfg.localOnly)).Handler())
			defer ts.Close()

			resp, err := http.Post(ts.URL+"/v1/jobs", "application/json", strings.NewReader(validContainerJob))
			if err != nil {
				t.Fatalf("POST /v1/jobs: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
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
			if body.Error.Code != "UNKNOWN_TASK_TYPE" {
				t.Fatalf("error.code = %q, want %q (message=%q)", body.Error.Code, "UNKNOWN_TASK_TYPE", body.Error.Message)
			}
		})
	}

	// Confirm round_robin_fallback is a runtime fallback state, not a directly settable policy.
	t.Run("round_robin_fallback_not_directly_settable", func(t *testing.T) {
		svc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
		if err := svc.SetDispatchPolicy(domain.DispatchPolicyRoundRobinFallback); !errors.Is(err, domain.ErrInvalidRequest) {
			t.Fatalf("SetDispatchPolicy(%q) = %v, want ErrInvalidRequest", domain.DispatchPolicyRoundRobinFallback, err)
		}
	})
}

// TestGuard_OD30C_BinariesDoNotImportContainerPackage verifies that cmd/coordinator and cmd/worker
// do not depend on internal/executor/container (directly or transitively) before V3-2 (ADR-0024
// Section 4.4, OD-30 C).
func TestGuard_OD30C_BinariesDoNotImportContainerPackage(t *testing.T) {
	const (
		forbiddenImport = "github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
		positiveControl = "github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	)
	cmd := exec.Command("go", "list", "-deps", "./cmd/coordinator", "./cmd/worker")
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps failed: %v\n%s", err, string(out))
	}

	deps := make(map[string]bool)
	for _, line := range strings.Split(string(out), "\n") {
		pkg := strings.TrimSpace(line)
		if pkg == "" {
			continue
		}
		deps[pkg] = true
		if pkg == forbiddenImport || strings.HasPrefix(pkg, forbiddenImport+"/") {
			t.Errorf("cmd/coordinator or cmd/worker transitively depends on forbidden package %q (OD-30 C)", pkg)
		}
	}
	if !deps[positiveControl] {
		t.Fatalf("positive control failed: expected %q in go list -deps output (got %d packages)", positiveControl, len(deps))
	}
}
