package worker_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
	"github.com/BlaZe08-Dev/MiniCloud/internal/version"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker/workertest"
)

const (
	ntWait     = 10 * time.Second // failure bound of every wait, never a timing assertion
	ntNodeReg  = "POST /v1/nodes/register"
	ntWorkReg  = "POST /v1/workers/register"
	ntPollPath = "/v1/workers/w1/poll"
	ntSecret   = "UNIQ-CPU-MODEL-xyz"
)

type ntReq struct{ method, path, body string }

func (r ntReq) key() string { return r.method + " " + r.path }

// ntReply is one scripted answer; the zero value means "the default answer for this path".
type ntReply struct {
	status int
	header map[string]string
	body   string
	block  bool // hold the request until the client gives up (client timeout)
}

type ntRig struct {
	t      *testing.T
	ts     *httptest.Server
	clock  *workertest.FakeClock
	agent  *worker.Agent
	cfg    *config.WorkerConfig
	logs   *syncBuffer
	script func(path string, hit int, body string) ntReply
	// intervalMS is the telemetry_interval_ms the fake coordinator's default 200 replies assign; 0
	// leaves the field out.
	intervalMS int64

	mu       sync.Mutex
	reqs     []ntReq
	hits     map[string]int
	consumed int

	cancel context.CancelFunc
	done   chan error
}

// ntProbe is a fake platform probe with recognisable values.
type ntProbe struct {
	telemetryCalls int
	panicFirst     bool
	mu             sync.Mutex
}

func (p *ntProbe) Hardware(context.Context) (domain.NodeHardware, error) {
	m, n := ntSecret, int64(424242)
	return domain.NodeHardware{OS: "linux", Arch: "amd64", CPUModel: &m, CPULogicalCores: &n}, nil
}

func (p *ntProbe) Telemetry(context.Context) (domain.NodeTelemetry, error) {
	p.mu.Lock()
	p.telemetryCalls++
	first := p.telemetryCalls == 1
	p.mu.Unlock()
	if p.panicFirst && first {
		panic("probe boom")
	}
	l, m := int64(424243), int64(7777777)
	return domain.NodeTelemetry{CPULoad1mMilli: &l, MemoryAvailableBytes: &m}, nil
}

// dropTime removes the top-level "time" attribute so a nanosecond timestamp cannot contain a
// secret digit string and fail the scan; every other byte is still scanned.
func dropTime(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 && a.Key == slog.TimeKey {
		return slog.Attr{}
	}
	return a
}

func ntLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug, ReplaceAttr: dropTime})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// ntCfg is a worker configuration plus the interval the fake coordinator assigns (0: none).
type ntCfg struct {
	config.WorkerConfig
	interval time.Duration
}

func ntSetup(t *testing.T, c ntCfg, script func(path string, hit int, body string) ntReply) *ntRig {
	t.Helper()
	cfg := c.WorkerConfig
	r := &ntRig{t: t, script: script, hits: map[string]int{}, logs: ntLogs(t), clock: workertest.NewFakeClock(time.Unix(1_700_000_000, 0)),
		intervalMS: c.interval.Milliseconds()}
	r.ts = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.ts.Close)
	cfg.WorkerID, cfg.CoordinatorURL, cfg.TotalSlots, cfg.HeartbeatInterval = "w1", r.ts.URL, 1, time.Hour
	r.cfg = &cfg
	r.agent = worker.NewAgent(r.cfg, executor.NewRegistry())
	r.agent.SetClock(r.clock)
	worker.SetProbeFactoryForTest(r.agent, func(string) platform.Probe { return &ntProbe{} })
	return r
}

func (r *ntRig) serve(w http.ResponseWriter, req *http.Request) {
	raw, _ := io.ReadAll(req.Body)
	q := ntReq{req.Method, req.URL.Path, string(raw)}
	r.mu.Lock()
	r.reqs = append(r.reqs, q)
	hit := r.hits[q.key()]
	r.hits[q.key()]++
	r.mu.Unlock()
	var rep ntReply
	if r.script != nil {
		rep = r.script(req.URL.Path, hit, q.body)
	}
	if rep.block {
		select {
		case <-req.Context().Done():
		case <-time.After(ntWait):
		}
		return
	}
	if rep.status == 0 {
		rep = r.ntDefault(req.URL.Path)
	}
	for k, v := range rep.header {
		w.Header().Set(k, v)
	}
	w.WriteHeader(rep.status)
	_, _ = io.WriteString(w, rep.body)
}

func (r *ntRig) ntDefault(path string) ntReply {
	iv := ""
	if r.intervalMS > 0 {
		iv = fmt.Sprintf(`,"telemetry_interval_ms":%d`, r.intervalMS)
	}
	switch {
	case path == ntPollPath:
		return ntReply{status: http.StatusNoContent}
	case path == "/v1/nodes/register":
		return ntReply{status: 200, body: `{"status":"REGISTERED"` + iv + `}`}
	case strings.HasSuffix(path, "/telemetry"):
		return ntReply{status: 200, body: `{"status":"ACK"` + iv + `}`}
	}
	return ntReply{status: 200, body: `{"status":"ACK"}`}
}

func ntErr(status int, code string, hdr map[string]string) ntReply {
	return ntReply{status: status, header: hdr, body: fmt.Sprintf(`{"error":{"code":%q,"message":"x"}}`, code)}
}

func (r *ntRig) start() {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan error, 1)
	go func() { r.done <- r.agent.Run(ctx) }()
	r.t.Cleanup(func() { r.stop() })
}

// runExpectingError runs a worker that must fail at startup. A run that keeps going (a fallback to
// legacy mode) is cancelled and reported as a failure instead of hanging the test.
func (r *ntRig) runExpectingError() error {
	r.t.Helper()
	r.start()
	select {
	case err := <-r.done:
		r.cancel = nil
		return err
	case <-time.After(3 * time.Second):
		r.stop()
		r.t.Fatal("Run kept running; a startup error was expected")
		return nil
	}
}

