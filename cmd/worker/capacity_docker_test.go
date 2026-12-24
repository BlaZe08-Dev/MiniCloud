//go:build docker

package main

// R-15 real-Docker capacity test: a real cmd/worker process (auth on, mTLS, throwaway CA, rootless
// mcworker daemon) with more free worker slots (5) than memory allows (K = 2 container jobs).
//
// How memory is limited (and why): the test overrides the node's reported MemoryTotalBytes and
// MemoryAvailableBytes at the coordinator repository boundary (capRepo) while keeping the real
// coordinator setting MinFreeReserveMB = 64. An earlier revision used live host /proc/meminfo with
// MinFreeReserveMB = avail - 455 MiB; it passed 5/5 standalone runs but failed in make test-docker
// when desktop MemAvailable rose by +129 MiB mid-run (455 -> 584 MiB, allowing 3 * 176 = 528 MiB).
// Fixing node telemetry in capRepo makes the test deterministic and immune to desktop memory jitter
// while still exercising the full real coordinator, API, mTLS, cmd/worker process, and rootless
// Docker execution path.
//
// How ContainerOverheadMB (48) is accounted for (ADR-0023 Section 7.5, V3-1f):
//   - Each container job requests requirements.memory_mb = 128 MiB (<= 128 MiB).
//   - With ContainerOverheadMB = 48 MiB, each job's host footprint is 128 + 48 = 176 MiB.
//   - Limited sets node memory to 64 (reserve) + 2 * 176 = 416 MiB (offer = 352 MiB).
//     Coordinator admission (domain.Admit) checks 128 MiB without overhead:
//       2 * 128 = 256 <= 352 (fits K = 2)
//       3 * 128 = 384 >  352 (blocks 3rd; waits in QUEUED with 0 attempts)
//     And with overhead, 2 * 176 = 352 <= 352 < 3 * 176 = 528.
//   - If a worker ever declines a claimed attempt for memory, DeclineAttempt transitions the job
//     RUNNING -> QUEUED, marks the attempt DECLINED ("declined: memory"), does NOT consume a retry
//     (domain.UsedAttempts = attemptNo - declined), and sets a per-job node cooldown.
//     Here coordinator admission itself blocks jobs 3..5, so waiting jobs use 0 attempts and 0 declines.
//   - Note: worker-side ContainerOverheadMB = 48 is separately guarded deterministically with fake
//     probes by TestWorker_Check_ContainerOverhead (internal/worker/resource_check_overhead_test.go)
//     and TestDocker_Overhead_FinalCheck (internal/worker/docker_lifecycle_test.go).
//   - Control sets node memory to 64 + 5 * 176 + 128 = 1072 MiB (offer = 1008 MiB), so all 5 jobs
//     are admitted and run concurrently in Docker (> K = 2).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

const (
	capK           = 2
	capNumJobs     = 5
	capWorkerSlots = 5
	capJobMemMB    = 128
	capReserveMB   = 64
	capHoldSeconds = 5
	capTelInterval = 6 * time.Second
	capDeclineCool = 12 * time.Second // >= 2 * capTelInterval and >= domain.MinDeclineCooldown (10s)
)

// capRepo wraps InMemoryRepository to report a fixed MemoryTotalBytes and MemoryAvailableBytes for
// the registered node so host desktop memory jitter cannot cause flaky capacity bounds.
type capRepo struct {
	*storage.InMemoryRepository
	memBytes int64
}

func (r *capRepo) RegisterNode(ctx context.Context, reg domain.NodeRegistration, limit domain.HardwareChangePolicy, telemetryInterval time.Duration) (*domain.NodeRegistrationResult, error) {
	v := r.memBytes
	reg.Hardware.MemoryTotalBytes = &v
	return r.InMemoryRepository.RegisterNode(ctx, reg, limit, telemetryInterval)
}

func (r *capRepo) RecordNodeTelemetry(ctx context.Context, nodeID string, report domain.NodeTelemetryReport, telemetryInterval time.Duration) error {
	v := r.memBytes
	report.MemoryAvailableBytes = &v
	return r.InMemoryRepository.RecordNodeTelemetry(ctx, nodeID, report, telemetryInterval)
}

