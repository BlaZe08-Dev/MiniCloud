package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// This file holds the pure placement decisions of ADR-0023 (slice V2-3a): job requirements, the
// decline and unplaceable vocabularies, used attempts, the memory reserve, the admission decision
// (rules 0 to 6 of Section 5.2) and holdable(j) with its reason (Section 6.1). Nothing here reads a
// clock, the database or the OS: callers pass every input, and the same functions serve the
// coordinator, the worker and the benchmark.

// MiB is the unit of every memory value in this file (ADR-0023 Section 4.1).
const MiB = 1 << 20

// Requirement and setting limits (ADR-0023 Sections 4.1, 5.1, 7.2 and 10; ADR-0022 Section 7.7).
const (
	// MaxRequirementMemoryMB is the upper bound of requirements.memory_mb (2^31 - 1).
	MaxRequirementMemoryMB = 1<<31 - 1
	// MemoryStrategyDynamic is the only accepted MINICLOUD_RESOURCE_MEMORY_STRATEGY.
	MemoryStrategyDynamic = "dynamic"
	// MaxMemoryMinFreeReserveMB is floor((2^53 - 1) / MiB), the bound of
	// MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB.
	MaxMemoryMinFreeReserveMB = MaxNodeBytes / MiB
	// MaxMemoryReservePercent bounds MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT (100 would reserve all).
	MaxMemoryReservePercent = 99

	// MINICLOUD_PLACEMENT_DECLINE_COOLDOWN: default 60 s, 10 s to 1 h, and at least
	// DeclineCooldownTelemetryFactor x MINICLOUD_NODE_TELEMETRY_INTERVAL. Starting defaults, not measured.
	DefaultDeclineCooldown         = 60 * time.Second
	MinDeclineCooldown             = 10 * time.Second
	MaxDeclineCooldown             = time.Hour
	DeclineCooldownTelemetryFactor = 2
	// MINICLOUD_PLACEMENT_MAX_DECLINES: default 5, 1 to 20.
	DefaultMaxDeclines = 5
	MinMaxDeclines     = 1
	MaxMaxDeclines     = 20
	// MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT: default 1 h; 0 (wait forever) or 1 min to 168 h.
	DefaultUnplaceableTimeout = time.Hour
	MinUnplaceableTimeout     = time.Minute
	MaxUnplaceableTimeout     = 168 * time.Hour

	// MaxUnplaceableDetailBytes caps the unplaceable detail (ADR-0023 Section 6.1.2).
	MaxUnplaceableDetailBytes = 256
	// maxDetailValues is how many distinct os or arch values a detail lists.
	maxDetailValues = 4
)

// Requirements is the optional requirements object of a job (ADR-0023 Section 4.1). nil fields are
// absent. MemoryMB is demand (reserved on the node); OS and Arch are constraints (filters).
type Requirements struct {
	MemoryMB *int64  `json:"memory_mb,omitempty"`
	OS       *string `json:"os,omitempty"`
	Arch     *string `json:"arch,omitempty"`
}

// Validate checks memory_mb in 1..MaxRequirementMemoryMB and os and arch with ValidateOSArch.
// Absent fields pass.
func (r Requirements) Validate() error {
	if r.MemoryMB != nil && (*r.MemoryMB < 1 || *r.MemoryMB > MaxRequirementMemoryMB) {
		return fmt.Errorf("%w: requirements.memory_mb must be 1..%d", ErrInvalidRequest, MaxRequirementMemoryMB)
	}
	if r.OS != nil {
		if err := ValidateOSArch("requirements.os", *r.OS); err != nil {
			return err
		}
	}
	if r.Arch != nil {
		if err := ValidateOSArch("requirements.arch", *r.Arch); err != nil {
			return err
		}
	}
	return nil
}

// IsEmpty reports whether r states no requirement (nil, or every field absent): rule 0.
func (r *Requirements) IsEmpty() bool {
	return r == nil || (r.MemoryMB == nil && r.OS == nil && r.Arch == nil)
}

