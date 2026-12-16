package worker

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
)

// ContainerReapInterval is the deadline reaper's period (ADR-0024 Section 7.6 item 2) [placeholder].
const ContainerReapInterval = 60 * time.Second

// ContainerTask builds the container task only as ADR-0025 Section 7.4 allows: the worker talks mTLS
// to the coordinator (an https URL and a loaded node certificate) and
// MINICLOUD_WORKER_CONTAINER_ENABLED is true. Otherwise it returns nil, and the worker never
// registers or advertises container. Building is not advertising: the self-check decides that
// (ADR-0024 Section 8.1). ConfigDir is left for the caller (it is created at run time).
func ContainerTask(cfg *config.WorkerConfig, nodeCert bool) *container.Task {
	if !cfg.ContainerEnabled || !strings.HasPrefix(cfg.CoordinatorURL, "https://") || !nodeCert {
		return nil
	}
	return &container.Task{Config: container.Config{
		AllowedImages: slices.Clone(cfg.ContainerImages),
		DockerPath:    cfg.DockerPath,
		DockerHost:    cfg.DockerHost,
		WorkerID:      cfg.WorkerID,
	}}
}

// startContainer runs at startup, after TLS and node registration and before worker registration.
// With the task built (ContainerTask) and the self-check passed, the task joins the registry, so the
// registration advertises it, and the deadline reaper starts; it returns a function that waits for
// the reaper (and stops it first, so it never waits for ctx). Otherwise the worker runs its in-process tasks only, as before.
func (a *Agent) startContainer(ctx context.Context, nodeReporting bool) (wait func()) {
	wait = func() {}
	// G9 (ADR-0026 Section 2.3): a stop during startup must not log a misleading container
	// self-check warning when the context is already cancelled.
	if ctx.Err() != nil {
		return wait
	}
	t := ContainerTask(a.cfg, a.nodeCert.Load() != nil)
	if t == nil {
		if a.cfg.ContainerEnabled {
			slog.Warn("MINICLOUD_WORKER_CONTAINER_ENABLED is true but the worker does not use mTLS (an https " +
				"coordinator URL and a node certificate); the container task is not built (ADR-0025 Section 7.4)")
		}
		return wait
	}
	dir, err := nodeStateDir(a.cfg)
	if err != nil {
		slog.Warn("container task not advertised: no state directory for the docker config directory", "err", err)
		return wait
	}
	// An empty directory passed as docker --config (ADR-0024 Section 6.4); the self-check refuses it
	// when it is not empty.
	t.Config.ConfigDir = filepath.Join(dir, "docker-config")
	if err := os.MkdirAll(t.Config.ConfigDir, 0o700); err != nil {
		slog.Warn("container task not advertised: docker config directory", "err", err)
		return wait
	}
	if !slices.Contains(container.AdvertisedTasks(ctx, t, nil, nodeReporting), container.TaskName) {
		return wait // AdvertisedTasks logged the failed check
	}
	a.registry.Register(t)
	slog.Info("container task enabled: self-check passed", "images", len(t.Config.AllowedImages))
	ctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			tick := a.clock.NewTimer(ContainerReapInterval)
			select {
			case <-ctx.Done():
				tick.Stop()
				return
			case <-tick.C():
				if _, err := t.ReapExpired(ctx, a.reapLease()); err != nil && ctx.Err() == nil {
					slog.Warn("container deadline reaper pass failed; retried next tick", "err", err)
				}
			}
		}
	}()
	return func() { stop(); <-done }
}

// maxLeaseSeconds is the longest lease the coordinator advertised in an assignment so far.
type maxLeaseSeconds struct{ v atomic.Int64 }

func (m *maxLeaseSeconds) note(s int) {
	for cur := m.v.Load(); int64(s) > cur && !m.v.CompareAndSwap(cur, int64(s)); cur = m.v.Load() {
	}
}

// reapLease is the lease duration the deadline reaper adds twice to a container's deadline: the
// longest lease advertised so far, at least domain.DefaultLeaseDuration, so a sibling's live attempt
// is never cut short by a reaper that has not seen an assignment yet.
func (a *Agent) reapLease() time.Duration {
	return max(domain.DefaultLeaseDuration, time.Duration(a.maxLease.v.Load())*time.Second)
}

// supportedTasks is the registration's task list: the in-process tasks, plus container only when
// startContainer registered it.
func (a *Agent) supportedTasks() []string {
	tasks := []string{"echo", "sleep", "sha256_loop"}
	if a.registry == nil {
		return tasks
	}
	if _, err := a.registry.Get(container.TaskName); err == nil {
		tasks = append(tasks, container.TaskName)
	}
	return tasks
}
