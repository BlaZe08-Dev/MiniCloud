package storagetest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Shared ADR-0022 node conformance cases (slice V2-1b). The in-memory and the PostgreSQL
// repositories run the same cases through a NodeHarness. Time is the repository clock: the injected
// clock in memory, the database clock in PostgreSQL, which cannot be moved, so the PostgreSQL
// harness moves every stored node timestamp back instead (never a sleep).
//
// The hardware change limit decision itself is one pure function, domain.HardwareChangeLimit, whose
// boundaries (a change exactly one window old, version 1 inside the window, pruned history,
// Retry-After rounding) are proven by TestDomain_HardwareChangeLimit. PostgreSQL's clock cannot be
// made to land on a boundary, so these cases prove that both repositories call that function with
// the kept history, by testing with margins on both sides.

// NodeTestPolicy is the hardware change limit these cases pass to RegisterNode (the coordinator
// default: 3 changes per rolling 60 minutes).
var NodeTestPolicy = domain.HardwareChangePolicy{MaxChanges: domain.DefaultHardwareMaxChanges, Window: domain.DefaultHardwareChangeWindow}

// NodeTestInterval is the telemetry interval these cases assign (the coordinator default).
const NodeTestInterval = domain.DefaultTelemetryInterval

// NodeHardwareRow is one stored node_hardware row, every column. Timestamps are UTC RFC 3339 strings
// so rows compare with reflect.DeepEqual.
type NodeHardwareRow struct {
	Version         int
	ContractVersion int
	AgentVersion    string
	Hardware        domain.NodeHardware
	ContentHash     string
	ReportedAt      string
}

// NodeTelemetryRow is the stored node_telemetry row, every column.
type NodeTelemetryRow struct {
	ContractVersion int
	SessionID       string
	Seq             int64
	ReceivedAt      string
	SampledAt       string
	ExpiresAt       string
	Telemetry       domain.NodeTelemetry
}

// NodeDump is the raw stored state of one node: the nodes row, every hardware row in ascending
// version, and the telemetry row (nil when none). It is read straight from storage, so it sees
// columns the NodeView hides (session_id, seq, content_hash).
type NodeDump struct {
	Exists      bool
	DisplayName string
	CreatedAt   string
	LastSeenAt  string
	// TelemetryIntervalMS is nodes.telemetry_interval_ms.
	TelemetryIntervalMS int64
	Hardware            []NodeHardwareRow
	Telemetry           *NodeTelemetryRow
}

// NodeHarness pairs a repository with the backend-specific hooks the node cases need.
type NodeHarness struct {
	Repo storage.Repository
	// Advance moves repository time forward by d (the injected clock in memory; in PostgreSQL every
	// stored node timestamp is moved back by d, which is the same for every comparison made).
	Advance func(t *testing.T, d time.Duration)
	// Dump reads the raw stored state of a node.
	Dump func(t *testing.T, nodeID string) NodeDump
}

func i64p(v int64) *int64         { return &v }
func strp(v string) *string       { return &v }
func sameDump(a, b NodeDump) bool { return reflect.DeepEqual(a, b) }

// NodeTestID returns the n-th deterministic, valid node (or session) UUID.
func NodeTestID(n int) string {
	return fmt.Sprintf("%08x-0000-4000-8000-%012x", 0xabc00000+n, n)
}

// nodeHW returns a complete hardware inventory that differs for every value of mem.
func nodeHW(mem int64) domain.NodeHardware {
	return domain.NodeHardware{
		OS: "linux", Arch: "amd64", CPUModel: strp("Test CPU"), CPULogicalCores: i64p(8), CPUPhysicalCores: i64p(4),
		MemoryTotalBytes: i64p(mem), DiskTotalBytes: i64p(1 << 40),
	}
}

func nodeRegistration(id, name string, mem int64) domain.NodeRegistration {
	return domain.NodeRegistration{NodeID: id, DisplayName: name, ContractVersion: domain.ContractVersion, AgentVersion: "v1.0.0", Hardware: nodeHW(mem)}
}

func telemetryReport(session string, seq, ageMS, load int64) domain.NodeTelemetryReport {
	return domain.NodeTelemetryReport{
		ContractVersion: domain.ContractVersion, SessionID: session, Seq: seq, SampleAgeMS: ageMS,
		NodeTelemetry: domain.NodeTelemetry{CPULoad1mMilli: i64p(load), MemoryAvailableBytes: i64p(1000 + load), DiskFreeBytes: nil},
	}
}

func mustRegister(t *testing.T, h NodeHarness, reg domain.NodeRegistration) *domain.NodeRegistrationResult {
	t.Helper()
	res, err := h.Repo.RegisterNode(context.Background(), reg, NodeTestPolicy, NodeTestInterval)
	if err != nil {
		t.Fatalf("RegisterNode(%s, %q, mem=%d): %v", reg.NodeID, reg.DisplayName, *reg.Hardware.MemoryTotalBytes, err)
	}
	return res
}

// ageNodes lets time pass after registration so that the sample ages used by the telemetry cases
// below (10 ms to 1.5 s) cannot put sampled_at before created_at, which the repositories reject
// (ADR-0022 Section 3.3 rule, enforced by storage). It is test setup only: no sleep, a repository
// clock advance in memory and a direct timestamp shift in PostgreSQL (NodeHarness.Advance).
func ageNodes(t *testing.T, h NodeHarness) {
	t.Helper()
	h.Advance(t, time.Hour)
}

func mustTelemetry(t *testing.T, h NodeHarness, nodeID string, r domain.NodeTelemetryReport) {
	t.Helper()
	if err := h.Repo.RecordNodeTelemetry(context.Background(), nodeID, r, NodeTestInterval); err != nil {
		t.Fatalf("RecordNodeTelemetry(session %s seq %d): %v", r.SessionID, r.Seq, err)
	}
}

func mustGetNode(t *testing.T, h NodeHarness, id string) *domain.NodeView {
	t.Helper()
	v, err := h.Repo.GetNode(context.Background(), id)
	if err != nil {
		t.Fatalf("GetNode(%s): %v", id, err)
	}
	return v
}

func hwVersions(d NodeDump) []int {
	out := make([]int, 0, len(d.Hardware))
	for _, r := range d.Hardware {
		out = append(out, r.Version)
	}
	return out
}

func expectRateLimited(t *testing.T, err error, wantRetry time.Duration) {
	t.Helper()
	if !errors.Is(err, domain.ErrNodeRateLimited) {
		t.Fatalf("expected a rate limit error, got %v", err)
	}
	var rl *domain.NodeRateLimitedError
	if !errors.As(err, &rl) {
		t.Fatalf("rate limit error %T does not carry RetryAfter", err)
	}
	if rl.RetryAfter != wantRetry || rl.RetryAfter%time.Second != 0 {
		t.Fatalf("RetryAfter = %v, want exactly %v (whole seconds)", rl.RetryAfter, wantRetry)
	}
}

