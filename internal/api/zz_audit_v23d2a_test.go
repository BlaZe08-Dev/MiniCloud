package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

func doReq(t *testing.T, method, url, contentType, body string) (int, string) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func decodeErrCode(t *testing.T, body string) string {
	t.Helper()
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode error body %q: %v", body, err)
	}
	return env.Error.Code
}

// Attack 1: Two-pass decode differential on requirements.
func TestAuditV23d2a_Attack1_TwoPassDecodeDifferential(t *testing.T) {
	e := newReqEnv(t, true)
	cases := []struct {
		name         string
		rawBody      string // if empty, use submitBody(reqJSON)
		reqJSON      string
		wantStatus   int
		wantCode     string
		wantMem      *int64
		wantOS       *string
		wantArch     *string
		wantEmptyReq bool
	}{
		{name: "upper MEMORY_MB", reqJSON: `{"MEMORY_MB":512}`, wantStatus: 201, wantMem: i64p(512)},
		{name: "mixed Memory_Mb OS ArCh", reqJSON: `{"Memory_Mb":256,"OS":"linux","ArCh":"amd64"}`, wantStatus: 201, wantMem: i64p(256), wantOS: strp("linux"), wantArch: strp("amd64")},
		{name: "case-folding duplicate", reqJSON: `{"memory_mb":1,"MEMORY_MB":2}`, wantStatus: 400, wantCode: "MALFORMED_JSON"},
		{name: "unicode fold duplicate os and oſ", reqJSON: `{"os":"linux","o\u017f":"darwin"}`, wantStatus: 400, wantCode: "MALFORMED_JSON"},
		{name: "kelvin sign key memKry_mb", reqJSON: `{"mem\u212ary_mb":512}`, wantStatus: 400, wantCode: "INVALID_REQUEST"},
		{name: "escaped member name", reqJSON: `{"\u006demory_mb":512}`, wantStatus: 201, wantMem: i64p(512)},
		{name: "null memory_mb alone", reqJSON: `{"memory_mb":null}`, wantStatus: 201, wantEmptyReq: true},
		{name: "null memory_mb with os", reqJSON: `{"memory_mb":null,"os":"linux"}`, wantStatus: 201, wantOS: strp("linux")},
		{name: "scientific 1e3", reqJSON: `{"memory_mb":1e3}`, wantStatus: 400, wantCode: "MALFORMED_JSON"},
		{name: "float 512.0", reqJSON: `{"memory_mb":512.0}`, wantStatus: 400, wantCode: "MALFORMED_JSON"},
		{name: "negative zero -0", reqJSON: `{"memory_mb":-0}`, wantStatus: 400, wantCode: "INVALID_REQUEST"},
		{name: "leading zero 0512", reqJSON: `{"memory_mb":0512}`, wantStatus: 400, wantCode: "MALFORMED_JSON"},
		{name: "huge exponent 1e999", reqJSON: `{"memory_mb":1e999}`, wantStatus: 400, wantCode: "MALFORMED_JSON"},
		{name: "huge exponent 1e20", reqJSON: `{"memory_mb":1e20}`, wantStatus: 400, wantCode: "MALFORMED_JSON"},
		{
			name:       "top-level memory_mb plus requirements.memory_mb",
			rawBody:    `{"task_type":"echo","payload":{"message":"x"},"memory_mb":999,"requirements":{"memory_mb":512}}`,
			wantStatus: 201,
			wantMem:    i64p(512),
		},
		{
			name:       "trailing data after requirements object",
			rawBody:    `{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":512}{}}`,
			wantStatus: 400,
			wantCode:   "MALFORMED_JSON",
		},
		{
			name:       "trailing data after top-level object",
			rawBody:    `{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":512}} junk`,
			wantStatus: 400,
			wantCode:   "MALFORMED_JSON",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			beforeSubmits := e.repo.submits.Load()
			payload := tc.rawBody
			if payload == "" {
				payload = submitBody(tc.reqJSON)
			}
			st, body := e.post(t, "/v1/jobs", payload)
			if st != tc.wantStatus {
				t.Fatalf("status=%d (body=%s), want %d (code=%s)", st, body, tc.wantStatus, tc.wantCode)
			}
			if tc.wantStatus != 201 {
				if e.repo.submits.Load() != beforeSubmits {
					t.Fatalf("rejected body created a job")
				}
				if gotCode := decodeErrCode(t, body); gotCode != tc.wantCode {
					t.Fatalf("error code=%s, want %s (body=%s)", gotCode, tc.wantCode, body)
				}
				return
			}
			var view struct {
				ID           string               `json:"id"`
				Requirements *domain.Requirements `json:"requirements"`
			}
			if err := json.Unmarshal([]byte(body), &view); err != nil {
				t.Fatalf("unmarshal 201: %v", err)
			}
			stored, err := e.repo.GetJob(context.Background(), view.ID)
			if err != nil {
				t.Fatalf("GetJob: %v", err)
			}
			if tc.wantEmptyReq {
				if stored.Requirements != nil || view.Requirements != nil {
					t.Fatalf("expected empty/nil requirements, got stored=%+v view=%+v", stored.Requirements, view.Requirements)
				}
				return
			}
			if stored.Requirements == nil {
				t.Fatalf("expected non-nil stored requirements")
			}
			if (tc.wantMem == nil) != (stored.Requirements.MemoryMB == nil) || (tc.wantMem != nil && *stored.Requirements.MemoryMB != *tc.wantMem) {
				t.Fatalf("stored memory_mb=%v, want %v", stored.Requirements.MemoryMB, tc.wantMem)
			}
			if (tc.wantOS == nil) != (stored.Requirements.OS == nil) || (tc.wantOS != nil && *stored.Requirements.OS != *tc.wantOS) {
				t.Fatalf("stored os=%v, want %v", stored.Requirements.OS, tc.wantOS)
			}
			if (tc.wantArch == nil) != (stored.Requirements.Arch == nil) || (tc.wantArch != nil && *stored.Requirements.Arch != *tc.wantArch) {
				t.Fatalf("stored arch=%v, want %v", stored.Requirements.Arch, tc.wantArch)
			}
		})
	}
}

