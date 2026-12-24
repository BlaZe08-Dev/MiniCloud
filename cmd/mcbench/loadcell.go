package main

// Scenario load: one cell. A fresh schema, a fresh coordinator process and N real worker agents
// (internal/worker) as goroutines of this process, each with its own connections.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
	"github.com/jackc/pgx/v5"
)

const (
	loadRegisterWait = 60 * time.Second  // all workers registered, or the cell is broken
	loadGrace        = 10 * time.Second  // jobs of the window may still finish
	loadBurstWait    = 120 * time.Second // the 500 waiting jobs are done, or the cell is broken
	loadRamp         = 2 * time.Second   // the workers start spread over this time
)

// ---- worker agents ----

// agentLog is the slog handler of the agents. From their two log lines per job it takes the time from
// "work done" to "result accepted", retries included (the task itself does nothing), and it counts
// their warnings: what a user reads on a worker.
type agentLog struct {
	mu     sync.Mutex
	begun  map[string]time.Time
	report []float64 // ms
	msgs   map[string]int
}

func newAgentLog() *agentLog { return &agentLog{begun: map[string]time.Time{}, msgs: map[string]int{}} }

func (l *agentLog) Enabled(_ context.Context, v slog.Level) bool { return v >= slog.LevelInfo }
func (l *agentLog) WithAttrs([]slog.Attr) slog.Handler           { return l }
func (l *agentLog) WithGroup(string) slog.Handler                { return l }

func (l *agentLog) Handle(_ context.Context, r slog.Record) error {
	attempt, detail := "", ""
	r.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "attempt_id":
			attempt = a.Value.String()
		case "err", "error", "status":
			detail += " " + a.Key + "=" + a.Value.String()
		}
		return true
	})
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case strings.HasPrefix(r.Message, "MINICLOUD_NODE_STATE_DIR is ignored"): // set by the harness, not by a user
	case r.Level >= slog.LevelWarn:
		l.msgs[generalise(r.Message+detail)]++
	case r.Message == "executing job assignment":
		l.begun[attempt] = r.Time
	case r.Message == "result successfully committed":
		if t, ok := l.begun[attempt]; ok {
			l.report = append(l.report, ms(r.Time.Sub(t)))
			delete(l.begun, attempt)
		}
	}
	return nil
}

func (l *agentLog) count(msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.msgs[generalise(msg)]++
}

var idLike = regexp.MustCompile(`[0-9a-f]{8,}|\d+`)

// generalise removes identifiers and numbers, so equal messages are counted together.
func generalise(s string) string { return idLike.ReplaceAllString(s, "#") }

var newAgentMu sync.Mutex

// startAgents runs one agent per configuration until stop, restarting one that ends (as systemd does).
func startAgents(ctx context.Context, cfgs []*config.WorkerConfig, log *agentLog) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for i, cfg := range cfgs {
		wg.Go(func() {
			wait := loadRamp * time.Duration(i) / time.Duration(len(cfgs))
			for sleepCtx(ctx, wait) {
				newAgentMu.Lock()
				if !strings.HasPrefix(cfg.CoordinatorURL, "https") { // an https agent makes its own transport
					http.DefaultTransport = http.DefaultTransport.(*http.Transport).Clone()
				}
				a := worker.NewAgent(cfg, executor.NewRegistry())
				newAgentMu.Unlock()
				if err := a.Run(ctx); err != nil && ctx.Err() == nil {
					log.count("worker stopped: " + err.Error())
				}
				wait = time.Second
			}
		})
	}
	return func() { cancel(); wg.Wait() }
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return ctx.Err() == nil
	}
}

// ---- schema and coordinator ----