// NormalizeRequirements validates the requirements of a new job and drops an empty object, so an
// empty object and an absent one are stored alike, as NULL columns (decision D3 of V2-3b).
func (j *Job) NormalizeRequirements() error {
	if j.Requirements.IsEmpty() {
		j.Requirements = nil
		return nil
	}
	return j.Requirements.Validate()
}

// DemandMB is the memory demand in MiB, 0 when there is none.
func (r *Requirements) DemandMB() int64 {
	if r == nil || r.MemoryMB == nil {
		return 0
	}
	return *r.MemoryMB
}

// DeclineReason is why a worker declined an attempt (ADR-0023 Section 7.5).
type DeclineReason string

const (
	// DeclineMemory: the live memory test failed. The cool-down skips the whole node (OV-8).
	DeclineMemory DeclineReason = "memory"
	// DeclineProbeUnknown: the probe failed or reported no available memory. The cool-down skips
	// only the declining worker (OV-8).
	DeclineProbeUnknown DeclineReason = "probe_unknown"
	// DeclineContainerUnavailable: Docker or the image is not usable on this worker (ADR-0024
	// Section 8.2, AM-1). The cool-down skips only the declining worker, as after probe_unknown.
	DeclineContainerUnavailable DeclineReason = "container_unavailable"
)

// Valid reports whether r is a known decline reason.
func (r DeclineReason) Valid() bool {
	return r == DeclineMemory || r == DeclineProbeUnknown || r == DeclineContainerUnavailable
}

// PlacementFailureReason is the JOB_FAILED reason of the three terminal placement outcomes
// (ADR-0023 Section 6.1.7). None of them is an attempt outcome or uses a retry.
type PlacementFailureReason string

const (
	FailureUnplaceable PlacementFailureReason = "unplaceable"
	FailureNotAdmitted PlacementFailureReason = "not_admitted"
	FailureDeclinedCap PlacementFailureReason = "declined_cap"
)

// UnplaceableReason is the reason shown while a job is unplaceable (ADR-0023 Sections 6.1.2 and
// 6.1.5). The first five are holdable stages in order; not_admitted is set only by the deadline.
type UnplaceableReason string

const (
	UnplaceableNotConfigured UnplaceableReason = "not_configured"
	UnplaceableNoNode        UnplaceableReason = "no_node"
	UnplaceableOS            UnplaceableReason = "os"
	UnplaceableArch          UnplaceableReason = "arch"
	UnplaceableMemory        UnplaceableReason = "memory"
	UnplaceableNotAdmitted   UnplaceableReason = "not_admitted"
)

// UsedAttempts is attemptNo minus the job's DECLINED attempts (ADR-0023 Section 7.2): the count the
// retry budget (ResolveFailure) and the backoff (ComputeBackoff) use, so a decline uses no retry.
func UsedAttempts(attemptNo, declined int) int {
	return attemptNo - declined
}

// MemoryHeadroom is the ADR-0022 Section 7.7 memory reserve settings. Configured is false when none
// of the three settings is set; a demand job is then refused (ADR-0023 Section 5.1).
type MemoryHeadroom struct {
	Configured       bool
	MinFreeReserveMB int64
	ReservePercent   int64
}

// ReserveMB is max(min_free_reserve, ceil(total x percent / 100)) computed in bytes, then rounded
// up to MiB (toward refusal). totalBytes is at most MaxNodeBytes, so nothing overflows.
func (h MemoryHeadroom) ReserveMB(totalBytes int64) int64 {
	pctBytes := ceilDiv(totalBytes*h.ReservePercent, 100)
	return ceilDiv(max(h.MinFreeReserveMB*MiB, pctBytes), MiB)
}

// maxMemoryTermMB bounds the reserve and recent inputs of MemoryFits (2^40 MiB): with available
// bytes at most 2^63 (2^43 MiB after FloorMiB), no subtraction can wrap.
const maxMemoryTermMB = 1 << 40

