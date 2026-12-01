package integration_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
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

func attemptPGDo(t *testing.T, method, url, body string) []byte {
	t.Helper()
	req, _ := http.NewRequest(method, url, bytes.NewReader([]byte(body)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		t.Fatalf("%s %s: status %d: %s", method, url, resp.StatusCode, b)
	}
	return b
}

// TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial is the PostgreSQL twin of
// TestAPI_AttemptEndpoints_NeverReturnLeaseMaterial (OD-28, SEC-069).
func TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial(t *testing.T) {
	_, pool, _ := setupPostgresTestSchema(t)
	svc := coordinator.NewPostgresService(postgres.NewRepository(pool), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc).Handler())
	defer ts.Close()

	attemptPGDo(t, "POST", ts.URL+"/v1/workers/register", `{"id":"worker-1","version":"v0.1.0","total_slots":2,"supported_tasks":["echo"]}`)
	var job domain.Job
	if err := json.Unmarshal(attemptPGDo(t, "POST", ts.URL+"/v1/jobs", `{"task_type":"echo","payload":{"message":"x"}}`), &job); err != nil {
		t.Fatal(err)
	}
	var poll struct {
		Assignment coordinator.WorkAssignment `json:"assignment"`
	}
	if err := json.Unmarshal(attemptPGDo(t, "POST", ts.URL+"/v1/workers/worker-1/poll", ""), &poll); err != nil {
		t.Fatal(err)
	}
	raw := poll.Assignment.LeaseToken
	hash := domain.HashLeaseToken(raw)
	var dbHash string
	if err := pool.QueryRow(t.Context(), `SELECT lease_token_hash FROM attempts WHERE id=$1`, poll.Assignment.AttemptID).Scan(&dbHash); err != nil {
		t.Fatal(err)
	}
	if raw == "" || hash == "" || dbHash != hash { // positive control
		t.Fatalf("positive control: token %q hash %q stored %q", raw, hash, dbHash)
	}

	check := func(phase, wantState string, wantKeys []string) {
		list := string(attemptPGDo(t, "GET", ts.URL+"/v1/jobs/"+job.ID+"/attempts", ""))
		jobBody := string(attemptPGDo(t, "GET", ts.URL+"/v1/jobs/"+job.ID, ""))
		for label, body := range map[string]string{"list": list, "job": jobBody} {
			for _, bad := range []string{"lease_token_hash", "lease_token", raw, hash} {
				if strings.Contains(body, bad) {
					t.Errorf("%s %s: contains %q: %s", phase, label, bad, body)
				}
			}
		}
		var out struct {
			Attempts []map[string]any `json:"attempts"`
		}
		if err := json.Unmarshal([]byte(list), &out); err != nil || len(out.Attempts) != 1 || out.Attempts[0]["state"] != wantState {
			t.Fatalf("%s: bad list (want %s) %s: %v", phase, wantState, list, err)
		}
		var got []string
		for k := range out.Attempts[0] {
			got = append(got, k)
		}
		sort.Strings(got)
		sort.Strings(wantKeys)
		if strings.Join(got, ",") != strings.Join(wantKeys, ",") {
			t.Errorf("%s: keys %v, want exactly %v", phase, got, wantKeys)
		}
	}
	base := []string{"attempt_no", "exit_code", "id", "job_id", "lease_expires_at", "output", "started_at", "state", "worker_id"}
	check("running", "RUNNING", append([]string{}, base...))
	attemptPGDo(t, "POST", ts.URL+"/v1/jobs/"+job.ID+"/attempts/"+poll.Assignment.AttemptID+"/result",
		`{"lease_token":"`+raw+`","worker_id":"worker-1","exit_code":0,"output":"ok"}`)
	check("finished", "COMPLETED", append(base, "finished_at"))
}