// newSchema creates a migrated private schema in the (already checked) test database.
func newSchema(ctx context.Context, dbURL string) (schemaURL string, conn *pgx.Conn, drop func(), err error) {
	u, err := url.Parse(dbURL)
	if err != nil {
		return "", nil, nil, errors.New("database URL does not parse")
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "mcload_" + hex.EncodeToString(b)
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	if conn, err = pgx.Connect(ctx, u.String()); err != nil {
		return "", nil, nil, fmt.Errorf("connect: %w", err)
	}
	drop = func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := conn.Exec(c, "DROP SCHEMA IF EXISTS "+name+" CASCADE"); err != nil {
			fmt.Fprintf(os.Stderr, "mcbench: schema %s is left behind: %v\n", name, err)
		}
		_ = conn.Close(c)
	}
	if _, err = conn.Exec(ctx, "CREATE SCHEMA "+name); err == nil {
		_, err = postgres.NewMigrator().Migrate(ctx, conn)
	}
	if err != nil {
		drop()
		return "", nil, nil, fmt.Errorf("private schema: %w", err)
	}
	return u.String(), conn, drop, nil
}

// cleanEnv is the environment without MINICLOUD_* and MCBENCH_*, so no setting of the caller reaches a cell.
func cleanEnv(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(s string) bool {
		return strings.HasPrefix(s, "MINICLOUD_") || strings.HasPrefix(s, "MCBENCH_")
	})
}

type cluster struct {
	api    *API
	url    string
	port   string
	dir    string // temporary files of this cluster
	caFile string // "" without TLS
	lock   string // lock counter socket, "" with the shipped binary
	proc   *exec.Cmd
	exited chan struct{}
}

func (c *cluster) stop() {
	_ = c.proc.Process.Signal(syscall.SIGTERM)
	select {
	case <-c.exited:
	case <-time.After(15 * time.Second):
		_ = c.proc.Process.Kill()
		<-c.exited
	}
}

func (c *cluster) logFile() string { return filepath.Join(c.dir, "coordinator.log") }

