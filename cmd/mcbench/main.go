package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

// startClusterFn is startCluster; tests replace it with a fake cluster.
var startClusterFn = startCluster

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "mcbench:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if isLoadScenario(args) {
		return runLoad(args, os.Stdout)
	}
	fs := flag.NewFlagSet("mcbench", flag.ContinueOnError)
	scenario := fs.String("scenario", "s1", "s1, s2, s3, s4, s5, s6, load (own flags: -scenario load -h)")
	dbURL := fs.String("db-url", os.Getenv("MINICLOUD_TEST_DATABASE_URL"), "own database URL (127.0.0.1:5433 only)")
	allowedDB := fs.String("allowed-db", "", "the only database name this run may use (required)")
	start := fs.Bool("start", true, "start coordinator and workers from -bin-dir; false targets -coordinator-url")
	coordURL := fs.String("coordinator-url", "http://127.0.0.1:18080", "coordinator URL (loopback only)")
	binDir := fs.String("bin-dir", "bin", "directory with coordinator and worker binaries (make build)")
	policy := fs.String("policy", "round_robin", "round_robin or fifo_pull")
	slots := fs.Int("slots", 4, "slots per worker")
	workers := fs.Int("workers", 2, "worker count")
	m := fs.Int("m", 40, "S1 jobs per run")
	b := fs.Int("b", 40, "S4 burst size")
	n := fs.Int("n", 5, "S3 repeats per worker (placeholder, not the V2-3 value, OD-22)")
	polls := fs.Int("polls", 200, "S2 idle polls (placeholder)")
	claims := fs.Int("claims", 200, "S2 claiming polls (placeholder)")
	warmup := fs.Int("warmup", 10, "S2 discarded warm-up measurements")
	repeats := fs.Int("repeats", 3, "S1/S4 recorded repeats after one discarded warm-up run")
	task := fs.String("task", "sleep", "S1/S4 task: echo, sleep, sha256_loop")
	sleepMs := fs.Int("sleep-ms", 200, "sleep task duration")
	iters := fs.Int("iterations", 200000, "sha256_loop iterations (S3 and sha256 S1/S4)")
	maxLoad := fs.Float64("max-load", DefaultMaxLoad, "abort when the 1-minute load average exceeds this")
	nodeInterval := fs.Duration("node-interval", 0, "s5 MINICLOUD_NODE_TELEMETRY_INTERVAL for the coordinator, which assigns it to every node (required for s5, no default)")
	duration := fs.Duration("duration", 0, "s5 run length")
	poll := fs.Duration("poll", 0, "s5 how often GET /v1/nodes/{id} is read; at most -node-interval/10")
	load := fs.String("load", "none", "s5 load: none or jobs (sleep jobs, uses -sleep-ms and -load-rate)")
	loadRate := fs.Float64("load-rate", 0, "s5 -load jobs: at most this many sleep jobs submitted per second")
	out := fs.String("out", "", "output directory (default: a new temporary directory)")
	// s6 (V2-3e, ADR-0023 Section 11). Every default is a Proposed placeholder, not measured.
	s6 := S6Config{}
	fs.IntVar(&s6.Nodes, "nodes", 3, "s6 simulated nodes, one worker each (with -real: real workers)")
	fs.Int64Var(&s6.NodeMemMB, "node-mem-mb", 4096, "s6 memory_total_bytes of each simulated node, in MiB")
	fs.Int64Var(&s6.ReserveMinMB, "reserve-min-mb", 256, "s6 MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB")
	fs.Int64Var(&s6.ReservePct, "reserve-pct", 10, "s6 MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT")
	fs.Int64Var(&s6.JobMB, "job-mb", 512, "s6 memory_mb of the demand jobs")
	fs.IntVar(&s6.JobMs, "job-ms", 2000, "s6 how long a simulated worker holds an assignment before reporting success")
	fs.Float64Var(&s6.SubmitRate, "submit-rate", 2, "s6 demand jobs per second (and as many zero-demand control jobs)")
	fs.StringVar(&s6.Script, "script", "all", "s6 script: 1 to 5 or all")
	fs.DurationVar(&s6.ScriptDuration, "script-duration", 120*time.Second, "s6 length of each script (at least 3 x -node-interval)")
	fs.Int64Var(&s6.Seed, "seed", 1, "s6 seed of the scripted noise")
	refMB := fs.Int64("ref-mb", 0, "s6 reference demand for verdict flips (default: -job-mb)")
	fs.IntVar(&s6.NeverFit, "never-fit", 5, "s6 never-fitting jobs of the unplaceable run (0: no unplaceable run)")
	fs.DurationVar(&s6.UnplaceableTimeout, "unplaceable-timeout", time.Minute, "s6 MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT")
	fs.Int64Var(&s6.EdgeAmpMB, "edge-amp-mb", 128, "s6 script 3 amplitude around reserve + job demand, in MiB")
	fs.BoolVar(&s6.Real, "real", false, "s6 real-worker run instead of the scripts")
	dryRun := fs.Bool("dry-run", false, "mark the result a dry run (not a result); refused under docs/benchmarks/")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := CheckDatabaseURL(*dbURL, *allowedDB); err != nil {
		return err
	}
	if err := CheckLoopbackURL(*coordURL); err != nil {
		return err
	}
	// ADR-0025 Section 4.2: mcbench is an API client; https needs MINICLOUD_CA_FILE (pki.ClientTransport).
	rt, err := pki.ClientTransport(*coordURL, os.Getenv("MINICLOUD_CA_FILE"))
	if err != nil {
		return err
	}
	// ADR-0025 Section 5.5: the API token is sent as mc sends it (https only, never printed).
	tok, err := pki.APIToken(rt != nil)
	if err != nil {
		return err
	}
	if rt != nil {
		rt = pki.WithBearer(rt, tok)
	}
	apiTransport = rt
	nodeCertFile := os.Getenv("MINICLOUD_NODE_CERT_FILE")
	nodeKeyFile := os.Getenv("MINICLOUD_NODE_KEY_FILE")
	if (nodeCertFile != "") != (nodeKeyFile != "") {
		return fmt.Errorf("MINICLOUD_NODE_CERT_FILE and MINICLOUD_NODE_KEY_FILE must be set together")
	}
	nodeTransport = nil
	if nodeCertFile != "" {
		if rt == nil {
			return fmt.Errorf("MINICLOUD_NODE_CERT_FILE requires an https coordinator URL")
		}
		cert, err := pki.LoadNodeCert(nodeCertFile, nodeKeyFile)
		if err != nil {
			return err
		}
		nrt, err := pki.NodeClientTransport(*coordURL, os.Getenv("MINICLOUD_CA_FILE"), cert)
		if err != nil {
			return err
		}
		nodeTransport = nrt
	}
	if *policy != "round_robin" && *policy != "fifo_pull" {
		return fmt.Errorf("--policy must be round_robin or fifo_pull")
	}
	if *scenario == "s2" {
		*workers = 0
	}
	source := resultSource(*dryRun)
	if *out != "" {
		if err := CheckOutDir(*out, source); err != nil {
			return err
		}
	}
	var coordExtra []string
	if *scenario == "s6" {
		s6.Interval = *nodeInterval
		if s6.RefMB = *refMB; s6.RefMB == 0 {
			s6.RefMB = s6.JobMB
		}
		if !*start {
			return fmt.Errorf("s6 needs -start (the coordinator must be started with the memory settings)")
		}
		if err := CheckS6Flags(s6); err != nil {
			return err
		}
		*workers = 0 // the simulated workers are played over HTTP
		if s6.Real {
			*workers = s6.Nodes
		}
		coordExtra = s6CoordinatorEnv(s6)
	}
	if *scenario == "s5" {
		if !*start || *workers < 1 {
			return fmt.Errorf("s5 needs -start and at least one worker")
		}
		if err := CheckS5Flags(*nodeInterval, *poll, *duration, *load, *loadRate); err != nil {
			return err
		}
	}
	before, err := CheckIdle(readLoad, *maxLoad)
	if err != nil {
		return err
	}
	env := collectEnv(*dbURL)
	env.Policy, env.Slots, env.Workers, env.N = *policy, *slots, *workers, *n
	env.PolicySource = "set by mcbench on the coordinator it started"
	if !*start {
		env.PolicySource = "declared by --policy; not verified on the targeted coordinator"
	}
	env.LoadBefore, env.MaxLoad, env.IdleCheck = before, *maxLoad, IdleCheckFor(*maxLoad)
	env.StartedAt = time.Now().UTC().Format(time.RFC3339)
	base := resultBase(*scenario, time.Now().UTC().Format("20060102"), env.Commit, s6.Real)
	if *out != "" {
		// Refuse before the run starts, so a long run is not wasted on a name already taken.
		if err := checkResultFree(*out, base); err != nil {
			return err
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var coordExited <-chan struct{}

	runID := fmt.Sprintf("mcbench%d", time.Now().Unix())
	var nodeDirs []string
	if *start {
		stateRoot := ""
		if *scenario == "s5" || (*scenario == "s6" && s6.Real) {
			if stateRoot, err = os.MkdirTemp("", "mcbench-nodes-"); err != nil {
				return err
			}
			defer os.RemoveAll(stateRoot)
			for i := 1; i <= *workers; i++ {
				nodeDirs = append(nodeDirs, filepath.Join(stateRoot, fmt.Sprintf("w%d", i)))
			}
		}
		stop, exited, err := startClusterFn(ctx, *binDir, *coordURL, *dbURL, *policy, *slots, *workers, runID, nodeDirs, *nodeInterval, coordExtra)
		if stop != nil {
			defer stop()
		}
		if err != nil {
			return err
		}
		coordExited = exited
	}
	if ctx.Err() != nil {
		return errInterrupted
	}
	api := NewAPI(*coordURL)
	p := Params{M: *m, B: *b, N: *n, Polls: *polls, Claims: *claims, Warmup: *warmup, Repeats: *repeats,
		Task: *task, SleepMs: *sleepMs, Iterations: *iters, Workers: *workers, ProbeID: runID + "-probe",
		Slots: *slots, NodeDirs: nodeDirs, Duration: *duration, Poll: *poll, Load: *load, LoadRate: *loadRate, Raw: map[string]any{},
		RunID: runID, S6: s6}
	if *scenario == "s3" {
		p.Task = "sha256_loop"
	}
	var series []Series
	var notes []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		series, notes, err = runScenario(api, p, *scenario, s6.Real)
	}()
	// On a signal or a dead coordinator, return at once: the deferred stop and RemoveAll clean up, and
	// the abandoned scenario goroutine ends with the process. No result is written.
	select {
	case <-done:
	case <-ctx.Done():
		return errInterrupted
	case <-coordExited:
		return fmt.Errorf("the coordinator exited during the run; no result was written")
	}
	if err != nil {
		return err
	}
	after, aerr := ParseLoadAvg(func() string { s, _ := readLoad(); return s }())
	if aerr != nil {
		after = LoadAvg{-1, -1, -1}
	}
	env.LoadAfter = after
	res := &Result{SchemaVersion: 1, Scenario: *scenario, Source: source, Command: "mcbench " + redact(strings.Join(args, " ")),
		Params: map[string]any{"policy": *policy, "slots": *slots, "workers": *workers, "m": *m, "b": *b, "n": *n, "polls": *polls,
			"claims": *claims, "warmup": *warmup, "repeats": *repeats, "task": p.Task, "sleep_ms": *sleepMs, "iterations": *iters},
		Env: env, Series: series, Notes: notes}
	if *scenario == "s5" {
		res.Params["node_interval"], res.Params["duration"], res.Params["poll"] = nodeInterval.String(), duration.String(), poll.String()
		res.Params["load"], res.Params["load_rate"] = *load, *loadRate
		res.Raw = p.Raw
	}
	if *scenario == "s6" {
		for k, v := range map[string]any{"nodes": s6.Nodes, "node_mem_mb": s6.NodeMemMB, "node_interval": s6.Interval.String(),
			"reserve_min_mb": s6.ReserveMinMB, "reserve_pct": s6.ReservePct, "reserve_mb": s6.ReserveMB(), "job_mb": s6.JobMB,
			"job_ms": s6.JobMs, "submit_rate": s6.SubmitRate, "script": s6.Script, "script_duration": s6.ScriptDuration.String(),
			"seed": s6.Seed, "ref_mb": s6.RefMB, "never_fit": s6.NeverFit, "unplaceable_timeout": s6.UnplaceableTimeout.String(),
			"edge_amp_mb": s6.EdgeAmpMB, "real": s6.Real, "decline_cooldown": s6.Cooldown().String()} {
			res.Params[k] = v
		}
		res.Raw = p.Raw
		if !s6.Real {
			res.Env.Workers, res.Env.PolicySource = s6.Nodes, res.Env.PolicySource+"; workers simulated over HTTP"
		}
	}
	res.Finish(time.Now())
	dir := *out
	if dir == "" {
		dir, _ = os.MkdirTemp("", "mcbench-")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	js, err := res.JSON()
	if err != nil {
		return err
	}
	if err := writeNew(filepath.Join(dir, base+".json"), js); err != nil {
		return err
	}
	if err := writeNew(filepath.Join(dir, base+".md"), []byte(res.Markdown())); err != nil {
		return err
	}
	fmt.Print(res.Markdown())
	fmt.Println("written:", filepath.Join(dir, base+".json"))
	return nil
}

var errInterrupted = errors.New("interrupted; the coordinator and workers were stopped and no result was written")

func runScenario(api *API, p Params, scenario string, real bool) ([]Series, []string, error) {
	switch scenario {
	case "s1":
		return RunS1(api, p)
	case "s2":
		return RunS2(api, p)
	case "s3":
		return RunS3(api, p)
	case "s4":
		return RunS4(api, p)
	case "s5":
		return RunS5(api, p)
	case "s6":
		if real {
			return RunS6Real(api, p)
		}
		return RunS6(api, p)
	}
	return nil, nil, fmt.Errorf("unknown scenario %q", scenario)
}

// resultBase is the result file name without extension. s1 to s5 keep their old names; an s6 -real
// run is "s6-real-..." so it never shares a name with a simulated s6 run of the same day and commit.
func resultBase(scenario, date, commit string, real bool) string {
	if scenario == "s6" && real {
		scenario = "s6-real"
	}
	return fmt.Sprintf("%s-%s-%.7s", scenario, date, commit)
}

// checkResultFree refuses when <dir>/<base>.json or .md already exists; it never deletes or renames.
func checkResultFree(dir, base string) error {
	for _, ext := range []string{".json", ".md"} {
		path := filepath.Join(dir, base+ext)
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("refusing to run: result file %s already exists (move it or use another -out)", path)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// writeNew writes a new file and fails if the path exists, so a result is never overwritten.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// resultSource is the "source" of the result: only a run not marked -dry-run is a "real run".
func resultSource(dryRun bool) string {
	if dryRun {
		return "dry run"
	}
	return "real run"
}

func redact(s string) string {
	fields := strings.Fields(s)
	for i, f := range fields {
		prefix := ""
		raw := f
		if strings.HasPrefix(f, "-db-url=") {
			prefix, raw = "-db-url=", strings.TrimPrefix(f, "-db-url=")
		}
		if strings.Contains(raw, "://") && strings.Contains(raw, "@") {
			if u, err := url.Parse(raw); err == nil {
				u.User = nil
				fields[i] = prefix + u.String()
			}
		}
	}
	return strings.Join(fields, " ")
}

// coordinatorEnv is the coordinator process environment. Since NODE-HARDEN the coordinator assigns the
// telemetry interval to every node (the worker ignores the key), so s5's -node-interval goes here; zero
// (scenarios other than s5) leaves the coordinator default.
// extra (s6 only) is appended last, so s1 to s5 get exactly the environment they had before s6.
func coordinatorEnv(base []string, host, dbURL, policy string, nodeInterval time.Duration, extra ...string) []string {
	env := append(base[:len(base):len(base)], "MINICLOUD_HTTP_ADDR="+host, "MINICLOUD_STORAGE_DRIVER=postgres",
		"MINICLOUD_DATABASE_URL="+dbURL, "MINICLOUD_DISPATCH_POLICY="+policy)
	if nodeInterval > 0 {
		env = append(env, "MINICLOUD_NODE_TELEMETRY_INTERVAL="+nodeInterval.String())
	}
	return append(env, extra...)
}

// startCluster starts one coordinator and the workers. It returns a stop function and a channel that
// is closed when the coordinator process exits. A signal (ctx done) during startup ends the wait.
func startCluster(ctx context.Context, binDir, coordURL, dbURL, policy string, slots, workers int, runID string, nodeDirs []string, nodeInterval time.Duration, coordExtra []string) (func(), <-chan struct{}, error) {
	u, _ := url.Parse(coordURL)
	var procs []*exec.Cmd
	var waited []chan struct{} // waited[i] is closed when procs[i] has exited (Wait may be called only once)
	start := func(c *exec.Cmd) error {
		if err := c.Start(); err != nil {
			return err
		}
		w := make(chan struct{})
		go func() { _ = c.Wait(); close(w) }()
		procs, waited = append(procs, c), append(waited, w)
		return nil
	}
	stop := func() {
		for i := len(procs) - 1; i >= 0; i-- {
			_ = procs[i].Process.Signal(syscall.SIGTERM)
		}
		for i, c := range procs {
			select {
			case <-waited[i]:
			case <-time.After(5 * time.Second):
				_ = c.Process.Kill()
				<-waited[i]
			}
		}
	}
	coord := exec.Command(filepath.Join(binDir, "coordinator"))
	coord.Env = coordinatorEnv(os.Environ(), u.Host, dbURL, policy, nodeInterval, coordExtra...)
	if err := start(coord); err != nil {
		return nil, nil, err
	}
	exited := waited[0]
	api := NewAPI(coordURL)
	ready := false
	for i := 0; i < 150 && !ready; i++ {
		if ctx.Err() != nil {
			return stop, exited, errInterrupted
		}
		select {
		case <-exited:
			return nil, nil, fmt.Errorf("coordinator exited at startup; if the database is not migrated, run make db-up / the migrator for your own database first")
		default:
		}
		if code, _, _, err := api.do("GET", "/readyz", nil); err == nil && code == 200 {
			ready = true
		} else {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !ready {
		return stop, exited, fmt.Errorf("coordinator not ready in 15s")
	}
	for i := 0; i < workers; i++ {
		w := exec.Command(filepath.Join(binDir, "worker"))
		w.Env = append(os.Environ(), "MINICLOUD_COORDINATOR_URL="+coordURL,
			fmt.Sprintf("MINICLOUD_WORKER_ID=%s-w%d", runID, i+1), fmt.Sprintf("MINICLOUD_WORKER_SLOTS=%d", slots))
		if len(nodeDirs) > i {
			w.Env = append(w.Env, "MINICLOUD_NODE_REPORTING_ENABLED=true", "MINICLOUD_NODE_STATE_DIR="+nodeDirs[i])
		}
		if err := start(w); err != nil {
			return stop, exited, err
		}
	}
	for i := 0; i < 150; i++ {
		if ctx.Err() != nil {
			return stop, exited, errInterrupted
		}
		if c, err := api.WorkerCount(runID); err == nil && c >= workers {
			return stop, exited, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return stop, exited, fmt.Errorf("workers did not register in 15s")
}