// RunNodeRegisterIdempotentConformance: the same ID registering twice leaves one nodes row and
// updates display_name; a second ID is a second row. (ADR-0022 Section 8.1, mutant N1.)
func RunNodeRegisterIdempotentConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	ctx := context.Background()
	a, b := NodeTestID(1), NodeTestID(2)

	if res := mustRegister(t, h, nodeRegistration(a, "first", 100)); res.HardwareVersion != 1 {
		t.Fatalf("first registration hardware version = %d, want 1", res.HardwareVersion)
	}
	h.Advance(t, time.Second)
	if res := mustRegister(t, h, nodeRegistration(a, "renamed", 100)); res.HardwareVersion != 1 {
		t.Fatalf("second registration hardware version = %d, want 1", res.HardwareVersion)
	}
	nodes, err := h.Repo.ListNodes(ctx, "", domain.MaxNodePageSize)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("after two registrations of one ID: ListNodes = %d nodes (err=%v), want 1", len(nodes), err)
	}
	v := mustGetNode(t, h, a)
	if v.DisplayName != "renamed" {
		t.Fatalf("display_name = %q, want \"renamed\"", v.DisplayName)
	}
	d := h.Dump(t, a)
	// The row is the same row, not a new one: its created_at is still the first registration's, one
	// second (plus the real time the test took, in PostgreSQL) before the second registration wrote
	// last_seen_at. A new row would have created_at == last_seen_at.
	created, err1 := time.Parse(time.RFC3339Nano, d.CreatedAt)
	seen, err2 := time.Parse(time.RFC3339Nano, d.LastSeenAt)
	if err1 != nil || err2 != nil {
		t.Fatalf("unparseable node timestamps: %q %q", d.CreatedAt, d.LastSeenAt)
	}
	if gap := seen.Sub(created); gap < time.Second || gap > time.Second+2*time.Second {
		t.Fatalf("last_seen_at - created_at = %v, want about 1s: the node row was replaced instead of updated", gap)
	}
	if len(d.Hardware) != 1 {
		t.Fatalf("hardware rows = %v, want exactly version 1", hwVersions(d))
	}

	mustRegister(t, h, nodeRegistration(b, "other", 100))
	if nodes, _ := h.Repo.ListNodes(ctx, "", domain.MaxNodePageSize); len(nodes) != 2 {
		t.Fatalf("a second node ID did not create a second node: %d nodes", len(nodes))
	}
}

// RunNodeInvalidRegistrationConformance: an invalid registration is rejected with ErrInvalidRequest
// and writes nothing.
func RunNodeInvalidRegistrationConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	ctx := context.Background()
	bad := map[string]domain.NodeRegistration{}
	r := nodeRegistration(NodeTestID(1), "n", 1)
	r.NodeID = "NOT-A-UUID"
	bad["bad node id"] = r
	r = nodeRegistration(NodeTestID(1), "n", 1)
	r.ContractVersion = 99
	bad["unsupported contract version"] = r
	r = nodeRegistration(NodeTestID(1), "tab\there", 1)
	bad["control character in display_name"] = r
	r = nodeRegistration(NodeTestID(1), "n", -1)
	bad["negative memory"] = r
	for name, reg := range bad {
		_, err := h.Repo.RegisterNode(ctx, reg, NodeTestPolicy, NodeTestInterval)
		if !errors.Is(err, domain.ErrInvalidRequest) {
			t.Errorf("%s: err = %v, want ErrInvalidRequest", name, err)
		}
	}
	if nodes, err := h.Repo.ListNodes(ctx, "", domain.MaxNodePageSize); err != nil || len(nodes) != 0 {
		t.Fatalf("rejected registrations left %d nodes (err=%v)", len(nodes), err)
	}
}

// RunNodeHardwareVersionOnChangeOnlyConformance: the same content never adds a version (even long
// after); changed content adds exactly version + 1; a new agent_version alone is not a change.
// (Mutant N2.)
func RunNodeHardwareVersionOnChangeOnlyConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	if res := mustRegister(t, h, nodeRegistration(id, "n", 100)); res.HardwareVersion != 1 {
		t.Fatalf("version = %d, want 1", res.HardwareVersion)
	}
	h.Advance(t, NodeTestPolicy.Window+time.Second)
	if res := mustRegister(t, h, nodeRegistration(id, "n", 100)); res.HardwareVersion != 1 {
		t.Fatalf("same content after the interval: version = %d, want 1 (no new version)", res.HardwareVersion)
	}
	if got := hwVersions(h.Dump(t, id)); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("hardware rows after an unchanged registration = %v, want [1]", got)
	}

	if res := mustRegister(t, h, nodeRegistration(id, "n", 200)); res.HardwareVersion != 2 {
		t.Fatalf("changed content: version = %d, want 2", res.HardwareVersion)
	}
	h.Advance(t, NodeTestPolicy.Window+time.Second)
	agent := nodeRegistration(id, "n", 200)
	agent.AgentVersion = "v9.9.9"
	if res := mustRegister(t, h, agent); res.HardwareVersion != 2 {
		t.Fatalf("only agent_version changed: version = %d, want 2 (agent_version is not hashed)", res.HardwareVersion)
	}
	h.Advance(t, NodeTestPolicy.Window+time.Second)
	if res := mustRegister(t, h, nodeRegistration(id, "n", 300)); res.HardwareVersion != 3 {
		t.Fatalf("second change: version = %d, want 3", res.HardwareVersion)
	}
	d := h.Dump(t, id)
	if got := hwVersions(d); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Fatalf("hardware rows = %v, want [1 2 3]", got)
	}
	for _, row := range d.Hardware {
		want := nodeHW(int64(row.Version) * 100).ContentHash()
		if row.ContentHash != want {
			t.Errorf("version %d stored content_hash = %s, want the domain ContentHash %s", row.Version, row.ContentHash, want)
		}
	}
	if cur := mustGetNode(t, h, id).Hardware; cur == nil || cur.Version != 3 || *cur.MemoryTotalBytes != 300 {
		t.Fatalf("current hardware view = %+v, want version 3 with memory 300", cur)
	}
}

// RunNodeHardwareHistoryKeepsLatest10Conformance: after 25 accepted changes exactly the newest 10
// versions remain, the current one is the highest, and an 11th row never exists. (Mutant N10.)
func RunNodeHardwareHistoryKeepsLatest10Conformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	const changes = 25
	for i := 1; i <= changes; i++ {
		if i > 1 {
			h.Advance(t, NodeTestPolicy.Window+time.Second)
		}
		if res := mustRegister(t, h, nodeRegistration(id, "n", int64(i))); res.HardwareVersion != i {
			t.Fatalf("change %d: version = %d, want %d", i, res.HardwareVersion, i)
		}
		d := h.Dump(t, id)
		if len(d.Hardware) > domain.MaxHardwareHistory {
			t.Fatalf("after change %d the node holds %d hardware rows, want at most %d: %v", i, len(d.Hardware), domain.MaxHardwareHistory, hwVersions(d))
		}
		if last := d.Hardware[len(d.Hardware)-1]; last.Version != i {
			t.Fatalf("after change %d the current (highest) row is version %d", i, last.Version)
		}
	}
	d := h.Dump(t, id)
	want := make([]int, 0, 10)
	for v := changes - domain.MaxHardwareHistory + 1; v <= changes; v++ {
		want = append(want, v)
	}
	if got := hwVersions(d); !reflect.DeepEqual(got, want) {
		t.Fatalf("surviving versions = %v, want exactly the newest 10: %v", got, want)
	}
	if cur := mustGetNode(t, h, id).Hardware; cur == nil || cur.Version != changes || *cur.MemoryTotalBytes != changes {
		t.Fatalf("current hardware = %+v, want version %d", cur, changes)
	}
}

// fillWindow registers id at version 1 and then three changed versions, one every 10 s, so the
// window holds exactly MaxChanges changes: v1 at 0 s (never counted), v2 at 10 s, v3 at 20 s, v4 at
// 30 s; repository time ends at 40 s.
func fillWindow(t *testing.T, h NodeHarness, id string) {
	t.Helper()
	mustRegister(t, h, nodeRegistration(id, "kept", 100))
	for v := 2; v <= 4; v++ {
		h.Advance(t, 10*time.Second)
		if res := mustRegister(t, h, nodeRegistration(id, "kept", int64(100*v))); res.HardwareVersion != v {
			t.Fatalf("change to version %d inside the limit: got version %d", v, res.HardwareVersion)
		}
	}
	h.Advance(t, 10*time.Second)
}

