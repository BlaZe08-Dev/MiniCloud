package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	"github.com/jackc/pgx/v5/pgxpool"
)

// wdProbe is a fake node probe: a 4 GiB linux/amd64 node. Telemetry reports the values of avail in
// turn and then repeats the last one (nil: unknown).
type wdProbe struct {
	mu    sync.Mutex
	avail []*int64
}

func newWDProbe(avail ...*int64) *wdProbe { return &wdProbe{avail: avail} }

func (p *wdProbe) Hardware(context.Context) (domain.NodeHardware, error) {
	total := int64(4 << 30)
	return domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: &total}, nil
}

func (p *wdProbe) Telemetry(context.Context) (domain.NodeTelemetry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.avail[0]
	if len(p.avail) > 1 {
		p.avail = p.avail[1:]
	}
	return domain.NodeTelemetry{MemoryAvailableBytes: v}, nil
}

func wdBytes(mib int64) *int64 { v := mib << 20; return &v }

// wdStartAgent runs a real worker with node reporting on. startNode builds the node goroutine's probe
// first and the final-check probe second; nodeProbe feeds the coordinator's telemetry (admission) and
// checkProbe the worker's own final check.
func wdStartAgent(t *testing.T, url, id, stateDir string, nodeProbe, checkProbe platform.Probe) (stop func()) {
	t.Helper()
	reg := executor.NewRegistry()
	reg.Register(&executor.EchoTask{})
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
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("worker %s: Run returned %v", id, err)
				}
			case <-time.After(15 * time.Second):
				t.Errorf("worker %s did not stop", id)
			}
		})
	}
}

