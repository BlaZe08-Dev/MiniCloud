package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// ---- HTTP calls s6 adds (s1 to s5 keep their own calls unchanged) ----

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func intervalOf(data []byte) time.Duration {
	var v struct {
		MS int64 `json:"telemetry_interval_ms"`
	}
	_ = json.Unmarshal(data, &v)
	return time.Duration(v.MS) * time.Millisecond
}

// RegisterNode registers a simulated node and returns the interval the coordinator assigns.
func (a *API) RegisterNode(id string, memTotalBytes int64) (time.Duration, error) {
	code, data, _, err := a.do("POST", "/v1/nodes/register", map[string]any{
		"node_id": id, "display_name": "", "contract_version": 1, "agent_version": "mcbench",
		"hardware": map[string]any{"os": "linux", "arch": "amd64", "memory_total_bytes": memTotalBytes},
	})
	if err != nil {
		return 0, err
	}
	if code != http.StatusOK {
		return 0, fmt.Errorf("register node: HTTP %d: %.200s", code, data)
	}
	return intervalOf(data), nil
}

// PostTelemetry sends one report and returns the interval in the reply.
func (a *API) PostTelemetry(id, session string, seq int64, availBytes int64) (time.Duration, error) {
	code, data, _, err := a.do("POST", "/v1/nodes/"+id+"/telemetry", map[string]any{
		"contract_version": 1, "session_id": session, "seq": seq, "sample_age_ms": 0, "memory_available_bytes": availBytes,
	})
	if err != nil {
		return 0, err
	}
	if code != http.StatusOK {
		return 0, fmt.Errorf("telemetry: HTTP %d: %.200s", code, data)
	}
	return intervalOf(data), nil
}

// RegisterNodeWorker registers a simulated worker on a node with checks_resources true.
func (a *API) RegisterNodeWorker(id, nodeID string, slots int) error {
	code, data, _, err := a.do("POST", "/v1/workers/register", map[string]any{
		"id": id, "version": "mcbench", "total_slots": slots, "available_slots": slots,
		"supported_tasks": []string{"echo", "sleep", "sha256_loop"}, "executes_concurrently": true,
		"node_id": nodeID, "checks_resources": true,
	})
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		return fmt.Errorf("register worker: HTTP %d: %.200s", code, data)
	}
	return nil
}

// SubmitDemand posts a job, with requirements.memory_mb when memMB > 0, and returns its id and the
// unplaceable reason of the reply ("" when holdable).
func (a *API) SubmitDemand(task string, payload any, memMB int64) (string, string, error) {
	body := map[string]any{"task_type": task, "payload": payload}
	if memMB > 0 {
		body["requirements"] = map[string]any{"memory_mb": memMB}
	}
	code, data, _, err := a.do("POST", "/v1/jobs", body)
	if err != nil {
		return "", "", err
	}
	if code != http.StatusCreated {
		return "", "", fmt.Errorf("submit: HTTP %d: %.200s", code, data)
	}
	v, err := parseJobView(data)
	return v.ID, v.Unplaceable.Reason, err
}