// RunNodeHardwareRateLimitRejectsChangeInsideIntervalConformance (OD-23): with three changes in the
// window (version 1 inside the window and not counted), a fourth change is rejected with the rate
// limit error and Retry-After = oldest counted change + window - now, and writes nothing:
// display_name, last_seen_at, the interval and the hardware history stay byte-identical. One second
// before the oldest change leaves the window it is still rejected. (Mutants N13, N15.)
func RunNodeHardwareRateLimitRejectsInsideIntervalConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	fillWindow(t, h, id)
	before := h.Dump(t, id)

	_, err := h.Repo.RegisterNode(context.Background(), nodeRegistration(id, "must-not-be-written", 900), NodeTestPolicy, 20*time.Second)
	expectRateLimited(t, err, NodeTestPolicy.Window-30*time.Second) // v2 at 10 s leaves at 10 s + 60 min; now 40 s
	after := h.Dump(t, id)
	if after.DisplayName != "kept" || after.LastSeenAt != before.LastSeenAt || after.TelemetryIntervalMS != before.TelemetryIntervalMS {
		t.Fatalf("a rejected registration changed the nodes row: before %+v after %+v", before, after)
	}
	if !sameDump(before, after) {
		t.Fatalf("a rejected registration changed stored state:\nbefore %+v\nafter  %+v", before, after)
	}

	// Margin: one second before v2 leaves the window it is still rejected, with a retry hint of 1 s.
	h.Advance(t, NodeTestPolicy.Window-30*time.Second-time.Second)
	before = h.Dump(t, id)
	_, err = h.Repo.RegisterNode(context.Background(), nodeRegistration(id, "must-not-be-written", 900), NodeTestPolicy, NodeTestInterval)
	expectRateLimited(t, err, time.Second)
	if after := h.Dump(t, id); !sameDump(before, after) {
		t.Fatalf("a rejected registration (window minus 1 s) changed stored state")
	}
}

// RunNodeHardwareRateLimitAllowsAfterIntervalConformance (OD-23): once the oldest counted change has
// left the window the next change is accepted; that refills the window, so a further change right
// after it is rejected until the next oldest leaves. Repository time moved, not a sleep.
func RunNodeHardwareRateLimitAllowsAfterIntervalConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	fillWindow(t, h, id)

	h.Advance(t, NodeTestPolicy.Window-30*time.Second+time.Second) // now 10 s + 60 min + 1 s: v2 has left
	res, err := h.Repo.RegisterNode(context.Background(), nodeRegistration(id, "n", 900), NodeTestPolicy, NodeTestInterval)
	if err != nil {
		t.Fatalf("after the oldest change left the window: %v", err)
	}
	if res.HardwareVersion != 5 {
		t.Fatalf("version = %d, want 5", res.HardwareVersion)
	}
	// v3 (20 s), v4 (30 s) and v5 (now) fill the window again; v3 leaves at 20 s + 60 min, 9 s from now.
	_, err = h.Repo.RegisterNode(context.Background(), nodeRegistration(id, "n", 1000), NodeTestPolicy, NodeTestInterval)
	expectRateLimited(t, err, 9*time.Second)
}

// RunNodeHardwareRateLimitUnchangedNeverLimitedConformance: an unchanged hash is never limited, not
// even with a full window, and never adds a hardware row; the nodes row is written only when the name
// changed or last_seen_at is at least domain.NodeLastSeenRefresh old. (Mutant N14.)
func RunNodeHardwareRateLimitUnchangedNeverLimitedConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	fillWindow(t, h, id)                     // current hardware: version 4, mem 400; the window is full
	h.Advance(t, domain.NodeLastSeenRefresh) // so the first repeat below refreshes last_seen_at once
	mustRegister(t, h, nodeRegistration(id, "n", 400))
	first := h.Dump(t, id)

	for i := 0; i < 5; i++ {
		if res := mustRegister(t, h, nodeRegistration(id, "n", 400)); res.HardwareVersion != 4 {
			t.Fatalf("repeat %d: version = %d, want 4", i, res.HardwareVersion)
		}
	}
	if d := h.Dump(t, id); !sameDump(first, d) {
		t.Fatalf("unchanged registrations inside the refresh wrote something:\nbefore %+v\nafter  %+v", first, d)
	}

	// Still inside the refresh, but the name changed: the nodes row is written (and only it).
	h.Advance(t, 5*time.Second)
	first = h.Dump(t, id) // re-read after the advance (PostgreSQL moves stored timestamps)
	mustRegister(t, h, nodeRegistration(id, "renamed", 400))
	d := h.Dump(t, id)
	if d.DisplayName != "renamed" || d.LastSeenAt == first.LastSeenAt {
		t.Fatalf("a name change was not written: %+v", d)
	}
	if !reflect.DeepEqual(d.Hardware, first.Hardware) {
		t.Fatalf("a name change touched the hardware rows")
	}

	// Same name, refresh minus 2 s since last_seen_at: not written.
	h.Advance(t, domain.NodeLastSeenRefresh-2*time.Second)
	afterRename := h.Dump(t, id)
	mustRegister(t, h, nodeRegistration(id, "renamed", 400))
	if d := h.Dump(t, id); !sameDump(afterRename, d) {
		t.Fatalf("an unchanged registration inside the refresh wrote the nodes row")
	}
	// Same name, refresh plus 1 s since last_seen_at: last_seen_at is refreshed.
	h.Advance(t, 3*time.Second)
	afterRename = h.Dump(t, id)
	hwBefore := afterRename.Hardware
	mustRegister(t, h, nodeRegistration(id, "renamed", 400))
	d = h.Dump(t, id)
	if d.LastSeenAt == afterRename.LastSeenAt {
		t.Fatalf("last_seen_at older than the refresh was not refreshed")
	}
	if !reflect.DeepEqual(d.Hardware, hwBefore) {
		t.Fatalf("a last_seen_at refresh touched the hardware rows")
	}
}

// RunNodeRateLimitErrorCarriesRetryAfterConformance: the rate limit error matches
// domain.ErrNodeRateLimited and carries RetryAfter as exact whole seconds, rounded up from the
// repository clock, never below one second.
func RunNodeRateLimitErrorCarriesRetryAfterConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	fillWindow(t, h, id) // now 40 s; v2 at 10 s leaves the window at 3610 s
	steps := []struct {
		advance time.Duration // cumulative now after this step: 40 s, 40.25 s, 3609.5 s
		want    time.Duration
	}{
		{0, 3570 * time.Second},                                // 3570 s minus a few ms rounds up to 3570
		{250 * time.Millisecond, 3570 * time.Second},           // 3569.75 s rounds up to 3570
		{3569*time.Second + 250*time.Millisecond, time.Second}, // 0.5 s rounds up to 1
	}
	for _, s := range steps {
		if s.advance > 0 {
			h.Advance(t, s.advance)
		}
		_, err := h.Repo.RegisterNode(context.Background(), nodeRegistration(id, "n", 900), NodeTestPolicy, NodeTestInterval)
		expectRateLimited(t, err, s.want)
		var rl *domain.NodeRateLimitedError
		if errors.As(err, &rl) && time.Duration(rl.RetryAfterSeconds())*time.Second != s.want {
			t.Fatalf("RetryAfterSeconds = %d, want %d", rl.RetryAfterSeconds(), int(s.want/time.Second))
		}
	}
}

