//go:build stress

// Package stress_test holds the GATE-3 release-gate stress tests (docs/security/test-plan.md section
// 2.2, "Submission Burst & Saturation" and "Worker Saturation Stress"). They start the real
// coordinator and worker binaries on 127.0.0.1 against PostgreSQL and submit through the real HTTP
// API. The stress build tag keeps them out of make gate, make test-db and make test-security; run
// them with make test-stress.
package stress_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest"
)

const (
	drainBound   = 10 * time.Minute // a hang fails the test instead of running forever
	settleAfter  = 30 * time.Second // memory and connections are sampled again this long after the drain
	appName      = "mcstress_coord" // application_name of the coordinator's database connections
	lease        = 30 * time.Second
	maxSubmitTry = 20 // a 503 is retried; a submit still without 201 after this many tries is a lost job
)

// TestMain proves no process started by the suite outlives it.
func TestMain(m *testing.M) {
	code := m.Run()
	if left := sectest.Cleanup(); left > 0 {
		fmt.Fprintf(os.Stderr, "%d process(es) outlived the run\n", left)
		code = 1
	}
	os.Exit(code)
}

type cluster struct {
	t       *testing.T
	pg      *sectest.PGSchema
	reader  *sectest.Rig // read-only view of the schema; its in-process service is never called
	url     string
	coord   *sectest.Proc
	workers []*sectest.Proc
	ids     []string
}

func startCluster(t *testing.T, policy string, nWorkers, slots int) *cluster {
	t.Helper()
	pg := sectest.NewPGSchema(t) // skips when MINICLOUD_TEST_DATABASE_URL is unset
	bin := sectest.Binaries(t)
	addr := sectest.FreePort(t)
	c := &cluster{t: t, pg: pg, url: "http://" + addr, reader: sectest.NewRig(t, sectest.KindPostgres, sectest.Options{PG: pg, PoolMaxConns: 4})}
	env := sectest.CoordinatorEnv(addr, pg.SchemaURL+"&application_name="+appName, lease, lease)
	for i, kv := range env {
		if strings.HasPrefix(kv, "MINICLOUD_DISPATCH_POLICY=") {
			env[i] = "MINICLOUD_DISPATCH_POLICY=" + policy
		}
	}
	c.coord = sectest.StartProc(t, "coordinator", filepath.Join(bin, "coordinator"), env)
	if !sectest.WaitFor(20*time.Second, func() bool { return sectest.DoRaw(c.url+"/readyz") == http.StatusOK }) {
		t.Fatalf("coordinator not ready; output:\n%s", c.coordOut())
	}
	for i := 1; i <= nWorkers; i++ {
		id := fmt.Sprintf("w%02d", i)
		c.ids = append(c.ids, id)
		c.workers = append(c.workers, sectest.StartProc(t, "worker-"+id, filepath.Join(bin, "worker"), sectest.WorkerEnv(id, c.url, slots)))
	}
	if !sectest.WaitFor(30*time.Second, func() bool {
		ws, err := c.reader.Repo.ListWorkers(context.Background())
		return err == nil && len(ws) == nWorkers
	}) {
		t.Fatalf("%d workers did not register; coordinator output:\n%s", nWorkers, c.coordOut())
	}
	t.Logf("cluster: policy %s, %d workers x %d slots, coordinator pid %d, load %s", policy, nWorkers, slots, c.coord.PID, loadavg())
	return c
}

func (c *cluster) coordOut() string {
	s := strings.ReplaceAll(c.coord.Out.String(), c.pg.SchemaURL, "<db-url>")
	if len(s) > 8000 {
		s = "...\n" + s[len(s)-8000:]
	}
	return s
}

// stop sends SIGTERM to the workers, then the coordinator, and waits for each; StartProc's cleanup
// SIGKILLs anything still alive, also when the test failed before reaching stop.
func (c *cluster) stop() {
	for _, w := range c.workers {
		w.Term()
	}
	for _, w := range c.workers {
		if !w.WaitExit(15 * time.Second) {
			c.t.Errorf("%s did not exit within 15 s of SIGTERM", w.Name)
			w.Kill9()
		}
	}
	c.coord.Term()
	if !c.coord.WaitExit(15 * time.Second) {
		c.t.Errorf("coordinator did not exit within 15 s of SIGTERM")
		c.coord.Kill9()
	}
}

