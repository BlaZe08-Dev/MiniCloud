package main

import (
	"context"
	"encoding/json"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// Attack 2: s1-s5 coordinatorEnv byte-for-byte unchanged vs 0a94405.
func TestAudit_V23e_Attack2_CoordinatorEnvS1ToS5(t *testing.T) {
	base := []string{"PATH=/usr/bin", "HOME=/tmp"}
	// s1..s4 (nodeInterval == 0, no extra)
	gotS1 := coordinatorEnv(base, "127.0.0.1:18080", "postgres://u:p@127.0.0.1:5433/db", "round_robin", 0)
	wantS1 := []string{
		"PATH=/usr/bin", "HOME=/tmp",
		"MINICLOUD_HTTP_ADDR=127.0.0.1:18080",
		"MINICLOUD_STORAGE_DRIVER=postgres",
		"MINICLOUD_DATABASE_URL=postgres://u:p@127.0.0.1:5433/db",
		"MINICLOUD_DISPATCH_POLICY=round_robin",
	}
	if !reflect.DeepEqual(gotS1, wantS1) {
		t.Fatalf("s1-s4 env = %#v, want %#v", gotS1, wantS1)
	}
	// s5 (nodeInterval == 2s, no extra)
	gotS5 := coordinatorEnv(base, "127.0.0.1:18080", "postgres://u:p@127.0.0.1:5433/db", "fifo_pull", 2*time.Second)
	wantS5 := []string{
		"PATH=/usr/bin", "HOME=/tmp",
		"MINICLOUD_HTTP_ADDR=127.0.0.1:18080",
		"MINICLOUD_STORAGE_DRIVER=postgres",
		"MINICLOUD_DATABASE_URL=postgres://u:p@127.0.0.1:5433/db",
		"MINICLOUD_DISPATCH_POLICY=fifo_pull",
		"MINICLOUD_NODE_TELEMETRY_INTERVAL=2s",
	}
	if !reflect.DeepEqual(gotS5, wantS5) {
		t.Fatalf("s5 env = %#v, want %#v", gotS5, wantS5)
	}
}

// Attack 3: CheckOutDir path variants.
func TestAudit_V23e_Attack3_CheckOutDir(t *testing.T) {
	// Real run is allowed anywhere, including docs/benchmarks.
	if err := CheckOutDir("docs/benchmarks", "real run"); err != nil {
		t.Fatalf("real run under docs/benchmarks rejected: %v", err)
	}

	absBench, err := filepath.Abs("../../docs/benchmarks")
	if err != nil {
		t.Fatal(err)
	}
	// Direct paths (from cmd/mcbench working directory, ../../docs/benchmarks is repo's docs/benchmarks;
	// relative "docs/benchmarks" also contains "/docs/benchmarks/" once Abs'd).
	for _, p := range []string{
		"docs/benchmarks",
		"docs/benchmarks/",
		"./docs/benchmarks",
		"docs/../docs/benchmarks",
		"docs/benchmarks/.",
		"docs/benchmarks/sub",
		absBench,
		absBench + "/sub",
	} {
		if err := CheckOutDir(p, "dry run"); err == nil {
			t.Errorf("CheckOutDir(%q, dry run) = nil, want refusal", p)
		}
	}

	// From another working directory: relative path "../benchmarks" from docs/.
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	docsDir := filepath.Dir(absBench)
	if err := os.Chdir(docsDir); err != nil {
		t.Fatal(err)
	}
	if err := CheckOutDir("benchmarks", "dry run"); err == nil {
		t.Errorf("CheckOutDir(\"benchmarks\" from docs/, dry run) = nil, want refusal")
	}
	if err := os.Chdir(origWD); err != nil {
		t.Fatal(err)
	}

	// Different case on Linux (case-sensitive filesystem): Docs/Benchmarks is a different directory.
	// Note that CheckOutDir is case-sensitive on Linux, so Docs/Benchmarks is allowed.
	if err := CheckOutDir("Docs/Benchmarks", "dry run"); err != nil {
		t.Logf("CheckOutDir(Docs/Benchmarks) returned: %v", err)
	}

	// Symlink to docs/benchmarks: CheckOutDir uses filepath.Abs (which does not resolve symlinks).
	// Record whether symlink bypasses CheckOutDir.
	tmpDir := t.TempDir()
	link := filepath.Join(tmpDir, "bm-link")
	if err := os.Symlink(absBench, link); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}
	if err := CheckOutDir(link, "dry run"); err == nil {
		t.Logf("FINDING: CheckOutDir(%q -> %q, dry run) returned nil (symlink bypasses guard)", link, absBench)
	}
}