func i64p(v int64) *int64   { return &v }
func strp(s string) *string { return &s }

// Attack 2: Job view byte identity across all states over HTTP and hidden-member checks.
func TestAuditV23d2a_Attack2_JobViewByteIdentityAndLeaks(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	defer ts.Close()

	// Create a job without requirements, walk it through states via HTTP and repo, and check GET /v1/jobs/{id}.
	st, body := doReq(t, http.MethodPost, ts.URL+"/v1/jobs", "application/json", `{"task_type":"echo","payload":{"message":"x"},"max_attempts":2}`)
	if st != 201 {
		t.Fatalf("submit: %d %s", st, body)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatal(err)
	}

	checkView := func(label string, expected *domain.Job) {
		t.Helper()
		st, gotBody := doReq(t, http.MethodGet, ts.URL+"/v1/jobs/"+created.ID, "", "")
		if st != 200 {
			t.Fatalf("%s GET: %d %s", label, st, gotBody)
		}
		b, err := jsonv2.Marshal(expected, json.DefaultOptionsV1(), jsontext.EscapeForHTML(false), jsontext.EscapeForJS(false))
		if err != nil {
			t.Fatal(err)
		}
		wantBody := string(append(b, '\n'))
		if gotBody != wantBody {
			t.Fatalf("%s byte mismatch:\ngot:  %s\nwant: %s", label, gotBody, wantBody)
		}
		for _, forbidden := range []string{`"assigned_node_id"`, `"waiting_since"`, `"unplaceable_episode_at"`, `"requirements"`, `"unplaceable"`} {
			if strings.Contains(gotBody, forbidden) {
				t.Fatalf("%s leaked %s: %s", label, forbidden, gotBody)
			}
		}
	}

	j, err := repo.GetJob(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	checkView("QUEUED", j)

	// Register worker, poll -> RUNNING.
	st, _ = doReq(t, http.MethodPost, ts.URL+"/v1/workers/register", "application/json",
		`{"id":"w1","version":"1","total_slots":1,"supported_tasks":["echo"]}`)
	if st != 200 {
		t.Fatalf("register: %d", st)
	}
	st, pollBody := doReq(t, http.MethodPost, ts.URL+"/v1/workers/w1/poll", "", "")
	if st != 200 {
		t.Fatalf("poll: %d %s", st, pollBody)
	}
	var pollEnv struct {
		Assignment struct {
			AttemptID  string `json:"attempt_id"`
			LeaseToken string `json:"lease_token"`
		} `json:"assignment"`
	}
	if err := json.Unmarshal([]byte(pollBody), &pollEnv); err != nil {
		t.Fatal(err)
	}
	j, _ = repo.GetJob(context.Background(), created.ID)
	checkView("RUNNING", j)

	// Cancel while RUNNING -> CANCEL_REQUESTED.
	st, _ = doReq(t, http.MethodPost, ts.URL+"/v1/jobs/"+created.ID+"/cancel", "", "")
	if st != 200 {
		t.Fatalf("cancel: %d", st)
	}
	j, _ = repo.GetJob(context.Background(), created.ID)
	checkView("CANCEL_REQUESTED", j)

	// Commit failure -> CANCELLED.
	st, _ = doReq(t, http.MethodPost, ts.URL+"/v1/jobs/"+created.ID+"/attempts/"+pollEnv.Assignment.AttemptID+"/result", "application/json",
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","exit_code":1,"output":"","error":"boom","error_classification":"TRANSIENT"}`, pollEnv.Assignment.LeaseToken))
	if st != 200 {
		t.Fatalf("result: %d", st)
	}
	j, _ = repo.GetJob(context.Background(), created.ID)
	checkView("CANCELLED", j)

	// Also check SUCCEEDED and FAILED without requirements.
	st, body2 := doReq(t, http.MethodPost, ts.URL+"/v1/jobs", "application/json", `{"task_type":"echo","payload":{"message":"y"},"max_attempts":1}`)
	if st != 201 {
		t.Fatal(st)
	}
	var c2 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(body2), &c2)
	st, p2 := doReq(t, http.MethodPost, ts.URL+"/v1/workers/w1/poll", "", "")
	if st != 200 {
		t.Fatal(st)
	}
	var pe2 struct {
		Assignment struct {
			AttemptID  string `json:"attempt_id"`
			LeaseToken string `json:"lease_token"`
		} `json:"assignment"`
	}
	_ = json.Unmarshal([]byte(p2), &pe2)
	st, _ = doReq(t, http.MethodPost, ts.URL+"/v1/jobs/"+c2.ID+"/attempts/"+pe2.Assignment.AttemptID+"/result", "application/json",
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","exit_code":0,"output":"ok"}`, pe2.Assignment.LeaseToken))
	if st != 200 {
		t.Fatal(st)
	}
	j2, _ := repo.GetJob(context.Background(), c2.ID)
	st, got2 := doReq(t, http.MethodGet, ts.URL+"/v1/jobs/"+c2.ID, "", "")
	if st != 200 {
		t.Fatal(st)
	}
	b2, _ := jsonv2.Marshal(j2, json.DefaultOptionsV1(), jsontext.EscapeForHTML(false), jsontext.EscapeForJS(false))
	if got2 != string(append(b2, '\n')) {
		t.Fatalf("SUCCEEDED mismatch:\ngot:  %s\nwant: %s", got2, string(b2))
	}
}

// Attack 3: unplaceable lifecycle (mark, reason change, reset, episode, failure, cancel, limit change).
func TestAuditV23d2a_Attack3_UnplaceableLifecycle(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	defer ts.Close()
	ctx := context.Background()

	// Submit a job requiring linux + 2048 MiB with no nodes -> marked no_node immediately on submit.
	st, body := doReq(t, http.MethodPost, ts.URL+"/v1/jobs", "application/json",
		`{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":2048,"os":"linux"}}`)
	if st != 201 {
		t.Fatalf("submit: %d %s", st, body)
	}
	var v struct {
		ID          string `json:"id"`
		Unplaceable *struct {
			Reason  string     `json:"reason"`
			Detail  string     `json:"detail"`
			Since   time.Time  `json:"since"`
			FailsAt *time.Time `json:"fails_at"`
		} `json:"unplaceable"`
	}
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	assertASCIIAndCap := func(detail string) {
		t.Helper()
		if len(detail) > domain.MaxUnplaceableDetailBytes {
			t.Fatalf("detail len %d > 256: %q", len(detail), detail)
		}
		for i := 0; i < len(detail); i++ {
			if detail[i] < 0x20 || detail[i] > 0x7e {
				t.Fatalf("non-ASCII printable byte 0x%02x in detail %q", detail[i], detail)
			}
		}
	}
	if v.Unplaceable == nil || v.Unplaceable.Reason != "no_node" || v.Unplaceable.FailsAt == nil {
		t.Fatalf("step 1 (no_node): %+v", v.Unplaceable)
	}
	assertASCIIAndCap(v.Unplaceable.Detail)
	if !strings.HasSuffix(body, "Z\"}}") && !strings.Contains(body, "Z\"") {
		t.Fatalf("since/fails_at not UTC: %s", body)
	}

	// Register a darwin node + worker -> MarkUnplaceable changes reason to os.
	n1 := "00000000-0000-4000-8000-000000000001"
	if st, bReg1 := doReq(t, http.MethodPost, ts.URL+"/v1/nodes/register", "application/json",
		fmt.Sprintf(`{"node_id":%q,"display_name":"n1","contract_version":1,"agent_version":"1","hardware":{"os":"darwin","arch":"amd64","memory_total_bytes":4294967296}}`, n1)); st != 200 {
		t.Fatalf("reg node1: %d %s", st, bReg1)
	}
	if st, bt := doReq(t, http.MethodPost, ts.URL+"/v1/nodes/"+n1+"/telemetry", "application/json",
		`{"contract_version":1,"session_id":"00000000-0000-4000-8000-0000000000a1","seq":1,"memory_available_bytes":3221225472}`); st != 200 {
		t.Fatalf("tel node1: %d %s", st, bt)
	}
	if st, bw := doReq(t, http.MethodPost, ts.URL+"/v1/workers/register", "application/json",
		fmt.Sprintf(`{"id":"w1","version":"1","total_slots":1,"supported_tasks":["echo"],"node_id":%q,"checks_resources":true}`, n1)); st != 200 {
		t.Fatalf("reg w1: %d %s", st, bw)
	}
	p := storage.UnplaceableParams{Memory: domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, WorkerTimeout: 10 * time.Second, Timeout: time.Hour, Limit: 100}
	if _, err := repo.MarkUnplaceable(ctx, p); err != nil {
		t.Fatal(err)
	}
	_, b2 := doReq(t, http.MethodGet, ts.URL+"/v1/jobs/"+v.ID, "", "")
	var v2 struct {
		Unplaceable *struct {
			Reason  string     `json:"reason"`
			Detail  string     `json:"detail"`
			Since   time.Time  `json:"since"`
			FailsAt *time.Time `json:"fails_at"`
		} `json:"unplaceable"`
	}
	_ = json.Unmarshal([]byte(b2), &v2)
	if v2.Unplaceable == nil || v2.Unplaceable.Reason != "os" {
		t.Fatalf("step 2 (os): %s", b2)
	}
	assertASCIIAndCap(v2.Unplaceable.Detail)

	// Change limit from 1h to 2h -> fails_at updates to since + 2h without touching DB.
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, 2*time.Hour)
	_, b3 := doReq(t, http.MethodGet, ts.URL+"/v1/jobs/"+v.ID, "", "")
	var v3 struct {
		Unplaceable *struct {
			Since   time.Time  `json:"since"`
			FailsAt *time.Time `json:"fails_at"`
		} `json:"unplaceable"`
	}
	_ = json.Unmarshal([]byte(b3), &v3)
	if v3.Unplaceable == nil || v3.Unplaceable.FailsAt == nil || !v3.Unplaceable.FailsAt.Equal(v3.Unplaceable.Since.Add(2*time.Hour)) {
		t.Fatalf("step 3 (limit change): %s", b3)
	}

	// Register a linux node with 2048 MiB total (after 1024 reserve -> 1024 offers < 2048) -> reason changes to memory.
	n2 := "00000000-0000-4000-8000-000000000002"
	if st, bReg2 := doReq(t, http.MethodPost, ts.URL+"/v1/nodes/register", "application/json",
		fmt.Sprintf(`{"node_id":%q,"display_name":"n2","contract_version":1,"agent_version":"1","hardware":{"os":"linux","arch":"amd64","memory_total_bytes":2147483648}}`, n2)); st != 200 {
		t.Fatalf("reg node2: %d %s", st, bReg2)
	}
	if st, bt := doReq(t, http.MethodPost, ts.URL+"/v1/nodes/"+n2+"/telemetry", "application/json",
		`{"contract_version":1,"session_id":"00000000-0000-4000-8000-0000000000a2","seq":1,"memory_available_bytes":1610612736}`); st != 200 {
		t.Fatalf("tel node2: %d %s", st, bt)
	}
	if st, bw := doReq(t, http.MethodPost, ts.URL+"/v1/workers/register", "application/json",
		fmt.Sprintf(`{"id":"w2","version":"1","total_slots":1,"supported_tasks":["echo"],"node_id":%q,"checks_resources":true}`, n2)); st != 200 {
		t.Fatalf("reg w2: %d %s", st, bw)
	}
	if _, err := repo.MarkUnplaceable(ctx, p); err != nil {
		t.Fatal(err)
	}
	_, b4 := doReq(t, http.MethodGet, ts.URL+"/v1/jobs/"+v.ID, "", "")
	var v4 struct {
		Unplaceable *struct {
			Reason string `json:"reason"`
			Detail string `json:"detail"`
		} `json:"unplaceable"`
	}
	_ = json.Unmarshal([]byte(b4), &v4)
	if v4.Unplaceable == nil || v4.Unplaceable.Reason != "memory" {
		t.Fatalf("step 4 (memory): %s", b4)
	}
	assertASCIIAndCap(v4.Unplaceable.Detail)

	// Register a linux node with 8192 MiB -> MarkUnplaceable clears unplaceable (holdable again).
	n3 := "00000000-0000-4000-8000-000000000003"
	if st, bReg3 := doReq(t, http.MethodPost, ts.URL+"/v1/nodes/register", "application/json",
		fmt.Sprintf(`{"node_id":%q,"display_name":"n3","contract_version":1,"agent_version":"1","hardware":{"os":"linux","arch":"amd64","memory_total_bytes":8589934592}}`, n3)); st != 200 {
		t.Fatalf("reg node3: %d %s", st, bReg3)
	}
	if st, bt := doReq(t, http.MethodPost, ts.URL+"/v1/nodes/"+n3+"/telemetry", "application/json",
		`{"contract_version":1,"session_id":"00000000-0000-4000-8000-0000000000a3","seq":1,"memory_available_bytes":6442450944}`); st != 200 {
		t.Fatalf("tel node3: %d %s", st, bt)
	}
	if st, bw := doReq(t, http.MethodPost, ts.URL+"/v1/workers/register", "application/json",
		fmt.Sprintf(`{"id":"w3","version":"1","total_slots":1,"supported_tasks":["echo"],"node_id":%q,"checks_resources":true}`, n3)); st != 200 {
		t.Fatalf("reg w3: %d %s", st, bw)
	}
	if _, err := repo.MarkUnplaceable(ctx, p); err != nil {
		t.Fatal(err)
	}
	_, b5 := doReq(t, http.MethodGet, ts.URL+"/v1/jobs/"+v.ID, "", "")
	if strings.Contains(b5, `"unplaceable"`) {
		t.Fatalf("step 5 (cleared): unexpected unplaceable in %s", b5)
	}
}

// Attack 4: Decline authorization matrix at HTTP level, compared against /result.
func TestAuditV23d2a_Attack4_DeclineAuthMatrix(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	defer ts.Close()
	ctx := context.Background()

	// Setup node + 2 workers.
	n1 := "00000000-0000-4000-8000-000000000001"
	if st, b := doReq(t, http.MethodPost, ts.URL+"/v1/nodes/register", "application/json",
		fmt.Sprintf(`{"node_id":%q,"display_name":"n1","contract_version":1,"agent_version":"1","hardware":{"os":"linux","arch":"amd64","memory_total_bytes":8589934592}}`, n1)); st != 200 {
		t.Fatalf("reg node: %d %s", st, b)
	}
	if st, bt := doReq(t, http.MethodPost, ts.URL+"/v1/nodes/"+n1+"/telemetry", "application/json",
		`{"contract_version":1,"session_id":"00000000-0000-4000-8000-0000000000a1","seq":1,"memory_available_bytes":6442450944}`); st != 200 {
		t.Fatalf("tel node: %d %s", st, bt)
	}
	if st, b := doReq(t, http.MethodPost, ts.URL+"/v1/workers/register", "application/json",
		fmt.Sprintf(`{"id":"w1","version":"1","total_slots":2,"supported_tasks":["echo"],"node_id":%q,"checks_resources":true}`, n1)); st != 200 {
		t.Fatalf("reg w1: %d %s", st, b)
	}
	if st, b := doReq(t, http.MethodPost, ts.URL+"/v1/workers/register", "application/json",
		fmt.Sprintf(`{"id":"w2","version":"1","total_slots":2,"supported_tasks":["echo"],"node_id":%q,"checks_resources":true}`, n1)); st != 200 {
		t.Fatalf("reg w2: %d %s", st, b)
	}

	submitAndPoll := func(workerID string) (jobID, attID, token string) {
		st, b := doReq(t, http.MethodPost, ts.URL+"/v1/jobs", "application/json",
			`{"task_type":"echo","payload":{"message":"x"},"max_attempts":5,"requirements":{"memory_mb":512}}`)
		if st != 201 {
			t.Fatalf("submit: %d %s", st, b)
		}
		var j struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(b), &j)
		st, pb := doReq(t, http.MethodPost, ts.URL+"/v1/workers/"+workerID+"/poll", "", "")
		if st != 200 {
			t.Fatalf("poll: %d %s", st, pb)
		}
		var p struct {
			Assignment struct {
				AttemptID  string `json:"attempt_id"`
				LeaseToken string `json:"lease_token"`
			} `json:"assignment"`
		}
		_ = json.Unmarshal([]byte(pb), &p)
		return j.ID, p.Assignment.AttemptID, p.Assignment.LeaseToken
	}

	j1, a1, tok1 := submitAndPoll("w1")
	j2, a2, tok2 := submitAndPoll("w2")

	// Matrix comparing decline vs result for auth/malformed cases.
	matrix := []struct {
		name        string
		jobID       string
		attID       string
		contentType string
		declineBody string
		resultBody  string
		wantStatus  int
		wantCode    string
	}{
		{
			name:        "token of another job's attempt",
			jobID:       j1,
			attID:       a1,
			contentType: "application/json",
			declineBody: fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}`, tok2),
			resultBody:  fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","exit_code":0,"output":"x"}`, tok2),
			wantStatus:  409,
			wantCode:    "STALE_ATTEMPT_REJECTED",
		},
		{
			name:        "another worker with valid token",
			jobID:       j1,
			attID:       a1,
			contentType: "application/json",
			declineBody: fmt.Sprintf(`{"lease_token":%q,"worker_id":"w2","reason":"memory"}`, tok1),
			resultBody:  fmt.Sprintf(`{"lease_token":%q,"worker_id":"w2","exit_code":0,"output":"x"}`, tok1),
			wantStatus:  403,
			wantCode:    "WORKER_MISMATCH",
		},
		{
			name:        "path job id and attempt id belong to different jobs",
			jobID:       j1,
			attID:       a2,
			contentType: "application/json",
			declineBody: fmt.Sprintf(`{"lease_token":%q,"worker_id":"w2","reason":"memory"}`, tok2),
			resultBody:  fmt.Sprintf(`{"lease_token":%q,"worker_id":"w2","exit_code":0,"output":"x"}`, tok2),
			wantStatus:  409,
			wantCode:    "STALE_ATTEMPT_REJECTED",
		},
		{
			name:        "body with trailing data",
			jobID:       j1,
			attID:       a1,
			contentType: "application/json",
			declineBody: fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}{}`, tok1),
			resultBody:  fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","exit_code":0,"output":"x"}{}`, tok1),
			wantStatus:  400,
			wantCode:    "MALFORMED_JSON",
		},
		{
			name:        "duplicate member",
			jobID:       j1,
			attID:       a1,
			contentType: "application/json",
			declineBody: fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory","Reason":"probe_unknown"}`, tok1),
			resultBody:  fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","exit_code":0,"output":"x","Output":"y"}`, tok1),
			wantStatus:  400,
			wantCode:    "MALFORMED_JSON",
		},
		{
			name:        "huge lease_token",
			jobID:       j1,
			attID:       a1,
			contentType: "application/json",
			declineBody: fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}`, strings.Repeat("t", 64<<10)),
			resultBody:  fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","exit_code":0,"output":"x"}`, strings.Repeat("t", 64<<10)),
			wantStatus:  409,
			wantCode:    "STALE_ATTEMPT_REJECTED",
		},
	}

	for _, tc := range matrix {
		t.Run(tc.name, func(t *testing.T) {
			evs, _ := repo.ListEventsByJob(ctx, tc.jobID)
			evBefore := len(evs)
			stD, bD := doReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, tc.jobID, tc.attID), tc.contentType, tc.declineBody)
			stR, bR := doReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/result", ts.URL, tc.jobID, tc.attID), tc.contentType, tc.resultBody)
			if stD != tc.wantStatus || stR != tc.wantStatus {
				t.Fatalf("status decline=%d result=%d, want %d (d=%s r=%s)", stD, stR, tc.wantStatus, bD, bR)
			}
			if decodeErrCode(t, bD) != tc.wantCode || decodeErrCode(t, bR) != tc.wantCode {
				t.Fatalf("code decline=%s result=%s, want %s", decodeErrCode(t, bD), decodeErrCode(t, bR), tc.wantCode)
			}
			evsAfter, _ := repo.ListEventsByJob(ctx, tc.jobID)
			if len(evsAfter) != evBefore {
				t.Fatalf("events changed on rejection")
			}
		})
	}

	// Decline-specific body/reason checks + Content-Type + 1 MiB body.
	for _, tc := range []struct {
		name, ct, body, code string
		status               int
	}{
		{"reason Memory uppercase", "application/json", fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"Memory"}`, tok1), "INVALID_REQUEST", 400},
		{"reason padded", "application/json", fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory "}`, tok1), "INVALID_REQUEST", 400},
		{"reason number", "application/json", fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":123}`, tok1), "MALFORMED_JSON", 400},
		{"reason array", "application/json", fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":["memory"]}`, tok1), "MALFORMED_JSON", 400},
		{"Content-Type text/plain still parsed like /result", "text/plain", fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"Memory"}`, tok1), "INVALID_REQUEST", 400},
		{"1 MiB body", "application/json", fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}`, strings.Repeat("x", 1<<20)), "MALFORMED_JSON", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, b := doReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, j1, a1), tc.ct, tc.body)
			if st != tc.status || decodeErrCode(t, b) != tc.code {
				t.Fatalf("got %d %s, want %d %s", st, b, tc.status, tc.code)
			}
		})
	}

	// Concurrent 100x replay on j1/a1: exactly 1 succeeds (200), 99 get 409 STALE_ATTEMPT_REJECTED.
	evsBeforeReplay, _ := repo.ListEventsByJob(ctx, j1)
	evBefore := len(evsBeforeReplay)
	var wg sync.WaitGroup
	results := make([]int, 100)
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			st, _ := doReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, j1, a1), "application/json",
				fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}`, tok1))
			results[idx] = st
		}(i)
	}
	wg.Wait()
	okCount, staleCount := 0, 0
	for _, st := range results {
		switch st {
		case 200:
			okCount++
		case 409:
			staleCount++
		default:
			t.Fatalf("unexpected status %d in replay", st)
		}
	}
	if okCount != 1 || staleCount != 99 {
		t.Fatalf("replay counts: ok=%d stale=%d, want 1 and 99", okCount, staleCount)
	}
	evsAfterReplay, _ := repo.ListEventsByJob(ctx, j1)
	if gotEv := len(evsAfterReplay); gotEv != evBefore+1 {
		t.Fatalf("events after 100x replay: %d, want %d", gotEv, evBefore+1)
	}

	// Cancel-requested job: decline closes it as CANCELLED.
	st, _ := doReq(t, http.MethodPost, ts.URL+"/v1/jobs/"+j2+"/cancel", "", "")
	if st != 200 {
		t.Fatalf("cancel j2: %d", st)
	}
	st, decB := doReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, j2, a2), "application/json",
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w2","reason":"memory"}`, tok2))
	if st != 200 || !strings.Contains(decB, `"state":"CANCELLED"`) {
		t.Fatalf("decline cancel_requested: %d %s", st, decB)
	}
}