// ---- submission ----

type jobSpec struct{ task, payload string }

type submitStats struct {
	ids        []string // acknowledged (201) job ids, in submission order
	n503       int64    // 503 responses (each was retried)
	other5xx   []string // any other 5xx: a hard failure
	otherError []string // non-201, non-5xx or transport errors after the last try
	lost       int      // submits that never got a 201
	elapsed    time.Duration
}

// submitAll submits specs with conc concurrent submitters. interval 0 submits as fast as the API
// allows; otherwise one submit is released every interval (a steady stream).
func submitAll(url string, specs []jobSpec, conc int, interval time.Duration) *submitStats {
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: conc, MaxConnsPerHost: conc}}
	defer client.CloseIdleConnections()
	st := &submitStats{ids: make([]string, len(specs))}
	var mu sync.Mutex
	next := make(chan int)
	go func() {
		var tick *time.Ticker
		if interval > 0 {
			tick = time.NewTicker(interval)
			defer tick.Stop()
		}
		for i := range specs {
			if tick != nil {
				<-tick.C
			}
			next <- i
		}
		close(next)
	}()
	start := time.Now()
	var wg sync.WaitGroup
	for w := 0; w < conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				body := fmt.Sprintf(`{"task_type":%q,"payload":%s,"max_attempts":3}`, specs[i].task, specs[i].payload)
				var last string
				for try := 1; try <= maxSubmitTry; try++ {
					status, raw, err := post(client, url+"/v1/jobs", body)
					if err == nil && status == http.StatusCreated {
						st.ids[i] = sectest.JobID(sectest.Resp{Body: raw})
						break
					}
					if err == nil && status == http.StatusServiceUnavailable {
						atomic.AddInt64(&st.n503, 1)
						last = fmt.Sprintf("503 %s", strings.TrimSpace(string(raw)))
						time.Sleep(time.Duration(try) * 50 * time.Millisecond) // back-pressure: back off and retry
						continue
					}
					mu.Lock()
					if err == nil && status >= 500 {
						st.other5xx = append(st.other5xx, fmt.Sprintf("%d %s", status, strings.TrimSpace(string(raw))))
					} else {
						st.otherError = append(st.otherError, fmt.Sprintf("status %d err %v body %s", status, err, strings.TrimSpace(string(raw))))
					}
					mu.Unlock()
					last = ""
					break
				}
				if st.ids[i] == "" && last != "" {
					mu.Lock()
					st.otherError = append(st.otherError, "gave up after "+strconv.Itoa(maxSubmitTry)+" tries: "+last)
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	st.elapsed = time.Since(start)
	for _, id := range st.ids {
		if id == "" {
			st.lost++
		}
	}
	return st
}

func post(c *http.Client, url, body string) (int, []byte, error) {
	resp, err := c.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, nil
}

// checkSubmit applies the submit pass rules: no 5xx other than 503, no lost job, nothing else failed.
func checkSubmit(t *testing.T, st *submitStats) {
	t.Helper()
	t.Logf("submit: %d acknowledged, %d responses 503 (retried), %d lost, %d other 5xx, %d other errors, in %v",
		len(st.ids)-st.lost, st.n503, st.lost, len(st.other5xx), len(st.otherError), st.elapsed.Round(time.Millisecond))
	for _, e := range st.other5xx {
		t.Errorf("submit returned a 5xx other than 503: %s", e)
	}
	for _, e := range st.otherError {
		t.Errorf("submit failed: %s", e)
	}
	if st.lost > 0 {
		t.Errorf("%d submitted jobs were lost (no 201)", st.lost)
	}
}

// ---- sampling ----

type mem struct{ rssKB, hwmKB int64 }

