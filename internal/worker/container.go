package worker

import (
	"cmp"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

// ContainerReapInterval is the deadline reaper's period (ADR-0024 Section 7.6 item 2) [placeholder].
const ContainerReapInterval = 60 * time.Second

// ContainerTask builds the container task only as ADR-0025 Section 7.4 allows: the worker talks mTLS
// to the coordinator (an https URL and a loaded node certificate) and
// MINICLOUD_WORKER_CONTAINER_ENABLED is true. Otherwise it returns nil, and the worker never
// registers or advertises container. Building is not advertising: the self-check decides that
// (ADR-0024 Section 8.1). ConfigDir is left for the caller (it is created at run time).
func ContainerTask(cfg *config.WorkerConfig, nodeCert bool) *container.Task {
	if !cfg.ContainerEnabled || !pki.AllHTTPS(cfg.CoordinatorURL) || !nodeCert {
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
// With the task built (ContainerTask) it runs the startup self-check and then the capability refresh
// (runContainer); it returns a function that stops and waits for the refresh and the deadline reaper,
// so it never waits for ctx. Otherwise the worker runs its in-process tasks only, as before.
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
	return a.runContainer(ctx, t, containerCheck(t, nodeReporting))
}

// containerCheck is runContainer's real check: the full self-check (startup reaper included) when
// full, the refresh check otherwise (ADR-0026 Section 8a.2).
func containerCheck(t *container.Task, nodeReporting bool) func(ctx context.Context, full bool) error {
	return func(ctx context.Context, full bool) error {
		if full {
			return t.SelfCheck(ctx, nodeReporting)
		}
		return t.Recheck(ctx, nodeReporting)
	}
}

// runContainer runs the startup check now, then a refresh check every recheck interval on the agent
// clock (ADR-0026 Section 8a). check(full) runs the self-check, with the startup reaper only when
// full: the first passing check of a process that has never advertised container, when no attempt of
// this process can hold a container. The first pass puts the task in the registry for good and starts
// the deadline reaper. advertised turns true after one pass and false after two consecutive failures;
// a change from the value the coordinator last accepted is reported by re-registering, retried next
// tick when that fails. The returned function stops and waits for both goroutines.
func (a *Agent) runContainer(ctx context.Context, t *container.Task, check func(ctx context.Context, full bool) error) func() {
	ctx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	registered, failures := false, 0
	pass := func() {
		err := check(ctx, !registered)
		if ctx.Err() != nil {
			return // stopped mid-check: not a result
		}
		if err != nil {
			slog.Warn("container self-check failed; not advertising the container task", "err", err)
			if failures++; failures >= 2 && a.advertised.Load() {
				a.advertised.Store(false)
				slog.Warn("container task withdrawn: self-check failed twice", "err", err)
			}
			return
		}
		failures = 0
		if !registered {
			registered = true
			a.registry.Register(t)
			wg.Go(func() { a.reapLoop(ctx, t) })
		}
		if !a.advertised.Swap(true) {
			slog.Info("container task advertised: self-check passed", "images", len(t.Config.AllowedImages))
		}
	}
	pass()
	accepted := a.advertised.Load() // Run's registration, right after this, sends it
	// cmp.Or: a config built in code (tests) has no interval; LoadWorkerConfig always sets one.
	interval := cmp.Or(a.cfg.ContainerRecheckInterval, config.DefaultContainerRecheckInterval)
	wg.Go(func() {
		for {
			tick := a.clock.NewTimer(interval)
			select {
			case <-ctx.Done():
				tick.Stop()
				return
			case <-tick.C():
			}
			pass()
			if adv := a.advertised.Load(); adv != accepted && ctx.Err() == nil {
				if err := a.register(ctx); err != nil {
					if ctx.Err() == nil {
						slog.Warn("capability change not reported; retried next tick", "err", err)
					}
					continue
				}
				accepted = adv
			}
		}
	})
	return func() { stop(); wg.Wait() }
}

// reapLoop is the deadline reaper (ADR-0024 Section 7.6 item 2): one pass every ContainerReapInterval
// until ctx ends.
func (a *Agent) reapLoop(ctx context.Context, t *container.Task) {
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

// supportedTasks is the registration's task list: the in-process tasks, plus container while
// runContainer advertises it (the registry keeps the task after a withdrawal, ADR-0026 Section 8a.5).
func (a *Agent) supportedTasks() []string {
	tasks := []string{"echo", "sleep", "sha256_loop"}
	if a.advertised.Load() {
		tasks = append(tasks, container.TaskName)
	}
	return tasks
}