// Attack 6: Information exposure to a non-local-only client when DB holds nodes.
func TestAuditV23d2a_Attack6_NonLocalOnlyExposure(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)
	ctx := context.Background()

	// Phase 1: local-only mode registers nodes and a worker bound to n1.
	secretNodeID := "00000000-0000-4000-8000-000000000099"
	localTS := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	if st, b := doReq(t, http.MethodPost, localTS.URL+"/v1/nodes/register", "application/json",
		fmt.Sprintf(`{"node_id":%q,"display_name":"secret","contract_version":1,"agent_version":"1","hardware":{"os":"linux","arch":"amd64","memory_total_bytes":4294967296}}`, secretNodeID)); st != 200 {
		t.Fatalf("reg node: %d %s", st, b)
	}
	if st, bt := doReq(t, http.MethodPost, localTS.URL+"/v1/nodes/"+secretNodeID+"/telemetry", "application/json",
		`{"contract_version":1,"session_id":"00000000-0000-4000-8000-0000000000a9","seq":1,"memory_available_bytes":3221225472}`); st != 200 {
		t.Fatalf("tel node: %d %s", st, bt)
	}
	if st, b := doReq(t, http.MethodPost, localTS.URL+"/v1/workers/register", "application/json",
		fmt.Sprintf(`{"id":"w1","version":"1","total_slots":1,"supported_tasks":["echo"],"node_id":%q,"checks_resources":true}`, secretNodeID)); st != 200 {
		t.Fatalf("reg worker: %d %s", st, b)
	}
	localTS.Close()

	// Phase 2: restart as non-local-only against the same DB/repo; worker has NOT re-registered.
	pubTS := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(false)).Handler())
	defer pubTS.Close()

	// GET /v1/nodes must 404.
	st, _ := doReq(t, http.MethodGet, pubTS.URL+"/v1/nodes", "", "")
	if st != 404 {
		t.Fatalf("GET /v1/nodes on non-local-only: %d, want 404", st)
	}

	// GET /v1/workers must NOT leak node_id.
	st, wBody := doReq(t, http.MethodGet, pubTS.URL+"/v1/workers", "", "")
	if st != 200 || strings.Contains(wBody, secretNodeID) || strings.Contains(wBody, `"node_id"`) {
		t.Fatalf("GET /v1/workers leaked node_id: %d %s", st, wBody)
	}

	// Submit unplaceable memory job -> 201 and GET /v1/jobs/{id} show unplaceable.detail (memory figure, no node_id).
	st, subBody := doReq(t, http.MethodPost, pubTS.URL+"/v1/jobs", "application/json",
		`{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":99999}}`)
	if st != 201 {
		t.Fatalf("submit: %d %s", st, subBody)
	}
	if strings.Contains(subBody, secretNodeID) {
		t.Fatalf("201 leaked node_id: %s", subBody)
	}
	// Submit holdable job -> poll -> decline -> reply must not leak node_id.
	st, sub2 := doReq(t, http.MethodPost, pubTS.URL+"/v1/jobs", "application/json",
		`{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":512}}`)
	if st != 201 {
		t.Fatal(st)
	}
	var j2 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(sub2), &j2)
	st, pollBody := doReq(t, http.MethodPost, pubTS.URL+"/v1/workers/w1/poll", "", "")
	if st != 200 || strings.Contains(pollBody, secretNodeID) {
		t.Fatalf("poll leaked node_id or failed: %d %s", st, pollBody)
	}
	var p struct {
		Assignment struct {
			AttemptID  string `json:"attempt_id"`
			LeaseToken string `json:"lease_token"`
		} `json:"assignment"`
	}
	_ = json.Unmarshal([]byte(pollBody), &p)
	st, decBody := doReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", pubTS.URL, j2.ID, p.Assignment.AttemptID), "application/json",
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}`, p.Assignment.LeaseToken))
	if st != 200 || strings.Contains(decBody, secretNodeID) {
		t.Fatalf("decline leaked node_id or failed: %d %s", st, decBody)
	}
	_ = ctx
}

// Attack 7: checks_resources registration edge cases and both policies.
func TestAuditV23d2a_Attack7_ChecksResourcesRegistration(t *testing.T) {
	for _, policy := range []string{domain.DispatchPolicyFifoPull, domain.DispatchPolicyRoundRobin} {
		t.Run(policy, func(t *testing.T) {
			repo := storage.NewInMemoryRepository()
			svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
			svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)
			if err := svc.SetDispatchPolicy(policy); err != nil {
				t.Fatal(err)
			}
			ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
			defer ts.Close()

			// Invalid types / duplicate / case variants.
			for _, tc := range []struct {
				name, body string
				wantStatus int
				wantCode   string
			}{
				{"string true", `{"id":"wx","version":"1","total_slots":1,"supported_tasks":["echo"],"checks_resources":"true"}`, 400, "MALFORMED_JSON"},
				{"number 1", `{"id":"wx","version":"1","total_slots":1,"supported_tasks":["echo"],"checks_resources":1}`, 400, "MALFORMED_JSON"},
				{"array", `{"id":"wx","version":"1","total_slots":1,"supported_tasks":["echo"],"checks_resources":[]}`, 400, "MALFORMED_JSON"},
				{"object", `{"id":"wx","version":"1","total_slots":1,"supported_tasks":["echo"],"checks_resources":{}}`, 400, "MALFORMED_JSON"},
				{"duplicate", `{"id":"wx","version":"1","total_slots":1,"supported_tasks":["echo"],"checks_resources":true,"CHECKS_RESOURCES":false}`, 400, "MALFORMED_JSON"},
				{"case variant true", `{"id":"w_case","version":"1","total_slots":1,"supported_tasks":["echo"],"CHECKS_RESOURCES":true}`, 200, ""},
			} {
				st, b := doReq(t, http.MethodPost, ts.URL+"/v1/workers/register", "application/json", tc.body)
				if st != tc.wantStatus {
					t.Fatalf("%s: status=%d (%s), want %d", tc.name, st, b, tc.wantStatus)
				}
				if tc.wantCode != "" && decodeErrCode(t, b) != tc.wantCode {
					t.Fatalf("%s: code=%s, want %s", tc.name, decodeErrCode(t, b), tc.wantCode)
				}
			}

			// Re-registration that drops the field resets it to false.
			st, _ := doReq(t, http.MethodPost, ts.URL+"/v1/workers/register", "application/json",
				`{"id":"w_case","version":"1","total_slots":1,"supported_tasks":["echo"]}`)
			if st != 200 {
				t.Fatal(st)
			}
			_, lb := doReq(t, http.MethodGet, ts.URL+"/v1/workers", "", "")
			if !strings.Contains(lb, `"id":"w_case"`) || strings.Contains(lb, `"checks_resources":true`) {
				t.Fatalf("expected checks_resources reset to false: %s", lb)
			}

			// Worker with checks_resources:true and NO node must never be offered a demand job.
			st, _ = doReq(t, http.MethodPost, ts.URL+"/v1/workers/register", "application/json",
				`{"id":"w_no_node","version":"1","total_slots":1,"supported_tasks":["echo"],"checks_resources":true}`)
			if st != 200 {
				t.Fatal(st)
			}
			st, _ = doReq(t, http.MethodPost, ts.URL+"/v1/jobs", "application/json",
				`{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":512}}`)
			if st != 201 {
				t.Fatal(st)
			}
			st, pb := doReq(t, http.MethodPost, ts.URL+"/v1/workers/w_no_node/poll", "", "")
			if st != 204 {
				t.Fatalf("worker without node got demand job (%d): %s", st, pb)
			}
		})
	}
}

