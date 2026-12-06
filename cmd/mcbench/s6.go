package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// s6, the flip-flop benchmark (V2-3e, ADR-0023 Section 11). This file holds the pure parts: the
// flags check, the scripted memory values, the verdict, flip, switch and balance counters and the
// pass/fail signals. s6run.go drives the coordinator over HTTP. Every default is a Proposed
// placeholder, not a measured value.

// S6Config is every s6 setting; all of it is recorded in the result.
type S6Config struct {
	Nodes              int
	NodeMemMB          int64
	Interval           time.Duration
	ReserveMinMB       int64
	ReservePct         int64
	JobMB              int64
	JobMs              int
	SubmitRate         float64
	Script             string
	ScriptDuration     time.Duration
	Seed               int64
	RefMB              int64
	NeverFit           int
	UnplaceableTimeout time.Duration
	EdgeAmpMB          int64
	Real               bool
}

// ReserveMB is the node reserve the coordinator computes (the same domain function).
func (c S6Config) ReserveMB() int64 {
	h := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: c.ReserveMinMB, ReservePercent: c.ReservePct}
	return h.ReserveMB(c.NodeMemMB * domain.MiB)
}

// UsableMB is a node's effective capacity: FloorMiB(total) - reserve (rule 4).
func (c S6Config) UsableMB() int64 { return c.NodeMemMB - c.ReserveMB() }

// Cooldown is the decline cool-down of a coordinator started with MINICLOUD_PLACEMENT_DECLINE_COOLDOWN
// unset (internal/config: max(default, factor x interval)).
func (c S6Config) Cooldown() time.Duration {
	return max(domain.DefaultDeclineCooldown, domain.DeclineCooldownTelemetryFactor*c.Interval)
}

// Scripts are the script numbers -script selects.
func (c S6Config) Scripts() []int {
	if c.Script == "all" {
		return []int{1, 2, 3, 4, 5}
	}
	return []int{int(c.Script[0] - '0')}
}

// CheckS6Flags refuses an s6 run the coordinator would refuse or that cannot show what it measures.
func CheckS6Flags(c S6Config) error {
	switch {
	case c.Nodes < 1:
		return fmt.Errorf("-nodes must be at least 1")
	case c.Interval < time.Second || c.Interval > 5*time.Minute:
		return fmt.Errorf("s6 needs -node-interval in 1s..5m (got %v)", c.Interval)
	case c.NodeMemMB < 1 || c.NodeMemMB > domain.MaxNodeBytes/domain.MiB:
		return fmt.Errorf("-node-mem-mb must be 1..%d", domain.MaxNodeBytes/domain.MiB)
	case c.ReserveMinMB < 0 || c.ReserveMinMB > domain.MaxMemoryMinFreeReserveMB:
		return fmt.Errorf("-reserve-min-mb must be 0..%d", domain.MaxMemoryMinFreeReserveMB)
	case c.ReservePct < 0 || c.ReservePct > domain.MaxMemoryReservePercent:
		return fmt.Errorf("-reserve-pct must be 0..%d", domain.MaxMemoryReservePercent)
	case c.JobMB < 1 || c.JobMB > c.UsableMB():
		return fmt.Errorf("-job-mb %d must be 1..%d (a node's usable memory after its %d MiB reserve)", c.JobMB, c.UsableMB(), c.ReserveMB())
	case c.RefMB < 1:
		return fmt.Errorf("-ref-mb must be at least 1")
	case c.JobMs < 0:
		return fmt.Errorf("-job-ms must not be negative")
	case c.SubmitRate <= 0:
		return fmt.Errorf("-submit-rate must be positive")
	case c.Script != "all" && (len(c.Script) != 1 || c.Script[0] < '1' || c.Script[0] > '5'):
		return fmt.Errorf("-script must be 1 to 5 or all")
	case c.ScriptDuration < 3*c.Interval:
		return fmt.Errorf("-script-duration %v is shorter than 3 telemetry intervals (%v)", c.ScriptDuration, 3*c.Interval)
	case c.ScriptDuration < c.Cooldown():
		return fmt.Errorf("-script-duration %v is shorter than the coordinator's decline cool-down (%v): a script could not show it", c.ScriptDuration, c.Cooldown())
	case c.NeverFit < 0:
		return fmt.Errorf("-never-fit must not be negative")
	case c.UnplaceableTimeout < domain.MinUnplaceableTimeout || c.UnplaceableTimeout > domain.MaxUnplaceableTimeout:
		return fmt.Errorf("-unplaceable-timeout must be %v..%v", domain.MinUnplaceableTimeout, domain.MaxUnplaceableTimeout)
	case c.EdgeAmpMB < 0:
		return fmt.Errorf("-edge-amp-mb must not be negative")
	}
	return nil
}