func (r *ntRig) stop() {
	if r.cancel == nil {
		return
	}
	r.cancel()
	deadline := time.After(ntWait)
	for {
		select {
		case err := <-r.done:
			if err != nil {
				r.t.Errorf("Run returned %v", err)
			}
			r.cancel = nil
			return
		case <-deadline:
			r.t.Error("Run did not return after cancel")
			r.cancel = nil
			return
		default:
			r.clock.Advance(time.Hour) // the work loop's idle sleep waits on the fake clock only
			time.Sleep(time.Millisecond)
		}
	}
}

func (r *ntRig) all() []ntReq {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.reqs)
}

// flow lists the requests that are not polls or heartbeats, in arrival order, as "METHOD path".
func (r *ntRig) flow() []string {
	var out []string
	for _, q := range r.all() {
		if q.path == ntPollPath || strings.HasSuffix(q.path, "/heartbeat") {
			continue
		}
		p := q.path
		if strings.HasSuffix(p, "/telemetry") {
			p = "/telemetry"
		}
		out = append(out, q.method+" "+p)
	}
	return out
}

func (r *ntRig) bodies(key string) []string {
	var out []string
	for _, q := range r.all() {
		if q.key() == key || (key == "telemetry" && strings.HasSuffix(q.path, "/telemetry")) {
			out = append(out, q.body)
		}
	}
	return out
}

func (r *ntRig) count(key string) int { return len(r.bodies(key)) }

func (r *ntRig) nodeRequests() int {
	n := 0
	for _, q := range r.all() {
		if strings.HasPrefix(q.path, "/v1/nodes/") {
			n++
		}
	}
	return n
}

func ntWaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(ntWait)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func (r *ntRig) waitCount(key string, n int) {
	r.t.Helper()
	ntWaitFor(r.t, fmt.Sprintf("%d x %s", n, key), func() bool { return r.count(key) >= n })
}

// nodeTimers lists the timers the node goroutine created (the work loop's 200 ms idle sleep is the
// only other timer of these tests).
func (r *ntRig) nodeTimers() []time.Duration {
	var out []time.Duration
	for _, d := range r.clock.Requested() {
		if d != worker.IdlePollInterval {
			out = append(out, d)
		}
	}
	return out
}

// tickNext waits for the next node timer, advances the clock by exactly its duration and returns it.
func (r *ntRig) tickNext() time.Duration {
	r.t.Helper()
	ntWaitFor(r.t, "a node timer", func() bool { return len(r.nodeTimers()) > r.consumed })
	d := r.nodeTimers()[r.consumed]
	r.consumed++
	r.clock.Advance(d)
	return d
}

// advanceUntilPoll advances the clock (repeatedly: the poll timer may not exist yet) until one more
// poll arrives. Only for runs that have no node timers.
func (r *ntRig) advanceUntilPoll(d time.Duration) {
	r.t.Helper()
	before := r.polls()
	ntWaitFor(r.t, "a poll after the advance", func() bool {
		r.clock.Advance(d)
		return r.polls() > before
	})
}

func (r *ntRig) polls() int { return r.count("POST " + ntPollPath) }

// ntDir is a state directory that does not exist yet: the platform code creates it with mode 0700
// and refuses an existing one that is wider (t.TempDir is 0775).
func ntDir(t *testing.T) string { return filepath.Join(t.TempDir(), "state") }

// ntOn turns reporting on; interval is what the fake coordinator assigns (0: no interval).
func ntOn(dir string, interval time.Duration) ntCfg {
	return ntCfg{WorkerConfig: config.WorkerConfig{NodeReportingEnabled: true, NodeStateDir: dir}, interval: interval}
}

func ntField(t *testing.T, body, key string) any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return m[key]
}

func ntSeq(t *testing.T, body string) int {
	return int(ntField(t, body, "seq").(float64))
}

func TestWorker_RegistersNodeThenSelf(t *testing.T) {
	dir := ntDir(t)
	r := ntSetup(t, ntOn(dir, 10*time.Second), nil)
	r.start()
	r.waitCount("telemetry", 1)

	want := []string{ntNodeReg, ntWorkReg, "POST /telemetry"}
	if got := r.flow(); !slices.Equal(got, want) {
		t.Fatalf("flow = %v, want %v", got, want)
	}
	idFile, err := os.ReadFile(filepath.Join(dir, "node_id"))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(idFile))
	nodeBody, workerBody, telBody := r.bodies(ntNodeReg)[0], r.bodies(ntWorkReg)[0], r.bodies("telemetry")[0]
	if ntField(t, nodeBody, "node_id") != id || ntField(t, workerBody, "node_id") != id {
		t.Fatalf("node id mismatch: node body %s, worker body %s, file %s", nodeBody, workerBody, id)
	}
	if ntField(t, nodeBody, "display_name") != "" || ntField(t, nodeBody, "agent_version") != version.Version || ntField(t, nodeBody, "contract_version") != float64(domain.ContractVersion) {
		t.Fatalf("node registration body = %s", nodeBody)
	}
	if hw, _ := ntField(t, nodeBody, "hardware").(map[string]any); hw["cpu_model"] != ntSecret {
		t.Fatalf("hardware = %v", hw)
	}
	if err := domain.ValidateSessionID(ntField(t, telBody, "session_id").(string)); err != nil || ntSeq(t, telBody) != 1 {
		t.Fatalf("telemetry body = %s (%v)", telBody, err)
	}
	if ntField(t, telBody, "cpu_load_1m_milli") != float64(424243) {
		t.Fatalf("telemetry body = %s", telBody)
	}
}

