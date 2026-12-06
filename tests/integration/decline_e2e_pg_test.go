package integration_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// TestPostgresDecline_EndToEndOverHTTP (ADR-0023 slice V2-3d2a): over HTTP and PostgreSQL, two nodes and
// two workers that check resources; a demand job is polled by worker A with a resource_check, declined
// with memory, and is QUEUED again with a DECLINED attempt and the event order SUBMITTED, QUEUED, DISPATCHED,
// DECLINED. During the cool-down worker A (and its node) is not offered the job; worker B on the other
// node is.
func TestPostgresDecline_EndToEndOverHTTP(t *testing.T) {
	_, pool, _ := setupPostgresTestSchema(t)
	svc := coordinator.NewPostgresService(postgres.NewRepository(pool), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), time.Hour)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, 10*time.Minute, time.Hour)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	defer ts.Close()

	do := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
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
	must := func(want int, method, path, body string) map[string]any {
		t.Helper()
		st, m := do(method, path, body)
		if st != want {
			t.Fatalf("%s %s: %d %v, want %d", method, path, st, m, want)
		}
		return m
	}

	nodes := []string{"3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b01", "3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b02"}
	for i, n := range nodes {
		must(200, "POST", "/v1/nodes/register", fmt.Sprintf(`{"node_id":%q,"display_name":"n%d","contract_version":1,"agent_version":"v","hardware":{"os":"linux","arch":"amd64","memory_total_bytes":4294967296}}`, n, i))
		must(200, "POST", "/v1/nodes/"+n+"/telemetry", fmt.Sprintf(`{"contract_version":1,"session_id":"3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1c%02d","seq":1,"sample_age_ms":0,"memory_available_bytes":4294967296}`, i))
	}
	for i, w := range []string{"wa", "wb"} {
		must(200, "POST", "/v1/workers/register", fmt.Sprintf(`{"id":%q,"version":"v","total_slots":1,"supported_tasks":["echo"],"checks_resources":true,"node_id":%q}`, w, nodes[i]))
	}

	job := must(201, "POST", "/v1/jobs", `{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":512}}`)
	id := job["id"].(string)
	if job["unplaceable"] != nil {
		t.Fatalf("a holdable job shows unplaceable: %v", job["unplaceable"])
	}

	a := must(200, "POST", "/v1/workers/wa/poll", `{}`)["assignment"].(map[string]any)
	rc := a["resource_check"].(map[string]any)
	if rc["memory_reserve_mb"] != float64(1024) || rc["telemetry_interval_ms"] != float64(domain.DefaultTelemetryInterval.Milliseconds()) {
		t.Fatalf("resource_check %v", rc)
	}
	if a["requirements"].(map[string]any)["memory_mb"] != float64(512) {
		t.Fatalf("requirements %v", a["requirements"])
	}

	declined := must(200, "POST", "/v1/jobs/"+id+"/attempts/"+a["attempt_id"].(string)+"/decline",
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"wa","reason":"memory"}`, a["lease_token"]))
	if declined["state"] != "QUEUED" || sub(declined, "requirements")["memory_mb"] != float64(512) {
		t.Fatalf("decline reply %v", declined)
	}
	if got := must(200, "GET", "/v1/jobs/"+id, "")["state"]; got != "QUEUED" {
		t.Fatalf("job %v after the decline, want QUEUED", got)
	}
	atts := must(200, "GET", "/v1/jobs/"+id+"/attempts", "")["attempts"].([]any)
	if len(atts) != 1 || atts[0].(map[string]any)["state"] != "DECLINED" || atts[0].(map[string]any)["error"] != "declined: memory" {
		t.Fatalf("attempts %v", atts)
	}
	rows, err := pool.Query(t.Context(), `SELECT event_type FROM job_events WHERE job_id = $1 ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	var evs []string
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			t.Fatal(err)
		}
		evs = append(evs, e)
	}
	rows.Close()
	if strings.Join(evs, ",") != "JOB_SUBMITTED,JOB_QUEUED,JOB_DISPATCHED,JOB_DECLINED" {
		t.Fatalf("events %v", evs)
	}

	// Cool-down: worker A is not offered the job again; worker B, on the other node, is.
	if st, _ := do("POST", "/v1/workers/wa/poll", `{}`); st != 204 {
		t.Fatalf("worker A polled during the cool-down: %d, want 204", st)
	}
	b := must(200, "POST", "/v1/workers/wb/poll", `{}`)["assignment"].(map[string]any)
	if b["job_id"] != id || b["attempt_no"] != float64(2) {
		t.Fatalf("worker B got %v", b)
	}
}

func sub(m map[string]any, k string) map[string]any { v, _ := m[k].(map[string]any); return v }