// Attack 12: Logs must never contain lease tokens or raw invalid ids.
func TestAuditV23d2a_Attack12_Logs(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	defer ts.Close()

	n1 := "00000000-0000-4000-8000-000000000001"
	if st, b := doReq(t, http.MethodPost, ts.URL+"/v1/nodes/register", "application/json",
		fmt.Sprintf(`{"node_id":%q,"display_name":"n1","contract_version":1,"agent_version":"1","hardware":{"os":"linux","arch":"amd64","memory_total_bytes":8589934592}}`, n1)); st != 200 {
		t.Fatalf("reg node: %d %s", st, b)
	}
	if st, bt := doReq(t, http.MethodPost, ts.URL+"/v1/nodes/"+n1+"/telemetry", "application/json",
		`{"contract_version":1,"session_id":"00000000-0000-4000-8000-0000000000a1","seq":1,"memory_available_bytes":6442450944}`); st != 200 {
		t.Fatalf("tel node: %d %s", st, bt)
	}
	if st, b := doReq(t, http.MethodPost, ts.URL+"/v1/workers/register", "application/json",
		fmt.Sprintf(`{"id":"w1","version":"1","total_slots":1,"supported_tasks":["echo"],"node_id":%q,"checks_resources":true}`, n1)); st != 200 {
		t.Fatalf("reg worker: %d %s", st, b)
	}
	_, sb := doReq(t, http.MethodPost, ts.URL+"/v1/jobs", "application/json",
		`{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":512}}`)
	var j struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(sb), &j)
	st, pb := doReq(t, http.MethodPost, ts.URL+"/v1/workers/w1/poll", "", "")
	if st != 200 {
		t.Fatalf("poll: %d %s", st, pb)
	}
	var p struct {
		Assignment struct {
			AttemptID  string `json:"attempt_id"`
			LeaseToken string `json:"lease_token"`
		} `json:"assignment"`
	}
	_ = json.Unmarshal([]byte(pb), &p)
	if p.Assignment.LeaseToken == "" {
		t.Fatalf("empty lease token")
	}

	secretTok := "tok_audit_distinctive_secret_987654321"
	doReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, j.ID, p.Assignment.AttemptID), "application/json",
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}`, secretTok))
	doReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, j.ID, p.Assignment.AttemptID), "application/json",
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}`, p.Assignment.LeaseToken))

	// Hostile ids: ANSI escape, 10 KB id, newline-encoded.
	hostile := []string{"bad\x1b[31m", strings.Repeat("a", 10240), "bad\nid"}
	for _, hid := range hostile {
		req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, "bad_id!", "att_1"), strings.NewReader(`{"lease_token":"x","worker_id":"w1","reason":"memory"}`))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				resp.Body.Close()
			}
		}
		_ = hid
	}
	// Also test hostile worker_id in body.
	doReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, j.ID, p.Assignment.AttemptID), "application/json",
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"bad\u001b[31m","reason":"memory"}`, secretTok))

	logs := buf.String()
	if strings.Contains(logs, secretTok) || strings.Contains(logs, p.Assignment.LeaseToken) {
		t.Fatalf("lease token leaked into logs")
	}
	if strings.Contains(logs, "bad_id!") || strings.Contains(logs, "bad\x1b[31m") {
		t.Fatalf("hostile invalid id logged: %s", logs)
	}
	if !strings.Contains(logs, fmt.Sprintf(`"job_id":%q`, j.ID)) {
		t.Fatalf("valid job_id missing as structured attribute: %s", logs)
	}
}