// startCoordinator starts bin on loopback, and also on extraIP when it is set. withTLS turns
// authentication on, with a new CA, server certificate and admin token.
func startCoordinator(ctx context.Context, bin, dir, schemaURL string, withTLS, lockstat bool, extraIP string, settings []string) (*cluster, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", "0"))
	if err != nil {
		return nil, err
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	c := &cluster{url: "http://127.0.0.1:" + port, port: port, dir: dir, exited: make(chan struct{})}
	addr := "127.0.0.1:" + port
	if extraIP != "" {
		addr += "," + net.JoinHostPort(extraIP, port)
	}
	env := append(cleanEnv(os.Environ()), "MINICLOUD_HTTP_ADDR="+addr, "MINICLOUD_STORAGE_DRIVER=postgres", "MINICLOUD_DATABASE_URL="+schemaURL)
	env = append(env, settings...)
	client := &http.Client{Timeout: 30 * time.Second, Transport: http.DefaultTransport.(*http.Transport).Clone()}
	if withTLS {
		p := filepath.Join(dir, "pki")
		c.url, c.caFile = "https://127.0.0.1:"+port, filepath.Join(p, "ca.crt")
		env = append(env, "MINICLOUD_AUTH_MODE=on", "MINICLOUD_TLS_CERT_FILE="+filepath.Join(p, "server.crt"),
			"MINICLOUD_TLS_KEY_FILE="+filepath.Join(p, "server.key"), "MINICLOUD_TLS_CLIENT_CA_FILE="+c.caFile,
			"MINICLOUD_CA_KEY_FILE="+filepath.Join(p, "ca.key"))
		if err := os.MkdirAll(p, 0o700); err != nil {
			return nil, err
		}
		hosts := []string{"ca", "issue-server", "--host", "127.0.0.1"}
		if extraIP != "" {
			hosts = append(hosts, "--host", extraIP)
		}
		token := ""
		for _, args := range [][]string{{"ca", "init"}, hosts, {"admin", "bootstrap"}} {
			cmd := exec.CommandContext(ctx, bin, args...)
			cmd.Env = env
			out, err := cmd.Output()
			if err != nil {
				return nil, fmt.Errorf("coordinator %s %s: %w", args[0], args[1], err)
			}
			token = strings.TrimSpace(string(out)) // the last command prints the admin token
		}
		rt, err := pki.ClientTransport(c.url, c.caFile)
		if err != nil {
			return nil, err
		}
		client.Transport = pki.WithBearer(rt, token)
	}
	c.api = &API{Base: c.url, HTTP: client, NodeHTTP: client, Now: time.Now, Sleep: time.Sleep}
	if lockstat {
		c.lock = filepath.Join(dir, "lock.sock")
		env = append(env, "MCBENCH_LOCKSTAT="+c.lock)
	}
	logf, err := os.Create(c.logFile())
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	c.proc = exec.Command(bin)
	c.proc.Env, c.proc.Stdout, c.proc.Stderr = env, logf, logf
	if err := c.proc.Start(); err != nil {
		return nil, err
	}
	go func() { _ = c.proc.Wait(); close(c.exited) }()
	for range 150 {
		if code, _, _, err := c.api.do("GET", "/readyz", nil); err == nil && code == http.StatusOK {
			return c, nil
		}
		select {
		case <-c.exited:
			return nil, errors.New("the coordinator exited at startup")
		default:
		}
		if !sleepCtx(ctx, 100*time.Millisecond) {
			break
		}
	}
	c.stop()
	if ctx.Err() != nil {
		return nil, errInterrupted
	}
	return nil, errors.New("coordinator not ready in 15s")
}

// workerConfigs returns n worker configurations. With TLS every worker is its own node: a key, an
// enrollment token, a certificate and an approval, over the real routes. runURL "" is the cluster's URL.
func (c *cluster) workerConfigs(ctx context.Context, n int, runURL string) ([]*config.WorkerConfig, error) {
	if runURL == "" {
		runURL = c.url
	}
	cfgs := make([]*config.WorkerConfig, n)
	for i := range cfgs {
		// Defaults of internal/config: 4 slots, a heartbeat every 2 s.
		cfgs[i] = &config.WorkerConfig{WorkerID: fmt.Sprintf("sim-%04d", i+1), CoordinatorURL: runURL, TotalSlots: 4,
			HeartbeatInterval: 2 * time.Second, NodeStateDir: filepath.Join(c.dir, "node"), CAFile: c.caFile}
	}
	if c.caFile == "" {
		return cfgs, nil
	}
	// Enrollment connections must not stay open and count as load.
	keep := http.DefaultTransport
	t := keep.(*http.Transport).Clone()
	t.DisableKeepAlives = true
	http.DefaultTransport = t
	defer func() { http.DefaultTransport = keep }()
	errs := make(chan error, n)
	slots := make(chan struct{}, 8)
	for i, cfg := range cfgs {
		cfg.NodeStateDir = filepath.Join(c.dir, fmt.Sprintf("node%04d", i+1))
		go func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			errs <- c.enroll(ctx, *cfg)
		}()
	}
	var err error
	for range cfgs {
		err = errors.Join(err, <-errs)
	}
	return cfgs, err
}

func (c *cluster) enroll(ctx context.Context, cfg config.WorkerConfig) error {
	cfg.CoordinatorURL = c.url // loopback, which no connection limit counts
	if err := os.MkdirAll(cfg.NodeStateDir, 0o700); err != nil {
		return err
	}
	code, data, _, err := c.api.do("POST", "/v1/admin/enroll-tokens", map[string]any{})
	var tok struct {
		Token string `json:"token"`
	}
	if err != nil || code != http.StatusCreated || json.Unmarshal(data, &tok) != nil {
		return fmt.Errorf("enrollment token: HTTP %d %v", code, err)
	}
	node, fp, err := worker.Enroll(ctx, &cfg, tok.Token, cfg.WorkerID, false)
	if err != nil {
		return err
	}
	if code, _, _, err = c.api.do("POST", "/v1/admin/nodes/"+node+"/approve", map[string]any{"fingerprint_sha256": fp}); err != nil || code != http.StatusOK {
		return fmt.Errorf("approve: HTTP %d %v", code, err)
	}
	return nil
}