// MemoryFits is the live memory test of ADR-0023 Sections 5.2 rule 5 and 7.5, the same function on the
// coordinator (Admit) and the worker (WorkerMemoryCheck): FloorMiB(available) - reserve - recent >=
// demand. A negative available, or a reserve or recent below 0 or above 2^40 MiB, fails (toward
// refusal); nothing wraps.
func MemoryFits(availableBytes, reserveMB, recentMB, demandMB int64) bool {
	if availableBytes < 0 || reserveMB < 0 || reserveMB > maxMemoryTermMB || recentMB < 0 || recentMB > maxMemoryTermMB {
		return false
	}
	return FloorMiB(availableBytes)-reserveMB-recentMB >= demandMB
}

// WorkerMemoryCheck is the worker's final check before it runs an attempt (ADR-0023 Section 7.5):
// an unknown available value declines probe_unknown, a failed MemoryFits declines memory.
func WorkerMemoryCheck(availableBytes *int64, reserveMB, recentMB, demandMB int64) (bool, DeclineReason) {
	if availableBytes == nil {
		return false, DeclineProbeUnknown
	}
	if !MemoryFits(*availableBytes, reserveMB, recentMB, demandMB) {
		return false, DeclineMemory
	}
	return true, ""
}

// FloorMiB converts a measured byte count to MiB, rounding down (toward refusal).
func FloorMiB(bytes int64) int64 { return bytes / MiB }

func ceilDiv(a, b int64) int64 { return (a + b - 1) / b }

// TelemetrySample is the latest telemetry row of a node as admission needs it.
type TelemetrySample struct {
	SampledAt            time.Time
	ExpiresAt            time.Time
	MemoryAvailableBytes *int64
}

// ActiveDemand is the demand snapshot of one PENDING or RUNNING attempt on a node.
type ActiveDemand struct {
	MemoryMB  int64
	StartedAt time.Time
}

// NodeSnapshot is what the repository reads for one node: the current hardware row (nil: none),
// the latest telemetry (nil: none), the node's assigned telemetry interval, the demand of its active
// attempts and the summed demand of its live reservations.
type NodeSnapshot struct {
	NodeID            string
	Hardware          *NodeHardware
	Telemetry         *TelemetrySample
	TelemetryInterval time.Duration
	Active            []ActiveDemand
	ReservationsMB    int64
}

// Snapshot is the NodeSnapshot of v with the demand inputs read in the same snapshot: the active
// attempts' demand on the node and the summed demand of its live reservations.
func (v *NodeView) Snapshot(active []ActiveDemand, reservationsMB int64) *NodeSnapshot {
	n := &NodeSnapshot{
		NodeID:            v.ID,
		TelemetryInterval: time.Duration(v.TelemetryIntervalMS) * time.Millisecond,
		Active:            active,
		ReservationsMB:    reservationsMB,
	}
	if v.Hardware != nil {
		hw := v.Hardware.NodeHardware
		n.Hardware = &hw
	}
	if t := v.Telemetry; t != nil {
		n.Telemetry = &TelemetrySample{SampledAt: t.SampledAt, ExpiresAt: t.ExpiresAt, MemoryAvailableBytes: t.MemoryAvailableBytes}
	}
	return n
}

// ReservedMB is reserved_mem(n): every active attempt's demand plus live reservations (ADR-0022
// Section 7.2).
func (n *NodeSnapshot) ReservedMB() int64 {
	sum := n.ReservationsMB
	for _, a := range n.Active {
		sum += a.MemoryMB
	}
	return sum
}

// RecentMB is recent_mem(n) (ADR-0023 Section 5.3): demand of active attempts claimed after
// sampledAt - interval, plus live reservations. Older attempts already show in the sample.
func (n *NodeSnapshot) RecentMB(sampledAt time.Time) int64 {
	cutoff := sampledAt.Add(-n.TelemetryInterval)
	sum := n.ReservationsMB
	for _, a := range n.Active {
		if a.StartedAt.After(cutoff) {
			sum += a.MemoryMB
		}
	}
	return sum
}

// PlacementWorker is one worker as placement sees it. Node is nil for a legacy worker.
type PlacementWorker struct {
	WorkerID        string
	ChecksResources bool
	Node            *NodeSnapshot
}

