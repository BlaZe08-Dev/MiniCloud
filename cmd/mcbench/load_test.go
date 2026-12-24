package main

import (
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoad_CPUGroup(t *testing.T) {
	const db = "minicloud_claude_test"
	for _, c := range []struct {
		pid           int
		comm, cmdline string
		want          string
	}{
		{1, "mcbench", "mcbench", cpuSim},
		{2, "coordinator", "/tmp/x/coordinator", cpuCoord},
		{3, "coordinator", "/usr/local/lib/minicloud/coordinator", cpuOwner},
		{3, "worker", "/usr/local/lib/minicloud/worker", cpuOwner},
		{3, "postgres", "postgres: postgres minicloud_claude_test 172.18.0.1(36950) idle", cpuPG},
		{3, "postgres", "postgres: autovacuum worker minicloud_claude_test", cpuPG},
		{3, "postgres", "postgres: postgres minicloud 172.18.0.1(36950) idle", cpuPGOther},
		{3, "postgres", "postgres: postgres minicloud [local] idle", cpuPGOther},
		{3, "postgres", "postgres: checkpointer", cpuPGShared},
		{3, "postgres", "postgres", cpuPGShared},
		{3, "docker-proxy", "/usr/bin/docker-proxy", cpuProxy},
		{3, "firefox", "firefox", ""},
	} {
		if got := cpuGroup(c.pid, 1, 2, c.comm, c.cmdline, db); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.comm, c.cmdline, got, c.want)
		}
	}
}

func TestLoad_ProcParsing(t *testing.T) {
	comm, ticks, ok := procTicks("7 (a (b) c) S 1 2 3 4 5 6 7 8 9 10 120 30 0 0 20 0")
	if !ok || comm != "a (b) c" || ticks != 150 {
		t.Errorf("procTicks = %q %v %v, want \"a (b) c\" 150 true", comm, ticks, ok)
	}
	if _, _, ok := procTicks("7 (x) S 1"); ok {
		t.Error("a short stat line was accepted")
	}
	// user nice system idle iowait irq softirq steal guest: guest is part of user already.
	if busy, total := machineTicks("cpu  10 1 5 80 4 2 3 1 9 9\ncpu0 1 1 1 1"); busy != 22 || total != 106 {
		t.Errorf("machineTicks = %v %v, want 22 106", busy, total)
	}
}

func TestLoad_CPUShares(t *testing.T) {
	a := cpuSnap{busy: 1000, total: 10000, procs: map[int]procUse{1: {cpuSim, 100}, 2: {cpuCoord, 50}, 3: {cpuPG, 10}}}
	// 10 s on 4 cores: 4000 ticks. Process 4 is new, process 3 has ended.
	b := cpuSnap{busy: 3500, total: 14000, procs: map[int]procUse{1: {cpuSim, 1100}, 2: {cpuCoord, 550}, 4: {cpuPG, 200}}}
	got := cpuShares(a, b, 10)
	for k, want := range map[string]float64{cpuSim: 1, cpuCoord: 0.5, cpuPG: 0.2, "other": 0.8, "machine": 4} {
		if math.Abs(got[k]-want) > 1e-9 {
			t.Errorf("%s = %v cores, want %v", k, got[k], want)
		}
	}
}

func TestLoad_FillArithmetic(t *testing.T) {
	t0 := time.Now()
	const sum, count = "_duration_seconds_sum", "_duration_seconds_count"
	a := snapshot{at: t0, lock: lockCounters{1, 2, 100}, cpu: cpuSnap{procs: map[int]procUse{}}, metrics: map[string]float64{
		"minicloud_db_query" + sum + `{op="ClaimForPoll"}`: 3}}
	b := snapshot{at: t0.Add(10 * time.Second), lock: lockCounters{4, 6, 300},
		cpu: cpuSnap{busy: 700, total: 1000, procs: map[int]procUse{1: {cpuSim, 600}, 2: {cpuPG, 30}, 3: {cpuPGShared, 20}, 4: {cpuPGOther, 40}}},
		metrics: map[string]float64{
			"minicloud_db_query" + sum + `{op="ClaimForPoll"}`:                 5,
			"minicloud_db_query" + sum + `{op="RecordHeartbeat"}`:              9, // not under the lock
			"minicloud_db_query" + sum + `{op="CommitAttempt"}`:                0.5,
			"minicloud_db_query" + count + `{op="CommitAttempt"}`:              50,
			"minicloud_http_request" + sum + `{route="` + pollRoute + `"}`:     4,
			"minicloud_http_request" + count + `{route="` + pollRoute + `"}`:   200,
			"minicloud_http_request" + sum + `{route="` + resultRoute + `"}`:   1,
			"minicloud_http_request" + count + `{route="` + resultRoute + `"}`: 50,
		}}
	r := CellResult{StartMs: []float64{5, 1, 9}, ReportMs: []float64{2, 4}}
	r.fill(a, b)
	for name, v := range map[string][2]float64{
		"lock held share": {r.LockHeld, 0.3}, "lock share from the database": {r.LockDB, 0.25},
		"lock wait": {r.LockWaitMs, 20}, "locks per second": {r.LocksPerSecond, 20},
		"polls per second": {r.PollsPerSecond, 20}, "poll": {r.PollAvgMs, 20},
		"result": {r.ResultAvgMs, 20}, "result database": {r.ResultDBAvgMs, 10},
		"PostgreSQL cores": {r.PGCores, 0.05}, "simulation share": {r.SimShare, 0.6},
		"start p95": {r.StartP95Ms, 9}, "report p95": {r.ReportP95Ms, 4},
	} {
		if math.Abs(v[0]-v[1]) > 1e-9 {
			t.Errorf("%s = %v, want %v", name, v[0], v[1])
		}
	}
}