// RunNodeHardwareChangeLimitConcurrentConformance (OD-23): many registrations of one node with
// different contents at once never get past the limit. The decision runs under the per-node lock
// (FOR NO KEY UPDATE in PostgreSQL, the mutex in memory), so exactly MaxChanges of them are accepted
// as versions 2..MaxChanges+1 and the rest get the rate limit error.
func RunNodeHardwareChangeLimitConcurrentConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	mustRegister(t, h, nodeRegistration(id, "n", 1))
	const n = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	versions := make([]int, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			res, err := h.Repo.RegisterNode(context.Background(), nodeRegistration(id, "n", int64(1000+i)), NodeTestPolicy, NodeTestInterval)
			errs[i] = err
			if err == nil {
				versions[i] = res.HardwareVersion
			}
		}(i)
	}
	close(start)
	wg.Wait()
	var accepted []int
	for i, err := range errs {
		switch {
		case err == nil:
			accepted = append(accepted, versions[i])
		case !errors.Is(err, domain.ErrNodeRateLimited):
			t.Fatalf("registration %d: %v, want success or the rate limit error", i, err)
		}
	}
	sort.Ints(accepted)
	if want := []int{2, 3, 4}; !reflect.DeepEqual(accepted, want) {
		t.Fatalf("accepted versions = %v, want exactly %v", accepted, want)
	}
	if got := hwVersions(h.Dump(t, id)); !reflect.DeepEqual(got, []int{1, 2, 3, 4}) {
		t.Fatalf("stored versions = %v, want [1 2 3 4]", got)
	}
}

// RunNodeTelemetryOutOfOrderRejectedConformance: same session, a lower seq is rejected with
// ErrTelemetryOutOfOrder and the stored row (every column, received_at included) is unchanged.
// (Mutants N20, N23.)
func RunNodeTelemetryOutOfOrderRejectedConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	mustRegister(t, h, nodeRegistration(id, "n", 100))
	s := NodeTestID(100)
	ageNodes(t, h)
	mustTelemetry(t, h, id, telemetryReport(s, 5, 120, 500))
	h.Advance(t, time.Second) // a rewritten received_at would now differ
	before := h.Dump(t, id)

	for _, seq := range []int64{4, 3, 1} {
		err := h.Repo.RecordNodeTelemetry(context.Background(), id, telemetryReport(s, seq, 999, 9000+seq), NodeTestInterval)
		if !errors.Is(err, domain.ErrTelemetryOutOfOrder) {
			t.Fatalf("seq %d after 5 in the same session: err = %v, want ErrTelemetryOutOfOrder", seq, err)
		}
		if after := h.Dump(t, id); !sameDump(before, after) {
			t.Fatalf("a rejected report (seq %d) changed stored state:\nbefore %+v\nafter  %+v", seq, before, after)
		}
	}
	if before.Telemetry == nil || before.Telemetry.Seq != 5 {
		t.Fatalf("stored telemetry = %+v, want seq 5", before.Telemetry)
	}
	// A greater seq of the same session is accepted and replaces the sample.
	mustTelemetry(t, h, id, telemetryReport(s, 6, 0, 700))
	if tv := mustGetNode(t, h, id).Telemetry; tv == nil || *tv.CPULoad1mMilli != 700 {
		t.Fatalf("telemetry after seq 6 = %+v, want load 700", tv)
	}
}

// RunNodeTelemetryReplaySameSeqRejectedConformance: same session, equal seq is rejected and the
// stored row is unchanged. (Mutant N21.)
func RunNodeTelemetryReplaySameSeqRejectedConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	mustRegister(t, h, nodeRegistration(id, "n", 100))
	s := NodeTestID(100)
	ageNodes(t, h)
	mustTelemetry(t, h, id, telemetryReport(s, 7, 10, 500))
	h.Advance(t, time.Second)
	before := h.Dump(t, id)
	err := h.Repo.RecordNodeTelemetry(context.Background(), id, telemetryReport(s, 7, 20, 600), NodeTestInterval)
	if !errors.Is(err, domain.ErrTelemetryOutOfOrder) {
		t.Fatalf("replay of seq 7: err = %v, want ErrTelemetryOutOfOrder", err)
	}
	if after := h.Dump(t, id); !sameDump(before, after) {
		t.Fatalf("a replayed report changed stored state:\nbefore %+v\nafter  %+v", before, after)
	}
}

// RunNodeTelemetryNewSessionAcceptedAfterRestartConformance: a new session_id with seq 1 is accepted
// when the stored seq is far higher and replaces the sample; the same seq in a different session is
// accepted. (Mutant N22.)
func RunNodeTelemetryNewSessionAcceptedAfterRestartConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	mustRegister(t, h, nodeRegistration(id, "n", 100))
	s1, s2, s3 := NodeTestID(101), NodeTestID(102), NodeTestID(103)

	ageNodes(t, h)
	mustTelemetry(t, h, id, telemetryReport(s1, 100000, 10, 500))
	h.Advance(t, time.Second)
	mustTelemetry(t, h, id, telemetryReport(s2, 1, 10, 800)) // worker restart: new session, seq 1
	d := h.Dump(t, id)
	if d.Telemetry == nil || d.Telemetry.SessionID != s2 || d.Telemetry.Seq != 1 || *d.Telemetry.Telemetry.CPULoad1mMilli != 800 {
		t.Fatalf("stored telemetry after the restart = %+v, want session %s seq 1 load 800", d.Telemetry, s2)
	}
	// The new session continues strictly: seq 1 again is a replay.
	if err := h.Repo.RecordNodeTelemetry(context.Background(), id, telemetryReport(s2, 1, 10, 900), NodeTestInterval); !errors.Is(err, domain.ErrTelemetryOutOfOrder) {
		t.Fatalf("seq 1 of the live session again: err = %v, want ErrTelemetryOutOfOrder", err)
	}
	// Same seq in a different session is accepted.
	mustTelemetry(t, h, id, telemetryReport(s3, 1, 10, 950))
	if d := h.Dump(t, id); d.Telemetry.SessionID != s3 || *d.Telemetry.Telemetry.CPULoad1mMilli != 950 {
		t.Fatalf("same seq in a different session was not accepted: %+v", d.Telemetry)
	}
}

// RunNodeTelemetryOlderSessionAfterNewerIsAcceptedConformance documents a KNOWN WEAKNESS of the
// ADR-0022 Section 3.3 rule (task V2-1b clarification K4; threat T11): a report from an OLDER
// session that arrives after a newer session's report has a different session_id and is therefore
// ACCEPTED and replaces the stored sample; the next report of the live session is accepted again for
// the same reason. This test pins the behaviour as the rule defines it. It is not a requirement that
// a late old-session report be accepted, and no new transition rule is invented: the ADR amendment
// owns any change.
func RunNodeTelemetryOlderSessionAfterNewerIsAcceptedConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	mustRegister(t, h, nodeRegistration(id, "n", 100))
	older, newer := NodeTestID(101), NodeTestID(102)

	ageNodes(t, h)
	mustTelemetry(t, h, id, telemetryReport(older, 5, 10, 500))
	mustTelemetry(t, h, id, telemetryReport(newer, 3, 10, 600)) // the worker restarted
	// A delayed report of the OLDER session arrives now: accepted, replaces the newer sample.
	mustTelemetry(t, h, id, telemetryReport(older, 6, 10, 700))
	if d := h.Dump(t, id); d.Telemetry.SessionID != older || d.Telemetry.Seq != 6 || *d.Telemetry.Telemetry.CPULoad1mMilli != 700 {
		t.Fatalf("older session after newer: stored %+v, want the older session's seq 6 (accepted by the rule)", d.Telemetry)
	}
	// The live (newer) session's next report is accepted again, because its session differs now.
	mustTelemetry(t, h, id, telemetryReport(newer, 4, 10, 800))
	if d := h.Dump(t, id); d.Telemetry.SessionID != newer || d.Telemetry.Seq != 4 {
		t.Fatalf("live session next report: stored %+v, want the newer session's seq 4", d.Telemetry)
	}
}