// procMem reads VmRSS and VmHWM of pid from /proc/<pid>/status.
func procMem(pid int) mem {
	f, err := os.Open(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return mem{-1, -1}
	}
	defer f.Close()
	var m mem
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 2 {
			continue
		}
		v, _ := strconv.ParseInt(fs[1], 10, 64)
		switch fs[0] {
		case "VmRSS:":
			m.rssKB = v
		case "VmHWM:":
			m.hwmKB = v
		}
	}
	return m
}

func (c *cluster) dbConns() int {
	return c.pg.Count(c.t, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND application_name = $1", appName)
}

type sample struct {
	coord, worker mem
	conns         int
}

func (c *cluster) sample() sample {
	return sample{coord: procMem(c.coord.PID), worker: procMem(c.workers[0].PID), conns: c.dbConns()}
}

// peakSampler samples every 200 ms until stopped and keeps the maxima.
type peakSampler struct {
	mu   sync.Mutex
	peak sample
	stop chan struct{}
	done chan struct{}
}

func (c *cluster) startPeak() *peakSampler {
	p := &peakSampler{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(p.done)
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			cm, wm := procMem(c.coord.PID), procMem(c.workers[0].PID)
			var n int
			_ = c.pg.Pool.QueryRow(context.Background(), "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND application_name = $1", appName).Scan(&n)
			p.mu.Lock()
			p.peak.coord.rssKB = max(p.peak.coord.rssKB, cm.rssKB)
			p.peak.coord.hwmKB = max(p.peak.coord.hwmKB, cm.hwmKB)
			p.peak.worker.rssKB = max(p.peak.worker.rssKB, wm.rssKB)
			p.peak.worker.hwmKB = max(p.peak.worker.hwmKB, wm.hwmKB)
			p.peak.conns = max(p.peak.conns, n)
			p.mu.Unlock()
			select {
			case <-p.stop:
				return
			case <-tick.C:
			}
		}
	}()
	return p
}

func (p *peakSampler) finish() sample {
	close(p.stop)
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.peak
}

func loadavg() string {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return "?"
	}
	return strings.TrimSpace(string(b))
}

// ---- drain and timings ----

// waitDrain waits until no job of the schema is waiting or running, bounded by drainBound.
func (c *cluster) waitDrain() {
	c.t.Helper()
	q := "SELECT count(*) FROM jobs WHERE state IN ('QUEUED','RETRYING','RUNNING','CANCEL_REQUESTED')"
	if !sectest.WaitFor(drainBound, func() bool { return c.pg.Count(c.t, q) == 0 }) {
		c.t.Fatalf("drain did not finish within %v: %d jobs still waiting or running; coordinator output tail:\n%s", drainBound, c.pg.Count(c.t, q), c.coordOut())
	}
}

type timings struct {
	firstClaim, drain time.Duration // from the first job's created_at (database clock)
	jobsPerSec        float64
}

func (c *cluster) timings(n int) timings {
	var firstCreated, firstStart, lastFinish time.Time
	err := c.pg.Pool.QueryRow(context.Background(),
		"SELECT (SELECT min(created_at) FROM jobs), (SELECT min(started_at) FROM attempts), (SELECT max(finished_at) FROM attempts)").
		Scan(&firstCreated, &firstStart, &lastFinish)
	if err != nil {
		c.t.Fatalf("timings: %v", err)
	}
	d := lastFinish.Sub(firstCreated)
	return timings{firstClaim: firstStart.Sub(firstCreated), drain: d, jobsPerSec: float64(n) / d.Seconds()}
}

// ---- correctness ----

type attemptRow struct {
	jobID, workerID, state string
	no                     int
	started                time.Time
	finished               *time.Time
}