func TestLoad_ParseMetrics(t *testing.T) {
	m := parseMetrics("# HELP x y 3\nx{route=\"POST /v1/jobs\"} 2.5\n\ny 1e3\n")
	if len(m) != 2 || m[`x{route="POST /v1/jobs"}`] != 2.5 || m["y"] != 1000 {
		t.Errorf("parseMetrics = %v", m)
	}
}

func TestLoad_BrokenAndVoid(t *testing.T) {
	good := CellResult{Cell: Cell{Workers: 10}, Registered: 10, Jobs: 2, ReportMs: []float64{1, 1},
		SimShare: 0.5, CPU: map[string]float64{"machine": 10, "other": 1}}
	for name, change := range map[string]func(*CellResult){
		"registered": func(r *CellResult) { r.Registered = 9 },
		"lost":       func(r *CellResult) { r.LostAttempts = 1 },
		"unhealthy":  func(r *CellResult) { r.Unhealthy = 1 },
		"unfinished": func(r *CellResult) { r.Unfinished = 1 },
		"refused":    func(r *CellResult) { r.RefusedSubmits = 1 },
	} {
		r := good
		change(&r)
		if brokenReason(r) == "" {
			t.Errorf("%s: not broken", name)
		}
	}
	if why := brokenReason(good); why != "" {
		t.Errorf("a good cell is broken: %s", why)
	}
	now := time.Now()
	a, b := snapshot{at: now, wall: now.Round(0)}, snapshot{at: now.Add(time.Minute), wall: now.Round(0).Add(time.Minute)}
	if why := voidReason(good, a, b, false); why != "" { // exactly half and exactly the placeholder are allowed
		t.Errorf("a good cell is void: %s", why)
	}
	if voidReason(good, a, b, true) == "" {
		t.Error("on battery: not void")
	}
	slept := b
	slept.wall = slept.wall.Add(5 * time.Second)
	if voidReason(good, a, slept, false) == "" {
		t.Error("the machine slept: not void")
	}
	for name, change := range map[string]func(*CellResult){
		"simulation":     func(r *CellResult) { r.SimShare = 0.51 },
		"other programs": func(r *CellResult) { r.CPU = map[string]float64{"machine": 10, "other": 1.1} },
		"missed results": func(r *CellResult) { r.ReportMs = []float64{1} },
	} {
		r := good
		change(&r)
		if voidReason(r, a, b, false) == "" {
			t.Errorf("%s: not void", name)
		}
	}
}

func cellAt(kind string, workers, rep int, f func(*CellResult)) CellResult {
	r := CellResult{Cell: Cell{Kind: kind, Workers: workers, Rep: rep}, Registered: workers}
	if f != nil {
		f(&r)
	}
	return r
}

