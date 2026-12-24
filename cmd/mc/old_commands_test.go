package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const oldGolden = "testdata/old_commands.golden"

// oldNode has a pending credential, for node approve.
const oldNode = `{"nodes":[{"node_id":"11111111-1111-4111-8111-111111111111","display_name":"desk\u001b[31m","state":"pending","credentials":[{"serial":"0a","fingerprint_sha256":"sha256:ab","state":"pending","not_after":"2027-01-01T00:00:00Z"}]}]}`

// oldReplies are fixed answers per route, with control characters where a worker or a task could put them.
var oldReplies = map[string]string{
	"POST /v1/jobs":                            `201 {"id":"job_1_aaaaaaaaaaaa","task_type":"echo","state":"QUEUED","max_attempts":3}`,
	"GET /v1/jobs/job_ok":                      `200 {"id":"job_ok","task_type":"echo","state":"SUCCEEDED","current_attempt_id":"att_1","created_at":"2026-12-24T10:00:00Z","updated_at":"2026-12-24T10:00:01Z","result":{"exit_code":0,"output":"hi\u001b[31m\nthere","error":""}}`,
	"GET /v1/jobs/job_bad":                     `200 {"id":"job_bad","task_type":"sleep","state":"FAILED","max_attempts":3,"created_at":"2026-12-24T10:00:00Z","updated_at":"2026-12-24T10:00:01Z"}`,
	"GET /v1/jobs/job_bad/attempts":            `200 {"job_id":"job_bad","attempts":[{"id":"att_9","attempt_no":1,"worker_id":"w\u0007","state":"FAILED","error_class":"PERMANENT","exit_code":1,"error":"boom","started_at":"2026-12-24T10:00:00Z"}]}`,
	"GET /v1/jobs/job_odd":                     `200 not json`,
	"GET /v1/workers":                          `200 {"workers":[{"id":"w1","status":"DRAINING","total_slots":2,"available_slots":2,"supported_tasks":["echo"],"last_heartbeat_at":"2026-12-24T10:00:00Z"}]}`,
	"POST /v1/admin/clients":                   `201 {"id":"cl_1","name":"ci"}`,
	"GET /v1/admin/clients":                    `200 {"clients":[{"id":"cl_1","name":"ci","scopes":["jobs:read"],"created_at":"2026-12-24T10:00:00Z"}]}`,
	"POST /v1/admin/clients/cl_1/disable":      `200 {}`,
	"POST /v1/admin/tokens":                    `201 {"id":"tok_1","expires_at":"2027-01-01T00:00:00Z","token":"mct_raw"}`,
	"GET /v1/admin/tokens":                     `200 {"tokens":[{"id":"tok_1","client_id":"cl_1","created_at":"a","expires_at":"b"}]}`,
	"POST /v1/admin/tokens/tok_1/revoke":       `200 {}`,
	"POST /v1/admin/enroll-tokens":             `201 {"id":"et_1","expires_at":"2027-01-01T00:00:00Z","token":"mce_raw"}`,
	"POST /v1/admin/enroll-tokens/et_1/revoke": `200 {}`,
	"GET /v1/admin/nodes/credentials":          `200 ` + oldNode,
	"POST /v1/admin/nodes/11111111-1111-4111-8111-111111111111/approve": `200 {}`,
	"POST /v1/admin/nodes/11111111-1111-4111-8111-111111111111/revoke":  `200 {}`,
	"POST /v1/admin/workers/w1/drain":                                   `200 {}`,
	"POST /v1/admin/workers/w1/undrain":                                 `200 {}`,
	"GET /v1/admin/audit":                                               `200 {"events":[{"id":1,"at":"2026-12-24T10:00:00Z","actor_kind":"client","actor_id":"cl_1","event":"client.created","target":"cl_2","details":{"name":"x"}}]}`,
}

// replyServer answers from replies ("<status> <body>", by method and path) and records every request.
func replyServer(t *testing.T, replies map[string]string) (url string, requests func() []string) {
	t.Helper()
	var reqs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		reqs = append(reqs, strings.TrimSpace(fmt.Sprintf("%s %s %s %s", r.Method, r.URL.RequestURI(), r.Header.Get("Content-Type"), body)))
		reply, ok := replies[r.Method+" "+r.URL.Path]
		if !ok {
			reply = `404 {"error":{"code":"JOB_NOT_FOUND","message":"job not found"}}`
		}
		var status int
		_, _ = fmt.Sscan(reply[:3], &status)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply[4:])
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string { out := reqs; reqs = nil; return out }
}

// mcEnv points mc at url with no other setting and an empty settings directory.
func mcEnv(t *testing.T, url string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MINICLOUD_COORDINATOR_URL", url)
	for _, k := range []string{"MINICLOUD_CA_FILE", "MINICLOUD_TOKEN_FILE", "MINICLOUD_TOKEN", "MINICLOUD_HTTP_TIMEOUT"} {
		t.Setenv(k, "")
	}
	t.Cleanup(func() { saved = settings{} })
}