// Attack 4: Differential test of Verdict against an independent model of ADR-0023 Section 5.2 rules 4 & 5
// and against domain.Admit.
func TestAudit_V23e_Attack4_VerdictDifferential(t *testing.T) {
	// Independent model of ADR-0023 Section 5.2 rules 4 and 5:
	// Rule 4: reservedMB + demandMB <= totalMB - reserveMB
	// Rule 5: postedBytes >= 0, reserveMB in [0, 2^40], recentMB in [0, 2^40],
	//         floor(postedBytes / 2^20) - reserveMB - recentMB >= demandMB
	independent := func(posted, totalMB, reserveMB, reservedMB, recentMB, refMB int64) bool {
		if reservedMB+refMB > totalMB-reserveMB {
			return false
		}
		if posted < 0 || reserveMB < 0 || reserveMB > (1<<40) || recentMB < 0 || recentMB > (1<<40) {
			return false
		}
		availMiB := posted / (1024 * 1024)
		return availMiB-reserveMB-recentMB >= refMB
	}

	// Boundary cases.
	boundaries := []struct {
		name                                              string
		posted, totalMB, reserveMB, reserved, recent, ref int64
	}{
		{"exact_fit", (410 + 512) * domain.MiB, 4096, 410, 0, 0, 512},
		{"one_mib_short_rule5", (410 + 511) * domain.MiB, 4096, 410, 0, 0, 512},
		{"one_byte_short_rule5", (410+512)*domain.MiB - 1, 4096, 410, 0, 0, 512},
		{"exact_fit_rule4", 4096 * domain.MiB, 4096, 410, 4096 - 410 - 512, 0, 512},
		{"one_mib_over_rule4", 4096 * domain.MiB, 4096, 410, 4096 - 410 - 511, 0, 512},
		{"reserved_eq_capacity", 4096 * domain.MiB, 4096, 410, 4096, 0, 1},
		{"negative_posted", -1, 4096, 410, 0, 0, 512},
		{"huge_posted", domain.MaxNodeBytes, 8589934591, 0, 0, 0, 512},
		{"reserve_zero", 512 * domain.MiB, 4096, 0, 0, 0, 512},
		{"reserve_max", (1<<40 + 1) * domain.MiB, 1 << 41, 1 << 40, 0, 0, 1},
		{"reserve_over_max", (1<<40 + 2) * domain.MiB, 1 << 41, (1 << 40) + 1, 0, 0, 1},
		{"recent_over_max", (1<<40 + 2) * domain.MiB, 1 << 41, 0, 0, (1 << 40) + 1, 1},
	}
	for _, tc := range boundaries {
		s := S6Sample{Posted: tc.posted, ReservedMB: tc.reserved, RecentMB: tc.recent}
		got := Verdict(s, tc.totalMB, tc.reserveMB, tc.ref)
		want := independent(tc.posted, tc.totalMB, tc.reserveMB, tc.reserved, tc.recent, tc.ref)
		if got != want {
			t.Errorf("%s: Verdict=%v, independent=%v", tc.name, got, want)
		}
	}

	// Random differential against independent model + domain.Admit (where valid for Admit).
	rng := rand.New(rand.NewSource(42))
	now := time.Unix(1700000000, 0)
	for i := 0; i < 10000; i++ {
		totalMB := int64(1 + rng.Intn(16384))
		reserveMB := int64(rng.Intn(int(totalMB) + 1))
		reservedMB := int64(rng.Intn(int(totalMB) + 100))
		recentMB := int64(rng.Intn(int(totalMB) + 100))
		refMB := int64(1 + rng.Intn(2048))
		posted := int64(rng.Intn(int(totalMB)+500))*domain.MiB + int64(rng.Intn(domain.MiB))
		if rng.Intn(20) == 0 {
			posted = -int64(rng.Intn(1000))
		}
		s := S6Sample{Posted: posted, ReservedMB: reservedMB, RecentMB: recentMB}
		got := Verdict(s, totalMB, reserveMB, refMB)
		want := independent(posted, totalMB, reserveMB, reservedMB, recentMB, refMB)
		if got != want {
			t.Fatalf("iter %d: Verdict=%v, independent=%v (%+v)", i, got, want, s)
		}
		// Compare against domain.Admit when posted >= 0 and totalMB > 0 and reservedMB == 0.
		if posted >= 0 && reservedMB == 0 {
			totBytes := totalMB * domain.MiB
			availBytes := posted
			snap := domain.NodeSnapshot{
				NodeID: "n1",
				Hardware: &domain.NodeHardware{
					OS:               "linux",
					Arch:             "amd64",
					MemoryTotalBytes: &totBytes,
				},
				Telemetry: &domain.TelemetrySample{
					SampledAt:            now,
					ExpiresAt:            now.Add(6 * time.Second),
					MemoryAvailableBytes: &availBytes,
				},
				TelemetryInterval: 2 * time.Second,
				Active:            []domain.ActiveDemand{{MemoryMB: recentMB, StartedAt: now}},
				ReservationsMB:    0,
			}
			req := &domain.Requirements{MemoryMB: &refMB}
			head := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: reserveMB, ReservePercent: 0}
			adm, refReason := domain.Admit(domain.AdmissionInput{
				Requirements: req,
				Worker:       domain.PlacementWorker{WorkerID: "w1", ChecksResources: true, Node: &snap},
				Memory:       head,
				Now:          now,
			})
			if adm != got {
				t.Fatalf("iter %d: domain.Admit=%v (%s), Verdict=%v", i, adm, refReason, got)
			}
		}
	}
}