func TestLoad_RowStatus(t *testing.T) {
	broken := func(r *CellResult) { r.Broken = "x" }
	void := func(r *CellResult) { r.Void = "x"; r.LockHeld = 9; r.LostAttempts = 7 }
	lock := func(v float64) func(*CellResult) { return func(r *CellResult) { r.LockHeld = v } }
	for _, c := range []struct {
		name, kind string
		f          [3]func(*CellResult)
		want       string
	}{
		{"at the lock limit", "idle", [3]func(*CellResult){lock(0.3), lock(0.3), lock(0.3)}, "good"},
		{"median decides", "idle", [3]func(*CellResult){lock(0.1), lock(0.31), lock(0.9)}, "slow"},
		{"the lock limit is for idle only", "rate5", [3]func(*CellResult){lock(1), lock(1), lock(1)}, "good"},
		{"void does not count", "idle", [3]func(*CellResult){lock(0.1), void, void}, "good"},
		{"all void", "idle", [3]func(*CellResult){void, void, void}, "void"},
		{"one of three broken", "idle", [3]func(*CellResult){broken, nil, nil}, "good"},
		{"two of three broken", "idle", [3]func(*CellResult){broken, broken, nil}, "broken"},
		{"one lost attempt", "rate1", [3]func(*CellResult){func(r *CellResult) { r.LostAttempts = 1 }, nil, nil}, "broken"},
	} {
		var cells []CellResult
		for i, f := range c.f {
			cells = append(cells, cellAt(c.kind, 10, i+1, f))
		}
		if got := newRow(cells, c.kind, 10, false).status(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	for _, c := range []struct {
		row  Row
		want string
	}{
		{Row{Kind: "idle", Cells: 1, PG: 0.26}, "slow"},
		{Row{Kind: "rate1", Cells: 1, StartP95: 1001}, "slow"},
		{Row{Kind: "rate5", Cells: 1, StartP95: 1000, ReportP95: 250}, "good"},
		{Row{Kind: "rate5", Cells: 1, ReportP95: 251}, "slow"},
		{Row{Kind: "rate1", Cells: 1, ReportP95: 251}, "good"}, // M3 is defined at 5 jobs per second
		{Row{Kind: "burst", Cells: 1, StartP95: 9000}, "good"}, // the jobs wait on purpose
	} {
		if got := c.row.status(); got != c.want {
			t.Errorf("%+v: %s, want %s", c.row, got, c.want)
		}
	}
}

func TestLoad_SkipAndLargest(t *testing.T) {
	broken := func(r *CellResult) { r.Broken = "x" }
	cells := []CellResult{cellAt("idle", 50, 1, nil), cellAt("rate5", 50, 1, nil), cellAt("idle", 100, 1, nil), cellAt("rate5", 100, 1, broken)}
	if n := largestWorking(cells); n != 50 {
		t.Errorf("largestWorking = %d, want 50 (rate5 broke at 100)", n)
	}
	if skipReason(cells, Cell{"rate5", 200, 1, false}) == "" {
		t.Error("rate5 at 200 runs although it broke at 100")
	}
	if why := skipReason(cells, Cell{"idle", 200, 1, false}); why != "" {
		t.Errorf("idle at 200 is skipped: %s", why)
	}
	if why := skipReason(cells, Cell{"rate5", 100, 2, false}); why != "" {
		t.Errorf("the repetitions of the broken size are skipped: %s", why)
	}
	at500 := []CellResult{cellAt("idle", 500, 1, nil), cellAt("burst", 500, 1, func(r *CellResult) { r.Void = "x" })}
	if skipReason(at500, Cell{"idle", 1000, 1, false}) == "" {
		t.Error("1000 workers run although a cell at 500 is void")
	}
	if why := skipReason(at500[:1], Cell{"idle", 1000, 1, false}); why != "" {
		t.Errorf("1000 workers are skipped: %s", why)
	}
}

func TestLoad_Estimate(t *testing.T) {
	got := estimate([]Cell{{"idle", 10, 1, false}, {"burst", 10, 1, false}, {"idle", 50, 1, true}}, time.Minute)
	if want := 2*time.Minute + 3*14*time.Second + time.Second; got != want {
		t.Errorf("estimate = %v, want %v", got, want)
	}
}

func TestLoad_CellsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cells.jsonl")
	if c, err := readCells(path); err != nil || c != nil {
		t.Fatalf("missing file: %v %v", c, err)
	}
	one, two := cellAt("idle", 2, 1, nil), cellAt("idle", 2, 2, nil)
	if err := appendCell(path, one); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(`{"kind":"idle","work`) // a power cut
	_ = f.Close()
	if c, err := readCells(path); err != nil || len(c) != 1 || c[0].Cell != one.Cell {
		t.Fatalf("torn last line: %v %v", c, err)
	}
	if err := appendCell(path, two); err != nil {
		t.Fatal(err)
	}
	if c, err := readCells(path); err != nil || len(c) != 2 || c[1].Cell != two.Cell {
		t.Fatalf("after the repair: %v %v", c, err)
	}
	if err := os.WriteFile(path, []byte("{\"kind\n{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readCells(path); err == nil {
		t.Error("a damaged line in the middle was accepted")
	}
}

func TestLoad_Guards(t *testing.T) {
	own := "postgres://u:p@127.0.0.1:5433/minicloud_claude_test?sslmode=disable"
	dry := t.TempDir()
	// Every case also has an impossible -max-load, so a missing guard never starts a cell; the message
	// shows which refusal answered.
	for _, c := range []struct {
		want string
		args []string
	}{
		{"must end in _test", []string{"-db-url", strings.Replace(own, "minicloud_claude_test", "minicloud", 1), "-allowed-db", "minicloud"}},
		{"is not the allowed database", []string{"-db-url", strings.Replace(own, "minicloud_claude_test", "minicloud", 1), "-allowed-db", "minicloud_claude_test"}},
		{"database host must be", []string{"-db-url", strings.Replace(own, "5433", "5432", 1), "-allowed-db", "minicloud_claude_test"}},
		{"refusing to write a dry run", []string{"-db-url", own, "-allowed-db", "minicloud_claude_test", "-dry-run", "-out", "../../docs/benchmarks"}},
		{"-load-kinds", []string{"-load-kinds", "idle,rate9"}},
		{"-load-workers", []string{"-load-workers", "2,1001"}},
		{"-load-reps", []string{"-load-reps", "0"}},
		{"machine is not idle", []string{"-db-url", own, "-allowed-db", "minicloud_claude_test", "-out", dry}},
	} {
		if err := runLoad(append(c.args, "-max-load", "-1"), io.Discard); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want a refusal with %q", c.args, err, c.want)
		}
	}
	for _, args := range [][]string{{"-scenario", "load"}, {"--scenario=load", "-out", "x"}} {
		if !isLoadScenario(args) {
			t.Errorf("%v is not the load scenario", args)
		}
	}
	for _, args := range [][]string{{"-scenario", "s1"}, {"-load", "none"}, {"-out", "scenario=load"}, nil} {
		if isLoadScenario(args) {
			t.Errorf("%v is the load scenario", args)
		}
	}
	env := cleanEnv([]string{"PATH=/bin", "MINICLOUD_DATABASE_URL=owner", "MCBENCH_X=1"})
	if len(env) != 1 || env[0] != "PATH=/bin" {
		t.Errorf("cleanEnv = %v", env)
	}
}

func TestLoad_OnBattery(t *testing.T) {
	root := t.TempDir()
	put := func(name, data string) {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(data+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if onBattery(root) {
		t.Error("a machine without a power supply entry is on battery")
	}
	put("BAT0/type", "Battery")
	put("AC/type", "Mains")
	put("AC/online", "0")
	if !onBattery(root) {
		t.Error("an unplugged laptop is not on battery")
	}
	put("AC/online", "1")
	if onBattery(root) {
		t.Error("a plugged-in laptop is on battery")
	}
}

func TestLoad_OverlayRefusesUnknownSource(t *testing.T) {
	for _, src := range []string{"type Service struct {\n\tmutex sync.Mutex\n}", "\tmu sync.Mutex\n\tmu sync.Mutex\n"} {
		if _, err := overlayService([]byte(src)); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

// TestLoad_MeasuredCoordinator builds the coordinator with the lock counters and runs real agents
// against it on in-memory storage: the overlay still fits the source, the counters move, the agents'
// log lines the report time is taken from still exist, and the repository is unchanged.
func TestLoad_MeasuredCoordinator(t *testing.T) {
	t.Chdir("../..")
	before, err := os.ReadFile("internal/coordinator/service.go")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin, err := buildMeasured(dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := startCoordinator(t.Context(), bin, dir, "", false, true, "", []string{"MINICLOUD_STORAGE_DRIVER=memory"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.stop()
	cfgs, err := c.workerConfigs(t.Context(), 3, "")
	if err != nil {
		t.Fatal(err)
	}
	log := newAgentLog()
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(log))
	stop := startAgents(t.Context(), cfgs, log)
	defer stop()
	id, _, err := c.api.Submit("echo", map[string]any{"message": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.api.WaitAll([]string{id}, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	lock, err := readLock(c.lock)
	if err != nil {
		t.Fatal(err)
	}
	if lock.held <= 0 || lock.count < 3 {
		t.Errorf("lock counters = %+v, want time held and at least one lock per worker", lock)
	}
	stop()
	if len(log.report) != 1 {
		t.Errorf("%d report times from the agents' log, want 1 (messages %v)", len(log.report), log.msgs)
	}
	if after, _ := os.ReadFile("internal/coordinator/service.go"); string(after) != string(before) {
		t.Error("the build changed service.go")
	}
	if _, err := os.Stat("internal/coordinator/lockstat.go"); !os.IsNotExist(err) {
		t.Errorf("the build left lockstat.go in the repository: %v", err)
	}
}