// answer sets what stdin holds and whether it is a terminal.
func answer(t *testing.T, terminal bool, text string) {
	t.Helper()
	oldIn, oldTerm := stdin, isTerminal
	stdin, isTerminal = strings.NewReader(text), func() bool { return terminal }
	t.Cleanup(func() { stdin, isTerminal = oldIn, oldTerm })
}

// TestMC_OldCommandsUnchanged runs every command of v1.5.0 and compares requests, stdout, stderr and exit
// code with a stored copy. The copy was recorded with an mc built from origin/main 86356df, before the short
// commands: MC_RECORD_WITH=<that binary> go test -run TestMC_OldCommandsUnchanged ./cmd/mc
func TestMC_OldCommandsUnchanged(t *testing.T) {
	url, requests := replyServer(t, oldReplies)
	mcEnv(t, url)
	node := "11111111-1111-4111-8111-111111111111"
	var got strings.Builder
	for _, tc := range []struct{ stdin, args string }{
		{"", `submit|--task|echo|--payload|"hello"`},
		{"", `submit|--task|sleep|--payload|{"duration_ms":5000}|--timeout|30|--max-attempts|2`},
		{"", `submit|--payload|{}`}, {"", `submit|--task|echo|--payload|{`}, {"", `submit|--nope`},
		{"", `get`}, {"", `get|job_ok`}, {"", `get|job_bad`}, {"", `get|job_none`}, {"", `get|job_odd`}, {"", `get|last`},
		{"", `attempts`}, {"", `attempts|job_bad`}, {"", `attempts|job_none`}, {"", `workers`},
		{"", `admin`}, {"", `admin|nope`}, {"", `admin|nope|nope`},
		{"", `admin|client|create|ci|--scopes|jobs:read`}, {"", `admin|client|create`}, {"", `admin|client|list`},
		{"", `admin|client|revoke|cl_1`}, {"", `admin|client|revoke|../x`},
		{"", `admin|token|create|--client|ci`}, {"", `admin|token|create`}, {"", `admin|token|list`}, {"", `admin|token|revoke|tok_1`},
		{"", `admin|enroll-token|create`}, {"", `admin|enroll-token|create|--expires|25h`}, {"", `admin|enroll-token|revoke|et_1`},
		{"", `admin|node|list`}, {"y\n", `admin|node|approve|` + node}, {"", `admin|node|approve|` + node}, {"", `admin|node|approve|` + node + `|--yes`},
		{"", `admin|node|approve|` + node + `|--fingerprint|sha256:ab|--yes`}, {"", `admin|node|revoke|` + node},
		{"", `admin|worker|drain|w1`}, {"", `admin|worker|drain|w1|--wait`}, {"", `admin|worker|undrain|w1`},
		{"", `admin|audit`}, {"", `admin|audit|--since|24h|--limit|5|--json`}, {"", `admin|audit|--limit|0`},
	} {
		args := strings.Split(tc.args, "|")
		var out, errs string
		var code int
		if bin := os.Getenv("MC_RECORD_WITH"); bin != "" {
			var o, e bytes.Buffer
			cmd := exec.Command(bin, args...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(tc.stdin), &o, &e
			err := cmd.Run()
			if ee := new(exec.ExitError); errors.As(err, &ee) {
				code = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			out, errs = o.String(), e.String()
		} else {
			answer(t, false, tc.stdin)
			out, errs, code = run(t, dispatch, args...)
		}
		fmt.Fprintf(&got, "$ mc %s\nrequests: %q\nexit: %d\nstdout:\n%sstderr:\n%s\n", strings.Join(args, " "), requests(), code, out,
			strings.ReplaceAll(errs, url, "http://COORDINATOR"))
	}
	if os.Getenv("MC_RECORD_WITH") != "" {
		if err := os.WriteFile(oldGolden, []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(oldGolden)
	if err != nil {
		t.Fatal(err)
	}
	g, w := strings.Split(got.String(), "\n"), strings.Split(string(want), "\n")
	for i := range min(len(g), len(w)) {
		if g[i] != w[i] {
			t.Fatalf("line %d of the old commands changed:\n got %q\nwant %q", i+1, g[i], w[i])
		}
	}
	if len(g) != len(w) {
		t.Fatalf("%d lines, want %d", len(g), len(w))
	}
}

// replySequence answers every request with the next reply; requests returns how many came.
func replySequence(t *testing.T, replies ...string) (url string, requests func() int) {
	t.Helper()
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := replies[min(n, len(replies)-1)]
		n++
		var status int
		_, _ = fmt.Sscan(reply[:3], &status)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply[4:])
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() int { return n }
}