// Attack 5: Differential test of heldSet.Check vs real worker.Agent final check.
type auditProbe struct {
	mu  sync.Mutex
	val *int64
}

func (p *auditProbe) Hardware(ctx context.Context) (domain.NodeHardware, error) {
	return domain.NodeHardware{OS: "linux", Arch: "amd64"}, nil
}
func (p *auditProbe) Telemetry(ctx context.Context) (domain.NodeTelemetry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return domain.NodeTelemetry{MemoryAvailableBytes: p.val}, nil
}

func TestAudit_V23e_Attack5_HeldSetVsRealWorker(t *testing.T) {
	probe := &auditProbe{}
	type declRec struct {
		attemptID string
		reason    string
	}
	var declMu sync.Mutex
	declines := map[string]string{}
	var resMu sync.Mutex
	results := map[string]bool{}

	pollCh := make(chan *coordinator.WorkAssignment, 8)
	polledCh := make(chan string, 8)
	declCh := make(chan string, 8)
	resCh := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Logf("HTTP %s %s", r.Method, r.URL.Path)
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/nodes/register":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"telemetry_interval_ms":200}`))
		case r.Method == "POST" && r.URL.Path == "/v1/workers/register":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"heartbeat_interval_seconds":2,"status":"REGISTERED"}`))
		case r.Method == "POST" && r.URL.Path == "/v1/workers/w1/poll":
			select {
			case asg := <-pollCh:
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(map[string]any{"assignment": asg})
				polledCh <- asg.AttemptID
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/decline"):
			var body struct {
				Reason string `json:"reason"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			parts := strings.Split(r.URL.Path, "/")
			attID := parts[5]
			declMu.Lock()
			declines[attID] = body.Reason
			declMu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"j1","state":"QUEUED"}`))
			declCh <- attID
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/result"):
			parts := strings.Split(r.URL.Path, "/")
			attID := parts[5]
			resMu.Lock()
			results[attID] = true
			resMu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"OK"}`))
			resCh <- attID
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/renew"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"OK"}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	agent := worker.NewAgent(&config.WorkerConfig{
		WorkerID:             "w1",
		CoordinatorURL:       srv.URL,
		TotalSlots:           4,
		HeartbeatInterval:    2 * time.Second,
		LogLevel:             "error",
		NodeReportingEnabled: true,
		NodeStateDir:         stateDir,
	}, executor.NewRegistry())
	agent.SetProbeFactory(func(string) platform.Probe { return probe })

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	var runWG sync.WaitGroup
	runWG.Add(1)
	go func() {
		defer runWG.Done()
		if err := agent.Run(runCtx); err != nil {
			t.Logf("agent.Run error: %v", err)
		}
	}()

	hs := newHeldSet()
	interval := 600 * time.Millisecond
	reserve := int64(100)

	makeAsg := func(attID string, demMB int64, sleepMS int) *coordinator.WorkAssignment {
		return &coordinator.WorkAssignment{
			JobID:                "job-" + attID,
			AttemptID:            attID,
			AttemptNo:            1,
			TaskType:             "sleep",
			Payload:              json.RawMessage(`{"duration_ms":` + strings.TrimSpace(string(rune('0'+sleepMS/100))) + `00}`),
			LeaseToken:           "tok-" + attID,
			LeaseDurationSeconds: 30,
			Requirements: &domain.Requirements{
				MemoryMB: &demMB,
			},
			ResourceCheck: &coordinator.ResourceCheck{
				MemoryReserveMB:     reserve,
				TelemetryIntervalMS: int64(interval / time.Millisecond),
			},
		}
	}

	// Step 1: att1 passes (1000 MiB avail, 100 reserve, 600 demand -> 900 >= 600) and holds for 900ms.
	v1 := int64(1000) * domain.MiB
	probe.mu.Lock()
	probe.val = &v1
	probe.mu.Unlock()
	pollCh <- &coordinator.WorkAssignment{
		JobID: "job-att1", AttemptID: "att1", AttemptNo: 1, TaskType: "sleep",
		Payload: json.RawMessage(`{"duration_ms":900}`), LeaseToken: "tok-att1", LeaseDurationSeconds: 30,
		Requirements:  &domain.Requirements{MemoryMB: ptrInt64(600)},
		ResourceCheck: &coordinator.ResourceCheck{MemoryReserveMB: reserve, TelemetryIntervalMS: 600},
	}
	<-polledCh
	t1 := time.Now()
	hsLive1 := v1
	hsOK1, hsR1, hsRec1 := hs.Check("att1", t1, &hsLive1, reserve, interval, 600)
	time.Sleep(50 * time.Millisecond)

	// Step 2: att2 arrives within interval (50ms < 600ms) with 400 demand -> 1000 - 100 - 600 = 300 < 400 -> decline memory.
	pollCh <- makeAsg("att2", 400, 100)
	<-polledCh
	t2 := time.Now()
	hsLive2 := v1
	hsOK2, hsR2, hsRec2 := hs.Check("att2", t2, &hsLive2, reserve, interval, 400)
	<-declCh

	declMu.Lock()
	wR2, wDecl2 := declines["att2"]
	declMu.Unlock()
	if hsOK1 != true || hsRec1 != 0 || hsR1 != "" {
		t.Fatalf("step 1 hs: ok=%v reason=%q recent=%d", hsOK1, hsR1, hsRec1)
	}
	if hsOK2 != false || hsR2 != domain.DeclineMemory || hsRec2 != 600 || !wDecl2 || wR2 != "memory" {
		t.Fatalf("step 2 mismatch: hs=(%v,%s,%d) worker=(%v,%s)", hsOK2, hsR2, hsRec2, wDecl2, wR2)
	}

	// Step 3: wait past interval (so att1 is older than 600ms) while att1 is still held; att3 (400 demand) now has recent=0 -> passes!
	time.Sleep(620 * time.Millisecond)
	pollCh <- &coordinator.WorkAssignment{
		JobID: "job-att3", AttemptID: "att3", AttemptNo: 1, TaskType: "sleep",
		Payload: json.RawMessage(`{"duration_ms":10}`), LeaseToken: "tok-att3", LeaseDurationSeconds: 30,
		Requirements:  &domain.Requirements{MemoryMB: ptrInt64(400)},
		ResourceCheck: &coordinator.ResourceCheck{MemoryReserveMB: reserve, TelemetryIntervalMS: 600},
	}
	<-polledCh
	t3 := time.Now()
	hsLive3 := v1
	hsOK3, hsR3, hsRec3 := hs.Check("att3", t3, &hsLive3, reserve, interval, 400)
	gotRes := map[string]bool{}
	for len(gotRes) < 2 {
		gotRes[<-resCh] = true
	}
	cancelRun()
	runWG.Wait()
	hs.Release("att3")
	hs.Release("att1")

	resMu.Lock()
	wRes3 := results["att3"]
	wRes1 := results["att1"]
	resMu.Unlock()
	if !hsOK3 || hsRec3 != 0 || hsR3 != "" || !wRes3 || !wRes1 {
		t.Fatalf("step 3 mismatch: hs=(%v,%s,%d) wRes3=%v wRes1=%v", hsOK3, hsR3, hsRec3, wRes3, wRes1)
	}

	// Step 4: duplicate attempt_id difference: heldSet has no copy counter, so Release deletes the single entry
	// while real worker (after V2-3d2b fix round 2) keeps it until both copies finish.
	hs2 := newHeldSet()
	now := time.Unix(1700000000, 0)
	live := int64(1000) * domain.MiB
	hs2.Check("dup", now, &live, 100, time.Second, 600)
	hs2.Check("dup", now.Add(10*time.Millisecond), &live, 100, time.Second, 600)
	hs2.Release("dup")
	_, recAfterFirstRelease := hs2.Snapshot(now.Add(20*time.Millisecond), time.Second)
	t.Logf("Attack 5 duplicate attempt_id: heldSet reserved after 1st Release = %d MiB (real worker keeps 600 MiB via copies counter)", recAfterFirstRelease)
}