// DeclineRecord is one DECLINED attempt of the job (rule 6 input).
type DeclineRecord struct {
	WorkerID   string
	NodeID     string
	Reason     DeclineReason
	FinishedAt time.Time
}

// AdmissionInput is everything rule 0 to 6 read for job j on worker w. Declines may hold every
// DECLINED attempt of j: the function applies the cool-down window itself.
type AdmissionInput struct {
	Requirements *Requirements
	Worker       PlacementWorker
	Declines     []DeclineRecord
	Memory       MemoryHeadroom
	Cooldown     time.Duration
	Now          time.Time
}

// AdmissionRefusal names the rule that refused; RefusalNone means admitted.
type AdmissionRefusal string

const (
	RefusalNone            AdmissionRefusal = ""
	RefusalCapacityUnknown AdmissionRefusal = "capacity_unknown" // rule 1
	RefusalOS              AdmissionRefusal = "os"               // rule 2
	RefusalArch            AdmissionRefusal = "arch"             // rule 2
	RefusalChecksResources AdmissionRefusal = "checks_resources" // rule 3
	RefusalStatic          AdmissionRefusal = "static"           // rule 4
	RefusalTelemetry       AdmissionRefusal = "telemetry"        // rule 5
	RefusalCooldown        AdmissionRefusal = "cooldown"         // rule 6
)

// Admit is the one admission decision of ADR-0023 Section 5.2 (rules 0 to 6). It reports whether j
// may be placed on w and, if not, the first rule that refused. Rules 4 and 5 can only refuse, and
// every conversion rounds toward refusal. A constraint-only job (os/arch, no demand) skips rules 3
// to 5.
func Admit(in AdmissionInput) (bool, AdmissionRefusal) {
	req := in.Requirements
	if req.IsEmpty() {
		return true, RefusalNone // rule 0: today's rules only
	}
	d := req.DemandMB()
	demand := req.MemoryMB != nil
	n := in.Worker.Node

	// Rule 1: a node with a current hardware row; for demand, a known total and configured memory.
	if n == nil || n.Hardware == nil || (demand && (n.Hardware.MemoryTotalBytes == nil || !in.Memory.Configured)) {
		return false, RefusalCapacityUnknown
	}
	// Rule 2.
	if req.OS != nil && *req.OS != n.Hardware.OS {
		return false, RefusalOS
	}
	if req.Arch != nil && *req.Arch != n.Hardware.Arch {
		return false, RefusalArch
	}
	if demand {
		// Rule 3.
		if !in.Worker.ChecksResources {
			return false, RefusalChecksResources
		}
		total := *n.Hardware.MemoryTotalBytes
		reserve := in.Memory.ReserveMB(total)
		// Rule 4, static.
		if n.ReservedMB()+d > FloorMiB(total)-reserve {
			return false, RefusalStatic
		}
		// Rule 5, telemetry: fresh sample with a known value, minus recent demand. Stale fails closed.
		t := n.Telemetry
		if t == nil || !t.ExpiresAt.After(in.Now) || t.MemoryAvailableBytes == nil ||
			!MemoryFits(*t.MemoryAvailableBytes, reserve, n.RecentMB(t.SampledAt), d) {
			return false, RefusalTelemetry
		}
	}
	// Rule 6: a live cool-down on the node (after memory) or on the worker (any other reason).
	since := in.Now.Add(-in.Cooldown)
	for _, c := range in.Declines {
		if !c.FinishedAt.After(since) {
			continue
		}
		if (c.Reason == DeclineMemory && c.NodeID == n.NodeID) ||
			(DeclineCooldownScope(c.Reason) == "worker" && c.WorkerID == in.Worker.WorkerID) {
			return false, RefusalCooldown
		}
	}
	return true, RefusalNone
}

// HoldableResult is holdable(j); Reason and Detail are set only when Holdable is false.
type HoldableResult struct {
	Holdable bool
	Reason   UnplaceableReason
	Detail   string
}