// checkCorrectness applies the hard pass rules to the stored state of the acknowledged jobs and
// returns the successful (COMPLETED) attempts per worker. Rules: the stored job set is exactly the
// acknowledged set; every job SUCCEEDED; exactly one COMPLETED attempt per job; no attempt RUNNING or PENDING;
// no job still holds a round_robin reservation; attempts of one job never overlap in time; then
// sectest.CheckInvariants (the P4-4e invariant checks).
func (c *cluster) checkCorrectness(ids []string) map[string]int {
	t := c.t
	t.Helper()
	ctx := context.Background()
	acked := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			acked[id] = true
		}
	}

	rows, err := c.pg.Pool.Query(ctx, "SELECT id, state FROM jobs")
	if err != nil {
		t.Fatalf("read jobs: %v", err)
	}
	stored := 0
	notSucceeded := map[string]int{}
	for rows.Next() {
		var id, state string
		if err := rows.Scan(&id, &state); err != nil {
			t.Fatalf("scan job: %v", err)
		}
		stored++
		if !acked[id] {
			t.Errorf("stored job %s (%s) was never acknowledged to a submitter", id, state)
		}
		if state != string(domain.StateSucceeded) {
			notSucceeded[state]++
		}
	}
	rows.Close()
	if stored != len(acked) {
		t.Errorf("%d jobs stored, %d acknowledged", stored, len(acked))
	}
	for s, n := range notSucceeded {
		t.Errorf("%d jobs ended %s, want SUCCEEDED", n, s)
	}
	if n := c.pg.Count(t, "SELECT count(*) FROM jobs WHERE assigned_worker_id IS NOT NULL"); n != 0 {
		t.Errorf("%d jobs still hold a reservation after the drain", n)
	}

	rows, err = c.pg.Pool.Query(ctx, "SELECT job_id, attempt_no, worker_id, state, started_at, finished_at FROM attempts")
	if err != nil {
		t.Fatalf("read attempts: %v", err)
	}
	byJob := map[string][]attemptRow{}
	for rows.Next() {
		var a attemptRow
		if err := rows.Scan(&a.jobID, &a.no, &a.workerID, &a.state, &a.started, &a.finished); err != nil {
			t.Fatalf("scan attempt: %v", err)
		}
		byJob[a.jobID] = append(byJob[a.jobID], a)
	}
	rows.Close()

	perWorker := map[string]int{}
	bad := map[string]int{}
	for id := range acked {
		atts := byJob[id]
		succ := 0
		for _, a := range atts {
			switch a.state {
			case string(domain.AttemptCompleted):
				succ++
				perWorker[a.workerID]++
			case string(domain.AttemptRunning), string(domain.AttemptPending):
				bad["attempt left "+a.state]++
			}
		}
		if succ != 1 {
			bad[fmt.Sprintf("job with %d successful (COMPLETED) attempts", succ)]++
		}
		if overlaps(atts) {
			bad["job claimed twice at the same time (overlapping attempts)"]++
		}
	}
	for what, n := range bad {
		t.Errorf("%d x %s", n, what)
	}

	sectest.CheckInvariants(t, c.reader, ids)
	return perWorker
}

// overlaps reports whether two attempts of one job were active at the same time. An attempt is
// active from started_at until finished_at (unfinished: forever).
func overlaps(atts []attemptRow) bool {
	s := append([]attemptRow(nil), atts...)
	sort.Slice(s, func(i, j int) bool { return s[i].started.Before(s[j].started) })
	for i := 1; i < len(s); i++ {
		prev := s[i-1]
		if prev.finished == nil || s[i].started.Before(*prev.finished) {
			return true
		}
	}
	return false
}

// ---- tests ----