func ptrInt64(v int64) *int64 { return &v }

// Attack 6: Script invariants across parameter combinations (including reserve=0, max node mem, phase, overflow).
func TestAudit_V23e_Attack6_Scripts(t *testing.T) {
	configs := []S6Config{
		{Nodes: 3, NodeMemMB: 4096, Interval: 2 * time.Second, ReserveMinMB: 256, ReservePct: 10, JobMB: 512, JobMs: 2000, SubmitRate: 2, Script: "all", ScriptDuration: 120 * time.Second, Seed: 1, RefMB: 512, UnplaceableTimeout: time.Minute, EdgeAmpMB: 128},
		{Nodes: 3, NodeMemMB: 4096, Interval: time.Second, ReserveMinMB: 0, ReservePct: 0, JobMB: 4096, JobMs: 100, SubmitRate: 1, Script: "all", ScriptDuration: 60 * time.Second, Seed: 99, RefMB: 512, UnplaceableTimeout: time.Minute, EdgeAmpMB: 128},
		{Nodes: 5, NodeMemMB: 1024, Interval: 3 * time.Second, ReserveMinMB: 128, ReservePct: 20, JobMB: 256, JobMs: 500, SubmitRate: 2, Script: "all", ScriptDuration: 61 * time.Second, Seed: 7, RefMB: 256, UnplaceableTimeout: time.Minute, EdgeAmpMB: 500},
		{Nodes: 2, NodeMemMB: domain.MaxNodeBytes / domain.MiB, Interval: 5 * time.Minute, ReserveMinMB: 0, ReservePct: 99, JobMB: 1, JobMs: 0, SubmitRate: 0.5, Script: "all", ScriptDuration: 20 * time.Minute, Seed: 42, RefMB: 1, UnplaceableTimeout: time.Minute, EdgeAmpMB: 1000},
	}

	for ci, cfg := range configs {
		if err := CheckS6Flags(cfg); err != nil {
			t.Fatalf("cfg %d rejected by CheckS6Flags: %v", ci, err)
		}
		for _, id := range []int{1, 2, 3, 4, 5} {
			sc := Script{ID: id, Cfg: cfg}
			r := cfg.ReserveMB()
			d := cfg.JobMB
			base := sc.BaseMB()
			for n := 0; n < cfg.Nodes; n++ {
				// Check telemetry reports for overflow / non-negative
				maxK := int(cfg.ScriptDuration / cfg.Interval)
				s4DipReports := 0
				for k := 0; k <= maxK; k++ {
					kt := time.Duration(k) * cfg.Interval
					tel := sc.Telemetry(n, k)
					if tel < 0 {
						t.Fatalf("cfg %d script %d node %d k=%d: negative telemetry %d", ci, id, n, k, tel)
					}
					if id == 1 && tel != base*domain.MiB {
						t.Fatalf("cfg %d script 1 not flat: %d != %d", ci, tel, base*domain.MiB)
					}
					if id == 2 {
						amp := sc.NoiseAmpMB()
						diff := tel/domain.MiB - base
						if diff < -amp || diff > amp {
							t.Fatalf("cfg %d script 2 diff %d outside [-%d, %d]", ci, diff, amp, amp)
						}
					}
					if id == 4 && kt >= sc.StepAt(n) && kt < sc.StepAt(n)+cfg.Interval {
						s4DipReports++
						if tel != (r+d/2)*domain.MiB {
							t.Fatalf("cfg %d script 4 report in dip = %d MiB, want %d", ci, tel/domain.MiB, r+d/2)
						}
					}
					if id == 5 && sc.Posts(n, k) != (kt < sc.StepAt(n)) {
						t.Fatalf("cfg %d script 5 Posts(%d,%d) wrong", ci, n, k)
					}
				}
				if id == 4 && s4DipReports != 1 {
					t.Fatalf("cfg %d script 4 node %d: %d reports landed in dip, want 1", ci, n, s4DipReports)
				}
				if id == 5 {
					endT := sc.StepAt(n) + cfg.Interval
					if got := sc.AvailMB(n, endT); got != r {
						t.Fatalf("cfg %d script 5 node %d at StepAt+interval: AvailMB=%d, want reserve=%d", ci, n, got, r)
					}
				}
			}
		}
	}
	// Check whether script 3 can exceed NodeMemMB when JobMB == UsableMB() and EdgeAmpMB > 0.
	sc3 := Script{ID: 3, Cfg: configs[1]}
	maxSeen := int64(0)
	for step := 0; step < 20; step++ {
		if v := sc3.AvailMB(0, time.Duration(step)*sc3.noiseStep()); v > maxSeen {
			maxSeen = v
		}
	}
	if maxSeen > configs[1].NodeMemMB {
		t.Logf("Attack 6 note: Script 3 AvailMB=%d > NodeMemMB=%d when JobMB=UsableMB and EdgeAmpMB=128 (unclamped above NodeMemMB)", maxSeen, configs[1].NodeMemMB)
	}
}

