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

// TestPostgresDecline_ContainerUnavailable (ADR-0024 Section 8.2, AM-1; V3-1b): over HTTP and
// PostgreSQL the decline endpoint accepts container_unavailable (stored thanks to migration 000012),
// the job is QUEUED again with a DECLINED attempt whose error is "declined: container_unavailable",
// the JOB_DECLINED event says cooldown_scope worker, and the cool-down skips only the declining
// worker: another worker on the same node is offered the job. An unknown reason is still 400.
func TestPostgresDecline_ContainerUnavailable(t *testing.T) {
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

	node := "3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b01"
	must(200, "POST", "/v1/nodes/register", fmt.Sprintf(`{"node_id":%q,"display_name":"n","contract_version":1,"agent_version":"v","hardware":{"os":"linux","arch":"amd64","memory_total_bytes":4294967296}}`, node))
	must(200, "POST", "/v1/nodes/"+node+"/telemetry", `{"contract_version":1,"session_id":"3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1c01","seq":1,"sample_age_ms":0,"memory_available_bytes":4294967296}`)
	for _, w := range []string{"wa", "wb"} {
		must(200, "POST", "/v1/workers/register", fmt.Sprintf(`{"id":%q,"version":"v","total_slots":1,"supported_tasks":["echo"],"checks_resources":true,"node_id":%q}`, w, node))
	}
	id := must(201, "POST", "/v1/jobs", `{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":512}}`)["id"].(string)
	a := must(200, "POST", "/v1/workers/wa/poll", `{}`)["assignment"].(map[string]any)
	path := "/v1/jobs/" + id + "/attempts/" + a["attempt_id"].(string) + "/decline"

	if st, m := do("POST", path, fmt.Sprintf(`{"lease_token":%q,"worker_id":"wa","reason":"container_gone"}`, a["lease_token"])); st != 400 {
		t.Fatalf("unknown reason: %d %v, want 400", st, m)
	}
	declined := must(200, "POST", path, fmt.Sprintf(`{"lease_token":%q,"worker_id":"wa","reason":"container_unavailable"}`, a["lease_token"]))
	if declined["state"] != "QUEUED" {
		t.Fatalf("decline reply %v", declined)
	}
	atts := must(200, "GET", "/v1/jobs/"+id+"/attempts", "")["attempts"].([]any)
	if len(atts) != 1 || atts[0].(map[string]any)["state"] != "DECLINED" || atts[0].(map[string]any)["error"] != "declined: container_unavailable" {
		t.Fatalf("attempts %v", atts)
	}
	var stored, scope string
	if err := pool.QueryRow(t.Context(), `SELECT decline_reason FROM attempts WHERE job_id = $1`, id).Scan(&stored); err != nil || stored != "container_unavailable" {
		t.Fatalf("stored decline_reason %q err %v", stored, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT details->>'cooldown_scope' FROM job_events WHERE job_id = $1 AND event_type = 'JOB_DECLINED'`, id).Scan(&scope); err != nil || scope != "worker" {
		t.Fatalf("JOB_DECLINED cooldown_scope %q err %v, want worker", scope, err)
	}

	// Worker-scoped cool-down: wa is not offered the job again; wb on the same node is.
	if st, _ := do("POST", "/v1/workers/wa/poll", `{}`); st != 204 {
		t.Fatalf("declining worker polled during the cool-down: %d, want 204", st)
	}
	b := must(200, "POST", "/v1/workers/wb/poll", `{}`)["assignment"].(map[string]any)
	if b["job_id"] != id || b["attempt_no"] != float64(2) {
		t.Fatalf("worker B got %v", b)
	}
}