func TestWorker_ReportingOff_LegacyRegistration(t *testing.T) {
	r := ntSetup(t, ntCfg{}, nil)
	var probeCalls int
	var mu sync.Mutex
	worker.SetProbeFactoryForTest(r.agent, func(string) platform.Probe {
		mu.Lock()
		probeCalls++
		mu.Unlock()
		t.Error("the probe must not be built with node reporting off")
		return &ntProbe{}
	})
	r.start()
	ntWaitFor(t, "a poll", func() bool { return r.polls() >= 1 })
	r.stop()

	// The body origin/main sent before V2-3d2b plus "checks_resources":false, byte for byte (the version string is the build's).
	want := fmt.Sprintf(`{"available_slots":1,"checks_resources":false,"executes_concurrently":true,"id":"w1","supported_tasks":["echo","sleep","sha256_loop"],"total_slots":1,"version":%q}`, version.Version)
	if got := r.bodies(ntWorkReg); len(got) != 1 || got[0] != want {
		t.Fatalf("register bodies = %q, want [%q]", got, want)
	}
	if n := r.nodeRequests(); n != 0 {
		t.Fatalf("node requests = %d, want 0", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if probeCalls != 0 {
		t.Fatalf("probe built %d times", probeCalls)
	}
}

func TestWorker_StateDirSetButReportingOff_NothingReadCreatedOrSent(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("mode 000 does not stop root")
	}
	t.Run("existing directory mode 000", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "state")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		ntStateDirOff(t, dir, func() {
			info, err := os.Stat(dir)
			if err != nil || info.Mode().Perm() != 0 {
				t.Fatalf("directory changed: %v %v", info, err)
			}
			_ = os.Chmod(dir, 0o700)
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Fatalf("directory was written to: %v", entries)
			}
		})
	})
	t.Run("missing directory", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "never", "created")
		ntStateDirOff(t, dir, func() {
			if _, err := os.Lstat(filepath.Dir(dir)); !os.IsNotExist(err) {
				t.Fatalf("the path was created (lstat err = %v)", err)
			}
		})
	})
}

func ntStateDirOff(t *testing.T, dir string, check func()) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	r := ntSetup(t, ntCfg{WorkerConfig: config.WorkerConfig{NodeStateDir: dir}}, nil)
	worker.SetProbeFactoryForTest(r.agent, func(string) platform.Probe {
		t.Error("the probe must not be built with node reporting off")
		return &ntProbe{}
	})
	r.start()
	ntWaitFor(t, "a poll", func() bool { return r.polls() >= 1 })
	r.stop()
	check()
	if n := r.nodeRequests(); n != 0 {
		t.Fatalf("node requests = %d", n)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Fatalf("home was written to: %v", entries)
	}
	warns := 0
	for _, line := range strings.Split(strings.TrimSpace(r.logs.String()), "\n") {
		if strings.Contains(line, dir) {
			t.Fatalf("a log line carries the path: %s", line)
		}
		if strings.Contains(line, `"level":"WARN"`) && strings.Contains(line, "MINICLOUD_NODE_STATE_DIR") {
			warns++
			if !strings.Contains(line, "MINICLOUD_NODE_REPORTING_ENABLED") {
				t.Fatalf("warning does not name both settings: %s", line)
			}
		}
	}
	if warns != 1 {
		t.Fatalf("warning lines = %d, want exactly 1\n%s", warns, r.logs.String())
	}
}

func TestWorker_ReportingOn_DefaultStateDirIsHomeMinicloud(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	r := ntSetup(t, ntOn("", 0), nil)
	r.start()
	ntWaitFor(t, "a poll", func() bool { return r.polls() >= 1 }) // Run is past registration
	r.stop()
	dir := filepath.Join(home, ".minicloud")
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("%s: %v %v, want mode 0700", dir, info, err)
	}
	if info, err := os.Stat(filepath.Join(dir, "node_id")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("node_id: %v %v, want mode 0600", info, err)
	}
}

func TestWorker_ReportingOn_NoHomeNoDir_StartupError(t *testing.T) {
	for _, unset := range []bool{true, false} {
		t.Setenv("HOME", "")
		if unset {
			os.Unsetenv("HOME")
		}
		r := ntSetup(t, ntOn("", 10*time.Second), nil)
		err := r.runExpectingError()
		if err == nil || !strings.Contains(err.Error(), "MINICLOUD_NODE_REPORTING_ENABLED") || !strings.Contains(err.Error(), "MINICLOUD_NODE_STATE_DIR") {
			t.Fatalf("unset=%v: Run error = %v, want one naming both settings", unset, err)
		}
		if n := len(r.all()); n != 0 {
			t.Fatalf("unset=%v: %d requests sent, want 0", unset, n)
		}
	}
}

