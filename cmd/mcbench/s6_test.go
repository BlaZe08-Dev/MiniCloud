package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

func s6Defaults() S6Config {
	return S6Config{Nodes: 3, NodeMemMB: 4096, Interval: 2 * time.Second, ReserveMinMB: 256, ReservePct: 10,
		JobMB: 512, JobMs: 2000, SubmitRate: 2, Script: "all", ScriptDuration: 120 * time.Second, Seed: 1,
		RefMB: 512, NeverFit: 5, UnplaceableTimeout: time.Minute, EdgeAmpMB: 128}
}

func TestCheckS6Flags(t *testing.T) {
	if err := CheckS6Flags(s6Defaults()); err != nil {
		t.Fatalf("defaults refused: %v", err)
	}
	if r := s6Defaults().ReserveMB(); r != 410 { // max(256, ceil(4096 x 10%))
		t.Fatalf("reserve %d, want 410", r)
	}
	cases := map[string]func(*S6Config){
		"no nodes":              func(c *S6Config) { c.Nodes = 0 },
		"interval below 1s":     func(c *S6Config) { c.Interval = 999 * time.Millisecond },
		"interval above 5m":     func(c *S6Config) { c.Interval = 5*time.Minute + time.Second },
		"node mem zero":         func(c *S6Config) { c.NodeMemMB = 0 },
		"reserve min negative":  func(c *S6Config) { c.ReserveMinMB = -1 },
		"reserve pct negative":  func(c *S6Config) { c.ReservePct = -1 },
		"reserve pct 100":       func(c *S6Config) { c.ReservePct = 100 },
		"job above usable":      func(c *S6Config) { c.JobMB = 4096 - 410 + 1 },
		"job zero":              func(c *S6Config) { c.JobMB = 0 },
		"ref zero":              func(c *S6Config) { c.RefMB = 0 },
		"job ms negative":       func(c *S6Config) { c.JobMs = -1 },
		"rate zero":             func(c *S6Config) { c.SubmitRate = 0 },
		"script 6":              func(c *S6Config) { c.Script = "6" },
		"script 12":             func(c *S6Config) { c.Script = "12" },
		"script below 3 ivs":    func(c *S6Config) { c.Interval, c.ScriptDuration = 30*time.Second, 89*time.Second },
		"script below cooldown": func(c *S6Config) { c.ScriptDuration = 59 * time.Second },
		"never-fit negative":    func(c *S6Config) { c.NeverFit = -1 },
		"timeout below 1m":      func(c *S6Config) { c.UnplaceableTimeout = 59 * time.Second },
		"timeout above 168h":    func(c *S6Config) { c.UnplaceableTimeout = 169 * time.Hour },
		"edge amp negative":     func(c *S6Config) { c.EdgeAmpMB = -1 },
	}
	for name, mut := range cases {
		c := s6Defaults()
		mut(&c)
		if err := CheckS6Flags(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ok := s6Defaults()
	ok.JobMB, ok.Interval, ok.ScriptDuration, ok.Script = 4096-410, 5*time.Minute, 15*time.Minute, "3"
	if err := CheckS6Flags(ok); err != nil {
		t.Errorf("boundary values refused: %v", err)
	}
}

// TestCoordinatorEnv_S1toS5Unchanged: s1 to s5 get byte for byte the environment they had before s6;
// s6 adds exactly its four settings, last.
func TestCoordinatorEnv_S1toS5Unchanged(t *testing.T) {
	base := []string{"PATH=/bin"}
	want := []string{"PATH=/bin", "MINICLOUD_HTTP_ADDR=127.0.0.1:18080", "MINICLOUD_STORAGE_DRIVER=postgres",
		"MINICLOUD_DATABASE_URL=postgres://x/y_test", "MINICLOUD_DISPATCH_POLICY=round_robin"}
	if got := coordinatorEnv(base, "127.0.0.1:18080", "postgres://x/y_test", "round_robin", 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("s1-s4 env\n got %q\nwant %q", got, want)
	}
	want5 := append(append([]string(nil), want...), "MINICLOUD_NODE_TELEMETRY_INTERVAL=2s")
	if got := coordinatorEnv(base, "127.0.0.1:18080", "postgres://x/y_test", "round_robin", 2*time.Second); !reflect.DeepEqual(got, want5) {
		t.Fatalf("s5 env\n got %q\nwant %q", got, want5)
	}
	extra := s6CoordinatorEnv(s6Defaults())
	want6 := append(append([]string(nil), want5...), "MINICLOUD_RESOURCE_MEMORY_STRATEGY=dynamic",
		"MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB=256", "MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT=10",
		"MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT=1m0s")
	if got := coordinatorEnv(base, "127.0.0.1:18080", "postgres://x/y_test", "round_robin", 2*time.Second, extra...); !reflect.DeepEqual(got, want6) {
		t.Fatalf("s6 env\n got %q\nwant %q", got, want6)
	}
}

func TestS6DryRun_SourceAndRefusedUnderDocsBenchmarks(t *testing.T) {
	if resultSource(true) != "dry run" || resultSource(false) != "real run" {
		t.Fatalf("source: dry %q, real %q", resultSource(true), resultSource(false))
	}
	if err := CheckOutDir("docs/benchmarks", "dry run"); err == nil {
		t.Error("dry run accepted under docs/benchmarks")
	}
	if err := CheckOutDir("/repo/docs/benchmarks/sub", "dry run"); err == nil {
		t.Error("dry run accepted under docs/benchmarks/sub")
	}
	if err := CheckOutDir(t.TempDir(), "dry run"); err != nil {
		t.Errorf("dry run refused outside docs/benchmarks: %v", err)
	}
	if err := CheckOutDir("docs/benchmarks", "real run"); err != nil {
		t.Errorf("real run refused: %v", err)
	}
}

func TestS6Script_SeedAndPhase(t *testing.T) {
	c := s6Defaults()
	a, b := Script{ID: 2, Cfg: c}, Script{ID: 2, Cfg: c}
	c2 := c
	c2.Seed = 2
	other := Script{ID: 2, Cfg: c2}
	same, differ := true, false
	for i := 0; i < 50; i++ {
		at := time.Duration(i) * 700 * time.Millisecond
		if a.AvailMB(0, at) != b.AvailMB(0, at) {
			same = false
		}
		if a.AvailMB(0, at) != other.AvailMB(0, at) {
			differ = true
		}
		if n := a.Noise(0, at); n < -1 || n > 1 {
			t.Fatalf("noise %v out of [-1, 1]", n)
		}
	}
	if !same || !differ {
		t.Fatalf("same seed same values: %v; another seed differs: %v", same, differ)
	}
	step := c.Interval / 2
	outOfPhase := false
	for k := 0; k < 20; k++ {
		at := time.Duration(k) * step
		if a.Noise(1, at) != a.Noise(0, at+noisePhase*step) {
			t.Fatalf("node 1 at step %d is not node 0 shifted by %d steps", k, noisePhase)
		}
		if a.Noise(1, at) != a.Noise(0, at) {
			outOfPhase = true
		}
	}
	if !outOfPhase {
		t.Fatal("nodes move together")
	}
	// Script 2's noise stays below the reserve; script 1 is flat.
	for i := 0; i < 200; i++ {
		at := time.Duration(i) * 300 * time.Millisecond
		if d := a.AvailMB(1, at) - a.BaseMB(); d >= c.ReserveMB() || -d >= c.ReserveMB() {
			t.Fatalf("script 2 noise %d MiB not below the reserve", d)
		}
		if v := (Script{ID: 1, Cfg: c}).AvailMB(2, at); v != 3072 {
			t.Fatalf("script 1 = %d", v)
		}
	}
}

// TestS6Script_TelemetryLagsLive: the coordinator's sample is the script at the last report, so a
// change shows in the live value up to one interval before the telemetry carries it.
func TestS6Script_TelemetryLagsLive(t *testing.T) {
	c := s6Defaults()
	s := Script{ID: 4, Cfg: c}
	at := s.StepAt(1) // node 1 steps between two reports
	k := int(at / c.Interval)
	if s.Telemetry(1, k) != s.BaseMB()*domain.MiB {
		t.Fatalf("report %d already carries the dip", k)
	}
	if s.Live(1, at) != (c.ReserveMB()+c.JobMB/2)*domain.MiB {
		t.Fatalf("live at the step = %d MiB", s.Live(1, at)/domain.MiB)
	}
	if s.Telemetry(1, k+1) != (c.ReserveMB()+c.JobMB/2)*domain.MiB {
		t.Fatal("the next report misses the one-interval dip")
	}
	if s.Live(1, at+c.Interval) != s.BaseMB()*domain.MiB {
		t.Fatal("the dip lasts longer than one interval")
	}
	// Script 5: reports stop at StepAt; the live value keeps falling to the reserve.
	s5 := Script{ID: 5, Cfg: c}
	last := int((s5.StepAt(0) - 1) / c.Interval)
	if !s5.Posts(0, last) || s5.Posts(0, last+1) {
		t.Fatalf("script 5 reports: %v %v", s5.Posts(0, last), s5.Posts(0, last+1))
	}
	// The live value reaches the reserve one interval after the stop, while the last sample is fresh.
	if s5.AvailMB(0, s5.StepAt(0)+c.Interval) != c.ReserveMB() || s5.AvailMB(0, s5.StepAt(0)+c.Interval/2) >= s5.BaseMB() ||
		s5.AvailMB(0, s5.StepAt(0)+3*c.Interval) != c.ReserveMB() {
		t.Fatal("script 5 live value does not fall to the reserve within one interval")
	}
}

func TestVerdict_UsesPostedTelemetryNotLive(t *testing.T) {
	s := S6Sample{Posted: 2000 * domain.MiB, Live: 500 * domain.MiB}
	if !Verdict(s, 4096, 410, 512) {
		t.Fatal("verdict read the live value")
	}
	s.Posted, s.Live = 500*domain.MiB, 2000*domain.MiB
	if Verdict(s, 4096, 410, 512) {
		t.Fatal("verdict read the live value")
	}
	// rule 4: what the harness holds counts against the static capacity; rule 5: recent counts.
	if Verdict(S6Sample{Posted: 4000 * domain.MiB, ReservedMB: 3686 - 511}, 4096, 410, 512) {
		t.Error("static rule ignored")
	}
	if Verdict(S6Sample{Posted: 1500 * domain.MiB, RecentMB: 579}, 4096, 410, 512) {
		t.Error("recent ignored")
	}
}

func TestCountFlips_SkipsWarmup(t *testing.T) {
	ss := []S6Sample{{AtMS: 0, Verdict: false}, {AtMS: 1000, Verdict: true}, {AtMS: 2000, Verdict: true},
		{AtMS: 3000, Verdict: false}, {AtMS: 4000, Verdict: false}}
	f, span := CountFlips(ss, 1000)
	if f != 1 || span != 3000 {
		t.Fatalf("flips %d span %v, want 1 and 3000", f, span)
	}
	if f, _ := CountFlips(ss[1:3], 1000); f != 0 {
		t.Fatalf("steady verdict counted %d flips", f)
	}
}

func TestCountSwitches_RotationVersusEligibleSet(t *testing.T) {
	p := []S6Placement{
		{Node: 2, AtMS: 10, Eligible: "011"}, // warm-up
		{Node: 0, AtMS: 1000, Eligible: "111"},
		{Node: 1, AtMS: 1100, Eligible: "111"}, // rotation
		{Node: 2, AtMS: 1200, Eligible: "111"}, // rotation
		{Node: 2, AtMS: 1300, Eligible: "011"}, // set changed, same node: no switch
		{Node: 1, AtMS: 1400, Eligible: "010"}, // switch with a set change
	}
	pairs, sw, attr := CountSwitches(p, 1000)
	if pairs != 4 || sw != 3 || attr != 1 {
		t.Fatalf("pairs %d switches %d attributed %d, want 4 3 1", pairs, sw, attr)
	}
}

func TestEligibleAt(t *testing.T) {
	by := [][]S6Sample{{{AtMS: 0, Verdict: true}, {AtMS: 2000, Verdict: false}}, {{AtMS: 500, Verdict: true}}, nil}
	for at, want := range map[float64]string{0: "1??", 600: "11?", 2000: "01?"} {
		if got := EligibleAt(by, at); got != want {
			t.Errorf("at %v: %q, want %q", at, got, want)
		}
	}
}

func TestHeldSet_RecentIsOtherAttemptsWithinOneInterval(t *testing.T) {
	h := newHeldSet()
	iv := 2 * time.Second
	now := t0.Add(time.Minute)
	big := int64(1 << 40)
	for id, ago := range map[string]time.Duration{"old": 3 * time.Second, "new": time.Second} {
		if ok, _, _ := h.Check(id, now.Add(-ago), &big, 0, iv, 100); !ok {
			t.Fatal("check failed")
		}
	}
	// "new" (1 s ago) counts, "old" (1.5 intervals ago) does not, the attempt itself does not.
	if ok, _, recent := h.Check("self", now, &big, 0, iv, 100); !ok || recent != 100 {
		t.Fatalf("recent %d, want 100", recent)
	}
	// A second check of the same attempt (now held) still excludes its own demand.
	if _, _, recent := h.Check("self", now, &big, 0, iv, 100); recent != 100 {
		t.Fatalf("second check of self: recent %d, want 100", recent)
	}
	r, res := h.Snapshot(now, iv)
	if r != 200 || res != 300 {
		t.Fatalf("snapshot recent %d reserved %d, want 200 300", r, res)
	}
	h.Release("new")
	if r, _ := h.Snapshot(now, iv); r != 100 {
		t.Fatalf("after release recent %d", r)
	}
	// The check uses the same domain function: 1000 MiB live - 410 - recent 100 < 512 declines memory.
	live := int64(1000 * domain.MiB)
	if ok, reason, _ := h.Check("x", now, &live, 410, iv, 512); ok || reason != domain.DeclineMemory {
		t.Fatalf("ok %v reason %q", ok, reason)
	}
	if ok, reason, _ := h.Check("y", now, nil, 410, iv, 1); ok || reason != domain.DeclineProbeUnknown {
		t.Fatalf("unknown live: ok %v reason %q", ok, reason)
	}
}

func TestComputeSignals_Boundaries(t *testing.T) {
	quiet := S6ScriptStats{Pairs: 10, Switches: 9}
	base := func() map[int]S6ScriptStats {
		return map[int]S6ScriptStats{1: quiet, 2: quiet, 3: {Claims: 20, Declines: 1}} // exactly 5%
	}
	cases := []struct {
		name string
		mut  func(map[int]S6ScriptStats)
		want string
	}{
		{"all quiet, declines exactly 5%", func(map[int]S6ScriptStats) {}, SignalNotNeeded},
		{"declines just above 5%", func(m map[int]S6ScriptStats) { m[3] = S6ScriptStats{Claims: 39, Declines: 2} }, SignalCandidate},
		{"script 2 one flip", func(m map[int]S6ScriptStats) { m[2] = S6ScriptStats{Flips: 1} }, SignalCandidate},
		{"script 1 one flip", func(m map[int]S6ScriptStats) { m[1] = S6ScriptStats{Flips: 1} }, SignalNone},
		{"script 1 switch beyond rotation", func(m map[int]S6ScriptStats) { m[1] = S6ScriptStats{Switches: 1, Attributed: 1} }, SignalNone},
		{"script 3 cap failure", func(m map[int]S6ScriptStats) { m[3] = S6ScriptStats{Claims: 20, CapFails: 1} }, SignalNone},
		{"script 3 not run", func(m map[int]S6ScriptStats) { delete(m, 3) }, SignalNone},
	}
	for _, c := range cases {
		m := base()
		c.mut(m)
		if _, got := ComputeSignals(m); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if ExceedsDeclines(1, 20) || !ExceedsDeclines(2, 39) || ExceedsDeclines(0, 0) {
		t.Error("ExceedsDeclines boundary")
	}
}

func TestBalanceSpread(t *testing.T) {
	spans := []S6Span{{Node: 0, DemandMB: 500, From: t0, To: t0.Add(2 * time.Second)}}
	warm, kept := BalanceSpread(spans, 2, []int64{1000, 1000}, t0, t0.Add(3*time.Second), time.Second, time.Second)
	if !reflect.DeepEqual(warm, []float64{0.5}) || !reflect.DeepEqual(kept, []float64{0.5, 0, 0}) {
		t.Fatalf("warm %v kept %v", warm, kept)
	}
}

// s6Fake records the simulated worker's requests.
type s6Fake struct {
	mu       sync.Mutex
	declines []map[string]any
	results  []string
	posts    []map[string]any
	state    string
}

func (f *s6Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body map[string]any
	b, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(b, &body)
	switch p := r.URL.Path; {
	case strings.HasSuffix(p, "/decline"):
		f.declines = append(f.declines, body)
		_, _ = w.Write([]byte(`{"id":"j1","state":"` + f.state + `"}`))
	case strings.HasSuffix(p, "/result"):
		f.results = append(f.results, p)
		_, _ = w.Write([]byte(`{}`))
	case strings.HasSuffix(p, "/telemetry"):
		f.posts = append(f.posts, body)
		_, _ = w.Write([]byte(`{"status":"ACK","telemetry_interval_ms":2000}`))
	default:
		w.WriteHeader(404)
	}
}

func s6FakeRun(t *testing.T, script int, state string) (*simRun, *s6Fake, *simNode) {
	f := &s6Fake{state: state}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	cfg := s6Defaults()
	cfg.JobMs = 0
	a := NewAPI(srv.URL)
	r := &simRun{a: a, cfg: cfg, sc: Script{ID: script, Cfg: cfg}, start: t0, stop: make(chan struct{})}
	return r, f, &simNode{idx: 0, id: "n0", worker: "w1", held: newHeldSet()}
}

func demandAssignment(id string, mem int64) *S6Assignment {
	as := &S6Assignment{Assignment: Assignment{JobID: "j-" + id, AttemptID: id, LeaseToken: "l-" + id}}
	as.Requirements = &struct {
		MemoryMB *int64 `json:"memory_mb"`
	}{&mem}
	as.ResourceCheck = &struct {
		MemoryReserveMB     int64 `json:"memory_reserve_mb"`
		TelemetryIntervalMS int64 `json:"telemetry_interval_ms"`
	}{410, 2000}
	return as
}

// TestS6Worker_DeclinesOrHoldsAndReports: a failed check declines with reason memory and the lease
// token and never reports; a passed check (and a zero-demand job) holds and reports exactly once.
func TestS6Worker_DeclinesOrHoldsAndReports(t *testing.T) {
	r, f, n := s6FakeRun(t, 4, "QUEUED")
	dip := r.sc.StepAt(0) + time.Millisecond
	r.a.Now = func() time.Time { return t0.Add(dip) } // live = reserve + job/2: fails for 512 MiB
	r.handle(n, demandAssignment("a1", 512))
	r.a.Now = func() time.Time { return t0.Add(time.Second) } // live = base: passes
	r.handle(n, demandAssignment("a2", 512))
	r.handle(n, &S6Assignment{Assignment: Assignment{JobID: "j-a3", AttemptID: "a3", LeaseToken: "l-a3"}})
	r.hold.Wait()
	if len(f.declines) != 1 || f.declines[0]["reason"] != "memory" || f.declines[0]["lease_token"] != "l-a1" || f.declines[0]["worker_id"] != "w1" {
		t.Fatalf("declines %v", f.declines)
	}
	want := []string{"/v1/jobs/j-a2/attempts/a2/result", "/v1/jobs/j-a3/attempts/a3/result"}
	if strings.Join(f.results, ",") != strings.Join(want, ",") && strings.Join(f.results, ",") != want[1]+","+want[0] {
		t.Fatalf("results %v, want %v (no result after a decline)", f.results, want)
	}
	if len(r.assigns) != 3 || !r.assigns[0].Declined || r.assigns[0].Reason != "memory" || r.assigns[1].Declined || r.assigns[0].CapFail {
		t.Fatalf("records %+v", r.assigns)
	}
	if _, held := n.held.Snapshot(t0, time.Second); held != 0 {
		t.Fatalf("held %d after the reports", held)
	}
}

func TestS6Worker_CapFailureFromDeclineReply(t *testing.T) {
	r, _, n := s6FakeRun(t, 4, "FAILED")
	r.a.Now = func() time.Time { return t0.Add(r.sc.StepAt(0)) }
	r.handle(n, demandAssignment("a1", 512))
	if len(r.assigns) != 1 || !r.assigns[0].CapFail {
		t.Fatalf("records %+v", r.assigns)
	}
}

// TestS6Telemetry_PostsScriptedReport: report k carries the script at k intervals, seq k+1, and the
// recorded sample's verdict is computed from it.
func TestS6Telemetry_PostsScriptedReport(t *testing.T) {
	r, f, n := s6FakeRun(t, 4, "QUEUED")
	n.idx = 1 // node 1's dip starts between reports k and k+1
	k := int(r.sc.StepAt(1) / r.cfg.Interval)
	sent := t0.Add(time.Duration(k)*r.cfg.Interval + 900*time.Millisecond) // after the dip started
	r.a.Now = func() time.Time { return sent }
	if r.sc.Live(1, sent.Sub(t0)) == r.sc.Telemetry(1, k) {
		t.Fatal("test setup: the live value must differ from report k")
	}
	r.postSample(n, "sess", k)
	if len(f.posts) != 1 || f.posts[0]["seq"] != float64(k+1) || f.posts[0]["memory_available_bytes"] != float64(r.sc.Telemetry(1, k)) {
		t.Fatalf("post %v, want seq %d value %d", f.posts, k+1, r.sc.Telemetry(1, k))
	}
	s := n.samples[0]
	if s.Posted != r.sc.Telemetry(1, k) || s.Verdict != Verdict(s, 4096, 410, 512) || len(r.errs) != 0 {
		t.Fatalf("sample %+v errs %v", s, r.errs)
	}
}