// RunNodeTelemetrySampleAgeBeforeCreatedAtRejectedConformance: a sample_age_ms that puts sampled_at
// strictly before the node's created_at is ErrInvalidRequest and writes nothing (no row for a first
// report; every column, received_at included, unchanged otherwise). The outcome order is unknown node,
// then this rule, then the session and sequence rule. This case does NOT use ageNodes: it controls
// its own timing, with margins on both sides and no sleeps. The node is 10 s old after the first
// Advance (PostgreSQL adds a few real milliseconds, far below the 1 s margins).
// (Mutants: created_at check removed from either repository, check after the write, rejected path
// writing received_at.)
func RunNodeTelemetrySampleAgeBeforeCreatedAtRejectedConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	ctx := context.Background()
	id := NodeTestID(1)
	mustRegister(t, h, nodeRegistration(id, "n", 100))
	h.Advance(t, 10*time.Second)
	s := NodeTestID(100)

	// First report, age = elapsed + 1 s: rejected, and no telemetry row is created.
	beforeFirst := h.Dump(t, id)
	err := h.Repo.RecordNodeTelemetry(ctx, id, telemetryReport(s, 1, 11000, 500), NodeTestInterval)
	if !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatalf("first report with age elapsed+1s: err = %v, want ErrInvalidRequest", err)
	}
	if after := h.Dump(t, id); after.Telemetry != nil || !sameDump(beforeFirst, after) {
		t.Fatalf("a rejected first report wrote state:\nbefore %+v\nafter  %+v", beforeFirst, after)
	}

	// Age 0 is accepted (well inside the margin).
	mustTelemetry(t, h, id, telemetryReport(s, 1, 0, 500))
	h.Advance(t, time.Second) // a rewritten received_at would now differ; the node is 11 s old
	before := h.Dump(t, id)
	if before.Telemetry == nil || before.Telemetry.Seq != 1 {
		t.Fatalf("stored telemetry = %+v, want seq 1", before.Telemetry)
	}

	// A greater seq with age elapsed+1s (12 s): rejected, stored sample byte-identical.
	err = h.Repo.RecordNodeTelemetry(ctx, id, telemetryReport(s, 2, 12000, 999), NodeTestInterval)
	if !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatalf("report with age elapsed+1s: err = %v, want ErrInvalidRequest", err)
	}
	if after := h.Dump(t, id); !sameDump(before, after) {
		t.Fatalf("a rejected report changed stored state:\nbefore %+v\nafter  %+v", before, after)
	}

	// Order of outcomes: the same report that is also a replay (same session, seq 1) is a 400-class
	// error, not ErrTelemetryOutOfOrder; and an unknown node is ErrNodeNotFound first.
	err = h.Repo.RecordNodeTelemetry(ctx, id, telemetryReport(s, 1, 12000, 999), NodeTestInterval)
	if !errors.Is(err, domain.ErrInvalidRequest) || errors.Is(err, domain.ErrTelemetryOutOfOrder) {
		t.Fatalf("replay with an impossible age: err = %v, want ErrInvalidRequest before ErrTelemetryOutOfOrder", err)
	}
	err = h.Repo.RecordNodeTelemetry(ctx, NodeTestID(9), telemetryReport(s, 1, 12000, 999), NodeTestInterval)
	if !errors.Is(err, domain.ErrNodeNotFound) {
		t.Fatalf("unknown node with an impossible age: err = %v, want ErrNodeNotFound first", err)
	}
	if after := h.Dump(t, id); !sameDump(before, after) {
		t.Fatalf("rejected reports changed stored state:\nbefore %+v\nafter  %+v", before, after)
	}

	// Age elapsed minus 1 s (10 s of 11 s) is accepted.
	mustTelemetry(t, h, id, telemetryReport(s, 2, 10000, 700))
	if d := h.Dump(t, id); d.Telemetry.Seq != 2 {
		t.Fatalf("report with age elapsed-1s was not stored: %+v", d.Telemetry)
	}
}

// RunNodeTelemetrySampledAtEqualsCheckedValueConformance: after an accepted report with age A,
// sampled_at equals received_at minus A to the millisecond, so the value that was checked against
// created_at is the value that is stored (one clock reading decides and stores).
func RunNodeTelemetrySampledAtEqualsCheckedValueConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	mustRegister(t, h, nodeRegistration(id, "n", 100))
	ageNodes(t, h)
	s := NodeTestID(100)
	for i, age := range []int64{0, 1, 1234, 600000} {
		mustTelemetry(t, h, id, telemetryReport(s, int64(i+1), age, 5))
		d := h.Dump(t, id)
		recv, err1 := time.Parse(time.RFC3339Nano, d.Telemetry.ReceivedAt)
		samp, err2 := time.Parse(time.RFC3339Nano, d.Telemetry.SampledAt)
		if err1 != nil || err2 != nil {
			t.Fatalf("parse stored timestamps: %v %v", err1, err2)
		}
		if got := recv.Sub(samp).Milliseconds(); got != age {
			t.Fatalf("age %d ms: received_at - sampled_at = %d ms, want %d", age, got, age)
		}
	}
}

// RunNodeTelemetryUnknownNodeConformance: telemetry for an unregistered node is ErrNodeNotFound,
// for a first report and for a high seq, never ErrTelemetryOutOfOrder, and nothing is created.
// (Mutant N31.)
func RunNodeTelemetryUnknownNodeConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	unknown := NodeTestID(9)
	for _, seq := range []int64{1, 2, 1 << 40, domain.MaxTelemetrySeq} {
		err := h.Repo.RecordNodeTelemetry(context.Background(), unknown, telemetryReport(NodeTestID(100), seq, 0, 1), NodeTestInterval)
		if !errors.Is(err, domain.ErrNodeNotFound) || errors.Is(err, domain.ErrTelemetryOutOfOrder) {
			t.Fatalf("seq %d for an unknown node: err = %v, want ErrNodeNotFound", seq, err)
		}
	}
	if _, err := h.Repo.GetNode(context.Background(), unknown); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Fatalf("GetNode of an unknown node: err = %v, want ErrNodeNotFound", err)
	}
	if d := h.Dump(t, unknown); d.Exists || d.Telemetry != nil {
		t.Fatalf("telemetry for an unknown node created state: %+v", d)
	}
	// An invalid report is a request error whatever the node.
	bad := telemetryReport("nope", 1, 0, 1)
	if err := h.Repo.RecordNodeTelemetry(context.Background(), unknown, bad, NodeTestInterval); !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatalf("invalid report: err = %v, want ErrInvalidRequest", err)
	}
}

// RunNodeTelemetryDoesNotTouchHardwareConformance: telemetry leaves the node_hardware rows and the
// nodes row (display_name, created_at, last_seen_at) byte-identical. (Mutant N3.)
func RunNodeTelemetryDoesNotTouchHardwareConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	mustRegister(t, h, nodeRegistration(id, "n", 100))
	h.Advance(t, 5*time.Second)
	before := h.Dump(t, id)
	s := NodeTestID(100)
	// No Advance between the reports: in PostgreSQL an advance would move the stored timestamps and
	// the comparison below must see only what telemetry itself writes.
	for seq := int64(1); seq <= 3; seq++ {
		mustTelemetry(t, h, id, telemetryReport(s, seq, 50, 100*seq))
	}
	after := h.Dump(t, id)
	if after.Telemetry == nil {
		t.Fatal("no telemetry stored")
	}
	if !reflect.DeepEqual(before.Hardware, after.Hardware) {
		t.Fatalf("telemetry changed the hardware rows:\nbefore %+v\nafter  %+v", before.Hardware, after.Hardware)
	}
	if before.DisplayName != after.DisplayName || before.CreatedAt != after.CreatedAt || before.LastSeenAt != after.LastSeenAt {
		t.Fatalf("telemetry changed the nodes row:\nbefore %+v\nafter  %+v", before, after)
	}
}