// coordinatorWarnings counts the WARN and ERROR lines of the coordinator log.
func coordinatorWarnings(path string) map[string]int {
	m := map[string]int{}
	b, _ := os.ReadFile(path)
	for _, l := range strings.Split(string(b), "\n") {
		var v struct {
			Level, Msg, Err, Reason string
		}
		if json.Unmarshal([]byte(l), &v) == nil && (v.Level == "WARN" || v.Level == "ERROR") {
			m[generalise(strings.TrimSpace(v.Msg+" "+v.Err+" "+v.Reason))]++
		}
	}
	return m
}

// ---- one cell ----

// Cell names one cell of the matrix.
type Cell struct {
	Kind    string `json:"kind"` // idle, rate1, rate5, burst
	Workers int    `json:"workers"`
	Rep     int    `json:"rep"`
	TLS     bool   `json:"tls"`
}

// CellResult is one line of the cells file.
type CellResult struct {
	Cell
	StartedAt     string  `json:"started_at"`
	WindowSeconds float64 `json:"window_seconds"`
	Registered    int     `json:"workers_registered"` // healthy when the window opened
	Unhealthy     int     `json:"workers_unhealthy"`  // not healthy when it closed, although all were alive

	LockHeld       float64 `json:"lock_held_share"`     // M1, measured in the lock
	LockDB         float64 `json:"lock_db_share"`       // method (c): database calls made under the lock
	LockWaitMs     float64 `json:"lock_wait_avg_ms"`    // mean wait for one lock
	LocksPerSecond float64 `json:"locks_per_second"`    //
	PollsPerSecond float64 `json:"polls_per_second"`    //
	PollAvgMs      float64 `json:"poll_avg_ms"`         // in the coordinator, waiting included
	ResultAvgMs    float64 `json:"result_avg_ms"`       // the same for a result
	ResultDBAvgMs  float64 `json:"result_db_avg_ms"`    // its database part
	PoolWaitSec    float64 `json:"pool_wait_seconds"`   // waiting for a free database connection
	Jobs           int     `json:"jobs"`                //
	RefusedSubmits int     `json:"refused_submissions"` //
	Unfinished     int     `json:"jobs_unfinished"`     // not done after the grace time
	LostAttempts   int     `json:"attempts_lost"`       // M4
	JobsPerSecond  float64 `json:"jobs_per_second"`     // burst: first start to last end
	StartP95Ms     float64 `json:"start_p95_ms"`        // M2
	ReportP95Ms    float64 `json:"report_p95_ms"`       // M3
	PGCores        float64 `json:"postgres_cores"`      // M5: own connections and shared processes
	SimShare       float64 `json:"simulation_share"`    // of the whole machine

	CPU          map[string]float64 `json:"cpu_cores"`
	StartMs      []float64          `json:"start_ms"`
	ReportMs     []float64          `json:"report_ms"`
	Metrics      map[string]float64 `json:"metrics_delta"`
	WorkerMsgs   map[string]int     `json:"worker_messages,omitempty"`
	CoordMsgs    map[string]int     `json:"coordinator_messages,omitempty"`
	LoadAvgStart float64            `json:"load_avg_1m_start"`
	Void         string             `json:"void,omitempty"`
	Broken       string             `json:"broken,omitempty"`
}

type loadEnv struct {
	dbURL, dbName string
	bin           string // the measured coordinator
	shipped       string // bin/coordinator
	window        time.Duration
	burst         int
}

type snapshot struct {
	at      time.Time
	wall    time.Time // without the monotonic clock, which stops while the machine sleeps
	cpu     cpuSnap
	lock    lockCounters
	metrics map[string]float64
}

func (e *loadEnv) snapshot(c *cluster) (snapshot, error) {
	code, text, _, err := c.api.do("GET", "/metrics", nil)
	if err != nil || code != http.StatusOK {
		return snapshot{}, fmt.Errorf("GET /metrics: HTTP %d %v", code, err)
	}
	lock, err := readLock(c.lock)
	if err != nil {
		return snapshot{}, err
	}
	now := time.Now()
	return snapshot{now, now.Round(0), readCPU(c.proc.Process.Pid, e.dbName), lock, parseMetrics(string(text))}, nil
}

