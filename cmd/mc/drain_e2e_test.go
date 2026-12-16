package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// TestMC_DrainEndToEnd (ADR-0026 Sections 7.2 and 7.5, slice V3-3b real run): auth mode on, the real
// api.Server and coordinator.Service over TLS 1.3 in process (in-memory repository, fifo_pull), a real
// worker.Agent with an enrolled and approved node certificate, and the mc commands. A drain with --wait
// returns once the worker's running sleep job has SUCCEEDED; a job submitted after the drain stays
// QUEUED with no attempt while the agent keeps polling; after undrain the same worker runs it.
func TestMC_DrainEndToEnd(t *testing.T) {
	url, caFile, adminFile := authCoordinator(t)
	t.Setenv("MINICLOUD_COORDINATOR_URL", url)
	t.Setenv("MINICLOUD_CA_FILE", caFile)
	t.Setenv("MINICLOUD_TOKEN", "")
	t.Setenv("MINICLOUD_TOKEN_FILE", adminFile)
	start := time.Now()
	logf := func(format string, a ...any) {
		t.Logf("%6.2fs "+format, append([]any{time.Since(start).Seconds()}, a...)...)
	}

	out, errs, code := run(t, handleAdmin, "enroll-token", "create")
	if code != 0 {
		t.Fatalf("enroll-token create: %d %q", code, errs)
	}
	cfg := &config.WorkerConfig{CoordinatorURL: url, CAFile: caFile, NodeStateDir: filepath.Join(t.TempDir(), "state"),
		WorkerID: "w-drain", TotalSlots: 1, HeartbeatInterval: 200 * time.Millisecond}
	nodeID, fp, err := worker.Enroll(context.Background(), cfg, strings.TrimSpace(out), "desk", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, errs, code := run(t, handleAdmin, "node", "approve", nodeID, "--fingerprint", fp, "--yes"); code != 0 {
		t.Fatalf("approve: %d %q", code, errs)
	}

	ctx, cancel := context.WithCancel(context.Background())
	agentDone := make(chan error, 1)
	go func() { agentDone <- worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-agentDone; err != nil {
			t.Errorf("agent: %v", err)
		}
	})

	getJSON := func(path string, v any) {
		t.Helper()
		b, err := adminDo("GET", path, nil)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	type attempt struct {
		WorkerID string `json:"worker_id"`
		State    string `json:"state"`
	}
	jobState := func(id string) (string, []attempt) {
		t.Helper()
		var j struct{ State string }
		getJSON("/v1/jobs/"+id, &j)
		var a struct{ Attempts []attempt }
		getJSON("/v1/jobs/"+id+"/attempts", &a)
		return j.State, a.Attempts
	}
	waitState := func(id, want string, within time.Duration) []attempt {
		t.Helper()
		deadline := time.Now().Add(within)
		for {
			s, atts := jobState(id)
			if s == want {
				logf("job %s %s, attempts %+v", id, s, atts)
				return atts
			}
			if time.Now().After(deadline) {
				t.Fatalf("job %s is %s after %v, want %s (attempts %+v)", id, s, within, want, atts)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	submit := func(ms int) string {
		t.Helper()
		b, err := adminDo("POST", "/v1/jobs", map[string]any{"task_type": "sleep", "payload": map[string]int{"duration_ms": ms}})
		if err != nil {
			t.Fatal(err)
		}
		var j struct{ ID string }
		_ = json.Unmarshal(b, &j)
		logf("submitted %s (sleep %d ms)", j.ID, ms)
		return j.ID
	}

	job1 := submit(1500)
	waitState(job1, "RUNNING", 10*time.Second)

	waitOut := make(chan [3]any, 1)
	go func() {
		o, e, c := run(t, handleAdmin, "worker", "drain", "w-drain", "--wait", "--timeout", "30s")
		waitOut <- [3]any{o, e, c}
	}()
	// The drain is in place once GET /v1/workers says so; job2 is submitted while job1 still runs.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var ws struct{ Workers []struct{ ID, Status string } }
		getJSON("/v1/workers", &ws)
		if len(ws.Workers) == 1 && ws.Workers[0].Status == "DRAINING" {
			logf("worker w-drain DRAINING")
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("drain not visible: %+v", ws)
		}
	}
	job2 := submit(100)
	if s, _ := jobState(job1); s != "RUNNING" {
		t.Fatalf("control: job1 finished before the drain took effect (%s); the run proves nothing", s)
	}
	r := <-waitOut
	logf("mc admin worker drain --wait: exit %v stdout %q", r[2], r[0])
	if r[2] != 0 || !strings.Contains(r[0].(string), "worker drained and idle: w-drain") {
		t.Fatalf("drain --wait: %v", r)
	}
	if atts := waitState(job1, "SUCCEEDED", time.Second); len(atts) != 1 || atts[0].WorkerID != "w-drain" {
		t.Fatalf("job1 attempts: %+v", atts)
	}
	time.Sleep(time.Second) // five heartbeats and many polls of the drained worker
	if s, atts := jobState(job2); s != "QUEUED" || len(atts) != 0 {
		t.Fatalf("job2 reached the drained worker: %s %+v", s, atts)
	}
	logf("job %s still QUEUED with no attempt 1 s after the drain completed", job2)

	if out, errs, code := run(t, handleAdmin, "worker", "undrain", "w-drain"); code != 0 {
		t.Fatalf("undrain: %d %q %q", code, out, errs)
	}
	logf("undrained")
	if atts := waitState(job2, "SUCCEEDED", 10*time.Second); len(atts) != 1 || atts[0].WorkerID != "w-drain" {
		t.Fatalf("job2 attempts after undrain: %+v", atts)
	}

	out, _, _ = run(t, handleAdmin, "audit")
	if strings.Count(out, storage.AuditWorkerDrained) != 1 || strings.Count(out, storage.AuditWorkerUndrained) != 1 {
		t.Fatalf("audit:\n%s", out)
	}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.Contains(l, "worker.") {
			logf("audit: %s", strings.Join(strings.Fields(l), " "))
		}
	}
}