// RunNodeUnknownStaysNullConformance: absent fields read back nil, not 0; a sent 0 reads back 0.
// (Mutant N4.)
func RunNodeUnknownStaysNullConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	unknownID, zeroID := NodeTestID(1), NodeTestID(2)

	unknown := domain.NodeRegistration{NodeID: unknownID, ContractVersion: 1, Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64"}}
	mustRegister(t, h, unknown)
	hw := mustGetNode(t, h, unknownID).Hardware
	if hw == nil {
		t.Fatal("no hardware view")
	}
	if hw.CPUModel != nil || hw.CPULogicalCores != nil || hw.CPUPhysicalCores != nil || hw.MemoryTotalBytes != nil ||
		hw.DiskTotalBytes != nil || hw.GPUCount != nil || hw.GPUModel != nil || hw.GPUVRAMTotalBytes != nil {
		t.Fatalf("absent hardware fields did not read back as nil: %+v", hw.NodeHardware)
	}
	mustTelemetry(t, h, unknownID, domain.NodeTelemetryReport{ContractVersion: 1, SessionID: NodeTestID(100), Seq: 1})
	if tv := mustGetNode(t, h, unknownID).Telemetry; tv == nil || tv.CPULoad1mMilli != nil || tv.MemoryAvailableBytes != nil || tv.DiskFreeBytes != nil {
		t.Fatalf("absent telemetry fields did not read back as nil: %+v", tv)
	}

	zero := domain.NodeRegistration{NodeID: zeroID, ContractVersion: 1, Hardware: domain.NodeHardware{
		OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(0), DiskTotalBytes: i64p(0), GPUCount: i64p(0), GPUVRAMTotalBytes: i64p(0)}}
	mustRegister(t, h, zero)
	hw = mustGetNode(t, h, zeroID).Hardware
	for name, p := range map[string]*int64{"memory_total_bytes": hw.MemoryTotalBytes, "disk_total_bytes": hw.DiskTotalBytes, "gpu_count": hw.GPUCount, "gpu_vram_total_bytes": hw.GPUVRAMTotalBytes} {
		if p == nil || *p != 0 {
			t.Errorf("a sent 0 for %s read back as %v, want 0", name, p)
		}
	}
	if hw.CPUModel != nil || hw.CPULogicalCores != nil {
		t.Errorf("fields that were not sent read back non-nil next to sent zeros: %+v", hw.NodeHardware)
	}
	z := int64(0)
	mustTelemetry(t, h, zeroID, domain.NodeTelemetryReport{ContractVersion: 1, SessionID: NodeTestID(101), Seq: 1,
		NodeTelemetry: domain.NodeTelemetry{CPULoad1mMilli: &z, MemoryAvailableBytes: &z, DiskFreeBytes: &z}})
	tv := mustGetNode(t, h, zeroID).Telemetry
	if tv == nil || tv.CPULoad1mMilli == nil || *tv.CPULoad1mMilli != 0 || tv.MemoryAvailableBytes == nil || *tv.MemoryAvailableBytes != 0 || tv.DiskFreeBytes == nil || *tv.DiskFreeBytes != 0 {
		t.Fatalf("sent 0 telemetry did not read back as 0: %+v", tv)
	}
	// Distinct unknown versus zero content hashes are stored distinctly.
	if hu, hz := h.Dump(t, unknownID).Hardware[0].ContentHash, h.Dump(t, zeroID).Hardware[0].ContentHash; hu == hz {
		t.Fatal("unknown and zero hardware stored the same content_hash")
	}
}

// RunNodeViewsConformance: the read model. ListNodes is ordered by ID; WorkerIDs are the workers
// that name the node, sorted; telemetry shows received_at and sampled_at = received_at - the sample
// age and nothing else of the write path; a node without telemetry reads nil.
func RunNodeViewsConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	ctx := context.Background()
	b, a := NodeTestID(2), NodeTestID(1)
	mustRegister(t, h, nodeRegistration(b, "bee", 100))
	mustRegister(t, h, nodeRegistration(a, "ay", 100))
	for _, w := range []struct{ id, node string }{{"w_z", a}, {"w_a", a}, {"w_m", b}} {
		node := w.node
		if err := h.Repo.UpsertWorker(ctx, &domain.Worker{ID: w.id, Version: "v", TotalSlots: 1, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{"echo"}, NodeID: &node}); err != nil {
			t.Fatalf("UpsertWorker(%s): %v", w.id, err)
		}
	}
	if err := h.Repo.UpsertWorker(ctx, &domain.Worker{ID: "w_legacy", Version: "v", TotalSlots: 1, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{"echo"}}); err != nil {
		t.Fatal(err)
	}
	ageNodes(t, h)
	mustTelemetry(t, h, a, telemetryReport(NodeTestID(100), 1, 1500, 321))

	nodes, err := h.Repo.ListNodes(ctx, "", domain.MaxNodePageSize)
	if err != nil || len(nodes) != 2 || nodes[0].ID != a || nodes[1].ID != b {
		t.Fatalf("ListNodes = %v (err=%v), want [%s %s]", nodes, err, a, b)
	}
	if !reflect.DeepEqual(nodes[0].WorkerIDs, []string{"w_a", "w_z"}) || !reflect.DeepEqual(nodes[1].WorkerIDs, []string{"w_m"}) {
		t.Fatalf("worker IDs = %v and %v, want [w_a w_z] and [w_m]", nodes[0].WorkerIDs, nodes[1].WorkerIDs)
	}
	if nodes[1].Telemetry != nil {
		t.Fatalf("node without telemetry has a telemetry view: %+v", nodes[1].Telemetry)
	}
	tv := nodes[0].Telemetry
	if tv == nil || *tv.CPULoad1mMilli != 321 || tv.ContractVersion != 1 {
		t.Fatalf("telemetry view = %+v", tv)
	}
	if got := tv.ReceivedAt.Sub(tv.SampledAt); got != 1500*time.Millisecond {
		t.Fatalf("received_at - sampled_at = %v, want 1.5s (the sample age)", got)
	}
	one, err := h.Repo.GetNode(ctx, a)
	if err != nil || !reflect.DeepEqual(one, nodes[0]) {
		t.Fatalf("GetNode and ListNodes disagree: %+v vs %+v (err=%v)", one, nodes[0], err)
	}
	if one.Hardware == nil || one.Hardware.Version != 1 || one.Hardware.AgentVersion != "v1.0.0" || one.Hardware.ContractVersion != 1 || one.Hardware.ReportedAt.IsZero() {
		t.Fatalf("hardware view = %+v", one.Hardware)
	}
}

// RunWorkerNodeIDRoundTripConformance: node_id is stored, read back by GetWorker and ListWorkers,
// shown on the node view, and reset to nil by a registration without it. (Mutant N8.)
func RunWorkerNodeIDRoundTripConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	ctx := context.Background()
	n1, n2 := NodeTestID(1), NodeTestID(2)
	mustRegister(t, h, nodeRegistration(n1, "one", 100))
	mustRegister(t, h, nodeRegistration(n2, "two", 100))
	upsert := func(node *string) {
		t.Helper()
		w := &domain.Worker{ID: "w1", Version: "v1", TotalSlots: 2, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{"echo"}, NodeID: node}
		if err := h.Repo.UpsertWorker(ctx, w); err != nil {
			t.Fatalf("UpsertWorker: %v", err)
		}
	}
	nodeOf := func() *string {
		t.Helper()
		w, err := h.Repo.GetWorker(ctx, "w1")
		if err != nil {
			t.Fatalf("GetWorker: %v", err)
		}
		ws, err := h.Repo.ListWorkers(ctx)
		if err != nil || len(ws) != 1 {
			t.Fatalf("ListWorkers: %v (err=%v)", ws, err)
		}
		if (w.NodeID == nil) != (ws[0].NodeID == nil) || (w.NodeID != nil && *w.NodeID != *ws[0].NodeID) {
			t.Fatalf("GetWorker and ListWorkers disagree on node_id: %v vs %v", w.NodeID, ws[0].NodeID)
		}
		return w.NodeID
	}

	upsert(nil)
	if got := nodeOf(); got != nil {
		t.Fatalf("a worker registered without node_id reads %q, want nil", *got)
	}
	upsert(&n1)
	if got := nodeOf(); got == nil || *got != n1 {
		t.Fatalf("node_id = %v, want %s", got, n1)
	}
	if ids := mustGetNode(t, h, n1).WorkerIDs; !reflect.DeepEqual(ids, []string{"w1"}) {
		t.Fatalf("node view worker IDs = %v, want [w1]", ids)
	}
	upsert(&n2) // the latest registration wins
	if got := nodeOf(); got == nil || *got != n2 {
		t.Fatalf("node_id after moving = %v, want %s", got, n2)
	}
	if ids := mustGetNode(t, h, n1).WorkerIDs; len(ids) != 0 {
		t.Fatalf("worker still listed on the old node: %v", ids)
	}
	upsert(nil) // a registration without it resets to NULL
	if got := nodeOf(); got != nil {
		t.Fatalf("node_id after a registration without it = %q, want nil", *got)
	}
}