// runCell runs one cell. An error means no result (interrupted, or the harness failed); a coordinator
// that cannot carry the load is a result with Broken set.
func (e *loadEnv) runCell(ctx context.Context, cell Cell) (r CellResult, err error) {
	r = CellResult{Cell: cell, StartedAt: time.Now().UTC().Format(time.RFC3339)}
	if s, err := readLoad(); err == nil {
		la, _ := ParseLoadAvg(s)
		r.LoadAvgStart = la.One
	}
	dir, err := os.MkdirTemp("", "mcload-")
	if err != nil {
		return r, err
	}
	defer os.RemoveAll(dir)
	schemaURL, db, drop, err := newSchema(ctx, e.dbURL)
	if err != nil {
		return r, err
	}
	defer drop()
	c, err := startCoordinator(ctx, e.bin, dir, schemaURL, cell.TLS, true, "", nil)
	if err != nil {
		return r, err
	}
	defer c.stop()
	cfgs, err := c.workerConfigs(ctx, cell.Workers, "")
	if err != nil {
		return r, err
	}
	log := newAgentLog()
	slog.SetDefault(slog.New(log))

	submit := func() {
		if _, _, err := c.api.Submit("echo", map[string]any{"message": "load"}); err != nil {
			log.mu.Lock()
			r.RefusedSubmits++
			log.mu.Unlock()
			log.count("submit: " + err.Error())
		}
	}
	burst := cell.Kind == "burst"
	if burst { // the jobs wait before the first worker comes
		for range e.burst {
			submit()
		}
	}
	var a, b snapshot
	if burst {
		if a, err = e.snapshot(c); err != nil {
			return r, err
		}
	}
	stopAgents := startAgents(ctx, cfgs, log)
	defer stopAgents()

	healthy := func() (n int, err error) {
		err = db.QueryRow(ctx, `SELECT count(*) FROM workers WHERE status = 'HEALTHY'`).Scan(&n)
		return n, err
	}
	for end := time.Now().Add(loadRegisterWait); r.Registered < cell.Workers && time.Now().Before(end); {
		if !sleepCtx(ctx, 250*time.Millisecond) {
			return r, errInterrupted
		}
		if r.Registered, err = healthy(); err != nil {
			return r, err
		}
	}
	openJobs := func() (n int, err error) {
		err = db.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE state NOT IN ('SUCCEEDED','FAILED','CANCELLED','REJECTED')`).Scan(&n)
		return n, err
	}
	waitJobs := func(d time.Duration) error {
		for end := time.Now().Add(d); ; {
			if r.Unfinished, err = openJobs(); err != nil || r.Unfinished == 0 || time.Now().After(end) {
				return err
			}
			if !sleepCtx(ctx, 100*time.Millisecond) {
				return errInterrupted
			}
		}
	}
	if burst {
		if err := waitJobs(loadBurstWait); err != nil {
			return r, err
		}
	} else {
		if !sleepCtx(ctx, 5*time.Second) { // settle
			return r, errInterrupted
		}
		if a, err = e.snapshot(c); err != nil {
			return r, err
		}
		if err := e.offer(ctx, cell.Kind, submit); err != nil {
			return r, err
		}
	}
	if b, err = e.snapshot(c); err != nil {
		return r, err
	}
	n, err := healthy()
	if err != nil {
		return r, err
	}
	r.Unhealthy = max(0, r.Registered-n)
	if !burst {
		if err := waitJobs(loadGrace); err != nil {
			return r, err
		}
	}
	if err := r.readJobs(ctx, db); err != nil {
		return r, err
	}
	log.mu.Lock() // before the agents are stopped: their "context canceled" is not a finding
	r.ReportMs, r.WorkerMsgs = slices.Clone(log.report), maps.Clone(log.msgs)
	log.mu.Unlock()
	stopAgents()
	r.CoordMsgs = coordinatorWarnings(c.logFile())
	r.fill(a, b)
	r.Broken = brokenReason(r)
	r.Void = voidReason(r, a, b, onBattery("/sys/class/power_supply"))
	return r, ctx.Err()
}

// offer submits jobs at the rate of kind for one window; a slow submission never delays the next.
func (e *loadEnv) offer(ctx context.Context, kind string, submit func()) error {
	every := map[string]time.Duration{"rate1": time.Second, "rate5": 200 * time.Millisecond}[kind]
	end := time.NewTimer(e.window)
	defer end.Stop()
	var tick <-chan time.Time // nil (idle) never fires
	if every > 0 {
		t := time.NewTicker(every)
		defer t.Stop()
		tick = t.C
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return errInterrupted
		case <-end.C:
			return nil
		case <-tick:
			wg.Go(submit)
		}
	}
}

// readJobs reads the jobs of the cell from its private schema. A job that never started counts with
// the time it has waited so far, so a jam cannot look fast.
func (r *CellResult) readJobs(ctx context.Context, db *pgx.Conn) error {
	rows, err := db.Query(ctx, `SELECT (EXTRACT(EPOCH FROM COALESCE(a.started_at, clock_timestamp()) - j.created_at) * 1000)::float8
		FROM jobs j LEFT JOIN attempts a ON a.job_id = j.id AND a.attempt_no = 1 ORDER BY j.created_at, j.id`)
	if err != nil {
		return err
	}
	if r.StartMs, err = pgx.CollectRows(rows, pgx.RowTo[float64]); err != nil {
		return err
	}
	r.Jobs = len(r.StartMs)
	var done int
	var seconds float64
	if err := db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state IN ('LOST','TIMED_OUT')), count(*) FILTER (WHERE state = 'COMPLETED'),
		COALESCE(EXTRACT(EPOCH FROM max(finished_at) - min(started_at)), 0)::float8 FROM attempts`).Scan(&r.LostAttempts, &done, &seconds); err != nil {
		return err
	}
	if r.Kind == "burst" && seconds > 0 {
		r.JobsPerSecond = float64(done) / seconds
	}
	return nil
}

