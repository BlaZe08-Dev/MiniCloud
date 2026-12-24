package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

const (
	nodeA = "11111111-1111-4111-8111-111111111111"
	nodeB = "1111ffff-1111-4111-8111-111111111111"
	image = "registry.example/go@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func with(base map[string]string, kv ...string) map[string]string {
	m := map[string]string{}
	for k, v := range base {
		m[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

// TestMC_EveryRowOfTheTable: each new command sends the request of the older command it replaces.
func TestMC_EveryRowOfTheTable(t *testing.T) {
	url, requests := replyServer(t, with(oldReplies,
		"GET /v1/jobs", `200 {"jobs":[{"id":"job_4_cc36fcb7c9f5","task_type":"echo","state":"RUNNING"}],"next_cursor":null}`,
		"GET /v1/jobs/job_4_cc36fcb7c9f5", `200 {"id":"job_4_cc36fcb7c9f5","task_type":"echo","state":"RUNNING"}`,
		"GET /v1/jobs/job_4_cc36fcb7c9f5/attempts", `200 {"job_id":"job_4_cc36fcb7c9f5","attempts":[]}`,
		"POST /v1/jobs/job_4_cc36fcb7c9f5/cancel", `200 {"state":"CANCELLED"}`))
	mcEnv(t, url)
	answer(t, true, "")
	job := "job_4_cc36fcb7c9f5"
	for _, tc := range []struct{ old, new, stdin, only string }{
		{`submit|--task|echo|--payload|"hello"`, `run|echo|hello`, "", ""},
		{`submit|--task|echo|--payload|"hello <big> world"`, `run|echo|hello|<big>|world`, "", ""},
		{`submit|--task|sleep|--payload|{"duration_ms":5000}`, `run|sleep|5s`, "", ""},
		{`submit|--task|sha256_loop|--payload|{"iterations":1000,"input":"x"}`, `run|sha256_loop|x|--times|1000`, "", ""},
		{`get|` + job, `show|` + job, "", "GET /v1/jobs/" + job},
		{`attempts|` + job, `show|last`, "", "GET /v1/jobs/" + job + "/attempts"},
		{`workers`, `machines`, "", "GET /v1/workers"},
		{`admin|node|list`, `machines`, "", "GET /v1/admin/nodes/credentials"},
		{`admin|enroll-token|create`, `machines|add`, "", ""},
		{`admin|node|approve|` + nodeA, `machines|approve|1111`, "y\n", "POST"},
		{`admin|worker|drain|w1`, `machines|pause|w1`, "", "POST"},
		{`admin|worker|undrain|w1`, `machines|resume|w1`, "", "POST"},
		{`admin|node|revoke|` + nodeA, `machines|remove|1111`, "y\n", "POST"},
		{`admin|client|create|ann`, `people|add|ann`, "", "POST /v1/admin/clients"},
		{`admin|token|create|--client|ann`, `people|add|ann`, "", "POST /v1/admin/tokens"},
		{`admin|client|revoke|cl_1`, `people|remove|ci`, "y\n", "POST"},
		{`admin|audit|--since|24h`, `history`, "", ""},
	} {
		sent := func(cmd string) string {
			stdin = strings.NewReader(tc.stdin)
			requests()
			if _, errs, code := run(t, dispatch, strings.Split(cmd, "|")...); code != 0 {
				t.Errorf("mc %s: exit %d: %s", cmd, code, errs)
			}
			var out []string
			for _, r := range requests() {
				if !strings.HasPrefix(r+" ", tc.only+" ") && (tc.only != "POST" || !strings.HasPrefix(r, "POST ")) && tc.only != "" {
					continue
				}
				i := strings.Index(r, "{")
				if i < 0 {
					out = append(out, r)
					continue
				}
				var v any // same JSON, whatever the member order
				if err := json.Unmarshal([]byte(r[i:]), &v); err != nil {
					t.Fatal(err)
				}
				b, _ := json.Marshal(v)
				out = append(out, r[:i]+string(b))
			}
			return strings.Join(out, "\n")
		}
		if o, n := sent(tc.old), sent(tc.new); o == "" || o != n {
			t.Errorf("mc %s sent\n%s\nmc %s sent\n%s", tc.old, o, tc.new, n)
		}
	}
	for cmd, want := range map[string]string{
		"list --state failed --limit 5": "GET /v1/jobs?limit=5&state=FAILED",
		"list --all --after 5.job_x":    "GET /v1/jobs?after=5.job_x&all=true&limit=20",
		"list":                          "GET /v1/jobs?limit=20",
		"stop cc36":                     "GET /v1/jobs?limit=200\nGET /v1/jobs/" + job + "\nPOST /v1/jobs/" + job + "/cancel",
		"run echo hi --memory 2GB":      `POST /v1/jobs application/json {"payload":"hi","requirements":{"memory_mb":2048},"task_type":"echo","timeout_seconds":60}`,
	} {
		run(t, dispatch, strings.Fields(cmd)...)
		if got := strings.Join(requests(), "\n"); got != want {
			t.Errorf("mc %s sent\n%s\nwant\n%s", cmd, got, want)
		}
	}
}

// TestMC_ShortIDAmbiguousDoesNothing: when a short job ID, machine ID or name matches more than one, all
// matches are listed and nothing but reads is sent, whatever the answer would be.
func TestMC_ShortIDAmbiguousDoesNothing(t *testing.T) {
	url, requests := replyServer(t, map[string]string{
		"GET /v1/jobs":                    `200 {"jobs":[{"id":"job_9_cc36aaaaaaaa","state":"RUNNING"},{"id":"job_4_cc36fcb7c9f5","state":"RUNNING"},{"id":"job_5_00cc36000000","state":"RUNNING"}],"next_cursor":null}`,
		"GET /v1/workers":                 `200 {"workers":[{"id":"w1","node_id":"` + nodeA + `"},{"id":"w2","node_id":"` + nodeA + `"}]}`,
		"GET /v1/admin/nodes/credentials": `200 {"nodes":[{"node_id":"` + nodeA + `"},{"node_id":"` + nodeB + `"}]}`,
		"GET /v1/admin/clients":           `200 {"clients":[{"id":"cl_1","name":"ann"},{"id":"cl_2","name":"ann"},{"id":"cl_3","name":"bob","disabled_at":"x"}]}`,
	})
	mcEnv(t, url)
	for cmd, listed := range map[string]string{
		"stop cc36": "job_9_cc36aaaaaaaa job_4_cc36fcb7c9f5", "show CC36": "job_4_cc36fcb7c9f5", "wait cc36": "job_4_cc36fcb7c9f5",
		"machines remove 1111 --yes": nodeA + " " + nodeB, "machines approve 1111 --fingerprint sha256:ab --yes": nodeB,
		"machines pause 11111111": "w1 w2", "people remove ann --yes": "cl_1 cl_2",
	} {
		answer(t, true, "y\n")
		_, errs, code := run(t, dispatch, strings.Fields(cmd)...)
		if code != 1 || !strings.Contains(errs, "nothing was done") {
			t.Errorf("mc %s: exit %d %q", cmd, code, errs)
		}
		for _, id := range strings.Fields(listed) {
			if !strings.Contains(errs, id) {
				t.Errorf("mc %s does not list %s: %q", cmd, id, errs)
			}
		}
		if strings.Contains(errs, "job_5_") {
			t.Errorf("mc %s matched inside the random part: %q", cmd, errs)
		}
		if r := strings.Join(requests(), "\n"); strings.Contains(r, "POST") {
			t.Errorf("mc %s sent\n%s", cmd, r)
		}
	}
	// Not an ID at all, too short, or the part every ID shares: refused without a request.
	for _, arg := range []string{"cc3", "job", "xyzz", "../v1", "job_1/../../admin", "LAST"} {
		if _, errs, code := run(t, dispatch, "stop", arg); code != 1 || len(requests()) != 0 {
			t.Errorf("mc stop %s: exit %d %q, or a request was sent", arg, code, errs)
		}
	}
	if _, errs, code := run(t, dispatch, "people", "remove", "bob", "--yes"); code != 1 || !strings.Contains(errs, "nobody") {
		t.Errorf("removing a person without access: %d %q", code, errs)
	}
}

// TestMC_ShortIDSearchesPages: a match on a later page counts, so a second match there is not missed.
func TestMC_ShortIDSearchesPages(t *testing.T) {
	repo, tok := jobServer(t)
	owner := "cl_alice"
	for i := range 250 {
		id := fmt.Sprintf("job_%d_%012x", i, 0xaaaa00000000+i)
		if i == 0 || i == 249 {
			id = fmt.Sprintf("job_%d_bbbb%08x", i, i)
		}
		submitAs(t, repo, id, &owner, time.Now().Add(time.Duration(i)*time.Second))
	}
	t.Setenv("MINICLOUD_TOKEN_FILE", tok["alice"])
	if _, errs, code := run(t, dispatch, "stop", "bbbb"); code != 1 || !strings.Contains(errs, "2 of your jobs match") {
		t.Errorf("match on page 2 missed: %d %q", code, errs)
	}
	if out, errs, code := run(t, dispatch, "show", "bbbb00000000"); code != 0 || !strings.Contains(out, "job_0_bbbb00000000") {
		t.Errorf("show of a job on page 2: %d %q %q", code, out, errs)
	}
}

// TestMC_TypoRunsNothing: one suggestion, exit 1, no request.
func TestMC_TypoRunsNothing(t *testing.T) {
	url, requests := replyServer(t, oldReplies)
	mcEnv(t, url)
	for cmd, want := range map[string]string{
		"lsit": `"list"`, "stp cc36": `"stop"`, "machine": `"machines"`, "sumbit --task echo": `"submit"`, "run eco hi": `"echo"`,
		"machines aprove 1111": `"machines approve"`, "people rmove ann --yes": `"people remove"`,
		"xyzzyx": "unknown command", "list --stat failed": "not defined", "stop": "usage", "stop a b": "Usage|usage", "run": "usage",
		"run sleep": "sleep needs", "run sleep soon": "sleep needs", "run echo": "usage", "run echo hi --memory 2": "--memory", "run echo hi --memory 9999999GB": "--memory",
		"run echo hi --memory 0MB": "--memory", "run echo hi --times 5": "--times", "run echo hi --timeout 1ms": "--timeout", "setup now": "usage",
	} {
		out, errs, code := run(t, dispatch, strings.Fields(cmd)...)
		ok := false
		for _, w := range strings.Split(want, "|") {
			ok = ok || strings.Contains(errs, w)
		}
		if code != 1 || out != "" || !ok || strings.Count(errs, "did you mean") > 1 {
			t.Errorf("mc %s: exit %d stdout %q stderr %q, want %s", cmd, code, out, errs, want)
		}
		if r := requests(); len(r) != 0 {
			t.Errorf("mc %s sent %q", cmd, r)
		}
	}
	if out, _, code := run(t, dispatch); code != 1 || strings.Count(out, "\n  mc ") != 6 {
		t.Errorf("mc alone: exit %d, %q; want exit 1 as before and six commands", code, out)
	}
	if out, _, _ := run(t, dispatch, "help", "all"); !strings.Contains(out, "mc submit --task") || !strings.Contains(out, "MINICLOUD_TOKEN_FILE") {
		t.Errorf("help all lacks the older commands: %q", out)
	}
}

// TestMC_AsksOnlyAtATerminal (C6): without a terminal a command that asks stops with an error, even when
// "y" is piped in; silence and anything but y mean no; --yes goes on.
func TestMC_AsksOnlyAtATerminal(t *testing.T) {
	url, requests := replyServer(t, oldReplies)
	mcEnv(t, url)
	posts := func() bool { return strings.Contains(strings.Join(requests(), "\n"), "POST") }
	for _, cmd := range []string{"machines remove 1111", "people remove ci", "machines approve 1111"} {
		for _, tc := range []struct {
			terminal bool
			stdin    string
			goes     bool
		}{{false, "y\n", false}, {false, "", false}, {true, "", false}, {true, "\n", false}, {true, "n\n", false}, {true, "yess\n", false}, {true, "y\n", true}} {
			answer(t, tc.terminal, tc.stdin)
			_, errs, code := run(t, dispatch, strings.Fields(cmd)...)
			if sent := posts(); sent != tc.goes || (code == 0) != tc.goes {
				t.Errorf("mc %s, terminal %v, answer %q: sent %v, exit %d, %q", cmd, tc.terminal, tc.stdin, sent, code, errs)
			}
			if !tc.terminal && !strings.Contains(errs, "--yes") {
				t.Errorf("mc %s without a terminal: %q does not name --yes", cmd, errs)
			}
		}
	}
	answer(t, false, "")
	for _, cmd := range []string{"machines remove 1111 --yes", "people remove ci --yes", "machines approve 1111 --yes --fingerprint sha256:ab"} {
		if _, errs, code := run(t, dispatch, strings.Fields(cmd)...); code != 0 || !posts() {
			t.Errorf("mc %s: exit %d %q", cmd, code, errs)
		}
	}
	// --yes never approves a fingerprint nobody compared.
	for _, cmd := range []string{"machines approve 1111 --yes", "machines approve 1111 --yes --fingerprint sha256:cd"} {
		if _, _, code := run(t, dispatch, strings.Fields(cmd)...); code != 1 || posts() {
			t.Errorf("mc %s approved", cmd)
		}
	}
	if _, errs, code := run(t, dispatch, "setup"); code != 1 || !strings.Contains(errs, "no terminal") {
		t.Errorf("setup without a terminal: %d %q", code, errs)
	}
}

// jobServer is authCoordinator with the people alice, bob and root (admin); it returns the repository and
// a token file for each.
func jobServer(t *testing.T) (*storage.InMemoryRepository, map[string]string) {
	t.Helper()
	url, caFile, repo := authCoordinatorRepo(t)
	mcEnv(t, url)
	t.Setenv("MINICLOUD_CA_FILE", caFile)
	files := map[string]string{}
	for name, scopes := range map[string][]string{"alice": storage.DefaultClientScopes, "bob": storage.DefaultClientScopes, "root": {storage.ScopeAdmin}} {
		if err := repo.CreateClient(context.Background(), &storage.APIClient{ID: "cl_" + name, Name: name, Scopes: scopes}); err != nil {
			t.Fatal(err)
		}
		raw, hash, _ := storage.NewAPIToken()
		if err := repo.CreateToken(context.Background(), name, &storage.APIToken{ID: "tok_" + name, Hash: hash}, time.Hour); err != nil {
			t.Fatal(err)
		}
		files[name] = filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(files[name], []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return repo, files
}

// TestMC_OnlyOwnJobs (C2, C3) over the real server: neither list, last nor a short ID reaches another
// person's job, for an admin too; list --all is the only way to it, and only the coordinator allows it.
func TestMC_OnlyOwnJobs(t *testing.T) {
	repo, tok := jobServer(t)
	alice, bob := "cl_alice", "cl_bob"
	now := time.Now()
	submitAs(t, repo, "job_1_aaaa11111111", &alice, now)
	submitAs(t, repo, "job_2_bbbb22222222", &bob, now.Add(time.Second))
	submitAs(t, repo, "job_3_cccc33333333", nil, now.Add(2*time.Second))

	as := func(who string, args ...string) (string, int) {
		t.Helper()
		t.Setenv("MINICLOUD_TOKEN_FILE", tok[who])
		out, errs, code := run(t, dispatch, args...)
		return out + errs, code
	}
	foreign := func(who, out string) {
		t.Helper()
		if strings.Contains(out, "bbbb2") || strings.Contains(out, "cccc3") || who != "alice" && strings.Contains(out, "aaaa1") {
			t.Errorf("%s sees somebody else's job: %q", who, out)
		}
	}
	for _, args := range [][]string{{"list"}, {"list", "--json"}, {"list", "--limit", "200", "--state", "queued"}, {"show", "last"}, {"status"}} {
		out, _ := as("alice", args...)
		foreign("alice", out)
		if !strings.Contains(out, "job_1_aaaa11111111") {
			t.Errorf("mc %v does not show alice's job: %q", args, out)
		}
	}
	for _, args := range [][]string{{"show", "bbbb"}, {"stop", "bbbb"}, {"wait", "cccc"}, {"stop", "bbbb22222222"}, {"list", "--all"}} {
		if out, code := as("alice", args...); code != 1 || strings.Contains(out, "job_2") || strings.Contains(out, "job_3") {
			t.Errorf("alice mc %v: exit %d %q", args, code, out)
		}
	}
	for _, args := range [][]string{{"list"}, {"show", "last"}, {"stop", "last"}, {"stop", "aaaa"}} {
		out, _ := as("root", args...)
		foreign("root", out)
	}
	if out, code := as("root", "stop", "last"); code != 1 || !strings.Contains(out, "you have no jobs yet") {
		t.Errorf("root stop last: %d %q", code, out)
	}
	if out, code := as("root", "list", "--all"); code != 0 || strings.Count(out, "job_") != 3 {
		t.Errorf("root list --all: %d %q", code, out)
	}
	if j, _ := repo.GetJob(context.Background(), "job_1_aaaa11111111"); j.State != "QUEUED" {
		t.Errorf("alice's job is %s after somebody else's stop", j.State)
	}
	// last is read at that moment: a newer job of the same person moves it, bob's never does. stop says which.
	submitAs(t, repo, "job_4_dddd44444444", &alice, now.Add(3*time.Second))
	submitAs(t, repo, "job_5_eeee55555555", &bob, now.Add(4*time.Second))
	if out, code := as("alice", "stop", "last", "--yes"); code != 0 || !strings.Contains(out, "Stopping job job_4_dddd44444444 (echo, QUEUED)") {
		t.Errorf("alice stop last: %d %q", code, out)
	}
	if out, code := as("alice", "stop", "last"); code != 1 || !strings.Contains(out, "already ended") {
		t.Errorf("second stop: %d %q", code, out)
	}
	if out, code := as("alice", "wait", "last"); code != 1 || !strings.Contains(out, "CANCELLED") {
		t.Errorf("wait for a cancelled job: %d %q", code, out)
	}
}

// TestMC_StopLast: "last" shows the job and asks, a named job stops at once, and what is stopped is the job
// that was shown, even if a newer one starts while the question is open.
func TestMC_StopLast(t *testing.T) {
	const first, newer = "job_1_aaaa11111111", "job_2_bbbb22222222"
	one := func(id, state string) string { return `{"id":"` + id + `","task_type":"echo","state":"` + state + `"}` }
	replies := map[string]string{}
	url, requests := replyServer(t, replies)
	mcEnv(t, url)
	// newAnswer resets the coordinator; when the answer is read, a newer job exists and first is in state now.
	newAnswer := func(terminal bool, text, now string) {
		answer(t, terminal, text)
		clear(replies)
		replies["GET /v1/jobs"] = `200 {"jobs":[` + one(first, "RUNNING") + `]}`
		for _, id := range []string{first, newer} {
			replies["GET /v1/jobs/"+id] = `200 ` + one(id, "RUNNING")
			replies["POST /v1/jobs/"+id+"/cancel"] = `200 {"state":"CANCEL_REQUESTED"}`
		}
		stdin = io.MultiReader(readFunc(func([]byte) (int, error) {
			replies["GET /v1/jobs"] = `200 {"jobs":[` + one(newer, "RUNNING") + `,` + one(first, now) + `]}`
			replies["GET /v1/jobs/"+first] = `200 ` + one(first, now)
			if now != "RUNNING" {
				replies["POST /v1/jobs/"+first+"/cancel"] = `409 {"error":{"code":"JOB_ALREADY_TERMINAL"}}`
			}
			return 0, io.EOF
		}), stdin)
	}
	const question = "Stop job " + first + " (echo, RUNNING)? [y/N]"
	for _, tc := range []struct {
		cmd      string
		terminal bool
		stdin    string
		asks     bool
		stops    bool
	}{
		{"stop last", true, "y\n", true, true}, {"stop last", true, "YES\n", true, true},
		{"stop last", true, "", true, false}, {"stop last", true, "\n", true, false}, {"stop last", true, "n\n", true, false}, {"stop last", true, "yep\n", true, false},
		{"stop last", false, "y\n", false, false}, {"stop last --yes", false, "", false, true}, {"stop last --yes", true, "", false, true},
		{"stop aaaa", false, "", false, true}, {"stop aaaa", true, "", false, true}, {"stop " + first, false, "", false, true}, {"stop " + first, true, "", false, true},
	} {
		newAnswer(tc.terminal, tc.stdin, "RUNNING")
		requests()
		out, errs, code := run(t, dispatch, strings.Fields(tc.cmd)...)
		reqs := strings.Join(requests(), "\n")
		if strings.Contains(errs, question) != tc.asks || strings.Contains(errs, "[y/N]") != tc.asks {
			t.Errorf("mc %s, terminal %v: asked %q, want question %v", tc.cmd, tc.terminal, errs, tc.asks)
		}
		if strings.Contains(reqs, "POST /v1/jobs/"+first+"/cancel") != tc.stops || (code == 0) != tc.stops || strings.Contains(reqs, newer) {
			t.Errorf("mc %s, terminal %v, answer %q: exit %d %q %q sent\n%s", tc.cmd, tc.terminal, tc.stdin, code, out, errs, reqs)
		}
		if tc.cmd == "stop last" && !tc.terminal && !strings.Contains(errs, "--yes") {
			t.Errorf("without a terminal: %q does not name --yes", errs)
		}
	}
	newAnswer(true, "y\n", "SUCCEEDED")
	if out, errs, code := run(t, dispatch, "stop", "last"); code != 1 || !strings.Contains(errs, first+" ended as SUCCEEDED in the meantime; nothing was stopped") {
		t.Errorf("the job ended while the question was open: %d %q %q", code, out, errs)
	}
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

// TestMC_MachinesRemoveByWorkerOrName (F-V4S1-2): a whole worker ID or a unique name finds the machine; the
// question shows it. Several matches do nothing, a whole machine ID wins over a name, approve takes IDs only.
func TestMC_MachinesRemoveByWorkerOrName(t *testing.T) {
	const c, d = "2222cccc-1111-4111-8111-111111111111", "3333dddd-1111-4111-8111-111111111111"
	url, requests := replyServer(t, map[string]string{
		"GET /v1/workers": `200 {"workers":[{"id":"mint-1","node_id":"` + nodeA + `"},{"id":"both","node_id":"` + nodeA + `"},{"id":"loose"}]}`,
		"GET /v1/admin/nodes/credentials": `200 {"nodes":[{"node_id":"` + nodeA + `","display_name":"desk","state":"approved"},{"node_id":"` + nodeB + `","display_name":"both"},` +
			`{"node_id":"` + c + `","display_name":"twin"},{"node_id":"` + d + `","display_name":"twin"},{"node_id":"4444eeee-1111-4111-8111-111111111111","display_name":"` + c + `"},{"node_id":"5555ffff-1111-4111-8111-111111111111"}]}`,
		"POST /v1/admin/nodes/" + nodeA + "/revoke": `200 {}`,
		"POST /v1/admin/nodes/" + c + "/revoke":     `200 {}`,
	})
	mcEnv(t, url)
	for arg, node := range map[string]string{"mint-1": nodeA, "desk": nodeA, nodeA: nodeA, c: c} {
		answer(t, true, "n\n")
		if _, errs, code := run(t, dispatch, "machines", "remove", arg); code != 1 || !strings.Contains(errs, "Remove machine "+node) || strings.Contains(strings.Join(requests(), "\n"), "POST") {
			t.Errorf("remove %s, answer no: %d %q", arg, code, errs)
		}
		answer(t, true, "y\n")
		if _, errs, code := run(t, dispatch, "machines", "remove", arg); code != 0 || !strings.Contains(strings.Join(requests(), "\n"), "POST /v1/admin/nodes/"+node+"/revoke") {
			t.Errorf("remove %s: %d %q", arg, code, errs)
		}
	}
	for arg, want := range map[string]string{
		"twin": c + " " + d + " nothing was done", "both": nodeA + " " + nodeB + " nothing was done",
		"loose": "no machine", "mint": "no machine", "MINT-1": "no machine", "des": "no machine", "": "no machine",
	} {
		_, errs, code := run(t, dispatch, "machines", "remove", arg, "--yes")
		for _, w := range append(strings.Fields(strings.TrimSuffix(want, " nothing was done")), "") {
			if !strings.Contains(errs, w) {
				t.Errorf("remove %q: %q lacks %q", arg, errs, w)
			}
		}
		if code != 1 || strings.Contains(strings.Join(requests(), "\n"), "POST") {
			t.Errorf("remove %q: exit %d %q, or something was removed", arg, code, errs)
		}
	}
	for _, arg := range []string{"mint-1", "desk"} {
		if _, errs, code := run(t, dispatch, "machines", "approve", arg, "--yes", "--fingerprint", "sha256:ab"); code != 1 || !strings.Contains(errs, "no machine") {
			t.Errorf("approve %s: %d %q", arg, code, errs)
		}
	}
}

// TestMC_LastAdministrator (F-V4S1-3): removing the only enabled administrator is said plainly, and --yes
// needs --last-admin for it; anybody else is removed as before.
func TestMC_LastAdministrator(t *testing.T) {
	const root, bob = `{"id":"cl_r","name":"root","scopes":["jobs:read","admin"]}`, `{"id":"cl_b","name":"bob","scopes":["jobs:read"]}`
	const off, eve = `{"id":"cl_o","name":"old","scopes":["admin"],"disabled_at":"x"}`, `{"id":"cl_e","name":"eve","scopes":["admin"]}`
	for _, tc := range []struct {
		clients, args string
		terminal      bool
		warns, goes   bool
	}{
		{root + "," + bob + "," + off, "root", true, true, true},
		{root + "," + bob + "," + off, "root --last-admin", true, true, true},
		{root + "," + bob + "," + off, "root --yes", true, true, false},
		{root + "," + bob + "," + off, "root --yes", false, true, false},
		{root + "," + bob + "," + off, "root --last-admin", false, false, false},
		{root + "," + bob + "," + off, "root --yes --last-admin", false, false, true},
		{root + "," + bob, "bob --yes", false, false, true},
		{root + "," + eve, "root --yes", false, false, true},
		{root + "," + eve, "root", true, false, true},
	} {
		url, requests := replyServer(t, map[string]string{"GET /v1/admin/clients": `200 {"clients":[` + tc.clients + `]}`,
			"POST /v1/admin/clients/cl_r/disable": `200 {}`, "POST /v1/admin/clients/cl_b/disable": `200 {}`})
		mcEnv(t, url)
		answer(t, tc.terminal, "y\n")
		_, errs, code := run(t, dispatch, append([]string{"people", "remove"}, strings.Fields(tc.args)...)...)
		if warned := strings.Contains(errs, "ONLY administrator") && strings.Contains(errs, "Part C of docs/runbooks/restore.md"); warned != tc.warns {
			t.Errorf("%s (terminal %v): warned %v: %q", tc.args, tc.terminal, warned, errs)
		}
		if sent := strings.Contains(strings.Join(requests(), "\n"), "POST"); sent != tc.goes || (code == 0) != tc.goes {
			t.Errorf("%s (terminal %v): sent %v, exit %d, %q", tc.args, tc.terminal, sent, code, errs)
		}
	}
}

// TestMC_ShowCannotBeFaked (F-V4S1-1): fields and cells of show, get and attempts hold one line; the output
// and error text of a job keep their lines in show, but none can look like a field or a table row.
func TestMC_ShowCannotBeFaked(t *testing.T) {
	evil := `x\u001b[2J\u0007\u202e\u009b1m\r\nFAKE\tROW`
	text := `one\ttab\nFAKE\u001b[2J\n  State:        SUCCEEDED\n2    att_2`
	att := `{"id":"` + evil + `","attempt_no":1,"worker_id":"` + evil + `","state":"` + evil + `","error_class":"` + evil + `","error":"` + text + `"}`
	url, _ := replyServer(t, map[string]string{
		"GET /v1/jobs/job_1": `200 {"id":"job_1","task_type":"` + evil + `","state":"FAILED","current_attempt_id":"` + evil + `","result":{"exit_code":1,"output":"` + text + `","error":"` + text + `"}}`,
		"GET /v1/jobs/job_2": `200 {"id":"` + evil + `","task_type":"` + evil + `","state":"` + evil + `","current_attempt_id":"` + evil + `"}`,

		"GET /v1/jobs/job_1/attempts": `200 {"job_id":"` + evil + `","attempts":[` + att + `]}`,
		"GET /v1/jobs/job_2/attempts": `200 {"job_id":"` + evil + `","attempts":[` + att + `]}`,
		"GET /v1/jobs/job_3":          `200 {"id":"job_3","state":"FAILED"}`,
		"GET /v1/jobs/job_3/attempts": `200 {"attempts":[{"attempt_no":1,"error_class":"` + evil + `"}]}`, // a class without a text
	})
	mcEnv(t, url)
	for _, cmd := range []string{"show job_1", "show job_2", "get job_2", "get job_3", "attempts job_1"} {
		out, errs, code := run(t, dispatch, strings.Fields(cmd)...)
		if code != 0 || strings.ContainsAny(out+errs, "\x1b\x07\r\u202e\u009b") {
			t.Errorf("mc %s: exit %d, or a raw control character: %q", cmd, code, out+errs)
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "FAKE") || strings.HasPrefix(line, "2 ") || line == "  State:        SUCCEEDED" {
				t.Errorf("mc %s printed a false line %q in\n%s", cmd, line, out)
			}
		}
	}
	out, _, _ := run(t, dispatch, "show", "job_1")
	pad := "\n" + strings.Repeat(" ", 16)
	want := "one\ttab" + pad + `FAKE\x1b[2J` + pad + "  State:        SUCCEEDED" + pad + "2    att_2"
	if n := strings.Count(out, want); n != 3 { // output, error and the reason of the failure
		t.Errorf("mc show has the readable text %d times, want 3:\n%s", n, out)
	}
}

// TestMC_LastKeepsNoState (C2): using last writes nothing on this computer.
func TestMC_LastKeepsNoState(t *testing.T) {
	repo, tok := jobServer(t)
	alice := "cl_alice"
	submitAs(t, repo, "job_1_aaaa11111111", &alice, time.Now())
	t.Setenv("MINICLOUD_TOKEN_FILE", tok["alice"])
	t.Setenv("HOME", t.TempDir())
	run(t, dispatch, "show", "last")
	run(t, dispatch, "run", "echo", "x")
	for _, d := range []string{os.Getenv("XDG_CONFIG_HOME"), os.Getenv("HOME")} {
		if es, err := os.ReadDir(d); err != nil || len(es) != 0 {
			t.Errorf("%s holds %v (%v)", d, es, err)
		}
	}
}

// TestMC_WaitExitCode: 0 only for SUCCEEDED; a job still running is polled, a coordinator that answers 503
// for a moment is tried again.
func TestMC_WaitExitCode(t *testing.T) {
	old := waitPollInterval
	waitPollInterval = 5 * time.Millisecond
	defer func() { waitPollInterval = old }()
	job := func(s string) string { return `200 {"id":"job_1_aaaa11111111","state":"` + s + `"}` }
	for state, want := range map[string]int{"SUCCEEDED": 0, "FAILED": 1, "CANCELLED": 1, "REJECTED": 1} {
		replies := map[string]string{"GET /v1/jobs/job_1_aaaa11111111": job(state)}
		url, _ := replyServer(t, replies)
		mcEnv(t, url)
		if _, _, code := run(t, dispatch, "wait", "job_1_aaaa11111111"); code != want {
			t.Errorf("%s: exit %d, want %d", state, code, want)
		}
	}
	url, requests := replySequence(t, `503 {}`, job("RUNNING"), job("CANCEL_REQUESTED"), `503 {}`, job("SUCCEEDED"))
	mcEnv(t, url)
	if _, errs, code := run(t, dispatch, "wait", "job_1_aaaa11111111"); code != 0 || requests() != 5 {
		t.Errorf("exit %d after %d requests, want 0 after 5: %q", code, requests(), errs)
	}
	url, requests = replySequence(t, `404 {}`)
	mcEnv(t, url)
	if _, _, code := run(t, dispatch, "wait", "job_1_aaaa11111111"); code != 1 || requests() != 1 {
		t.Errorf("missing job: exit %d after %d requests, want 1 after 1", code, requests())
	}
}

// TestMC_ContainerKeepsTheChecks (C4): mc sends the image and command as given, adds no image, no memory
// and no shell, and the coordinator still refuses a person without container:submit.
func TestMC_ContainerKeepsTheChecks(t *testing.T) {
	url, requests := replyServer(t, oldReplies)
	mcEnv(t, url)
	for _, cmd := range []string{
		"run container", "run container " + image, "run container " + image + " --memory 512MB", "run container --memory 512MB -- go test",
		"run container " + image + " -- go test", "run container " + image + " extra --memory 512MB -- go test", "run container " + image + " go test --memory 512MB",
	} {
		if _, errs, code := run(t, dispatch, strings.Fields(cmd)...); code != 1 || len(requests()) != 0 {
			t.Errorf("mc %s: exit %d %q, or a request was sent", cmd, code, errs)
		}
	}
	args := []string{"run", "container", image, "--memory", "512MB", "--timeout", "10m", "--", "sh", "-c", "echo $HOME; ls --help", "--memory", "9GB", "-h", "--"}
	_, errs, code := run(t, dispatch, args...)
	want := `POST /v1/jobs application/json {"payload":{"command":["sh","-c","echo $HOME; ls --help","--memory","9GB","-h","--"],"image":"` + image +
		`"},"requirements":{"memory_mb":512},"task_type":"container","timeout_seconds":600}`
	if got := strings.Join(requests(), "\n"); code != 0 || got != want {
		t.Errorf("exit %d %q sent\n%s\nwant\n%s", code, errs, got, want)
	}

	_, tok := jobServer(t)
	t.Setenv("MINICLOUD_TOKEN_FILE", tok["alice"])
	if _, errs, code := run(t, dispatch, args...); code != 1 || !strings.Contains(errs, "403") || !strings.Contains(errs, "container:submit") {
		t.Errorf("without container:submit: %d %q", code, errs)
	}
}

// TestMC_ControlCharacters: a name, ID, state or output with control characters, tabs or newlines cannot
// move the cursor or draw a false table row in any new command.
func TestMC_ControlCharacters(t *testing.T) {
	evil := `x\u001b[2J\u0007\u202e\u009b1m\r`
	row := evil + `\nFAKE\tROW`
	id := "job_1_aaaa11111111"
	url, _ := replyServer(t, map[string]string{
		"GET /readyz":                      `200 {}`,
		"GET /v1/jobs":                     `200 {"jobs":[{"id":"` + id + `","task_type":"` + row + `","state":"` + row + `"}],"next_cursor":"` + row + `"}`,
		"GET /v1/jobs/" + id:               `200 {"id":"` + id + `","task_type":"` + evil + `","state":"RUNNING","result":{"output":"` + evil + `","error":"` + evil + `"}}`,
		"GET /v1/jobs/" + id + "/attempts": `200 {"attempts":[{"id":"a","worker_id":"` + evil + `"}]}`,
		"POST /v1/jobs/" + id + "/cancel":  `200 {"state":"` + row + `"}`,
		"POST /v1/jobs":                    `201 {"id":"` + row + `","task_type":"` + row + `"}`,
		"GET /v1/workers":                  `200 {"workers":[{"id":"` + row + `","status":"` + row + `","node_id":"` + nodeA + `"}]}`,
		"GET /v1/admin/nodes/credentials":  `200 {"nodes":[{"node_id":"` + nodeA + `","display_name":"` + row + `","state":"` + row + `"},{"node_id":"` + nodeB + `","display_name":"` + row + `"}]}`,
		"GET /v1/admin/clients":            `200 {"clients":[{"id":"cl_1","name":"ann","scopes":["` + row + `"]}]}`,
		"GET /v1/admin/audit":              `500 ` + "\x1b[2J\x07",
	})
	mcEnv(t, url)
	for _, cmd := range []string{"list", "list --json", "show last", "show last --json", "stop last", "run echo hi", "status", "status --json", "machines",
		"machines --json", "machines remove 1111", "machines remove 11111111", "people remove ann", "history"} {
		answer(t, true, "n\n")
		out, errs, _ := run(t, dispatch, strings.Fields(cmd)...)
		if i := strings.IndexAny(out+errs, "\x1b\x07\r\u202e\u009b"); i >= 0 && !(strings.HasSuffix(cmd, "--json") && !strings.ContainsAny(out+errs, "\x1b\x07\r\u009b")) {
			t.Errorf("mc %s printed a raw control character: %q", cmd, out+errs)
		}
		if strings.Contains(out+errs, "\nFAKE") {
			t.Errorf("mc %s printed a false row: %q", cmd, out+errs)
		}
	}
}

// TestMC_Status: exit 0 only when the coordinator is ready, the token works and a worker is healthy.
func TestMC_Status(t *testing.T) {
	good := map[string]string{"GET /readyz": `200 {}`, "GET /v1/jobs": `200 {"jobs":[]}`, "GET /v1/workers": `200 {"workers":[{"status":"HEALTHY"},{"status":"UNHEALTHY"}]}`}
	for name, tc := range map[string]struct {
		route, reply string
		code         int
		want         string
	}{
		"good":            {"GET /readyz", `200 {}`, 0, "1 of 2 healthy"},
		"not ready":       {"GET /readyz", `503 {}`, 1, "PROBLEM: HTTP 503"},
		"bad token":       {"GET /v1/jobs", `401 {}`, 1, "PROBLEM: HTTP 401"},
		"old coordinator": {"GET /v1/jobs", `405 x`, 1, "older than mc"},
		"no worker":       {"GET /v1/workers", `200 {"workers":[]}`, 1, "0 of 0 healthy; jobs will wait"},
		"plain person":    {"GET /v1/workers", `403 {}`, 0, "needs cluster:read"},
	} {
		url, _ := replyServer(t, with(good, tc.route, tc.reply))
		mcEnv(t, strings.Replace(url, "http://", "http://me:hunter2@", 1))
		out, errs, code := run(t, dispatch, "status")
		if code != tc.code || !strings.Contains(out, tc.want) || strings.Contains(out+errs, "hunter2") {
			t.Errorf("%s: exit %d %q %q", name, code, out, errs)
		}
	}
}