func TestWorker_StartupErrors_NoFallback(t *testing.T) {
	t.Run("relative state dir is a config error", func(t *testing.T) {
		t.Setenv("MINICLOUD_NODE_REPORTING_ENABLED", "true")
		t.Setenv("MINICLOUD_NODE_STATE_DIR", "relative/dir")
		if _, err := config.LoadWorkerConfig(); err == nil || !strings.Contains(err.Error(), "MINICLOUD_NODE_STATE_DIR") {
			t.Fatalf("err = %v", err)
		}
	})
	if os.Getuid() == 0 {
		t.Skip("permission checks do not stop root")
	}
	const goodID = "3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23"
	cases := map[string]func(t *testing.T, parent string) string{
		"unwritable dir": func(t *testing.T, parent string) string {
			if err := os.Chmod(parent, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
			return filepath.Join(parent, "state")
		},
		"corrupt node_id": func(t *testing.T, parent string) string {
			dir := filepath.Join(parent, "state")
			_ = os.Mkdir(dir, 0o700)
			if err := os.WriteFile(filepath.Join(dir, "node_id"), []byte("garbage\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return dir
		},
		"node_id mode 0644": func(t *testing.T, parent string) string {
			dir := filepath.Join(parent, "state")
			_ = os.Mkdir(dir, 0o700)
			if err := os.WriteFile(filepath.Join(dir, "node_id"), []byte(goodID+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Join(dir, "node_id"), 0o644); err != nil {
				t.Fatal(err)
			}
			return dir
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			parent := t.TempDir()
			dir := mk(t, parent)
			r := ntSetup(t, ntOn(dir, 10*time.Second), nil)
			if err := r.runExpectingError(); err == nil {
				t.Fatal("Run returned nil, want a startup error")
			}
			if n := len(r.all()); n != 0 {
				t.Fatalf("%d requests sent, want 0", n)
			}
			if entries, _ := os.ReadDir(home); len(entries) != 0 {
				t.Fatalf("an identity or directory was created in HOME: %v", entries)
			}
			if _, err := os.Stat(filepath.Join(parent, "node_id")); err == nil {
				t.Fatal("a node_id was created next to the state directory")
			}
		})
	}
}

func TestWorker_ReportingOn_NoTelemetryIntervalSendsNoTelemetry(t *testing.T) {
	r := ntSetup(t, ntOn(ntDir(t), 0), nil)
	r.start()
	r.waitCount(ntWorkReg, 1)
	for i := 0; i < 5; i++ {
		r.advanceUntilPoll(24 * time.Hour)
	}
	r.stop()
	if got := r.flow(); !slices.Equal(got, []string{ntNodeReg, ntWorkReg}) {
		t.Fatalf("flow = %v, want node register then worker register only", got)
	}
	if !strings.Contains(r.bodies(ntWorkReg)[0], `"node_id"`) {
		t.Fatal("the worker registration did not carry node_id")
	}
	// NODE-HARDEN: the coordinator assigned no interval (the reply has none), so no telemetry is sent
	// and the refusal is logged once.
	if n := ntCountLines(r.logs.String(), `"level":"WARN"`, "telemetry interval outside"); n != 1 {
		t.Fatalf("warnings about the missing interval = %d, want 1", n)
	}
}

func ntCountLines(logs string, parts ...string) int {
	n := 0
	for _, line := range strings.Split(logs, "\n") {
		all := line != ""
		for _, p := range parts {
			all = all && strings.Contains(line, p)
		}
		if all {
			n++
		}
	}
	return n
}

func TestWorker_TelemetrySeqIncreasesAndRetryUsesNewSeq(t *testing.T) {
	// Telemetry answers by hit: 0-2 ok, 3 server error, 4 client timeout, 5 ok, 6 out of order, 7+ ok.
	r := ntSetup(t, ntOn(ntDir(t), 10*time.Second), func(path string, hit int, _ string) ntReply {
		if !strings.HasSuffix(path, "/telemetry") {
			return ntReply{}
		}
		switch hit {
		case 3:
			return ntErr(500, "INTERNAL_ERROR", nil)
		case 4:
			return ntReply{block: true}
		case 6:
			return ntErr(409, "TELEMETRY_OUT_OF_ORDER", nil)
		}
		return ntReply{}
	})
	worker.SetHTTPTimeoutForTest(r.agent, 200*time.Millisecond)
	r.start()
	for i := 1; i <= 9; i++ {
		r.waitCount("telemetry", i)
		if i < 9 {
			if d := r.tickNext(); d != 10*time.Second {
				t.Fatalf("wait after report %d = %v, want the 10 s interval", i, d)
			}
		}
	}
	r.stop()
	bodies := r.bodies("telemetry")
	var seqs []int
	var sessions []string
	for _, b := range bodies {
		seqs = append(seqs, ntSeq(t, b))
		sessions = append(sessions, ntField(t, b, "session_id").(string))
	}
	if want := []int{1, 2, 3, 4, 5, 6, 7, 1, 2}; !slices.Equal(seqs, want) {
		t.Fatalf("seqs = %v, want %v", seqs, want)
	}
	for i := 1; i < 7; i++ {
		if sessions[i] != sessions[0] {
			t.Fatalf("report %d left the session", i)
		}
	}
	if sessions[7] == sessions[0] || domain.ValidateSessionID(sessions[7]) != nil || sessions[8] != sessions[7] {
		t.Fatalf("session after 409 = %q (first %q)", sessions[7], sessions[0])
	}
	for i, b := range bodies {
		if i != 6 && b == bodies[6] {
			t.Fatalf("the rejected body was sent again as report %d", i)
		}
		if i > 0 && b == bodies[i-1] {
			t.Fatalf("report %d is identical to the previous one", i)
		}
	}
}

// ntLegacy runs a worker against a node register answer that means "legacy for life".
func ntLegacy(t *testing.T, rep ntReply) {
	t.Helper()
	r := ntSetup(t, ntOn(ntDir(t), 10*time.Second), func(path string, _ int, _ string) ntReply {
		if path == "/v1/nodes/register" {
			return rep
		}
		return ntReply{}
	})
	r.start()
	r.waitCount(ntWorkReg, 1)
	if strings.Contains(r.bodies(ntWorkReg)[0], "node_id") {
		t.Fatalf("legacy worker registered with node_id: %s", r.bodies(ntWorkReg)[0])
	}
	for i := 0; i < 5; i++ {
		r.advanceUntilPoll(24 * time.Hour)
	}
	r.stop()
	if got := r.flow(); !slices.Equal(got, []string{ntNodeReg, ntWorkReg}) {
		t.Fatalf("flow = %v, want one node register and one worker register", got)
	}
	lines := 0
	for _, line := range strings.Split(r.logs.String(), "\n") {
		if strings.Contains(line, "node reporting is off for this process") {
			lines++
		}
	}
	if lines != 1 {
		t.Fatalf("legacy log lines = %d, want 1", lines)
	}
}

func TestWorker_Node404_LegacyNoRetry(t *testing.T) {
	t.Run("empty body", func(t *testing.T) { ntLegacy(t, ntReply{status: 404}) })
	t.Run("text body", func(t *testing.T) { ntLegacy(t, ntReply{status: 404, body: "404 page not found\n"}) })
}

func TestWorker_NodeLegacyForLife_OnLimitAnd400(t *testing.T) {
	t.Run("429 NODE_LIMIT_REACHED", func(t *testing.T) { ntLegacy(t, ntErr(429, "NODE_LIMIT_REACHED", nil)) })
	t.Run("400 INVALID_REQUEST", func(t *testing.T) { ntLegacy(t, ntErr(400, "INVALID_REQUEST", nil)) })
	t.Run("400 UNSUPPORTED_CONTRACT_VERSION", func(t *testing.T) { ntLegacy(t, ntErr(400, "UNSUPPORTED_CONTRACT_VERSION", nil)) })
	t.Run("400 MALFORMED_JSON", func(t *testing.T) { ntLegacy(t, ntErr(400, "MALFORMED_JSON", nil)) })
}

func TestWorker_Node429_RegistersWithNodeIDAndRetriesAfter(t *testing.T) {
	cases := []struct {
		name  string
		retry map[string]string
		want  time.Duration
	}{
		{"seven seconds", map[string]string{"Retry-After": "7"}, 7 * time.Second},
		{"absent", nil, 60 * time.Second},
		{"not a number", map[string]string{"Retry-After": "soon"}, 60 * time.Second},
		{"negative", map[string]string{"Retry-After": "-3"}, 60 * time.Second},
		{"huge is capped at 24 h", map[string]string{"Retry-After": "99999999999"}, 24 * time.Hour},
		// F-AUDIT-1 (e): "0" is floored at one second, so a 429 can never become a hot loop.
		{"zero is floored at 1 s", map[string]string{"Retry-After": "0"}, time.Second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := ntSetup(t, ntOn(ntDir(t), 0), func(path string, hit int, _ string) ntReply {
				if path == "/v1/nodes/register" && hit == 0 {
					return ntErr(429, "RATE_LIMITED", c.retry)
				}
				return ntReply{}
			})
			r.start()
			r.waitCount(ntWorkReg, 1)
			if !strings.Contains(r.bodies(ntWorkReg)[0], `"node_id"`) {
				t.Fatal("the worker did not register with node_id after the 429")
			}
			ntWaitFor(t, "the re-send timer", func() bool { return len(r.nodeTimers()) >= 1 })
			if got := r.nodeTimers()[0]; got != c.want {
				t.Fatalf("re-send timer = %v, want %v", got, c.want)
			}
			r.clock.Advance(c.want - time.Second)
			if n := r.count(ntNodeReg); n != 1 {
				t.Fatalf("node register sent %d times before Retry-After passed", n)
			}
			r.clock.Advance(time.Second)
			r.waitCount(ntNodeReg, 2)
			if n := r.count(ntWorkReg); n != 1 {
				t.Fatalf("worker registered %d times; a 200 re-send needs no new registration", n)
			}
		})
	}
}

// F-01: the node goroutine's own worker registration fails with a 500 (not the D5 400). The worker
// must detach and register the node and then the worker again after the backoff.
func TestWorker_InLoopWorkerRegisterFailure_Retried(t *testing.T) {
	r := ntSetup(t, ntOn(ntDir(t), 0), func(path string, hit int, _ string) ntReply {
		switch {
		case path == "/v1/nodes/register" && hit == 0:
			return ntErr(500, "INTERNAL_ERROR", nil)
		case path == "/v1/workers/register" && hit == 1:
			return ntErr(500, "INTERNAL_ERROR", nil)
		}
		return ntReply{}
	})
	r.start()
	ntWaitFor(t, "the first backoff timer", func() bool { return len(r.nodeTimers()) >= 1 })
	if d := r.tickNext(); d < 500*time.Millisecond || d >= time.Second {
		t.Fatalf("first backoff = %v, want within [0.5 s, 1 s)", d)
	}
	// Node register 200, then the worker register carrying node_id fails with 500.
	r.waitCount(ntWorkReg, 2)
	ntWaitFor(t, "the second backoff timer", func() bool { return len(r.nodeTimers()) >= 2 })
	if d := r.tickNext(); d < 500*time.Millisecond || d >= time.Second {
		t.Fatalf("second backoff = %v, want within [0.5 s, 1 s)", d)
	}
	r.waitCount(ntWorkReg, 3)
	want := []string{ntNodeReg, ntWorkReg, ntNodeReg, ntWorkReg, ntNodeReg, ntWorkReg}
	if got := r.flow(); !slices.Equal(got, want) {
		t.Fatalf("flow = %v, want %v", got, want)
	}
	b := r.bodies(ntWorkReg)
	if strings.Contains(b[0], "node_id") || !strings.Contains(b[1], `"node_id"`) || !strings.Contains(b[2], `"node_id"`) {
		t.Fatalf("node_id presence in the worker registrations is wrong: %q", b)
	}
}

func TestWorker_NodeRegisterFails_FallsBackToLegacy(t *testing.T) {
	r := ntSetup(t, ntOn(ntDir(t), 0), func(path string, hit int, _ string) ntReply {
		switch {
		case path == "/v1/nodes/register" && hit == 0:
			return ntErr(500, "INTERNAL_ERROR", nil)
		case path == ntPollPath && hit == 0:
			return ntReply{status: 200, body: mustJSON(map[string]any{"assignment": coordinator.WorkAssignment{
				JobID: "job-1", AttemptID: "att-1", AttemptNo: 1, LeaseToken: "tok", TaskType: "echo",
				Payload: json.RawMessage(`{"m":"hi"}`), TimeoutSeconds: 30}})}
		case strings.HasSuffix(path, "/renew"):
			return ntReply{status: 200, body: `{"status":"RENEWED","cancel_requested":false}`}
		}
		return ntReply{}
	})
	r.start()
	r.waitCount("POST /v1/jobs/job-1/attempts/att-1/result", 1)
	if strings.Contains(r.bodies(ntWorkReg)[0], "node_id") {
		t.Fatalf("first registration carried node_id: %s", r.bodies(ntWorkReg)[0])
	}
	ntWaitFor(t, "the backoff timer", func() bool { return len(r.nodeTimers()) >= 1 })
	d := r.tickNext()
	if d < 500*time.Millisecond || d > time.Second {
		t.Fatalf("first backoff = %v, want within [0.5 s, 1 s)", d)
	}
	r.waitCount(ntWorkReg, 2)
	if !strings.Contains(r.bodies(ntWorkReg)[1], `"node_id"`) {
		t.Fatalf("second registration lacks node_id: %s", r.bodies(ntWorkReg)[1])
	}
	if n := r.count(ntNodeReg); n != 2 {
		t.Fatalf("node registers = %d, want 2 (the failed one and the retry)", n)
	}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestWorker_RegisterWithNodeID400_FallsBackAndReattaches(t *testing.T) {
	t.Run("recovers", func(t *testing.T) {
		r := ntSetup(t, ntOn(ntDir(t), 0), func(path string, hit int, body string) ntReply {
			if path == "/v1/workers/register" && hit == 0 {
				return ntErr(400, "INVALID_REQUEST", nil)
			}
			return ntReply{}
		})
		r.start()
		r.waitCount(ntWorkReg, 3)
		want := []string{ntNodeReg, ntWorkReg, ntWorkReg, ntNodeReg, ntWorkReg}
		if got := r.flow(); !slices.Equal(got, want) {
			t.Fatalf("flow = %v, want %v", got, want)
		}
		b := r.bodies(ntWorkReg)
		if !strings.Contains(b[0], "node_id") || strings.Contains(b[1], "node_id") || !strings.Contains(b[2], "node_id") {
			t.Fatalf("node_id presence in the three worker registrations is wrong: %q", b)
		}
	})
	t.Run("no loop while the server keeps rejecting node_id", func(t *testing.T) {
		r := ntSetup(t, ntOn(ntDir(t), 0), func(path string, _ int, body string) ntReply {
			if path == "/v1/workers/register" && strings.Contains(body, "node_id") {
				return ntErr(400, "INVALID_REQUEST", nil)
			}
			return ntReply{}
		})
		r.start()
		// The node goroutine ends each failed cycle by arming one backoff timer.
		ntWaitFor(t, "the backoff timer", func() bool { return len(r.nodeTimers()) >= 1 })
		if n, w := r.count(ntNodeReg), r.count(ntWorkReg); n != 2 || w != 4 {
			t.Fatalf("after the first failed cycle: node registers %d, worker registers %d, want 2 and 4", n, w)
		}
		r.tickNext()
		ntWaitFor(t, "the next backoff timer", func() bool { return len(r.nodeTimers()) >= 2 })
		if n, w := r.count(ntNodeReg), r.count(ntWorkReg); n != 3 || w != 6 {
			t.Fatalf("after one more cycle: node registers %d, worker registers %d, want 3 and 6", n, w)
		}
	})
}

func TestWorker_Telemetry404_ReregistersNodeAndSelf(t *testing.T) {
	r := ntSetup(t, ntOn(ntDir(t), 10*time.Second), func(path string, hit int, _ string) ntReply {
		if strings.HasSuffix(path, "/telemetry") && hit == 0 {
			return ntErr(404, "NODE_NOT_FOUND", nil)
		}
		return ntReply{}
	})
	r.start()
	r.waitCount("telemetry", 2)
	want := []string{ntNodeReg, ntWorkReg, "POST /telemetry", ntNodeReg, ntWorkReg, "POST /telemetry"}
	if got := r.flow(); !slices.Equal(got, want) {
		t.Fatalf("flow = %v, want %v", got, want)
	}
	if !strings.Contains(r.bodies(ntWorkReg)[1], `"node_id"`) {
		t.Fatal("the second worker registration lacks node_id")
	}
}

func TestWorker_TelemetryServerErrorBacksOff(t *testing.T) {
	const interval = time.Second
	r := ntSetup(t, ntOn(ntDir(t), interval), func(path string, _ int, _ string) ntReply {
		if strings.HasSuffix(path, "/telemetry") {
			return ntErr(500, "INTERNAL_ERROR", nil)
		}
		return ntReply{}
	})
	r.start()
	const rounds = 8
	pollsBefore := 0
	for i := 0; i < rounds; i++ {
		r.waitCount("telemetry", i+1)
		ntWaitFor(t, "the next report timer", func() bool { return len(r.nodeTimers()) > i })
		if i == 1 {
			pollsBefore = r.polls()
		}
		d := r.nodeTimers()[i]
		if d < interval || d > 30*time.Second {
			t.Fatalf("wait after failure %d = %v, want within [interval, 30 s]", i+1, d)
		}
		r.tickNext()
	}
	if waits := r.nodeTimers(); slices.Max(waits) <= interval {
		t.Fatalf("waits %v never grew past the interval", waits)
	}
	ntWaitFor(t, "polls to continue", func() bool { return r.polls() > pollsBefore })
}

func TestWorker_NodeLogsCarryNoValues(t *testing.T) {
	dir := ntDir(t)
	r := ntSetup(t, ntOn(dir, 10*time.Second), func(path string, hit int, _ string) ntReply {
		switch {
		case path == "/v1/nodes/register" && hit == 0:
			return ntErr(429, "RATE_LIMITED", map[string]string{"Retry-After": "3"})
		case strings.HasSuffix(path, "/telemetry"):
			switch hit {
			case 1:
				return ntErr(409, "TELEMETRY_OUT_OF_ORDER", nil)
			case 2:
				return ntErr(404, "NODE_NOT_FOUND", nil)
			case 3:
				return ntErr(500, "INTERNAL_ERROR", nil)
			}
		}
		return ntReply{}
	})
	r.start()
	// Timers in order: the 3 s re-send, then the 10 s report waits (the 404 re-attaches and the
	// next report follows at once).
	for i := 0; i < 4; i++ {
		r.tickNext()
	}
	r.waitCount("telemetry", 5)
	r.stop()
	if r.count(ntNodeReg) < 2 {
		t.Fatalf("the 404 did not cause a node re-registration: %v", r.flow())
	}
	logs := r.logs.String()
	forbidden := []string{ntSecret, "424242", "424243", "7777777", dir}
	for _, b := range r.bodies("telemetry") {
		forbidden = append(forbidden, ntField(t, b, "session_id").(string))
	}
	for _, f := range forbidden {
		if containsSecret(logs, f) {
			t.Fatalf("logs contain %q:\n%s", f, logs)
		}
	}
}

// containsSecret reports whether f occurs in hay; an all-digit f matches only as a whole number.
func containsSecret(hay, f string) bool {
	if regexp.MustCompile(`^\d+$`).MatchString(f) {
		return regexp.MustCompile(`\b` + f + `\b`).MatchString(hay)
	}
	return strings.Contains(hay, f)
}

func TestWorker_NodePanicIsRecovered(t *testing.T) {
	r := ntSetup(t, ntOn(ntDir(t), 10*time.Second), nil)
	worker.SetProbeFactoryForTest(r.agent, func(string) platform.Probe { return &ntProbe{panicFirst: true} })
	r.start()
	ntWaitFor(t, "the panic log", func() bool { return strings.Contains(r.logs.String(), `"goroutine":"node"`) })
	r.tickNext()
	r.waitCount("telemetry", 1) // the first sample panicked before any send; the next tick reports
}

func TestWorker_NodeGoroutineStopsWithRun(t *testing.T) {
	baseline := runtime.NumGoroutine()
	r := ntSetup(t, ntOn(ntDir(t), 10*time.Second), nil)
	r.start()
	r.waitCount("telemetry", 1)
	r.stop()
	r.ts.Close()
	worker.CloseIdleConnectionsForTest(r.agent)
	deadline := time.Now().Add(ntWait)
	for runtime.NumGoroutine() > baseline {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			t.Fatalf("goroutines: %d after Run returned, baseline %d\n%s", runtime.NumGoroutine(), baseline, buf[:n])
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestWorker_FollowsAssignedTelemetryInterval (NODE-HARDEN): the worker waits the interval the
// coordinator assigned in its last valid reply (registration, then every telemetry reply). A value
// outside 1 s..5 min is refused: the last valid interval stays and one warning is logged per run of
// the same bad value (an int64 that would overflow a Duration into range included).
func TestWorker_FollowsAssignedTelemetryInterval(t *testing.T) {
	assigned := []string{"5000", "999", "999", "300001", "9223372036854775807", "0", "2000"}
	r := ntSetup(t, ntOn(ntDir(t), 2*time.Second), func(path string, hit int, _ string) ntReply {
		if strings.HasSuffix(path, "/telemetry") && hit < len(assigned) {
			return ntReply{status: 200, body: `{"status":"ACK","telemetry_interval_ms":` + assigned[hit] + `}`}
		}
		return ntReply{}
	})
	r.start()
	r.waitCount("telemetry", 1) // the first report goes out at attach
	var waits []time.Duration
	for i := 1; i <= len(assigned); i++ {
		waits = append(waits, r.tickNext())
		r.waitCount("telemetry", i+1)
	}
	want := []time.Duration{5 * time.Second, 5 * time.Second, 5 * time.Second, 5 * time.Second, 5 * time.Second, 5 * time.Second, 2 * time.Second}
	if !slices.Equal(waits, want) {
		t.Fatalf("waits after each reply = %v, want %v", waits, want)
	}
	logs := r.logs.String()
	for _, v := range []string{"999", "300001", "9223372036854775807", "0"} {
		if got := ntCountLines(logs, `"level":"WARN"`, "telemetry interval outside", `"telemetry_interval_ms":`+v+`,`); got != 1 {
			t.Errorf("warnings naming %s = %d, want 1", v, got)
		}
	}
}

// TestWorker_NoValidIntervalNoTelemetry (NODE-HARDEN): before the first valid assigned interval the
// worker sends no telemetry, whether the registration reply has no interval or an out-of-bounds one.
func TestWorker_NoValidIntervalNoTelemetry(t *testing.T) {
	for _, iv := range []string{"0", "999", "300001", "-1000", `"10000"`} {
		t.Run(iv, func(t *testing.T) {
			r := ntSetup(t, ntOn(ntDir(t), 0), func(path string, _ int, _ string) ntReply {
				if path == "/v1/nodes/register" {
					return ntReply{status: 200, body: `{"status":"REGISTERED","telemetry_interval_ms":` + iv + `}`}
				}
				return ntReply{}
			})
			r.start()
			r.waitCount(ntWorkReg, 1)
			for i := 0; i < 3; i++ {
				r.advanceUntilPoll(24 * time.Hour)
			}
			r.stop()
			if n := r.count("telemetry"); n != 0 {
				t.Fatalf("%d telemetry reports sent without a valid interval", n)
			}
			if n := ntCountLines(r.logs.String(), `"level":"WARN"`, "telemetry interval outside"); n != 1 {
				t.Fatalf("warnings = %d, want 1", n)
			}
		})
	}
}

// TestWorker_TelemetryIntervalEnvIgnored (NODE-HARDEN): MINICLOUD_NODE_TELEMETRY_INTERVAL belongs to
// the coordinator. A worker that has it set (one shared .env) starts and works normally and logs one
// info line naming the key; without it, no such line. With reporting on, the interval it follows is
// the coordinator's, not anything local.
func TestWorker_TelemetryIntervalEnvIgnored(t *testing.T) {
	for _, set := range []bool{true, false} {
		for _, reporting := range []bool{true, false} {
			t.Run(fmt.Sprintf("set=%v reporting=%v", set, reporting), func(t *testing.T) {
				c := ntCfg{}
				if reporting {
					c = ntOn(ntDir(t), 3*time.Second)
				}
				c.NodeTelemetryIntervalSet = set
				r := ntSetup(t, c, nil)
				r.start()
				r.waitCount(ntWorkReg, 1)
				if reporting {
					r.waitCount("telemetry", 1)
					if d := r.tickNext(); d != 3*time.Second {
						t.Fatalf("telemetry wait = %v, want the coordinator's 3 s", d)
					}
				} else {
					r.advanceUntilPoll(time.Hour)
				}
				r.stop()
				want := 0
				if set {
					want = 1
				}
				if n := ntCountLines(r.logs.String(), `"level":"INFO"`, "MINICLOUD_NODE_TELEMETRY_INTERVAL is ignored by the worker"); n != want {
					t.Fatalf("info lines naming the key = %d, want %d", n, want)
				}
			})
		}
	}
}

// TestWorker_ReattachStopsOldTelemetryTimer (F-AUDIT-2): register() on the work loop detaches the
// node (400 to node_id, D5) while a telemetry timer is armed. The re-attach must stop that timer, so
// exactly one telemetry timer is pending afterwards, not the stale one as well.
func TestWorker_ReattachStopsOldTelemetryTimer(t *testing.T) {
	gate := make(chan struct{})
	r := ntSetup(t, ntOn(ntDir(t), 10*time.Second), func(path string, hit int, body string) ntReply {
		switch {
		case path == ntPollPath && hit == 0:
			<-gate // poll only once the first telemetry timer is armed
			return ntErr(404, "WORKER_NOT_FOUND", nil)
		case path == "/v1/workers/register" && hit == 1:
			return ntErr(400, "INVALID_REQUEST", nil) // the work loop's register() carries node_id
		}
		return ntReply{}
	})
	r.start()
	ntWaitFor(t, "the first telemetry timer", func() bool { return len(r.nodeTimers()) >= 1 })
	close(gate)
	idle := func() int {
		n := 0
		for _, d := range r.clock.Requested() {
			if d == worker.IdlePollInterval {
				n++
			}
		}
		return n
	}
	ntWaitFor(t, "re-attach, the second report and the work loop's idle wait", func() bool {
		return r.count("telemetry") >= 2 && len(r.nodeTimers()) >= 2 && idle() >= 1
	})
	// The woken node goroutine and the work loop's second registration run concurrently, so only the
	// counts are fixed: node 2, worker 4 (start, 400, fallback, re-attach), telemetry 2.
	if n, w, tel := r.count(ntNodeReg), r.count(ntWorkReg), r.count("telemetry"); n != 2 || w != 4 || tel != 2 {
		t.Fatalf("node %d worker %d telemetry %d, want 2, 4, 2: %v", n, w, tel, r.flow())
	}
	// No clock advance happened: the pending timers are the work loop's idle wait and the node's
	// telemetry timers that were not stopped.
	if got := r.clock.Pending(); got != 2 {
		t.Fatalf("pending timers = %d, want 2 (idle wait + one telemetry timer); the old telemetry timer was not stopped", got)
	}
}

// TestWorker_NodeErrorCodeSanitized (F-AUDIT-1 (c)): a coordinator error code that is not upper case,
// digits and underscore (or is longer than 64 bytes) never reaches a log line.
func TestWorker_NodeErrorCodeSanitized(t *testing.T) {
	for _, code := range []string{"injected lower case", "INJECTED\nFORGED", strings.Repeat("A", 65)} {
		t.Run(fmt.Sprintf("%.12q", code), func(t *testing.T) {
			r := ntSetup(t, ntOn(ntDir(t), 0), func(path string, _ int, _ string) ntReply {
				if path == "/v1/nodes/register" {
					return ntErr(503, code, nil)
				}
				return ntReply{}
			})
			r.start()
			ntWaitFor(t, "the first poll", func() bool { return r.polls() >= 1 }) // registration done
			r.stop()
			logs := r.logs.String()
			if n := ntCountLines(logs, "node registration was not accepted", `"status":503`, `"code":""`); n != 1 {
				t.Fatalf("want one warning with an empty code, got %d:\n%s", n, logs)
			}
			enc, _ := json.Marshal(code)
			if strings.Contains(logs, strings.Trim(string(enc), `"`)) {
				t.Fatalf("logs carry the hostile code %q:\n%s", code, logs)
			}
		})
	}
}

// TestWorker_NodeResponseReadIsBounded (F-AUDIT-1 (d)): a node reply is read up to 64 KiB only. A 200
// registration whose interval sits after 64 KiB of padding is cut off, so the interval is not taken
// and no telemetry is sent.
func TestWorker_NodeResponseReadIsBounded(t *testing.T) {
	pad := strings.Repeat("x", 64<<10)
	r := ntSetup(t, ntOn(ntDir(t), 0), func(path string, _ int, _ string) ntReply {
		if path == "/v1/nodes/register" {
			return ntReply{status: 200, body: `{"status":"REGISTERED","pad":"` + pad + `","telemetry_interval_ms":1000}`}
		}
		return ntReply{}
	})
	r.start()
	r.waitCount(ntWorkReg, 1)
	for i := 0; i < 3; i++ {
		r.advanceUntilPoll(time.Hour)
	}
	r.stop()
	if n := r.count("telemetry"); n != 0 {
		t.Fatalf("%d telemetry reports: the interval past 64 KiB was read", n)
	}
	if !strings.Contains(r.bodies(ntWorkReg)[0], `"node_id"`) {
		t.Fatal("a cut-off 200 must still attach the node")
	}
}

// TestWorker_RegisterKeepsReattachedNode (F-AUDIT-1 (b), D5): register() detaches only the node ID it
// sent. If the node goroutine re-attached while the request with node_id was in flight, the 400 must
// not clear the new attachment (compare-and-swap, not an unconditional store) and must not wake the
// node goroutine.
func TestWorker_RegisterKeepsReattachedNode(t *testing.T) {
	var a *worker.Agent
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		if req.URL.Path == "/v1/workers/register" && strings.Contains(string(raw), "node_id") {
			worker.AttachNodeForTest(a, "re-attached") // the node goroutine re-attaches meanwhile
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"INVALID_REQUEST","message":"x"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"status":"ACK"}`)
	}))
	t.Cleanup(ts.Close)
	a = worker.NewAgent(&config.WorkerConfig{WorkerID: "w1", CoordinatorURL: ts.URL, TotalSlots: 1, HeartbeatInterval: time.Hour}, executor.NewRegistry())
	worker.AttachNodeForTest(a, "first")
	if err := worker.RegisterForTest(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if got := worker.AttachedNodeForTest(a); got == nil || *got != "re-attached" {
		t.Fatalf("attached node after the 400 = %v, want the re-attached one kept", got)
	}
	if worker.NodeWokenForTest(a) {
		t.Fatal("the node goroutine was woken although its new attachment was kept")
	}
}