// lockedOps are the repository methods called while Service.mu is held (method (c)).
var lockedOps = []string{"RecordPoll", "AssignmentPassStale", "ClaimForPoll", "AssignQueuedJobs", "CommitAttempt", "UpsertWorker", "CancelJob"}

const (
	pollRoute   = "POST /v1/workers/{id}/poll"
	resultRoute = "POST /v1/jobs/{id}/attempts/{attempt_id}/result"
)

// fill computes the measures of the window between the snapshots.
func (r *CellResult) fill(a, b snapshot) {
	s := b.at.Sub(a.at).Seconds()
	r.WindowSeconds = s
	d := metricDelta(a.metrics, b.metrics)
	r.LockHeld = (b.lock.held - a.lock.held) / s
	for _, op := range lockedOps {
		r.LockDB += opSeconds(d, op) / s
	}
	if n := b.lock.count - a.lock.count; n > 0 {
		r.LockWaitMs = 1000 * (b.lock.waited - a.lock.waited) / n
		r.LocksPerSecond = n / s
	}
	r.PollsPerSecond = d[`minicloud_http_request_duration_seconds_count{route="`+pollRoute+`"}`] / s
	r.PollAvgMs, r.ResultAvgMs = httpAvgMs(d, pollRoute), httpAvgMs(d, resultRoute)
	if n := d[`minicloud_db_query_duration_seconds_count{op="CommitAttempt"}`]; n > 0 {
		r.ResultDBAvgMs = 1000 * opSeconds(d, "CommitAttempt") / n
	}
	r.PoolWaitSec = d["minicloud_db_pool_empty_acquire_wait_seconds_total"]
	r.CPU = cpuShares(a.cpu, b.cpu, s)
	r.PGCores = r.CPU[cpuPG] + r.CPU[cpuPGShared]
	if m := r.CPU["machine"]; m > 0 {
		r.SimShare = r.CPU[cpuSim] / m
	}
	r.StartP95Ms, r.ReportP95Ms = Summarize(r.StartMs).P95, Summarize(r.ReportMs).P95
	r.Metrics = map[string]float64{}
	for k, v := range d {
		if !strings.Contains(k, "_bucket{") {
			r.Metrics[k] = v
		}
	}
}
