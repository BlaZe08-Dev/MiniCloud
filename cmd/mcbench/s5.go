package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CheckS5Flags refuses an s5 run whose poll interval cannot resolve the report interval
// (-poll must be at most -node-interval/10) or whose other flags are unusable.
func CheckS5Flags(nodeInterval, poll, duration time.Duration, load string, loadRate float64) error {
	if nodeInterval <= 0 {
		return fmt.Errorf("s5 needs -node-interval (positive, no default)")
	}
	if poll <= 0 || poll > nodeInterval/10 {
		return fmt.Errorf("-poll %v must be positive and at most -node-interval/10 (%v)", poll, nodeInterval/10)
	}
	if duration < 3*nodeInterval {
		return fmt.Errorf("-duration %v is shorter than 3 report intervals (%v)", duration, 3*nodeInterval)
	}
	switch load {
	case "none":
	case "jobs":
		if loadRate <= 0 {
			return fmt.Errorf("-load jobs needs -load-rate > 0")
		}
	default:
		return fmt.Errorf("-load must be none or jobs")
	}
	return nil
}

// Report is one distinct telemetry report as seen by the harness.
type Report struct {
	ReceivedAt  time.Time `json:"received_at"`
	SampleAgeMS float64   `json:"sample_age_ms"`
	Discarded   bool      `json:"warmup_discarded"`
}

// NodeTrack turns repeated reads of one node's latest sample into distinct reports and gaps.
// The first report is warm-up: it and the gap that ends at the second report are discarded.
type NodeTrack struct {
	Reports     []Report
	Gaps        []float64 // ms between consecutive distinct received_at, warm-up gap excluded
	WarmGaps    []float64
	NoTelemetry int // polls that saw no telemetry yet
	Backwards   int // polls whose received_at was older than the newest seen (not counted as a report)
}

// Observe records one poll. received nil means the node had no telemetry. The sample age is
// received_at minus sampled_at, both stamped by the database (the view has no sample_age_ms field).
func (n *NodeTrack) Observe(received, sampled *time.Time) {
	if received == nil || sampled == nil {
		n.NoTelemetry++
		return
	}
	var last *Report
	if len(n.Reports) > 0 {
		last = &n.Reports[len(n.Reports)-1]
	}
	if last != nil {
		if received.Equal(last.ReceivedAt) {
			return // same report read again
		}
		if received.Before(last.ReceivedAt) {
			n.Backwards++
			return
		}
	}
	r := Report{ReceivedAt: *received, SampleAgeMS: ms(received.Sub(*sampled)), Discarded: last == nil}
	if last != nil {
		gap := ms(received.Sub(last.ReceivedAt))
		if len(n.Reports) == 1 {
			n.WarmGaps = append(n.WarmGaps, gap)
		} else {
			n.Gaps = append(n.Gaps, gap)
		}
	}
	n.Reports = append(n.Reports, r)
}

func (n *NodeTrack) ages() (warm, kept []float64) {
	for _, r := range n.Reports {
		if r.Discarded {
			warm = append(warm, r.SampleAgeMS)
		} else {
			kept = append(kept, r.SampleAgeMS)
		}
	}
	return
}