// TestPostgresWorkerDecline_EndToEnd (ADR-0023 Section 7.5, V2-3d2b): a real coordinator on PostgreSQL
// and real workers with fake probes. The coordinator's sample admits the demand job on node A, but A's
// final check sees too little (memory) or nothing (probe_unknown) and declines without running it.
// memory: A's whole node is cooled down and a worker on node B runs it as attempt 2 (COMPLETED; the job
// SUCCEEDED) with one used attempt. probe_unknown: only worker A is cooled down; another worker on node A is
// offered the job.
func TestPostgresWorkerDecline_EndToEnd(t *testing.T) {
	// Skip here, not inside the subtests, so the gate shows one SKIP (not a PASS) and the DB coverage
	// check counts this test once.
	if os.Getenv("MINICLOUD_TEST_DATABASE_URL") == "" {
		t.Skip("skipping postgres integration test: MINICLOUD_TEST_DATABASE_URL is unset")
	}
	cases := []struct {
		name   string
		check  *int64 // what worker A's final check sees
		reason string
	}{
		{"memory", wdBytes(100), "memory"},
		{"probe_unknown", nil, "probe_unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, pool, _ := setupPostgresTestSchema(t)
			svc := coordinator.NewPostgresService(postgres.NewRepository(pool), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), time.Hour)
			svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, 10*time.Minute, time.Hour)
			ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
			defer ts.Close()
			h := &wdHTTP{t: t, url: ts.URL}

			stopA := wdStartAgent(t, ts.URL, "wa", filepath.Join(t.TempDir(), "a"), newWDProbe(wdBytes(4096)), newWDProbe(wdBytes(4096), c.check))
			defer stopA()
			nodeA := h.waitWorkerNode("wa")
			h.waitTelemetry(nodeA)

			id := h.must(201, "POST", "/v1/jobs", `{"task_type":"echo","payload":{"message":"hello-v23d2b"},"requirements":{"memory_mb":512}}`)["id"].(string)
			var atts []any
			nrWait(t, "worker A's decline", func() bool {
				atts = h.attempts(id)
				return len(atts) == 1 && atts[0].(map[string]any)["state"] == "DECLINED"
			})
			if e := atts[0].(map[string]any)["error"]; e != "declined: "+c.reason {
				t.Fatalf("attempt 1 error %v, want declined: %s", e, c.reason)
			}
			if st := h.must(200, "GET", "/v1/jobs/"+id, "")["state"]; st != "QUEUED" {
				t.Fatalf("job %v after the decline, want QUEUED", st)
			}
			if evs := wdEvents(t, pool, id); !strings.HasSuffix(evs, "JOB_DISPATCHED,JOB_DECLINED") || strings.Contains(evs, "JOB_COMPLETED") {
				t.Fatalf("events %s", evs)
			}
			// Worker A keeps polling (every 200 ms) during the cool-down and is not offered the job.
			time.Sleep(time.Second)
			if n := len(h.attempts(id)); n != 1 {
				t.Fatalf("worker A was offered the job again during the cool-down: %d attempts", n)
			}

			// Another worker on node A: refused after memory (the node is cooled down), offered after
			// probe_unknown (only worker A is).
			h.must(200, "POST", "/v1/workers/register", fmt.Sprintf(`{"id":"wa2","version":"v","total_slots":1,"supported_tasks":["echo"],"checks_resources":true,"node_id":%q}`, nodeA))
			st, body := h.do("POST", "/v1/workers/wa2/poll", `{}`)
			if c.reason == "probe_unknown" {
				asg, _ := body["assignment"].(map[string]any)
				if st != 200 || asg["job_id"] != id || asg["attempt_no"] != float64(2) {
					t.Fatalf("worker wa2 on node A after probe_unknown: %d %v, want attempt 2 of the job", st, body)
				}
				return
			}
			if st != 204 {
				t.Fatalf("worker wa2 on the cooled-down node A: %d %v, want 204", st, body)
			}

			stopB := wdStartAgent(t, ts.URL, "wb", filepath.Join(t.TempDir(), "b"), newWDProbe(wdBytes(4096)), newWDProbe(wdBytes(4096)))
			defer stopB()
			h.waitWorkerNode("wb")
			waitErr := wdWait(func() bool { return h.must(200, "GET", "/v1/jobs/"+id, "")["state"] == "SUCCEEDED" })
			if waitErr {
				t.Fatalf("the job did not succeed on worker B: job %v attempts %v workers %v", h.must(200, "GET", "/v1/jobs/"+id, ""), h.attempts(id), h.must(200, "GET", "/v1/workers", ""))
			}
			atts = h.attempts(id)
			if len(atts) != 2 || atts[0].(map[string]any)["state"] != "DECLINED" || atts[1].(map[string]any)["attempt_no"] != float64(2) || atts[1].(map[string]any)["state"] != "COMPLETED" ||
				atts[1].(map[string]any)["worker_id"] != "wb" {
				t.Fatalf("attempts %v, want DECLINED then attempt 2 on wb", atts)
			}
			var used int
			if err := pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE state <> 'DECLINED') FROM attempts WHERE job_id = $1`, id).Scan(&used); err != nil || used != 1 {
				t.Fatalf("used attempts %d (%v), want 1", used, err)
			}
			if out := h.must(200, "GET", "/v1/jobs/"+id, "")["result"].(map[string]any)["output"]; !strings.Contains(fmt.Sprint(out), "hello-v23d2b") {
				t.Fatalf("result output %v", out)
			}
		})
	}
}

type wdHTTP struct {
	t   *testing.T
	url string
}

func (h *wdHTTP) do(method, path, body string) (int, map[string]any) {
	h.t.Helper()
	req, _ := http.NewRequest(method, h.url+path, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if m == nil {
		m = map[string]any{"raw": string(raw)}
	}
	return resp.StatusCode, m
}

// attempts is the job's attempt list (the reply holds null before the first attempt).
func (h *wdHTTP) attempts(jobID string) []any {
	h.t.Helper()
	a, _ := h.must(200, "GET", "/v1/jobs/"+jobID+"/attempts", "")["attempts"].([]any)
	return a
}

func (h *wdHTTP) must(want int, method, path, body string) map[string]any {
	h.t.Helper()
	st, m := h.do(method, path, body)
	if st != want {
		h.t.Fatalf("%s %s: %d %v, want %d", method, path, st, m, want)
	}
	return m
}

// waitWorkerNode waits until the worker row shows checks_resources true and a node, and returns it.
func (h *wdHTTP) waitWorkerNode(id string) string {
	h.t.Helper()
	var node string
	nrWait(h.t, "worker "+id+" attached with checks_resources", func() bool {
		for _, w := range h.must(200, "GET", "/v1/workers", "")["workers"].([]any) {
			m := w.(map[string]any)
			if m["id"] == id && m["checks_resources"] == true {
				node, _ = m["node_id"].(string)
			}
		}
		return node != ""
	})
	return node
}

func (h *wdHTTP) waitTelemetry(node string) {
	h.t.Helper()
	nrWait(h.t, "telemetry of node "+node, func() bool {
		return h.must(200, "GET", "/v1/nodes/"+node, "")["telemetry"] != nil
	})
}

func wdEvents(t *testing.T, pool *pgxpool.Pool, jobID string) string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT event_type FROM job_events WHERE job_id = $1 ORDER BY id`, jobID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var evs []string
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			t.Fatal(err)
		}
		evs = append(evs, e)
	}
	return strings.Join(evs, ",")
}

// wdWait is nrWait that returns true on timeout instead of failing, so the caller can print state.
func wdWait(cond func() bool) bool {
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}