// Holdable is holdable(j) and its reason (ADR-0023 Sections 6.1.1 and 6.1.2). present must be the
// workers present for taskType (HEALTHY, fresh heartbeat, supports the type), busy or not; the
// caller's query decides presence. It reads only hardware rows, checks_resources and the memory
// settings: never telemetry, reservations or active attempts (nothing reserved). A job with no
// requirements is always holdable. Each stage narrows the node set, and the first empty stage is
// the reason.
func Holdable(req *Requirements, taskType string, present []PlacementWorker, mem MemoryHeadroom) HoldableResult {
	if req.IsEmpty() {
		return HoldableResult{Holdable: true}
	}
	demand := req.MemoryMB != nil
	if demand && !mem.Configured {
		return unholdable(UnplaceableNotConfigured, "memory settings are not configured on the coordinator")
	}

	var nodes []*NodeHardware
	for _, w := range present {
		if w.Node != nil && w.Node.Hardware != nil && (!demand || w.ChecksResources) {
			nodes = append(nodes, w.Node.Hardware)
		}
	}
	if len(nodes) == 0 {
		detail := "no worker for task type " + taskType + " reports node hardware"
		if demand {
			detail += " and checks resources"
		}
		return unholdable(UnplaceableNoNode, detail)
	}

	if req.OS != nil {
		kept := filterHW(nodes, func(h *NodeHardware) bool { return h.OS == *req.OS })
		if len(kept) == 0 {
			return unholdable(UnplaceableOS, "needs os "+*req.OS+"; present nodes report "+listValues(nodes, func(h *NodeHardware) string { return h.OS }))
		}
		nodes = kept
	}
	if req.Arch != nil {
		kept := filterHW(nodes, func(h *NodeHardware) bool { return h.Arch == *req.Arch })
		if len(kept) == 0 {
			return unholdable(UnplaceableArch, "needs arch "+*req.Arch+"; matching nodes report "+listValues(nodes, func(h *NodeHardware) string { return h.Arch }))
		}
		nodes = kept
	}
	if demand {
		d := req.DemandMB()
		best, known := int64(0), false
		for _, h := range nodes {
			if h.MemoryTotalBytes == nil {
				continue // a NULL total fails at this stage, not at no_node
			}
			offer := FloorMiB(*h.MemoryTotalBytes) - mem.ReserveMB(*h.MemoryTotalBytes)
			if d <= offer {
				return HoldableResult{Holdable: true}
			}
			if !known || offer > best {
				best, known = offer, true
			}
		}
		if !known {
			return unholdable(UnplaceableMemory, fmt.Sprintf("needs %d MiB; no matching node reports its memory total", d))
		}
		return unholdable(UnplaceableMemory, fmt.Sprintf("needs %d MiB; largest matching node offers %d MiB after its reserve", d, max(best, 0)))
	}
	return HoldableResult{Holdable: true}
}

func unholdable(reason UnplaceableReason, detail string) HoldableResult {
	return HoldableResult{Reason: reason, Detail: clampDetail(detail)}
}

// clampDetail cuts s to MaxUnplaceableDetailBytes without splitting a UTF-8 sequence.
func clampDetail(s string) string {
	if len(s) <= MaxUnplaceableDetailBytes {
		return s
	}
	n := MaxUnplaceableDetailBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func filterHW(in []*NodeHardware, keep func(*NodeHardware) bool) []*NodeHardware {
	var out []*NodeHardware
	for _, h := range in {
		if keep(h) {
			out = append(out, h)
		}
	}
	return out
}

// listValues is the distinct values, sorted, at most maxDetailValues, then ", ..." if more.
func listValues(nodes []*NodeHardware, value func(*NodeHardware) string) string {
	seen := map[string]bool{}
	var vals []string
	for _, h := range nodes {
		if v := value(h); !seen[v] {
			seen[v] = true
			vals = append(vals, v)
		}
	}
	sort.Strings(vals)
	if len(vals) > maxDetailValues {
		return strings.Join(vals[:maxDetailValues], ", ") + ", ..."
	}
	return strings.Join(vals, ", ")
}