// Attack 7: Counters and Percentile edge inputs.
func TestAudit_V23e_Attack7_CountersEdgeInputs(t *testing.T) {
	// Empty
	if f, sp := CountFlips(nil, 1000); f != 0 || sp != 0 {
		t.Fatalf("empty CountFlips = %d, %v", f, sp)
	}
	// One report
	if f, sp := CountFlips([]S6Sample{{AtMS: 2000, Verdict: true}}, 1000); f != 0 || sp != 0 {
		t.Fatalf("1-report CountFlips = %d, %v", f, sp)
	}
	// Only warm-up
	if f, sp := CountFlips([]S6Sample{{AtMS: 0, Verdict: true}, {AtMS: 999, Verdict: false}}, 1000); f != 0 || sp != 0 {
		t.Fatalf("warmup-only CountFlips = %d, %v", f, sp)
	}
	// Flip on warm-up boundary: AtMS == 1000 is kept (not < warmMS), AtMS == 0 is warm-up,
	// so 0->1000 is not counted, while 1000->2000 is 1 flip over 1000ms.
	if f, sp := CountFlips([]S6Sample{{AtMS: 0, Verdict: true}, {AtMS: 1000, Verdict: false}, {AtMS: 2000, Verdict: true}}, 1000); f != 1 || sp != 1000 {
		t.Fatalf("boundary CountFlips = %d, %v, want 1, 1000", f, sp)
	}
	// Unknown eligibility '?' and placement before first report
	byNode := [][]S6Sample{{{AtMS: 500, Verdict: true}}, {{AtMS: 500, Verdict: false}}}
	if got := EligibleAt(byNode, 100); got != "??" {
		t.Fatalf("before first report EligibleAt = %q, want ??", got)
	}
	if got := EligibleAt(byNode, 500); got != "10" {
		t.Fatalf("at first report EligibleAt = %q, want 10", got)
	}
	// Ties in started_at: sortedPlacements preserves relative order (SortStable)
	t0 := time.Unix(1700000000, 0)
	pls := []S6Placement{{Node: 2, AtMS: 100}, {Node: 0, AtMS: 200}, {Node: 1, AtMS: 300}}
	sorted := sortedPlacements(pls, []time.Time{t0.Add(time.Second), t0, t0})
	if sorted[0].Node != 0 || sorted[1].Node != 1 || sorted[2].Node != 2 {
		t.Fatalf("ties in sortedPlacements = %+v", sorted)
	}
	// N < 20: p95 equals max
	s19 := make([]float64, 19)
	for i := range s19 {
		s19[i] = float64(i + 1)
	}
	if p95 := Percentile(s19, 95); p95 != 19 {
		t.Fatalf("Percentile(N=19, 95) = %v, want 19", p95)
	}
	// BalanceSpread with step=0 or nodes=0
	w, k := BalanceSpread(nil, 0, nil, t0, t0.Add(time.Second), 0, time.Second)
	if w != nil || k != nil {
		t.Fatalf("BalanceSpread zero = %v, %v", w, k)
	}
	// CountSwitches empty / 1 placement
	if p, sw, att := CountSwitches(nil, 1000); p != 0 || sw != 0 || att != 0 {
		t.Fatalf("empty CountSwitches = %d,%d,%d", p, sw, att)
	}
	if p, sw, att := CountSwitches([]S6Placement{{Node: 0, AtMS: 1000, Eligible: "11"}}, 1000); p != 0 || sw != 0 || att != 0 {
		t.Fatalf("1-placement CountSwitches = %d,%d,%d", p, sw, att)
	}
}