// TestStress_Burst is test-plan 2.2 "Submission Burst & Saturation": 1 coordinator, 3 workers x 4
// slots, 2,000 mixed sleep (20 ms) and echo jobs from 16 concurrent submitters, per policy.
func TestStress_Burst(t *testing.T) {
	const jobs, submitters = 2000, 16
	for _, policy := range []string{"round_robin", "fifo_pull"} {
		t.Run(policy, func(t *testing.T) {
			c := startCluster(t, policy, 3, 4)
			specs := make([]jobSpec, jobs)
			for i := range specs {
				if i%2 == 0 {
					specs[i] = jobSpec{"sleep", `{"duration_ms":20}`}
				} else {
					specs[i] = jobSpec{"echo", fmt.Sprintf(`{"message":"burst-%d"}`, i)}
				}
			}
			before := c.sample()
			peak := c.startPeak()
			st := submitAll(c.url, specs, submitters, 0)
			checkSubmit(t, st)
			c.waitDrain()
			during := peak.finish()
			tm := c.timings(len(st.ids) - st.lost)
			c.checkCorrectness(st.ids)
			time.Sleep(settleAfter)
			after := c.sample()
			c.stop()

			t.Logf("RESULT burst policy=%s jobs=%d submit=%v first_claim=%v drain=%v jobs_per_sec=%.1f 503s=%d",
				policy, jobs, st.elapsed.Round(time.Millisecond), tm.firstClaim.Round(time.Millisecond), tm.drain.Round(time.Millisecond), tm.jobsPerSec, st.n503)
			t.Logf("RESULT burst policy=%s coordinator_kB rss before/peak/after=%d/%d/%d hwm before/peak/after=%d/%d/%d",
				policy, before.coord.rssKB, during.coord.rssKB, after.coord.rssKB, before.coord.hwmKB, during.coord.hwmKB, after.coord.hwmKB)
			t.Logf("RESULT burst policy=%s worker_w01_kB rss before/peak/after=%d/%d/%d hwm before/peak/after=%d/%d/%d",
				policy, before.worker.rssKB, during.worker.rssKB, after.worker.rssKB, before.worker.hwmKB, during.worker.hwmKB, after.worker.hwmKB)
			t.Logf("RESULT burst policy=%s db_conns before/peak/after=%d/%d/%d goroutines=not measurable (no endpoint exposes them)",
				policy, before.conns, during.conns, after.conns)
		})
	}
}

// TestStress_WorkerSaturation is test-plan 2.2 "Worker Saturation Stress": 1 coordinator, 12 worker
// processes with 1 and then 2 slots each, 1,200 sleep (50 ms) jobs in a steady stream of one
// submit every 5 ms (200 per second), per policy. No worker may starve.
func TestStress_WorkerSaturation(t *testing.T) {
	const jobs, nWorkers = 1200, 12
	for _, slots := range []int{1, 2} {
		for _, policy := range []string{"round_robin", "fifo_pull"} {
			t.Run(fmt.Sprintf("slots%d/%s", slots, policy), func(t *testing.T) {
				c := startCluster(t, policy, nWorkers, slots)
				specs := make([]jobSpec, jobs)
				for i := range specs {
					specs[i] = jobSpec{"sleep", `{"duration_ms":50}`}
				}
				st := submitAll(c.url, specs, 4, 5*time.Millisecond)
				checkSubmit(t, st)
				c.waitDrain()
				tm := c.timings(len(st.ids) - st.lost)
				perWorker := c.checkCorrectness(st.ids)
				c.stop()

				counts := make([]int, 0, nWorkers)
				total := 0
				for _, id := range c.ids {
					n := perWorker[id]
					if n == 0 {
						t.Errorf("starvation: worker %s completed no job", id)
					}
					counts = append(counts, n)
					total += n
				}
				sort.Ints(counts)
				lo, hi := counts[0], counts[len(counts)-1]
				med := float64(counts[len(counts)/2-1]+counts[len(counts)/2]) / 2
				ratio := "inf"
				if lo > 0 {
					ratio = fmt.Sprintf("%.2f", float64(hi)/float64(lo))
				}
				t.Logf("RESULT saturation slots=%d policy=%s per_worker min/median/max=%d/%.1f/%d max_over_min=%s busiest_share=%.1f%% drain=%v first_claim=%v jobs_per_sec=%.1f 503s=%d counts=%v",
					slots, policy, lo, med, hi, ratio, 100*float64(hi)/float64(max(total, 1)), tm.drain.Round(time.Millisecond), tm.firstClaim.Round(time.Millisecond), tm.jobsPerSec, st.n503, counts)
			})
		}
	}
}
