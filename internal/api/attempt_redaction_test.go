package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

func apiDo(t *testing.T, method, url, body string) []byte {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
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

// attemptKeys is the exact key set of the public attempt view (protocol 3.3). A new field must be added here on purpose.
var attemptKeys = []string{"attempt_no", "exit_code", "id", "job_id", "output", "started_at", "state", "worker_id"}

// assertNoLeaseMaterial fails if body has a lease key, the raw token or its hash.
func assertNoLeaseMaterial(t *testing.T, label, body, rawToken, hash string) {
	t.Helper()
	for _, bad := range []string{"lease_token_hash", "lease_token", rawToken, hash} {
		if strings.Contains(body, bad) {
			t.Errorf("%s: response contains %q: %s", label, bad, body)
		}
	}
}

// TestAPI_AttemptEndpoints_NeverReturnLeaseMaterial (OD-28, SEC-069): a running and a finished attempt,
// every attempt-reading endpoint. Positive control: the token and the hash are non-empty and match.
func TestAPI_AttemptEndpoints_NeverReturnLeaseMaterial(t *testing.T) {
	ts, svc := setupTestServer()
	defer ts.Close()
	runAttemptRedactionScenario(t, ts, svc)
}

func runAttemptRedactionScenario(t *testing.T, ts *httptest.Server, svc *coordinator.Service) {
	t.Helper()
	apiDo(t, "POST", ts.URL+"/v1/workers/register", `{"id":"worker-1","version":"v0.1.0","total_slots":2,"supported_tasks":["echo"]}`)
	var job domain.Job
	if err := json.Unmarshal(apiDo(t, "POST", ts.URL+"/v1/jobs", `{"task_type":"echo","payload":{"message":"x"}}`), &job); err != nil {
		t.Fatal(err)
	}
	var poll struct {
		Assignment coordinator.WorkAssignment `json:"assignment"`
	}
	if err := json.Unmarshal(apiDo(t, "POST", ts.URL+"/v1/workers/worker-1/poll", ""), &poll); err != nil {
		t.Fatal(err)
	}
	raw := poll.Assignment.LeaseToken
	hash := domain.HashLeaseToken(raw)
	if raw == "" || hash == "" {
		t.Fatalf("positive control: empty token %q or hash %q", raw, hash)
	}
	stored, err := svc.ListAttempts(t.Context(), job.ID)
	if err != nil || len(stored) != 1 || stored[0].LeaseTokenHash != hash {
		t.Fatalf("positive control: repository must hold the hash %q: %v %+v", hash, err, stored)
	}

	check := func(phase string, wantState string) {
		list := string(apiDo(t, "GET", ts.URL+"/v1/jobs/"+job.ID+"/attempts", ""))
		assertNoLeaseMaterial(t, phase+" list attempts", list, raw, hash)
		assertNoLeaseMaterial(t, phase+" get job", string(apiDo(t, "GET", ts.URL+"/v1/jobs/"+job.ID, "")), raw, hash)
		var out struct {
			Attempts []map[string]any `json:"attempts"`
		}
		if err := json.Unmarshal([]byte(list), &out); err != nil || len(out.Attempts) != 1 {
			t.Fatalf("%s: bad list %s: %v", phase, list, err)
		}
		a := out.Attempts[0]
		if a["state"] != wantState {
			t.Fatalf("%s: state %v, want %s", phase, a["state"], wantState)
		}
		var got []string
		for k := range a {
			got = append(got, k)
		}
		sort.Strings(got)
		want := append([]string{}, attemptKeys...)
		want = append(want, "lease_expires_at")
		if wantState != "RUNNING" {
			want = append(want, "finished_at")
		}
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: attempt keys %v, want exactly %v", phase, got, want)
		}
	}
	check("running", "RUNNING")

	apiDo(t, "POST", ts.URL+"/v1/jobs/"+job.ID+"/attempts/"+poll.Assignment.AttemptID+"/result",
		`{"lease_token":"`+raw+`","worker_id":"worker-1","exit_code":0,"output":"ok"}`)
	check("finished", "COMPLETED")
}