// JobView is the part of the job view s6 reads.
type JobView struct {
	ID          string    `json:"id"`
	State       string    `json:"state"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Unplaceable struct {
		Reason string `json:"reason"`
	} `json:"unplaceable"`
}

func parseJobView(data []byte) (JobView, error) {
	var v JobView
	if err := json.Unmarshal(data, &v); err != nil || v.ID == "" {
		return v, fmt.Errorf("bad job view")
	}
	return v, nil
}

// Job reads GET /v1/jobs/{id}.
func (a *API) Job(id string) (JobView, error) {
	code, data, _, err := a.do("GET", "/v1/jobs/"+id, nil)
	if err != nil {
		return JobView{}, err
	}
	if code != http.StatusOK {
		return JobView{}, fmt.Errorf("get job: HTTP %d", code)
	}
	return parseJobView(data)
}

// Cancel requests cancellation of a job (best effort; used for leftovers at the end of a script).
func (a *API) Cancel(id string) {
	_, _, _, _ = a.do("POST", "/v1/jobs/"+id+"/cancel", map[string]any{})
}

// S6Assignment is a claimed job with the placement members of the assignment.
type S6Assignment struct {
	Assignment
	Requirements *struct {
		MemoryMB *int64 `json:"memory_mb"`
	} `json:"requirements"`
	ResourceCheck *struct {
		MemoryReserveMB     int64 `json:"memory_reserve_mb"`
		TelemetryIntervalMS int64 `json:"telemetry_interval_ms"`
	} `json:"resource_check"`
}

// PollFull calls PollWork once and keeps the placement members; nil on 204.
func (a *API) PollFull(workerID string) (*S6Assignment, error) {
	code, data, _, err := a.do("POST", "/v1/workers/"+workerID+"/poll", nil)
	if err != nil {
		return nil, err
	}
	switch code {
	case http.StatusNoContent:
		return nil, nil
	case http.StatusOK:
		var v struct {
			Assignment S6Assignment `json:"assignment"`
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return nil, err
		}
		return &v.Assignment, nil
	}
	return nil, fmt.Errorf("poll: HTTP %d: %.200s", code, strings.TrimSpace(string(data)))
}

// Decline declines an attempt and returns the job state in the reply (FAILED: the decline cap).
func (a *API) Decline(workerID string, as *Assignment, reason domain.DeclineReason) (string, error) {
	code, data, _, err := a.do("POST", "/v1/jobs/"+as.JobID+"/attempts/"+as.AttemptID+"/decline",
		map[string]any{"lease_token": as.LeaseToken, "worker_id": workerID, "reason": string(reason)})
	if err != nil {
		return "", err
	}
	if code != http.StatusOK {
		return "", fmt.Errorf("decline: HTTP %d: %.200s", code, data)
	}
	v, err := parseJobView(data)
	return v.State, err
}

func (a *API) heartbeatSlots(workerID string, slots int) {
	_, _, _, _ = a.do("POST", "/v1/workers/"+workerID+"/heartbeat", map[string]any{"available_slots": slots})
}

// NodeMemTotal reads memory_total_bytes of a node (the real-worker run).
func (a *API) NodeMemTotal(id string) (int64, error) {
	code, data, _, err := a.do("GET", "/v1/nodes/"+id, nil)
	if err != nil {
		return 0, err
	}
	if code != http.StatusOK {
		return 0, fmt.Errorf("get node: HTTP %d", code)
	}
	var v struct {
		Hardware *struct {
			MemoryTotalBytes *int64 `json:"memory_total_bytes"`
		} `json:"hardware"`
	}
	if err := json.Unmarshal(data, &v); err != nil || v.Hardware == nil || v.Hardware.MemoryTotalBytes == nil {
		return 0, fmt.Errorf("node %s reports no memory total", id)
	}
	return *v.Hardware.MemoryTotalBytes, nil
}

// ---- the simulated run ----

// s6Assign is one assignment as the simulated worker received and handled it.
type s6Assign struct {
	JobID     string  `json:"job_id"`
	AttemptID string  `json:"attempt_id"`
	Node      int     `json:"node"`
	AtMS      float64 `json:"at_ms"`
	DemandMB  int64   `json:"demand_mb"`
	LiveMB    int64   `json:"live_mb,omitempty"`
	RecentMB  int64   `json:"recent_mb,omitempty"`
	Declined  bool    `json:"declined"`
	Reason    string  `json:"reason,omitempty"`
	CapFail   bool    `json:"cap_failure,omitempty"`
	Err       string  `json:"error,omitempty"`
}

type s6Job struct {
	ID       string  `json:"id"`
	DemandMB int64   `json:"demand_mb"`
	AtMS     float64 `json:"submitted_at_ms"`
	NeverFit bool    `json:"never_fit,omitempty"`
	Marked   string  `json:"unplaceable_at_submit,omitempty"`
}

type simNode struct {
	idx     int
	id      string
	worker  string
	held    *heldSet
	mu      sync.Mutex
	samples []S6Sample
}

// simRun is one script (or the unplaceable run) against the coordinator.
type simRun struct {
	a     *API
	cfg   S6Config
	sc    Script
	slots int
	start time.Time
	nodes []*simNode
	stop  chan struct{}
	wg    sync.WaitGroup // node loops
	hold  sync.WaitGroup // held assignments

	mu      sync.Mutex
	assigns []s6Assign
	errs    []string
}

func (r *simRun) since(t time.Time) float64 { return ms(t.Sub(r.start)) }

// wait sleeps d or until the run stops; false when stopped.
func (r *simRun) wait(d time.Duration) bool {
	select {
	case <-r.stop:
		return false
	case <-time.After(d):
		return true
	}
}

func (r *simRun) fail(format string, args ...any) {
	r.mu.Lock()
	if len(r.errs) < 50 {
		r.errs = append(r.errs, fmt.Sprintf(format, args...))
	}
	r.mu.Unlock()
}

// telemetry posts the script's value for report k at k intervals and records it.
func (r *simRun) telemetry(n *simNode) {
	defer r.wg.Done()
	session := newUUID()
	for k := 0; r.sc.Posts(n.idx, k); k++ {
		if left := r.start.Add(time.Duration(k) * r.cfg.Interval).Sub(r.a.Now()); left > 0 && !r.wait(left) {
			return
		}
		select {
		case <-r.stop:
			return
		default:
		}
		r.postSample(n, session, k)
	}
}

// postSample sends report k of node n and records the sample as posted.
func (r *simRun) postSample(n *simNode, session string, k int) {
	now := r.a.Now()
	at := now.Sub(r.start)
	s := S6Sample{K: k, AtMS: ms(at), Posted: r.sc.Telemetry(n.idx, k), Live: r.sc.Live(n.idx, at)}
	s.RecentMB, s.ReservedMB = n.held.Snapshot(now, r.cfg.Interval)
	s.Verdict = Verdict(s, r.cfg.NodeMemMB, r.cfg.ReserveMB(), r.cfg.RefMB)
	if iv, err := r.a.PostTelemetry(n.id, session, int64(k+1), s.Posted); err != nil {
		r.fail("node %d report %d: %v", n.idx, k, err)
		return
	} else if iv != r.cfg.Interval {
		r.fail("node %d: coordinator assigned %v, not -node-interval %v", n.idx, iv, r.cfg.Interval)
	}
	n.mu.Lock()
	n.samples = append(n.samples, s)
	n.mu.Unlock()
}

func (r *simRun) heartbeat(n *simNode) {
	defer r.wg.Done()
	for r.wait(time.Second) {
		r.a.heartbeatSlots(n.worker, r.slots)
	}
}

func (r *simRun) poll(n *simNode) {
	defer r.wg.Done()
	for {
		select {
		case <-r.stop:
			return
		default:
		}
		as, err := r.a.PollFull(n.worker)
		if err != nil {
			r.fail("poll %s: %v", n.worker, err)
		}
		if as == nil {
			if !r.wait(20 * time.Millisecond) {
				return
			}
			continue
		}
		r.handle(n, as)
	}
}

// handle is the simulated worker's reaction to one assignment: for a demand job the final check
// with the domain function on the live scripted value, then a decline or a hold; a zero-demand job is
// held. A held job is reported after -job-ms; a declined one never is.
func (r *simRun) handle(n *simNode, as *S6Assignment) {
	recv := r.a.Now()
	rec := s6Assign{JobID: as.JobID, AttemptID: as.AttemptID, Node: n.idx, AtMS: r.since(recv)}
	if as.Requirements != nil && as.Requirements.MemoryMB != nil {
		rec.DemandMB = *as.Requirements.MemoryMB
		var ok bool
		var reason domain.DeclineReason
		if rc := as.ResourceCheck; rc == nil || rc.TelemetryIntervalMS <= 0 {
			reason = domain.DeclineProbeUnknown // the worker fails closed the same way
		} else {
			live := r.sc.Live(n.idx, recv.Sub(r.start))
			rec.LiveMB = domain.FloorMiB(live)
			ok, reason, rec.RecentMB = n.held.Check(as.AttemptID, recv, &live, rc.MemoryReserveMB,
				time.Duration(rc.TelemetryIntervalMS)*time.Millisecond, rec.DemandMB)
		}
		if !ok {
			rec.Declined, rec.Reason = true, string(reason)
			state, err := r.a.Decline(n.worker, &as.Assignment, reason)
			if err != nil {
				rec.Err = err.Error()
			}
			rec.CapFail = state == "FAILED"
			r.record(rec)
			return
		}
	}
	r.record(rec)
	r.hold.Add(1)
	go func() {
		defer r.hold.Done()
		if r.cfg.JobMs > 0 {
			time.Sleep(time.Duration(r.cfg.JobMs) * time.Millisecond)
		}
		if err := r.a.Report(n.worker, &as.Assignment); err != nil {
			r.fail("report %s: %v", as.JobID, err)
		}
		n.held.Release(as.AttemptID)
	}()
}

func (r *simRun) record(a s6Assign) {
	r.mu.Lock()
	r.assigns = append(r.assigns, a)
	r.mu.Unlock()
}

// s6Script is everything one script (or the unplaceable run) produced.
type s6Script struct {
	ID          int
	Name        string
	Nodes       []*simNode
	Jobs        []s6Job
	Assigns     []s6Assign
	Errs        []string
	DurationMS  float64
	Leftover    int
	WorkerNodes map[string]int
}

// runSim registers fresh nodes (the same worker ids re-registered onto them), starts the loops,
// submits one demand and one control job every 1/rate seconds for the script duration (the
// unplaceable run first submits the never-fit jobs and runs until they ended), drains, cancels what
// is left and stops.
func runSim(a *API, cfg S6Config, sc Script, workers []string, slots int, unplaceable bool) (*s6Script, error) {
	r := &simRun{a: a, cfg: cfg, sc: sc, slots: slots, stop: make(chan struct{})}
	out := &s6Script{ID: sc.ID, WorkerNodes: map[string]int{}}
	for i := 0; i < cfg.Nodes; i++ {
		n := &simNode{idx: i, id: newUUID(), worker: workers[i], held: newHeldSet()}
		iv, err := a.RegisterNode(n.id, cfg.NodeMemMB*domain.MiB)
		if err != nil {
			return nil, err
		}
		if iv != cfg.Interval {
			return nil, fmt.Errorf("coordinator assigns %v, not -node-interval %v", iv, cfg.Interval)
		}
		if err := a.RegisterNodeWorker(n.worker, n.id, slots); err != nil {
			return nil, err
		}
		r.nodes = append(r.nodes, n)
		out.WorkerNodes[n.worker] = i
	}
	r.start = a.Now()
	for _, n := range r.nodes {
		r.wg.Add(3)
		go r.telemetry(n)
		go r.heartbeat(n)
		go r.poll(n)
	}
	sleepPayload := map[string]any{"duration_ms": cfg.JobMs}
	var jobs []s6Job
	submit := func(memMB int64, neverFit bool) {
		id, marked, err := a.SubmitDemand("sleep", sleepPayload, memMB)
		if err != nil {
			r.fail("submit: %v", err)
			return
		}
		jobs = append(jobs, s6Job{ID: id, DemandMB: memMB, AtMS: r.since(a.Now()), NeverFit: neverFit, Marked: marked})
	}
	var neverFit []string
	if unplaceable {
		for i := 0; i < cfg.NeverFit; i++ {
			submit(cfg.UsableMB()+1, true) // above every node's usable memory
			neverFit = append(neverFit, jobs[len(jobs)-1].ID)
		}
	}
	every := time.Duration(float64(time.Second) / cfg.SubmitRate)
	deadline := cfg.ScriptDuration
	if unplaceable {
		deadline = cfg.UnplaceableTimeout + 3*time.Minute
	}
	for i := 0; ; i++ {
		at := time.Duration(i) * every
		if at >= deadline || (unplaceable && i%int(max(1, cfg.SubmitRate)) == 0 && allTerminal(a, neverFit)) {
			break
		}
		if left := r.start.Add(at).Sub(a.Now()); left > 0 {
			time.Sleep(left)
		}
		submit(cfg.JobMB, false)
		submit(0, false)
	}
	// Drain: what was placed finishes; what cannot be placed (script 5 after its telemetry stopped)
	// is cancelled after the drain limit.
	drainEnd := a.Now().Add(max(3*cfg.Interval, 10*time.Second) + time.Duration(cfg.JobMs)*time.Millisecond)
	var ids []string
	for _, j := range jobs {
		ids = append(ids, j.ID)
	}
	for !allTerminal(a, ids) && a.Now().Before(drainEnd) {
		time.Sleep(200 * time.Millisecond)
	}
	for _, id := range ids {
		if v, err := a.Job(id); err == nil && !isTerminal(v.State) {
			a.Cancel(id)
			out.Leftover++
		}
	}
	if out.Leftover > 0 {
		time.Sleep(time.Second) // let a cancelled job's held attempt report
	}
	out.DurationMS = r.since(a.Now())
	close(r.stop)
	r.wg.Wait()
	r.hold.Wait()
	out.Nodes, out.Jobs, out.Assigns, out.Errs = r.nodes, jobs, r.assigns, r.errs
	return out, nil
}

func allTerminal(a *API, ids []string) bool {
	for _, id := range ids {
		if v, err := a.Job(id); err != nil || !isTerminal(v.State) {
			return false
		}
	}
	return true
}

// jobTimes reads, per job, the job view and its attempts: time to placement (first attempt
// started_at minus created_at, both stamped by the coordinator) and the demand spans per node.
type jobTimes struct {
	ttpDemand, ttpDemandWarm, ttpControl, ttpControlWarm []float64
	spans                                                []S6Span
	claims                                               []claim
	first, last                                          time.Time
	failed                                               int
	views                                                map[string]JobView
	declinedAttempts                                     int
}

type claim struct {
	jobID, attemptID, worker string
	at                       time.Time
}

func collectJobs(a *API, jobs []s6Job, workerNode map[string]int, warmMS float64) (*jobTimes, error) {
	jt := &jobTimes{views: map[string]JobView{}}
	for _, j := range jobs {
		v, err := a.Job(j.ID)
		if err != nil {
			return nil, err
		}
		jt.views[j.ID] = v
		if v.State == "FAILED" {
			jt.failed++
		}
		at, _, err := a.Attempts(j.ID)
		if err != nil {
			return nil, err
		}
		if jt.first.IsZero() || v.CreatedAt.Before(jt.first) {
			jt.first = v.CreatedAt
		}
		if len(at) > 0 {
			ttp := ms(at[0].StartedAt.Sub(v.CreatedAt))
			warm := j.AtMS < warmMS
			switch {
			case j.DemandMB > 0 && warm:
				jt.ttpDemandWarm = append(jt.ttpDemandWarm, ttp)
			case j.DemandMB > 0:
				jt.ttpDemand = append(jt.ttpDemand, ttp)
			case warm:
				jt.ttpControlWarm = append(jt.ttpControlWarm, ttp)
			default:
				jt.ttpControl = append(jt.ttpControl, ttp)
			}
		}
		for _, x := range at {
			if x.State == "DECLINED" {
				jt.declinedAttempts++
			}
			end := v.UpdatedAt
			if x.FinishedAt != nil {
				end = *x.FinishedAt
			}
			if end.After(jt.last) {
				jt.last = end
			}
			if j.DemandMB <= 0 || j.NeverFit {
				continue
			}
			jt.claims = append(jt.claims, claim{j.ID, x.ID, x.WorkerID, x.StartedAt})
			if node, ok := workerNode[x.WorkerID]; ok {
				jt.spans = append(jt.spans, S6Span{Node: node, DemandMB: j.DemandMB, From: x.StartedAt, To: end})
			}
		}
	}
	return jt, nil
}

func pctNote(name string, v []float64) string {
	if len(v) == 0 {
		return name + ": N=0"
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return fmt.Sprintf("%s: N=%d p50 %.1f p95 %.1f p99 %.1f max %.1f ms (nearest rank)", name, len(s), Percentile(s, 50), Percentile(s, 95), Percentile(s, 99), s[len(s)-1])
}

// analyseScript turns one script's records into series, notes, the signal numbers and the raw record.
func analyseScript(a *API, cfg S6Config, out *s6Script, label string) ([]Series, []string, S6ScriptStats, map[string]any, error) {
	warmMS := ms(cfg.Interval)
	st := S6ScriptStats{}
	pre := "s6_" + label + "_"
	var notes []string
	var flipRates []float64
	byNode := make([][]S6Sample, len(out.Nodes))
	for i, n := range out.Nodes {
		byNode[i] = n.samples
		f, span := CountFlips(n.samples, warmMS)
		st.Flips += f
		rate := 0.0
		if span > 0 {
			rate = float64(f) / (span / 60000)
		}
		flipRates = append(flipRates, rate)
		notes = append(notes, fmt.Sprintf("%s node %d: %d reports, %d verdict flips over %.1f s of kept reports.", label, i, len(n.samples), f, span/1000))
	}
	jt, err := collectJobs(a, out.Jobs, out.WorkerNodes, warmMS)
	if err != nil {
		return nil, nil, st, nil, err
	}
	// Placements: the coordinator's demand claims in claim order, each matched to the harness record
	// of the same attempt for its receive time (the eligible set is looked up then).
	recv := map[string]s6Assign{}
	for _, x := range out.Assigns {
		recv[x.AttemptID] = x
	}
	var pl []S6Placement
	var claimedAt []time.Time
	unmatched := 0
	for _, c := range jt.claims {
		x, ok := recv[c.attemptID]
		if !ok {
			unmatched++
			continue
		}
		pl = append(pl, S6Placement{Node: x.Node, AtMS: x.AtMS, Eligible: EligibleAt(byNode, x.AtMS)})
		claimedAt = append(claimedAt, c.at)
	}
	pl = sortedPlacements(pl, claimedAt)
	st.Pairs, st.Switches, st.Attributed = CountSwitches(pl, warmMS)
	byReason := map[string]int{}
	for _, x := range out.Assigns {
		if x.DemandMB <= 0 || x.AtMS < warmMS {
			continue
		}
		st.Claims++
		if x.Declined {
			st.Declines++
			byReason[x.Reason]++
		}
		if x.CapFail {
			st.CapFails++
		}
	}
	if out.ID == 5 {
		// Declines while the last sample is still fresh: from the stop of a node's reports to 3 intervals later.
		sc, inWindow := Script{ID: 5, Cfg: cfg}, 0
		for _, x := range out.Assigns {
			if at := ms(sc.StepAt(x.Node)); x.Declined && x.AtMS >= at && x.AtMS < at+3*ms(cfg.Interval) {
				inWindow++
			}
		}
		notes = append(notes, fmt.Sprintf("%s: %d declines between a node's last report and 3 intervals later (the sample still fresh), of %d declines.", label, inWindow, st.Declines))
	}
	usable := make([]int64, cfg.Nodes)
	for i := range usable {
		usable[i] = cfg.UsableMB()
	}
	bw, bk := BalanceSpread(jt.spans, cfg.Nodes, usable, jt.first.Add(balanceStep/2), jt.last, balanceStep, cfg.Interval)
	rotation := "every placement pair whose eligible set did not change is counted as rotation"
	if cfg.Nodes == 1 {
		rotation = "one node: no rotation is possible"
	}
	notes = append(notes,
		fmt.Sprintf("%s: %d demand claims after warm-up, %d declines (memory %d, probe_unknown %d), %d cap failures (decline reply FAILED), %d jobs FAILED in all, %d leftover jobs cancelled at the end, run %.1f s.",
			label, st.Claims, st.Declines, byReason["memory"], byReason["probe_unknown"], st.CapFails, jt.failed, out.Leftover, out.DurationMS/1000),
		fmt.Sprintf("%s placement switches: %d raw over %d consecutive demand placements; %d coincide with a change of the harness-computed eligible set, %d do not (%s); %d coordinator claims had no harness record.",
			label, st.Switches, st.Pairs, st.Attributed, st.Switches-st.Attributed, rotation, unmatched),
		pctNote(label+" time to placement, demand", jt.ttpDemand), pctNote(label+" time to placement, control", jt.ttpControl))
	for _, e := range out.Errs {
		notes = append(notes, label+" error: "+e)
	}
	series := []Series{
		NewSeries(pre+"verdict_flips_per_node_per_min", "flips/min", "one value per node; harness computation of rules 4 and 5 for -ref-mb with domain.MemoryFits on the telemetry as posted", nil, flipRates),
		NewSeries(pre+"time_to_placement_demand", "ms", "first attempt started_at minus job created_at (coordinator clock)", jt.ttpDemandWarm, jt.ttpDemand),
		NewSeries(pre+"time_to_placement_control", "ms", "first attempt started_at minus job created_at (coordinator clock)", jt.ttpControlWarm, jt.ttpControl),
		NewSeries(pre+"balance_spread", "ratio", "every 100 ms: max minus min across nodes of reserved / (FloorMiB(total) - reserve), from attempt spans (coordinator clock)", bw, bk),
	}
	raw := map[string]any{"stats": st, "samples": byNode, "assignments": out.Assigns, "jobs": out.Jobs,
		"placements": pl, "declines_by_reason": byReason, "leftover_cancelled": out.Leftover}
	return series, notes, st, raw, nil
}

// balanceStep is the balance sampling step. It is fine and offset by half a step from the first
// submit, so samples do not line up with the submit cadence (whole intervals sampled only the gaps
// between short sha256_loop jobs in a dry run).
const balanceStep = 100 * time.Millisecond

// RunS6 runs the selected scripts, then the unplaceable run when -never-fit > 0.
func RunS6(a *API, p Params) ([]Series, []string, error) {
	cfg := p.S6
	var workers []string
	for i := 1; i <= cfg.Nodes; i++ {
		workers = append(workers, fmt.Sprintf("%s-s6w%d", p.RunID, i))
	}
	// Enough slots that slots never limit: every job of 2 x job-ms at the submit rate on one worker.
	slots := min(int(2*cfg.SubmitRate*float64(cfg.JobMs)/1000)+4, 1024)
	var series []Series
	notes := []string{
		"Simulation: the nodes and workers are played by mcbench over HTTP; the coordinator is the real binary. Left out: the real probe (MemAvailable), the real worker Agent bookkeeping (the simulated recent sum re-implements ownRecent: other held attempts received within one interval), real process memory (a held job does not lower the scripted value). The -real run is the check on that.",
		fmt.Sprintf("Scripts: node total %d MiB, reserve %d MiB, usable %d MiB, base %d MiB (3/4 of total), script-2 noise amplitude %d MiB (half the reserve), script-3 centre %d MiB (reserve + job) and amplitude %d MiB, noise step %v, node phase %d steps, seed %d. Telemetry report k carries the script at k intervals; the worker check reads the script at the receive time, so the coordinator's sample is up to one interval behind.",
			cfg.NodeMemMB, cfg.ReserveMB(), cfg.UsableMB(), Script{Cfg: cfg}.BaseMB(), Script{Cfg: cfg}.NoiseAmpMB(), cfg.ReserveMB()+cfg.JobMB, cfg.EdgeAmpMB, cfg.Interval/2, noisePhase, cfg.Seed),
		fmt.Sprintf("Warm-up: the first interval (%v) of each script: its reports, claims and submitted jobs are recorded and excluded.", cfg.Interval),
		"Verdict flips are the harness's computation of rules 4 and 5 (domain.MemoryFits and the static test) on the telemetry as posted, the reserve and what the harness itself held on the node; they are not an observation of the coordinator's internal verdict.",
		fmt.Sprintf("%d simulated workers, %d slots each.", cfg.Nodes, slots),
		"Not measured (the API does not show them): cool-down hits (rule 6 refusals); assignment pass duration under backlog; demand claim wait on the node lock; sweeper unplaceable-check duration.",
	}
	stats := map[int]S6ScriptStats{}
	for _, id := range cfg.Scripts() {
		label := fmt.Sprintf("script%d", id)
		out, err := runSim(a, cfg, Script{ID: id, Cfg: cfg}, workers, slots, false)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", label, err)
		}
		s, n, st, raw, err := analyseScript(a, cfg, out, label)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", label, err)
		}
		st.Script = id
		stats[id] = st
		series, notes = append(series, s...), append(notes, n...)
		p.Raw[label] = raw
	}
	if cfg.NeverFit > 0 {
		s, n, err := runUnplaceable(a, cfg, workers, slots, p.Raw)
		if err != nil {
			return nil, nil, fmt.Errorf("unplaceable run: %w", err)
		}
		series, notes = append(series, s...), append(notes, n...)
	}
	lines, verdict := ComputeSignals(stats)
	p.Raw["signals"] = map[string]any{"lines": lines, "verdict": verdict, "stats": stats}
	notes = append(notes, lines...)
	notes = append(notes, "Signals verdict: "+verdict)
	return series, notes, nil
}

// runUnplaceable submits -never-fit jobs (demand above every node) at the head of the type, then
// normal demand and control jobs, on quiet nodes, until the never-fit jobs ended.
func runUnplaceable(a *API, cfg S6Config, workers []string, slots int, raw map[string]any) ([]Series, []string, error) {
	out, err := runSim(a, cfg, Script{ID: 1, Cfg: cfg}, workers, slots, true)
	if err != nil {
		return nil, nil, err
	}
	jt, err := collectJobs(a, out.Jobs, out.WorkerNodes, ms(cfg.Interval))
	if err != nil {
		return nil, nil, err
	}
	var toFail []float64
	marked, failedUnplaceable := 0, 0
	for _, j := range out.Jobs {
		if !j.NeverFit {
			continue
		}
		if j.Marked == "memory" {
			marked++
		}
		v := jt.views[j.ID]
		if v.State == "FAILED" && v.Unplaceable.Reason != "" {
			failedUnplaceable++
			toFail = append(toFail, ms(v.UpdatedAt.Sub(v.CreatedAt)))
		}
	}
	raw["unplaceable"] = map[string]any{"jobs": out.Jobs, "assignments": out.Assigns, "leftover_cancelled": out.Leftover}
	notes := []string{
		fmt.Sprintf("unplaceable run: %d never-fit jobs of %d MiB (usable %d MiB); %d marked unplaceable with reason memory at submit (static filter); %d FAILED with an unplaceable reason; %d claims of never-fit jobs (expected 0); timeout %v; run %.1f s; %d leftover jobs cancelled.",
			cfg.NeverFit, cfg.UsableMB()+1, cfg.UsableMB(), marked, failedUnplaceable, neverFitClaims(out), cfg.UnplaceableTimeout, out.DurationMS/1000, out.Leftover),
		pctNote("unplaceable run: time to placement of normal demand jobs behind the never-fit head", jt.ttpDemand),
	}
	for _, e := range out.Errs {
		notes = append(notes, "unplaceable run error: "+e)
	}
	return []Series{
		NewSeries("s6_unplaceable_submit_to_failed", "ms", "never-fit job: updated_at at FAILED minus created_at (coordinator clock)", nil, toFail),
		NewSeries("s6_unplaceable_time_to_placement_demand", "ms", "normal demand jobs submitted after the never-fit head", jt.ttpDemandWarm, jt.ttpDemand),
	}, notes, nil
}

func neverFitClaims(out *s6Script) int {
	nf := map[string]bool{}
	for _, j := range out.Jobs {
		if j.NeverFit {
			nf[j.ID] = true
		}
	}
	n := 0
	for _, x := range out.Assigns {
		if nf[x.JobID] {
			n++
		}
	}
	return n
}

// RunS6Real is the real-worker run: real workers with node reporting on (the real MemAvailable and
// the real Agent check), sha256_loop demand and control jobs at the submit rate for one script
// duration. No scripts and no signals.
func RunS6Real(a *API, p Params) ([]Series, []string, error) {
	cfg := p.S6
	ids, err := readNodeIDs(p.NodeDirs, a)
	if err != nil {
		return nil, nil, err
	}
	workerNode := map[string]int{}
	usable := make([]int64, len(ids))
	head := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: cfg.ReserveMinMB, ReservePercent: cfg.ReservePct}
	for i, id := range ids {
		workerNode[fmt.Sprintf("%s-w%d", p.RunID, i+1)] = i
		total, err := a.NodeMemTotal(id)
		if err != nil {
			return nil, nil, err
		}
		usable[i] = domain.FloorMiB(total) - head.ReserveMB(total)
	}
	payload := map[string]any{"iterations": p.Iterations, "input": "mcbench"}
	start := a.Now()
	every := time.Duration(float64(time.Second) / cfg.SubmitRate)
	var jobs []s6Job
	var subErr []string
	for i := 0; time.Duration(i)*every < cfg.ScriptDuration; i++ {
		if left := start.Add(time.Duration(i) * every).Sub(a.Now()); left > 0 {
			time.Sleep(left)
		}
		for _, mem := range []int64{cfg.JobMB, 0} {
			id, _, err := a.SubmitDemand("sha256_loop", payload, mem)
			if err != nil {
				subErr = append(subErr, err.Error())
				continue
			}
			jobs = append(jobs, s6Job{ID: id, DemandMB: mem, AtMS: ms(a.Now().Sub(start))})
		}
	}
	var all []string
	for _, j := range jobs {
		all = append(all, j.ID)
	}
	leftover := 0
	if _, _, err := a.WaitAll(all, 5*time.Minute); err != nil {
		for _, id := range all {
			if v, e := a.Job(id); e == nil && !isTerminal(v.State) {
				a.Cancel(id)
				leftover++
			}
		}
	}
	jt, err := collectJobs(a, jobs, workerNode, ms(cfg.Interval))
	if err != nil {
		return nil, nil, err
	}
	bw, bk := BalanceSpread(jt.spans, len(ids), usable, jt.first.Add(balanceStep/2), jt.last, balanceStep, cfg.Interval)
	p.Raw["real"] = map[string]any{"jobs": jobs, "node_ids": ids, "usable_mb": usable}
	notes := []string{
		fmt.Sprintf("real-worker run: %d workers with node reporting on (the real MemAvailable, the real worker check), sha256_loop iterations %d, %d demand (%d MiB) and control jobs submitted at %.2f/s each for %v; %d DECLINED attempts in all; %d jobs FAILED; %d leftover jobs cancelled; %d submit errors.",
			len(ids), p.Iterations, len(jobs), cfg.JobMB, cfg.SubmitRate, cfg.ScriptDuration, jt.declinedAttempts, jt.failed, leftover, len(subErr)),
		"Not measured in the real-worker run: declines by reason (the attempts view does not carry the decline reason; only the DECLINED count is shown). All workers share one machine's MemAvailable.",
		pctNote("real time to placement, demand", jt.ttpDemand), pctNote("real time to placement, control", jt.ttpControl),
	}
	return []Series{
		NewSeries("s6_real_time_to_placement_demand", "ms", "first attempt started_at minus job created_at", jt.ttpDemandWarm, jt.ttpDemand),
		NewSeries("s6_real_time_to_placement_control", "ms", "first attempt started_at minus job created_at", jt.ttpControlWarm, jt.ttpControl),
		NewSeries("s6_real_balance_spread", "ratio", "every 100 ms: max minus min across nodes of reserved / (FloorMiB(total) - reserve), from attempt spans (coordinator clock)", bw, bk),
	}, notes, nil
}