// S5Series builds the pooled and per-node series from the tracks, in node order.
func S5Series(ids []string, tracks map[string]*NodeTrack) []Series {
	var pg, pgw, pa, paw []float64
	var per []Series
	for _, id := range ids {
		t := tracks[id]
		aw, ak := t.ages()
		pg, pgw, pa, paw = append(pg, t.Gaps...), append(pgw, t.WarmGaps...), append(pa, ak...), append(paw, aw...)
		per = append(per,
			NewSeries("s5_gap_node_"+shortID(id), "ms", "gap between consecutive distinct received_at; differences of database-stamped received_at; a report missed between two polls merges two gaps", t.WarmGaps, t.Gaps),
			NewSeries("s5_sample_age_node_"+shortID(id), "ms", "received_at minus sampled_at (database clock)", aw, ak))
	}
	out := []Series{
		NewSeries("s5_gap_pooled", "ms", "gap between consecutive distinct received_at, all nodes; differences of database-stamped received_at; a report missed between two polls merges two gaps", pgw, pg),
		NewSeries("s5_sample_age_pooled", "ms", "sample_age_ms = received_at minus sampled_at (database clock), all nodes", paw, pa),
	}
	return append(out, per...)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// NodeObs is the telemetry part of GET /v1/nodes/{id}; nil times mean no telemetry yet.
type NodeObs struct {
	ReceivedAt *time.Time
	SampledAt  *time.Time
}

// Node reads GET /v1/nodes/{id}.
func (a *API) Node(id string) (NodeObs, error) {
	code, data, _, err := a.do("GET", "/v1/nodes/"+id, nil)
	if err != nil {
		return NodeObs{}, err
	}
	if code != http.StatusOK {
		return NodeObs{}, fmt.Errorf("get node: HTTP %d", code)
	}
	var v struct {
		Telemetry *struct {
			ReceivedAt time.Time `json:"received_at"`
			SampledAt  time.Time `json:"sampled_at"`
		} `json:"telemetry"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return NodeObs{}, err
	}
	if v.Telemetry == nil {
		return NodeObs{}, nil
	}
	return NodeObs{&v.Telemetry.ReceivedAt, &v.Telemetry.SampledAt}, nil
}

// readNodeIDs waits for each worker's node_id file under its state directory.
func readNodeIDs(dirs []string, a *API) ([]string, error) {
	ids := make([]string, 0, len(dirs))
	for _, d := range dirs {
		var id string
		for i := 0; i < 150 && id == ""; i++ {
			if b, err := os.ReadFile(filepath.Join(d, "node_id")); err == nil {
				id = strings.TrimSpace(string(b))
			} else {
				a.Sleep(100 * time.Millisecond)
			}
		}
		if id == "" {
			return nil, fmt.Errorf("no node_id in %s after 15s: is node reporting on?", d)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// loadGen submits sleep jobs at most LoadRate per second, never more than cap unfinished
// (checked FIFO), so the run leaves no backlog in the shared database. stop ends it; drain waits.
type loadGen struct {
	a        *API
	p        Params
	submit   int
	pending  []string
	done     chan struct{}
	finished chan struct{}
}

func (g *loadGen) run() {
	defer close(g.finished)
	limit := 2 * g.p.Workers * g.p.Slots
	every := time.Duration(float64(time.Second) / g.p.LoadRate)
	for {
		select {
		case <-g.done:
			return
		default:
		}
		for len(g.pending) >= limit {
			s, err := g.a.JobState(g.pending[0])
			if err == nil && isTerminal(s) {
				g.pending = g.pending[1:]
				continue
			}
			break
		}
		if len(g.pending) < limit {
			if id, _, err := g.a.Submit("sleep", map[string]any{"duration_ms": g.p.SleepMs}); err == nil {
				g.pending = append(g.pending, id)
				g.submit++
			}
		}
		g.a.Sleep(every)
	}
}

// RunS5 polls each node's latest telemetry for p.Duration and records distinct reports.
func RunS5(a *API, p Params) ([]Series, []string, error) {
	ids, err := readNodeIDs(p.NodeDirs, a)
	if err != nil {
		return nil, nil, err
	}
	tracks := map[string]*NodeTrack{}
	for _, id := range ids {
		tracks[id] = &NodeTrack{}
	}
	var g *loadGen
	if p.Load == "jobs" {
		g = &loadGen{a: a, p: p, done: make(chan struct{}), finished: make(chan struct{})}
		go g.run()
	}
	start := a.Now()
	polls, errs := 0, 0
	var maxSpacing time.Duration
	var prev time.Time
	for a.Now().Sub(start) < p.Duration {
		t0 := a.Now()
		if !prev.IsZero() && t0.Sub(prev) > maxSpacing {
			maxSpacing = t0.Sub(prev)
		}
		prev = t0
		for _, id := range ids {
			o, err := a.Node(id)
			if err != nil {
				errs++
				continue
			}
			tracks[id].Observe(o.ReceivedAt, o.SampledAt)
		}
		polls++
		if left := p.Poll - a.Now().Sub(t0); left > 0 {
			a.Sleep(left)
		}
	}
	notes := []string{
		fmt.Sprintf("poll interval %v, %d poll rounds over %d nodes, %d failed reads, longest spacing between rounds %v.", p.Poll, polls, len(ids), errs, maxSpacing.Round(time.Millisecond)),
		"Gap values are differences of database-stamped received_at values, so a gap is not rounded to the poll interval. The poll interval limits detection: a report replaced by the next one before a poll reads it is never seen, and the two gaps around it appear as one longer gap.",
		"Warm-up: the first report per node and the gap that ends at the second report are discarded (labelled warmup_discarded) and excluded from statistics.",
		"sample_age_ms is received_at minus sampled_at, both stamped by the database clock; the node view has no separate sample_age_ms field.",
	}
	for _, id := range ids {
		t := tracks[id]
		notes = append(notes, fmt.Sprintf("node %s: %d distinct reports, %d polls with no telemetry yet, %d polls with received_at older than seen.", shortID(id), len(t.Reports), t.NoTelemetry, t.Backwards))
		p.Raw[id] = map[string]any{"reports": t.Reports, "polls_without_telemetry": t.NoTelemetry, "backwards": t.Backwards}
	}
	if g != nil {
		close(g.done)
		<-g.finished
		if len(g.pending) > 0 {
			if _, _, err := a.WaitAll(g.pending, 2*time.Minute); err != nil {
				notes = append(notes, "load drain: "+err.Error())
			}
		}
		notes = append(notes, fmt.Sprintf("load: %d sleep jobs submitted (%d ms each, at most %.2f/s, at most %d unfinished).", g.submit, p.SleepMs, p.LoadRate, 2*p.Workers*p.Slots))
	}
	return S5Series(ids, tracks), notes, nil
}