// s6CoordinatorEnv is the four settings s6 adds to the coordinator environment.
func s6CoordinatorEnv(c S6Config) []string {
	return []string{
		"MINICLOUD_RESOURCE_MEMORY_STRATEGY=" + domain.MemoryStrategyDynamic,
		fmt.Sprintf("MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB=%d", c.ReserveMinMB),
		fmt.Sprintf("MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT=%d", c.ReservePct),
		"MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT=" + c.UnplaceableTimeout.String(),
	}
}

// CheckOutDir refuses to write a dry run under docs/benchmarks/, where only kept real runs go.
func CheckOutDir(dir, source string) error {
	if source == "real run" {
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	// Resolve symlinks in the nearest existing ancestor, so a link into docs/benchmarks is refused too.
	for p, rest := abs, ""; ; {
		r, err := filepath.EvalSymlinks(p)
		if err == nil {
			abs = filepath.Join(r, rest)
			break
		}
		if !os.IsNotExist(err) {
			return err
		}
		if filepath.Dir(p) == p {
			break
		}
		p, rest = filepath.Dir(p), filepath.Join(filepath.Base(p), rest)
	}
	if strings.Contains(filepath.ToSlash(abs)+"/", "/docs/benchmarks/") {
		return fmt.Errorf("refusing to write a %s under docs/benchmarks/ (%s): only real runs the owner keeps go there", source, abs)
	}
	return nil
}

// noisePhase is how many noise steps apart two neighbouring nodes are, so nodes do not move together.
const noisePhase = 7

// Script is one scripted memory curve A(node, t), t being the time since the script started.
type Script struct {
	ID  int
	Cfg S6Config
}

// BaseMB is the quiet level: three quarters of the node total.
func (s Script) BaseMB() int64 { return s.Cfg.NodeMemMB * 3 / 4 }

// NoiseAmpMB is script 2's noise amplitude: half the reserve, so below it.
func (s Script) NoiseAmpMB() int64 { return s.Cfg.ReserveMB() / 2 }

// noiseStep is how often the scripted noise takes a new value: half a telemetry interval.
func (s Script) noiseStep() time.Duration { return s.Cfg.Interval / 2 }

// offset is node i's phase within one interval (steps and telemetry stops do not line up).
func (s Script) offset(node int) time.Duration {
	return s.Cfg.Interval * time.Duration(node) / time.Duration(s.Cfg.Nodes)
}

// Noise is a seeded value in [-1, 1], constant within one noise step; node i is noisePhase steps
// behind node i-1 on the same sequence.
func (s Script) Noise(node int, t time.Duration) float64 {
	k := uint64(t/s.noiseStep()) + uint64(node*noisePhase)
	x := splitmix64(uint64(s.Cfg.Seed)*0x9e3779b97f4a7c15 + k)
	return float64(x>>11)/float64(1<<53)*2 - 1
}

func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// StepAt is when script 4's dip starts and script 5's telemetry stops on node i.
func (s Script) StepAt(node int) time.Duration { return s.Cfg.ScriptDuration/2 + s.offset(node) }

// AvailMB is the scripted available memory A(node, t) in MiB, never negative.
func (s Script) AvailMB(node int, t time.Duration) int64 {
	r, d, base := s.Cfg.ReserveMB(), s.Cfg.JobMB, s.BaseMB()
	var v int64
	switch s.ID {
	case 1:
		v = base
	case 2:
		v = base + int64(s.Noise(node, t)*float64(s.NoiseAmpMB()))
	case 3:
		v = r + d + int64(s.Noise(node, t)*float64(s.Cfg.EdgeAmpMB))
	case 4:
		v = base
		if at := s.StepAt(node); t >= at && t < at+s.Cfg.Interval {
			v = r + d/2 // below reserve + one job for exactly one interval
		}
	case 5:
		v = base
		if at := s.StepAt(node); t >= at {
			// falls from base to the reserve within one interval, so it is below reserve + job for most
			// of the 3 intervals the last sample stays fresh
			fall := float64(t-at) / float64(s.Cfg.Interval)
			v = max(r, base-int64(fall*float64(base-r)))
		}
	}
	return max(v, 0)
}

// Live is the value the simulated worker reads at time t: the script itself.
func (s Script) Live(node int, t time.Duration) int64 { return s.AvailMB(node, t) * domain.MiB }

// Telemetry is the value of report k, sent at k intervals: the script sampled then. The coordinator
// holds it until report k+1, so its sample is up to one interval behind the live value.
func (s Script) Telemetry(node, k int) int64 {
	return s.AvailMB(node, time.Duration(k)*s.Cfg.Interval) * domain.MiB
}

// Posts reports whether node i sends report k (script 5 stops at StepAt).
func (s Script) Posts(node, k int) bool {
	return s.ID != 5 || time.Duration(k)*s.Cfg.Interval < s.StepAt(node)
}

// S6Sample is one telemetry report as posted, with what the harness itself held on the node then.
type S6Sample struct {
	K          int     `json:"k"`
	AtMS       float64 `json:"at_ms"` // since the script started, harness clock
	Posted     int64   `json:"posted_bytes"`
	Live       int64   `json:"live_bytes"` // diagnostics only; never used for the verdict
	RecentMB   int64   `json:"recent_mb"`
	ReservedMB int64   `json:"reserved_mb"`
	Verdict    bool    `json:"verdict"`
}

// Verdict is admission rules 4 and 5 for refMB, computed by the harness with the domain functions the
// coordinator uses on the telemetry as posted and the harness's own reservations; it is not an
// observation of the coordinator's internal verdict.
func Verdict(s S6Sample, totalMB, reserveMB, refMB int64) bool {
	return s.ReservedMB+refMB <= totalMB-reserveMB && domain.MemoryFits(s.Posted, reserveMB, s.RecentMB, refMB)
}

// CountFlips counts verdict changes between consecutive samples, both after the warm-up, and the
// time those kept samples span.
func CountFlips(samples []S6Sample, warmMS float64) (flips int, spanMS float64) {
	var prev *S6Sample
	first := 0.0
	for i := range samples {
		s := &samples[i]
		if s.AtMS < warmMS {
			continue
		}
		if prev == nil {
			first = s.AtMS
		} else {
			if s.Verdict != prev.Verdict {
				flips++
			}
			spanMS = s.AtMS - first
		}
		prev = s
	}
	return flips, spanMS
}

// EligibleAt is the set of nodes whose latest sample at or before atMS has a true verdict, as a
// string with one character per node ('1' eligible, '0' not, '?' no sample yet).
func EligibleAt(byNode [][]S6Sample, atMS float64) string {
	var b strings.Builder
	for _, ss := range byNode {
		c := byte('?')
		for _, s := range ss {
			if s.AtMS > atMS {
				break
			}
			c = '0'
			if s.Verdict {
				c = '1'
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// S6Placement is one demand claim: the node of the claiming worker, when the harness received it,
// and the harness-computed eligible set at that moment.
type S6Placement struct {
	Node     int     `json:"node"`
	AtMS     float64 `json:"at_ms"`
	Eligible string  `json:"eligible"`
}

// CountSwitches walks consecutive placements (in the coordinator's claim order), both after the
// warm-up. A switch is a change of node; it is attributed to the eligible set when the set differs
// between the two placements, otherwise it is counted as rotation.
func CountSwitches(p []S6Placement, warmMS float64) (pairs, switches, attributed int) {
	var prev *S6Placement
	for i := range p {
		if p[i].AtMS < warmMS {
			continue
		}
		if prev != nil {
			pairs++
			if p[i].Node != prev.Node {
				switches++
				if p[i].Eligible != prev.Eligible {
					attributed++
				}
			}
		}
		prev = &p[i]
	}
	return
}

// heldSet is a simulated worker's record of attempts that passed the check and are still held: the
// re-implementation of the worker's checked map (internal/worker ownRecent).
type heldSet struct {
	mu sync.Mutex
	m  map[string]heldRec
}

type heldRec struct {
	demandMB int64
	at       time.Time
}

func newHeldSet() *heldSet { return &heldSet{m: map[string]heldRec{}} }

// recentLocked is the demand of the other held attempts received after at - interval.
func (h *heldSet) recentLocked(at time.Time, interval time.Duration, exclude string) int64 {
	cutoff := at.Add(-interval)
	var sum int64
	for id, r := range h.m {
		if id != exclude && r.at.After(cutoff) {
			sum += r.demandMB
		}
	}
	return sum
}

// Check runs the worker's final check (the same domain function) and records the attempt when it
// passes, under one lock as the worker does.
func (h *heldSet) Check(id string, at time.Time, live *int64, reserveMB int64, interval time.Duration, demandMB int64) (bool, domain.DeclineReason, int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	recent := h.recentLocked(at, interval, id)
	ok, reason := domain.WorkerMemoryCheck(live, reserveMB, recent, demandMB)
	if ok {
		h.m[id] = heldRec{demandMB: demandMB, at: at}
	}
	return ok, reason, recent
}

// Release forgets a finished attempt.
func (h *heldSet) Release(id string) {
	h.mu.Lock()
	delete(h.m, id)
	h.mu.Unlock()
}

// Snapshot is the recent (as Recent with no exclusion) and total held demand at time at.
func (h *heldSet) Snapshot(at time.Time, interval time.Duration) (recentMB, reservedMB int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.m {
		reservedMB += r.demandMB
	}
	return h.recentLocked(at, interval, ""), reservedMB
}

// S6Span is one attempt's demand on a node between its claim and its end (database clock).
type S6Span struct {
	Node     int
	DemandMB int64
	From, To time.Time
}

// BalanceSpread samples reserved / effective capacity per node every step from t0 and returns, per
// sample, max minus min across the nodes. Samples before t0 + warm are returned separately.
func BalanceSpread(spans []S6Span, nodes int, usableMB []int64, t0, end time.Time, step, warm time.Duration) (warmup, kept []float64) {
	if step <= 0 || nodes == 0 {
		return nil, nil
	}
	for t := t0; !t.After(end); t = t.Add(step) {
		res := make([]int64, nodes)
		for _, s := range spans {
			if !s.From.After(t) && s.To.After(t) {
				res[s.Node] += s.DemandMB
			}
		}
		lo, hi := 2.0, -1.0
		for i, r := range res {
			f := float64(r) / float64(max(usableMB[i], 1))
			lo, hi = min(lo, f), max(hi, f)
		}
		if t.Before(t0.Add(warm)) {
			warmup = append(warmup, hi-lo)
		} else {
			kept = append(kept, hi-lo)
		}
	}
	return
}

// S6ScriptStats are the numbers behind the signals for one script.
type S6ScriptStats struct {
	Script     int `json:"script"`
	Flips      int `json:"verdict_flips"`
	Pairs      int `json:"placement_pairs"`
	Switches   int `json:"placement_switches_raw"`
	Attributed int `json:"placement_switches_eligible_set_changed"`
	Claims     int `json:"demand_claims"`
	Declines   int `json:"declines"`
	CapFails   int `json:"cap_failures"`
}

// DeclineThresholdPct is the OV-13 placeholder threshold (not measured).
const DeclineThresholdPct = 5

// ExceedsDeclines reports declines strictly above DeclineThresholdPct percent of claims.
func ExceedsDeclines(declines, claims int) bool { return declines*100 > DeclineThresholdPct*claims }

// Signal verdict lines, worded as in ADR-0023 Section 11.
const (
	SignalNotNeeded = "smoothing not needed by these signals"
	SignalCandidate = "smoothing is a candidate"
	SignalNone      = "no verdict: the signals are incomplete or mixed; the numbers go to the owner"
)

// ComputeSignals evaluates the OV-13 signals on the scripts that ran and returns the lines behind
// them and the verdict. A failed signal goes to the owner and changes no design.
func ComputeSignals(st map[int]S6ScriptStats) (lines []string, verdict string) {
	s1, ok1 := st[1]
	s2, ok2 := st[2]
	s3, ok3 := st[3]
	quiet := func(s S6ScriptStats, ok bool, n int) bool {
		if !ok {
			lines = append(lines, fmt.Sprintf("(a) script %d: not run", n))
			return false
		}
		lines = append(lines, fmt.Sprintf("(a) script %d: verdict flips %d (any flip: %v), placement switches beyond rotation %d of %d raw switches over %d pairs (any: %v)",
			n, s.Flips, s.Flips > 0, s.Attributed, s.Switches, s.Pairs, s.Attributed > 0))
		return s.Flips == 0 && s.Attributed == 0
	}
	q1, q2 := quiet(s1, ok1, 1), quiet(s2, ok2, 2)
	edgeOK, exceeded := false, false
	if ok3 {
		exceeded = ExceedsDeclines(s3.Declines, s3.Claims)
		lines = append(lines, fmt.Sprintf("(b) script 3: declines %d of %d demand claims, above %d%%: %v; cap failures for jobs that fit a node %d (any: %v)",
			s3.Declines, s3.Claims, DeclineThresholdPct, exceeded, s3.CapFails, s3.CapFails > 0))
		edgeOK = !exceeded && s3.CapFails == 0
	} else {
		lines = append(lines, "(b) script 3: not run")
	}
	flip2 := ok2 && s2.Flips > 0
	if ok2 {
		lines = append(lines, fmt.Sprintf("(c) script 2: any verdict flip: %v (%d)", flip2, s2.Flips))
	} else {
		lines = append(lines, "(c) script 2: not run")
	}
	switch {
	case flip2 || exceeded:
		verdict = SignalCandidate
	case q1 && q2 && edgeOK:
		verdict = SignalNotNeeded
	default:
		verdict = SignalNone
	}
	lines = append(lines, "OV-13 thresholds are placeholders, not measured. A failed signal goes to the owner with the numbers; it changes no design.")
	return lines, verdict
}

// sortedPlacements orders placements by the coordinator's claim time.
func sortedPlacements(p []S6Placement, claimed []time.Time) []S6Placement {
	idx := make([]int, len(p))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return claimed[idx[a]].Before(claimed[idx[b]]) })
	out := make([]S6Placement, len(p))
	for i, j := range idx {
		out[i] = p[j]
	}
	return out
}