// RunWorkerUnknownNodeRejectedConformance: a worker registration that names an unregistered node is
// rejected with ErrNodeNotFound and stores nothing; a failed move leaves the worker on its node.
// (Mutant: existence check removed.)
func RunWorkerUnknownNodeRejectedConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	ctx := context.Background()
	known, unknown := NodeTestID(1), NodeTestID(9)
	mustRegister(t, h, nodeRegistration(known, "n", 100))

	w := &domain.Worker{ID: "w_new", Version: "v1", TotalSlots: 1, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{"echo"}, NodeID: &unknown}
	if err := h.Repo.UpsertWorker(ctx, w); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Fatalf("UpsertWorker with an unregistered node: err = %v, want ErrNodeNotFound", err)
	}
	if _, err := h.Repo.GetWorker(ctx, "w_new"); !errors.Is(err, domain.ErrWorkerNotFound) {
		t.Fatalf("the rejected worker was stored: GetWorker err = %v", err)
	}

	ok := &domain.Worker{ID: "w_ok", Version: "v1", TotalSlots: 1, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{"echo"}, NodeID: &known}
	if err := h.Repo.UpsertWorker(ctx, ok); err != nil {
		t.Fatal(err)
	}
	move := &domain.Worker{ID: "w_ok", Version: "v2", TotalSlots: 3, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{"echo"}, NodeID: &unknown}
	if err := h.Repo.UpsertWorker(ctx, move); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Fatalf("moving to an unregistered node: err = %v, want ErrNodeNotFound", err)
	}
	got, err := h.Repo.GetWorker(ctx, "w_ok")
	if err != nil || got.NodeID == nil || *got.NodeID != known || got.Version != "v1" || got.TotalSlots != 1 {
		t.Fatalf("a rejected move changed the worker: %+v (err=%v)", got, err)
	}
}

// RunNodeListEmptyConformance: ListNodes with no nodes returns an empty non-nil slice in every
// backend (audit A-05a), and CountNodes is 0.
func RunNodeListEmptyConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	nodes, err := h.Repo.ListNodes(context.Background(), "", domain.DefaultNodePageSize)
	if err != nil {
		t.Fatalf("ListNodes on an empty repository: %v", err)
	}
	if nodes == nil || len(nodes) != 0 {
		t.Fatalf("ListNodes on an empty repository = %#v, want an empty non-nil slice", nodes)
	}
	if n, err := h.Repo.CountNodes(context.Background()); err != nil || n != 0 {
		t.Fatalf("CountNodes = %d (err=%v), want 0", n, err)
	}
}

func nodeIDs(views []*domain.NodeView) []string {
	out := make([]string, 0, len(views))
	for _, v := range views {
		out = append(out, v.ID)
	}
	return out
}

// RunNodePagingConformance (audit A-04): page order, the cursor boundary (afterID itself is
// excluded), a last page shorter than limit, limit 1, an empty result past the end, limit
// validation, a page that carries hardware, telemetry and worker IDs only for its own nodes, and
// CountNodes.
func RunNodePagingConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	ctx := context.Background()
	// Register in a scrambled order so ID order is not insertion order.
	order := []int{3, 1, 5, 2, 4}
	for _, n := range order {
		mustRegister(t, h, nodeRegistration(NodeTestID(n), fmt.Sprintf("n%d", n), int64(100+n)))
	}
	id := NodeTestID
	node3 := id(3)
	if err := h.Repo.UpsertWorker(ctx, &domain.Worker{ID: "w_on3", Version: "v", TotalSlots: 1, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{"echo"}, NodeID: &node3}); err != nil {
		t.Fatal(err)
	}
	ageNodes(t, h)
	mustTelemetry(t, h, id(4), telemetryReport(NodeTestID(100), 1, 10, 7))

	if n, err := h.Repo.CountNodes(ctx); err != nil || n != 5 {
		t.Fatalf("CountNodes = %d (err=%v), want 5", n, err)
	}

	page := func(after string, limit int) []*domain.NodeView {
		t.Helper()
		v, err := h.Repo.ListNodes(ctx, after, limit)
		if err != nil {
			t.Fatalf("ListNodes(%q, %d): %v", after, limit, err)
		}
		if v == nil {
			t.Fatalf("ListNodes(%q, %d) returned a nil slice", after, limit)
		}
		return v
	}
	want := func(name string, got []*domain.NodeView, ns ...int) {
		t.Helper()
		var w []string
		for _, n := range ns {
			w = append(w, id(n))
		}
		if w == nil {
			w = []string{}
		}
		if !reflect.DeepEqual(nodeIDs(got), w) {
			t.Fatalf("%s: ids = %v, want %v", name, nodeIDs(got), w)
		}
	}

	want("whole list in id order", page("", 100), 1, 2, 3, 4, 5)
	want("first page of 2", page("", 2), 1, 2)
	want("cursor boundary: afterID itself is excluded", page(id(2), 2), 3, 4)
	want("last page shorter than limit", page(id(4), 2), 5)
	want("limit 1", page("", 1), 1)
	want("limit 1 after 3", page(id(3), 1), 4)
	want("empty result past the last id", page(id(5), 10))
	want("cursor that names no node", page(id(2)+"0", 10), 3, 4, 5)

	// The page carries the children of its own nodes and nothing else.
	p := page(id(2), 2)
	if len(p) != 2 || !reflect.DeepEqual(p[0].WorkerIDs, []string{"w_on3"}) || p[0].Hardware == nil || p[0].Hardware.Version != 1 {
		t.Fatalf("page view of node 3 = %+v", p[0])
	}
	if p[1].Telemetry == nil || *p[1].Telemetry.CPULoad1mMilli != 7 || len(p[1].WorkerIDs) != 0 {
		t.Fatalf("page view of node 4 = %+v", p[1])
	}

	for _, limit := range []int{0, -1, domain.MaxNodePageSize + 1} {
		if _, err := h.Repo.ListNodes(ctx, "", limit); !errors.Is(err, domain.ErrInvalidRequest) {
			t.Errorf("ListNodes(limit=%d) err = %v, want ErrInvalidRequest", limit, err)
		}
	}
	if _, err := h.Repo.ListNodes(ctx, "", domain.MaxNodePageSize); err != nil {
		t.Errorf("ListNodes(limit=MaxNodePageSize): %v", err)
	}
	if _, err := h.Repo.ListNodes(ctx, "a\x00b", 10); err != nil && !errors.Is(err, domain.ErrInvalidRequest) {
		t.Errorf("ListNodes with a NUL cursor: %v, want nil or ErrInvalidRequest", err)
	}
}