// Attack 8: ComputeSignals exhaustive combinations.
func TestAudit_V23e_Attack8_ComputeSignalsExhaustive(t *testing.T) {
	// Test all combinations of: s1 run/not, s2 run/not, s3 run/not, s1 flip/attr, s2 flip/attr, s3 >5%, s3 capFail.
	for _, s1Run := range []bool{false, true} {
		for _, s2Run := range []bool{false, true} {
			for _, s3Run := range []bool{false, true} {
				for _, s1Bad := range []bool{false, true} {
					for _, s2Flip := range []bool{false, true} {
						for _, s2Attr := range []bool{false, true} {
							for _, s3Over5 := range []bool{false, true} {
								for _, s3Cap := range []bool{false, true} {
									st := map[int]S6ScriptStats{}
									if s1Run {
										st[1] = S6ScriptStats{Flips: btoi(s1Bad), Attributed: btoi(s1Bad)}
									}
									if s2Run {
										st[2] = S6ScriptStats{Flips: btoi(s2Flip), Attributed: btoi(s2Attr)}
									}
									if s3Run {
										claims := 20
										declines := 1 // 5.00% exactly
										if s3Over5 {
											declines = 2 // 10%
										}
										st[3] = S6ScriptStats{Claims: claims, Declines: declines, CapFails: btoi(s3Cap)}
									}
									lines, verdict := ComputeSignals(st)
									joined := strings.Join(lines, "\n")
									if !strings.Contains(joined, "thresholds are placeholders, not measured") || !strings.Contains(joined, "changes no design") {
										t.Fatalf("missing disclaimer in lines: %s", joined)
									}
									var want string
									switch {
									case (s2Run && s2Flip) || (s3Run && s3Over5):
										want = SignalCandidate
									case s1Run && s2Run && s3Run && !s1Bad && !s2Flip && !s2Attr && !s3Over5 && !s3Cap:
										want = SignalNotNeeded
									default:
										want = SignalNone
									}
									if verdict != want {
										t.Fatalf("verdict=%q, want %q (s1=%v/%v s2=%v/%v/%v s3=%v/%v/%v)",
											verdict, want, s1Run, s1Bad, s2Run, s2Flip, s2Attr, s3Run, s3Over5, s3Cap)
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Attack 9: simRun.handle on non-200 decline replies (409, 404, 500) and failed /result report.
func TestAudit_V23e_Attack9_HandleErrors(t *testing.T) {
	for _, status := range []int{http.StatusConflict, http.StatusNotFound, http.StatusInternalServerError} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"err"}`))
		}))
		a := NewAPI(srv.URL)
		cfg := S6Config{Nodes: 1, NodeMemMB: 4096, Interval: time.Second, ReserveMinMB: 256, ReservePct: 10, JobMB: 512, JobMs: 0}
		r := &simRun{a: a, cfg: cfg, sc: Script{ID: 5, Cfg: cfg}, start: a.Now(), stop: make(chan struct{})}
		n := &simNode{idx: 0, id: "n1", worker: "w1", held: newHeldSet()}
		// Missing resource_check triggers decline probe_unknown
		r.handle(n, &S6Assignment{
			Assignment: Assignment{JobID: "j1", AttemptID: "a1", LeaseToken: "tok"},
			Requirements: &struct {
				MemoryMB *int64 `json:"memory_mb"`
			}{MemoryMB: ptrInt64(512)},
		})
		srv.Close()
		if len(r.assigns) != 1 || !r.assigns[0].Declined || r.assigns[0].Err == "" || r.assigns[0].CapFail {
			t.Fatalf("status %d: assigns=%+v", status, r.assigns)
		}
	}

	// Failed /result report: records error and releases hold.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	a := NewAPI(srv.URL)
	cfg := S6Config{Nodes: 1, NodeMemMB: 4096, Interval: time.Second, ReserveMinMB: 256, ReservePct: 10, JobMB: 512, JobMs: 10}
	r := &simRun{a: a, cfg: cfg, sc: Script{ID: 1, Cfg: cfg}, start: a.Now(), stop: make(chan struct{})}
	n := &simNode{idx: 0, id: "n1", worker: "w1", held: newHeldSet()}
	r.handle(n, &S6Assignment{
		Assignment: Assignment{JobID: "j1", AttemptID: "a1", LeaseToken: "tok"},
		Requirements: &struct {
			MemoryMB *int64 `json:"memory_mb"`
		}{MemoryMB: ptrInt64(512)},
		ResourceCheck: &struct {
			MemoryReserveMB     int64 `json:"memory_reserve_mb"`
			TelemetryIntervalMS int64 `json:"telemetry_interval_ms"`
		}{MemoryReserveMB: 410, TelemetryIntervalMS: 1000},
	})
	r.hold.Wait()
	if len(r.errs) != 1 {
		t.Fatalf("expected 1 report error, got %v", r.errs)
	}
	if _, res := n.held.Snapshot(a.Now(), time.Second); res != 0 {
		t.Fatalf("expected 0 reserved after Release, got %d", res)
	}
}

// Attack 13: Hand-made BalanceSpread (100ms sampling, offset 50ms) check.
func TestAudit_V23e_Attack13_BalanceSpreadHandMade(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	// 2 nodes, usable 1000 MiB each.
	// Span on node 0: 500 MiB from t0+20ms to t0+180ms.
	// Warmup = 100ms, step = 100ms, sampled from t0+50ms to t0+250ms:
	//   t0+50ms  (warmup): node0=0.5, node1=0.0 -> spread 0.5
	//   t0+150ms (kept):   node0=0.5, node1=0.0 -> spread 0.5
	//   t0+250ms (kept):   node0=0.0, node1=0.0 -> spread 0.0
	spans := []S6Span{{Node: 0, DemandMB: 500, From: t0.Add(20 * time.Millisecond), To: t0.Add(180 * time.Millisecond)}}
	warm, kept := BalanceSpread(spans, 2, []int64{1000, 1000}, t0.Add(50*time.Millisecond), t0.Add(250*time.Millisecond), 100*time.Millisecond, 100*time.Millisecond)
	if len(warm) != 1 || math.Abs(warm[0]-0.5) > 1e-9 {
		t.Fatalf("warm = %v, want [0.5]", warm)
	}
	if len(kept) != 2 || math.Abs(kept[0]-0.5) > 1e-9 || math.Abs(kept[1]-0.0) > 1e-9 {
		t.Fatalf("kept = %v, want [0.5 0]", kept)
	}
}