type capAttempt struct {
	ID         string     `json:"id"`
	AttemptNo  int        `json:"attempt_no"`
	State      string     `json:"state"`
	WorkerID   string     `json:"worker_id"`
	ExitCode   int        `json:"exit_code"`
	Error      string     `json:"error"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

type capSampleResult struct {
	samples             int
	maxRunning          int
	maxRunningNames     []string
	overCapAt           time.Time
	overCapNames        []string
	sawQueuedWhileAtCap bool
	queuedWhileAtCap    int
	sampleErr           error
}

// TestDocker_E2E_MemoryCapacity verifies aggregate container capacity under real Docker (R-15):
//   - Limited: node memory fits exactly K = 2 container jobs (counting ContainerOverheadMB = 48) on
//     a 5-slot worker; N = 5 jobs run at most 2 at once in Docker, waiting jobs stay QUEUED with 0
//     attempts consumed, all 5 end SUCCEEDED with no OOM, and no container remains.
//   - Control: the same 5 jobs on the same 5-slot worker with ample memory run more than K = 2
//     containers at once.
func TestDocker_E2E_MemoryCapacity(t *testing.T) {
	t.Run("Limited", func(t *testing.T) {
		runMemoryCapacityCase(t, true)
	})
	t.Run("Control", func(t *testing.T) {
		runMemoryCapacityCase(t, false)
	})
}

func runMemoryCapacityCase(t *testing.T, limited bool) {
	t.Helper()
	if left := e2eLeft(false); left != "" {
		t.Fatalf("leftover containers before subtest: %q", left)
	}
	if container.ContainerOverheadMB != 48 {
		t.Fatalf("ContainerOverheadMB = %d, expected 48 (update capacity math if changed)", container.ContainerOverheadMB)
	}

	workerDemandMB := int64(capJobMemMB + container.ContainerOverheadMB) // 176 MiB
	var nodeMemMB int64
	if limited {
		nodeMemMB = capReserveMB + capK*workerDemandMB // 64 + 352 = 416 MiB (offer = 352 MiB)
	} else {
		nodeMemMB = capReserveMB + int64(capNumJobs)*workerDemandMB + 128 // 64 + 880 + 128 = 1072 MiB
	}

	repo := &capRepo{
		InMemoryRepository: storage.NewInMemoryRepository(),
		memBytes:           nodeMemMB * domain.MiB,
	}
	e := newE2EEnvWithRepo(t, repo.InMemoryRepository, repo)
	e.slots = capWorkerSlots
	if err := e.svc.SetNodeTelemetryInterval(capTelInterval); err != nil {
		t.Fatalf("SetNodeTelemetryInterval: %v", err)
	}
	headroom := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: capReserveMB}
	e.svc.SetPlacementSettings(headroom, capDeclineCool, time.Hour)
	e.enrollAndApprove()
	wk, out := e.startWorker()
	defer func() {
		if wk.ProcessState == nil {
			_ = wk.Process.Kill()
			_ = wk.Wait()
		}
	}()

	ctx := context.Background()
	w, err := e.repo.GetWorker(ctx, e2eWorkerID)
	if err != nil {
		t.Fatalf("GetWorker: %v", err)
	}
	if w.TotalSlots != capWorkerSlots || w.TotalSlots <= capK {
		t.Fatalf("worker TotalSlots = %d, want %d (> K=%d)", w.TotalSlots, capWorkerSlots, capK)
	}
	t.Logf("worker %s registered with TotalSlots=%d (> K=%d)", e2eWorkerID, w.TotalSlots, capK)

	// Wait for the worker's first telemetry report so admission has a fresh sample (rule 5).
	var node *domain.NodeView
	waitFor(t, time.Minute, "node hardware and telemetry", out, func() bool {
		nodes, err := e.repo.ListNodes(ctx, "", 10)
		if err != nil || len(nodes) != 1 {
			return false
		}
		n := nodes[0]
		if n.Hardware == nil || n.Hardware.MemoryTotalBytes == nil ||
			n.Telemetry == nil || n.Telemetry.MemoryAvailableBytes == nil || n.Telemetry.Stale {
			return false
		}
		node = n
		return true
	})

	totalMiB := domain.FloorMiB(*node.Hardware.MemoryTotalBytes)
	availMiB := domain.FloorMiB(*node.Telemetry.MemoryAvailableBytes)
	gotReserve := headroom.ReserveMB(*node.Hardware.MemoryTotalBytes)
	offerMiB := availMiB - gotReserve
	if totalMiB != nodeMemMB || availMiB != nodeMemMB || gotReserve != capReserveMB {
		t.Fatalf("node memory mismatch: total=%d avail=%d reserve=%d, want %d/%d/%d",
			totalMiB, availMiB, gotReserve, nodeMemMB, nodeMemMB, capReserveMB)
	}
	if limited {
		if offerMiB/capJobMemMB != capK || offerMiB/workerDemandMB != capK {
			t.Fatalf("offer=%d MiB does not fit exactly K=%d jobs (coord demand=%d -> %d, worker demand=%d -> %d)",
				offerMiB, capK, capJobMemMB, offerMiB/capJobMemMB, workerDemandMB, offerMiB/workerDemandMB)
		}
		t.Logf("LIMITED: total=%d MiB avail=%d MiB reserve=%d MiB offer=%d MiB (fits %d*%d=%d and %d*%d=%d; blocks %d*%d=%d and %d*%d=%d)",
			totalMiB, availMiB, gotReserve, offerMiB,
			capK, capJobMemMB, capK*capJobMemMB,
			capK, workerDemandMB, capK*workerDemandMB,
			capK+1, capJobMemMB, (capK+1)*capJobMemMB,
			capK+1, workerDemandMB, (capK+1)*workerDemandMB)
	} else {
		if offerMiB < int64(capNumJobs)*workerDemandMB {
			t.Fatalf("control offer %d MiB too small for %d jobs of %d MiB", offerMiB, capNumJobs, workerDemandMB)
		}
		t.Logf("CONTROL: total=%d MiB avail=%d MiB reserve=%d MiB offer=%d MiB (fits %d jobs of %d MiB)",
			totalMiB, availMiB, gotReserve, offerMiB, capNumJobs, workerDemandMB)
	}

	tok := e.token("cap", storage.ScopeJobsSubmit, storage.ScopeJobsRead, storage.ScopeContainerSubmit)
	jobBody := fmt.Sprintf(
		`{"task_type":"container","payload":{"image":%q,"command":["sleep","%d"]},"requirements":{"memory_mb":%d},"timeout_seconds":60,"max_attempts":1}`,
		e2eImage, capHoldSeconds, capJobMemMB,
	)

	var (
		mu       sync.Mutex
		jobIDs   []string
		stopCh   = make(chan struct{})
		doneCh   = make(chan capSampleResult, 1)
		client   = e.client
		baseURL  = e.url
		authHead = "Bearer " + tok
	)
	getJobState := func(id string) (string, error) {
		req, err := http.NewRequest(http.MethodGet, baseURL+"/v1/jobs/"+id, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", authHead)
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return "", err
		}
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("GET /v1/jobs/%s: %d %s", id, resp.StatusCode, b)
		}
		var m struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(b, &m); err != nil {
			return "", err
		}
		return m.State, nil
	}

	// Start Docker sampling before submitting any job so no transient peak is missed.
	go func() {
		var res capSampleResult
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			names := strings.Fields(e2eLeft(true))
			res.samples++
			if len(names) > res.maxRunning {
				res.maxRunning = len(names)
				res.maxRunningNames = slices.Clone(names)
			}
			if limited && len(names) > capK && res.overCapAt.IsZero() {
				res.overCapAt = time.Now()
				res.overCapNames = slices.Clone(names)
			}
			if limited && len(names) == capK && !res.sawQueuedWhileAtCap {
				mu.Lock()
				ids := slices.Clone(jobIDs)
				mu.Unlock()
				if len(ids) == capNumJobs {
					queued := 0
					for _, id := range ids {
						st, err := getJobState(id)
						if err != nil {
							res.sampleErr = err
							break
						}
						if st == string(domain.StateQueued) {
							queued++
						}
					}
					if queued > 0 {
						res.sawQueuedWhileAtCap = true
						res.queuedWhileAtCap = queued
					}
				}
			}
			select {
			case <-stopCh:
				doneCh <- res
				return
			case <-tick.C:
			}
		}
	}()

	for i := 0; i < capNumJobs; i++ {
		st, body := e.do(http.MethodPost, "/v1/jobs", tok, jobBody)
		if st != http.StatusCreated {
			close(stopCh)
			<-doneCh
			t.Fatalf("submit job %d: %d %s", i+1, st, body)
		}
		var sub struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(body), &sub); err != nil || sub.ID == "" {
			close(stopCh)
			<-doneCh
			t.Fatalf("decode submit response %d: %q (%v)", i+1, body, err)
		}
		mu.Lock()
		jobIDs = append(jobIDs, sub.ID)
		mu.Unlock()
	}
	t.Logf("submitted %d jobs: %v", len(jobIDs), jobIDs)

	waitFor(t, 3*time.Minute, fmt.Sprintf("all %d jobs terminal", capNumJobs), out, func() bool {
		for _, id := range jobIDs {
			s, _ := e.job(tok, id)["state"].(string)
			if s == string(domain.StateFailed) || s == string(domain.StateCancelled) {
				close(stopCh)
				<-doneCh
				t.Fatalf("job %s ended %s: %v\nworker output:\n%s", id, s, e.job(tok, id), out.String())
			}
			if s != string(domain.StateSucceeded) {
				return false
			}
		}
		return true
	})

	close(stopCh)
	res := <-doneCh
	if res.sampleErr != nil {
		t.Fatalf("sampler error: %v", res.sampleErr)
	}

	var (
		totalDeclines int
		succeeded     []capAttempt
	)
	for _, id := range jobIDs {
		st, body := e.do(http.MethodGet, "/v1/jobs/"+id+"/attempts", tok, "")
		if st != http.StatusOK {
			t.Fatalf("GET attempts for %s: %d %s", id, st, body)
		}
		var resp struct {
			Attempts []capAttempt `json:"attempts"`
		}
		if err := json.Unmarshal([]byte(body), &resp); err != nil {
			t.Fatalf("decode attempts for %s: %v (%s)", id, err, body)
		}
		declined := 0
		var jobSucc []capAttempt
		for _, a := range resp.Attempts {
			switch a.State {
			case string(domain.AttemptDeclined):
				declined++
				if a.Error != "declined: memory" {
					t.Fatalf("job %s attempt %d declined with error %q, want %q", id, a.AttemptNo, a.Error, "declined: memory")
				}
			case string(domain.AttemptCompleted):
				if a.ExitCode != 0 || a.WorkerID != e2eWorkerID || a.FinishedAt == nil {
					t.Fatalf("job %s completed attempt malformed: %+v", id, a)
				}
				jobSucc = append(jobSucc, a)
			default:
				t.Fatalf("job %s unexpected attempt state: %+v", id, a)
			}
		}
		totalDeclines += declined
		if len(jobSucc) != 1 {
			t.Fatalf("job %s has %d COMPLETED attempts, want 1 (%+v)", id, len(jobSucc), resp.Attempts)
		}
		if used := domain.UsedAttempts(len(resp.Attempts), declined); used != 1 {
			t.Fatalf("job %s UsedAttempts(%d, %d) = %d, want 1 (waiting/declines must not consume retries)", id, len(resp.Attempts), declined, used)
		}
		succeeded = append(succeeded, jobSucc[0])
		t.Logf("job %s: attempts=%d declined=%d succeeded_at=%s..%s exit=%d",
			id, len(resp.Attempts), declined,
			jobSucc[0].StartedAt.Format(time.RFC3339Nano),
			jobSucc[0].FinishedAt.Format(time.RFC3339Nano),
			jobSucc[0].ExitCode)
	}

	t.Logf("samples=%d maxRunning=%d %v sawQueuedWhileAtCap=%v (queued=%d) totalDeclines=%d",
		res.samples, res.maxRunning, res.maxRunningNames, res.sawQueuedWhileAtCap, res.queuedWhileAtCap, totalDeclines)

	if limited {
		if res.maxRunning > capK {
			t.Fatalf("exceeded K=%d concurrent containers in Docker: maxRunning=%d (first over-cap at %s: %v)\nworker output:\n%s",
				capK, res.maxRunning, res.overCapAt.Format(time.RFC3339Nano), res.overCapNames, out.String())
		}
		if res.maxRunning != capK {
			t.Fatalf("never reached K=%d concurrent containers in Docker: maxRunning=%d\nworker output:\n%s",
				capK, res.maxRunning, out.String())
		}
		if !res.sawQueuedWhileAtCap {
			t.Fatalf("never observed a job waiting in QUEUED while %d containers ran", capK)
		}
		if totalDeclines != 0 {
			t.Fatalf("expected 0 declines when coordinator admission enforces K=%d (offer=%d MiB), got %d",
				capK, offerMiB, totalDeclines)
		}
		// Ordering check: waiting jobs must start after a running place is freed.
		sort.Slice(succeeded, func(i, j int) bool { return succeeded[i].StartedAt.Before(succeeded[j].StartedAt) })
		if !succeeded[capK].StartedAt.After(*succeeded[0].FinishedAt) {
			t.Fatalf("3rd job started (%s) before 1st job finished (%s)",
				succeeded[capK].StartedAt.Format(time.RFC3339Nano),
				succeeded[0].FinishedAt.Format(time.RFC3339Nano))
		}
		t.Logf("ordering OK: 1st finished %s, 3rd started %s (gap %v)",
			succeeded[0].FinishedAt.Format(time.RFC3339Nano),
			succeeded[capK].StartedAt.Format(time.RFC3339Nano),
			succeeded[capK].StartedAt.Sub(*succeeded[0].FinishedAt))
	} else {
		if res.maxRunning <= capK {
			t.Fatalf("control run failed to exceed K=%d concurrent containers: maxRunning=%d (slots=%d)\nworker output:\n%s",
				capK, res.maxRunning, capWorkerSlots, out.String())
		}
		if totalDeclines != 0 {
			t.Fatalf("control run had %d unexpected declines\nworker output:\n%s", totalDeclines, out.String())
		}
	}

	if err := wk.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	exitCh := make(chan error, 1)
	go func() { exitCh <- wk.Wait() }()
	select {
	case err := <-exitCh:
		if err != nil {
			t.Fatalf("worker exit: %v\n%s", err, out.String())
		}
	case <-time.After(time.Minute):
		t.Fatalf("worker did not stop on SIGTERM\n%s", out.String())
	}

	if left := e2eLeft(false); left != "" {
		t.Fatalf("containers left after subtest: %q", left)
	}
}