// RunNodeTelemetryIntervalAssignedConformance (NODE-HARDEN, OD-23): an accepted registration stores
// the coordinator's interval as the node's assigned interval and returns it; a re-registration
// with a new setting stores the new one even when nothing else changed; the read view shows it; a
// rejected registration stores nothing.
func RunNodeTelemetryIntervalAssignedConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	ctx := context.Background()
	id := NodeTestID(1)
	register := func(mem int64, interval time.Duration) (*domain.NodeRegistrationResult, error) {
		return h.Repo.RegisterNode(ctx, nodeRegistration(id, "n", mem), NodeTestPolicy, interval)
	}

	res, err := register(100, 2*time.Second)
	if err != nil || res.TelemetryInterval != 2*time.Second {
		t.Fatalf("first registration: res %+v err %v, want interval 2 s", res, err)
	}
	if d := h.Dump(t, id); d.TelemetryIntervalMS != 2000 {
		t.Fatalf("stored interval = %d ms, want 2000", d.TelemetryIntervalMS)
	}
	if v := mustGetNode(t, h, id); v.TelemetryIntervalMS != 2000 {
		t.Fatalf("view interval = %d ms, want 2000", v.TelemetryIntervalMS)
	}

	// Same hash, same name, last_seen_at fresh: only the changed setting makes this a write.
	before := h.Dump(t, id)
	if res, err = register(100, 20*time.Second); err != nil || res.TelemetryInterval != 20*time.Second {
		t.Fatalf("re-registration: res %+v err %v, want interval 20 s", res, err)
	}
	after := h.Dump(t, id)
	if after.TelemetryIntervalMS != 20000 {
		t.Fatalf("stored interval after re-registration = %d ms, want 20000", after.TelemetryIntervalMS)
	}
	if !reflect.DeepEqual(before.Hardware, after.Hardware) {
		t.Fatal("an interval change wrote a hardware row")
	}

	// A rate-limited registration writes nothing, the interval included: fill the window with three
	// changes (version 1 does not count), then a fourth change is refused.
	for mem := int64(200); mem <= 400; mem += 100 {
		if _, err := register(mem, 20*time.Second); err != nil {
			t.Fatalf("change to mem %d inside the limit: %v", mem, err)
		}
	}
	before = h.Dump(t, id)
	if _, err := register(500, 5*time.Second); !errors.Is(err, domain.ErrNodeRateLimited) {
		t.Fatalf("changed hardware inside the limit: err = %v, want a rate limit rejection", err)
	}
	if after := h.Dump(t, id); !sameDump(before, after) {
		t.Fatalf("a rejected registration changed stored state:\nbefore %+v\nafter  %+v", before, after)
	}
}

// RunNodeTelemetryExpiryUsesPreviousIntervalConformance (NODE-HARDEN, OD-23): an accepted report
// gets expires_at = received_at + 3 x the interval stored before it (the one the node was told), then
// the coordinator's current interval is stored; a rejected (409) report changes neither.
func RunNodeTelemetryExpiryUsesPreviousIntervalConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	ctx := context.Background()
	id := NodeTestID(1)
	if _, err := h.Repo.RegisterNode(ctx, nodeRegistration(id, "n", 100), NodeTestPolicy, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	ageNodes(t, h)
	s := NodeTestID(100)
	expiry := func(d NodeDump) time.Duration {
		t.Helper()
		recv, err1 := time.Parse(time.RFC3339Nano, d.Telemetry.ReceivedAt)
		exp, err2 := time.Parse(time.RFC3339Nano, d.Telemetry.ExpiresAt)
		if err1 != nil || err2 != nil {
			t.Fatalf("parse stored times: %v %v", err1, err2)
		}
		return exp.Sub(recv)
	}

	// The setting changed to 20 s; the report was sent under 10 s, so it expires after 30 s.
	if err := h.Repo.RecordNodeTelemetry(ctx, id, telemetryReport(s, 1, 0, 1), 20*time.Second); err != nil {
		t.Fatal(err)
	}
	d := h.Dump(t, id)
	if got := expiry(d); got != 30*time.Second {
		t.Fatalf("expires_at - received_at = %v, want 3 x the previous 10 s = 30 s", got)
	}
	if d.TelemetryIntervalMS != 20000 {
		t.Fatalf("stored interval = %d ms, want the new 20000", d.TelemetryIntervalMS)
	}
	// The next report was sent under 20 s.
	if err := h.Repo.RecordNodeTelemetry(ctx, id, telemetryReport(s, 2, 0, 2), 20*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := expiry(h.Dump(t, id)); got != 60*time.Second {
		t.Fatalf("expires_at - received_at = %v, want 3 x 20 s = 60 s", got)
	}
	v := mustGetNode(t, h, id)
	if v.Telemetry == nil || !v.Telemetry.ExpiresAt.Equal(v.Telemetry.ReceivedAt.Add(60*time.Second)) {
		t.Fatalf("view telemetry = %+v, want expires_at = received_at + 60 s", v.Telemetry)
	}
	// A rejected report changes nothing, the interval included.
	before := h.Dump(t, id)
	if err := h.Repo.RecordNodeTelemetry(ctx, id, telemetryReport(s, 2, 0, 3), 5*time.Second); !errors.Is(err, domain.ErrTelemetryOutOfOrder) {
		t.Fatalf("replayed seq: err = %v, want ErrTelemetryOutOfOrder", err)
	}
	if after := h.Dump(t, id); !sameDump(before, after) {
		t.Fatalf("a rejected report changed stored state:\nbefore %+v\nafter  %+v", before, after)
	}
}

// RunNodeTelemetryStaleAfterThreeIntervalsConformance (NODE-HARDEN, OD-23): the read view's stale
// flag is false before expires_at and true after it, on the repository clock. The exact boundary
// (now == expires_at is stale) is proven on the in-memory clock by
// TestInMemoryRepository_Node_StaleExactlyAtExpiresAt; PostgreSQL time cannot land on it, so this
// case uses one-second margins on both sides.
func RunNodeTelemetryStaleAfterThreeIntervalsConformance(t *testing.T, newHarness func(t *testing.T) NodeHarness) {
	h := newHarness(t)
	id := NodeTestID(1)
	mustRegister(t, h, nodeRegistration(id, "n", 100))
	ageNodes(t, h)
	if v := mustGetNode(t, h, id); v.Telemetry != nil {
		t.Fatalf("telemetry before any report: %+v", v.Telemetry)
	}
	mustTelemetry(t, h, id, telemetryReport(NodeTestID(100), 1, 0, 1))
	if v := mustGetNode(t, h, id); v.Telemetry == nil || v.Telemetry.Stale {
		t.Fatalf("fresh report reads stale: %+v", v.Telemetry)
	}
	h.Advance(t, domain.TelemetryStaleMultiplier*NodeTestInterval-time.Second)
	if v := mustGetNode(t, h, id); v.Telemetry.Stale {
		t.Fatalf("stale 1 s before expires_at: %+v", v.Telemetry)
	}
	h.Advance(t, 2*time.Second)
	if v := mustGetNode(t, h, id); !v.Telemetry.Stale {
		t.Fatalf("not stale 1 s after expires_at: %+v", v.Telemetry)
	}
	views, err := h.Repo.ListNodes(context.Background(), "", domain.MaxNodePageSize)
	if err != nil || len(views) != 1 || views[0].Telemetry == nil || !views[0].Telemetry.Stale {
		t.Fatalf("ListNodes after expiry: %v %+v", err, views)
	}
	// A new accepted report makes it fresh again.
	mustTelemetry(t, h, id, telemetryReport(NodeTestID(100), 2, 0, 2))
	if v := mustGetNode(t, h, id); v.Telemetry.Stale {
		t.Fatalf("stale right after a new report: %+v", v.Telemetry)
	}
}
