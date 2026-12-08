package domain_test

import (
	"errors"
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

const mib = int64(1 << 20)

func i64(v int64) *int64   { return &v }
func str(s string) *string { return &s }

var now = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// headroom: max(1024 MiB, ceil(16384 MiB x 10%)) = 1639 MiB on a 16384 MiB node.
var headroom = domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024, ReservePercent: 10}

// baseWorker is a 16384 MiB linux/amd64 node with a fresh sample of availMB, one old attempt
// (1000 MiB, outside the recent window) and 500 MiB of live reservations.
// reserved = 1500, so static room = 16384 - 1639 - 1500 = 13245 MiB.
// recent = 500, so telemetry room = availMB - 1639 - 500.
func baseWorker(availMB int64) domain.PlacementWorker {
	return domain.PlacementWorker{
		WorkerID:        "w1",
		ChecksResources: true,
		Node: &domain.NodeSnapshot{
			NodeID:            "n1",
			Hardware:          &domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64(16384 * mib)},
			Telemetry:         &domain.TelemetrySample{SampledAt: now.Add(-time.Second), ExpiresAt: now.Add(10 * time.Second), MemoryAvailableBytes: i64(availMB * mib)},
			TelemetryInterval: 10 * time.Second,
			Active:            []domain.ActiveDemand{{MemoryMB: 1000, StartedAt: now.Add(-time.Minute)}},
			ReservationsMB:    500,
		},
	}
}

func memReq(mb int64) *domain.Requirements { return &domain.Requirements{MemoryMB: i64(mb)} }

func TestAdmission_Table(t *testing.T) {
	type tc struct {
		name   string
		req    *domain.Requirements
		worker func() domain.PlacementWorker
		mem    *domain.MemoryHeadroom
		dec    []domain.DeclineRecord
		want   domain.AdmissionRefusal
	}
	telemetryBound := func() domain.PlacementWorker { return baseWorker(12000) } // room 9861
	staticBound := func() domain.PlacementWorker { return baseWorker(16384) }    // telemetry room 14245 > static 13245
	with := func(f func(*domain.PlacementWorker)) func() domain.PlacementWorker {
		return func() domain.PlacementWorker { w := telemetryBound(); f(&w); return w }
	}
	window := now.Add(-time.Second).Add(-10 * time.Second) // sampled_at - interval
	notConfigured := domain.MemoryHeadroom{}
	cool := func(r domain.DeclineReason, worker, node string, finished time.Time) []domain.DeclineRecord {
		return []domain.DeclineRecord{{WorkerID: worker, NodeID: node, Reason: r, FinishedAt: finished}}
	}
	live := now.Add(-time.Minute + time.Nanosecond) // cool-down is 60 s
	cases := []tc{
		// Boundaries of rules 4 and 5.
		{"telemetry exact fit admits", memReq(9861), telemetryBound, nil, nil, domain.RefusalNone},
		{"telemetry 1 MiB over refuses", memReq(9862), telemetryBound, nil, nil, domain.RefusalTelemetry},
		{"static exact fit admits", memReq(13245), staticBound, nil, nil, domain.RefusalNone},
		{"static 1 MiB over refuses", memReq(13246), staticBound, nil, nil, domain.RefusalStatic},

		// Rounding toward refusal: totals and samples one byte short of the next MiB floor down.
		{"total floored", memReq(13246), func() domain.PlacementWorker {
			w := staticBound()
			w.Node.Hardware.MemoryTotalBytes = i64(16384*mib + mib - 1)
			return w
		}, nil, nil, domain.RefusalStatic},
		{"available floored", memReq(9862), with(func(w *domain.PlacementWorker) {
			w.Node.Telemetry.MemoryAvailableBytes = i64(12000*mib + mib - 1)
		}), nil, nil, domain.RefusalTelemetry},
		{"reserve rounded up", memReq(14745), func() domain.PlacementWorker {
			// 16384 MiB x 10% = 1638.4 MiB -> 1639; with min 0 room = 16384 - 1639 - 0 reserved.
			w := staticBound()
			w.Node.Active, w.Node.ReservationsMB = nil, 0
			w.Node.Telemetry.MemoryAvailableBytes = i64(32768 * mib)
			return w
		}, &domain.MemoryHeadroom{Configured: true, ReservePercent: 10}, nil, domain.RefusalNone},
		{"reserve rounded up, 1 MiB over", memReq(14746), func() domain.PlacementWorker {
			w := staticBound()
			w.Node.Active, w.Node.ReservationsMB = nil, 0
			w.Node.Telemetry.MemoryAvailableBytes = i64(32768 * mib)
			return w
		}, &domain.MemoryHeadroom{Configured: true, ReservePercent: 10}, nil, domain.RefusalStatic},

		// Recent demand (Section 5.3).
		{"attempt just outside window not subtracted", memReq(9861), with(func(w *domain.PlacementWorker) {
			w.Node.Active = append(w.Node.Active, domain.ActiveDemand{MemoryMB: 100, StartedAt: window})
		}), nil, nil, domain.RefusalNone},
		{"attempt inside window subtracted", memReq(9861), with(func(w *domain.PlacementWorker) {
			w.Node.Active = append(w.Node.Active, domain.ActiveDemand{MemoryMB: 100, StartedAt: window.Add(time.Nanosecond)})
		}), nil, nil, domain.RefusalTelemetry},
		{"attempt inside window, fits after subtraction", memReq(9761), with(func(w *domain.PlacementWorker) {
			w.Node.Active = append(w.Node.Active, domain.ActiveDemand{MemoryMB: 100, StartedAt: window.Add(time.Nanosecond)})
		}), nil, nil, domain.RefusalNone},
		{"attempt claimed after the sample subtracted", memReq(9861), with(func(w *domain.PlacementWorker) {
			w.Node.Active = append(w.Node.Active, domain.ActiveDemand{MemoryMB: 1, StartedAt: now})
		}), nil, nil, domain.RefusalTelemetry},

		// Rule 1.
		{"legacy worker refuses demand", memReq(1), with(func(w *domain.PlacementWorker) { w.Node = nil }), nil, nil, domain.RefusalCapacityUnknown},
		{"no hardware row", memReq(1), with(func(w *domain.PlacementWorker) { w.Node.Hardware = nil }), nil, nil, domain.RefusalCapacityUnknown},
		{"NULL hardware total", memReq(1), with(func(w *domain.PlacementWorker) { w.Node.Hardware.MemoryTotalBytes = nil }), nil, nil, domain.RefusalCapacityUnknown},
		{"memory not configured", memReq(1), telemetryBound, &notConfigured, nil, domain.RefusalCapacityUnknown},
		// Rule 2.
		{"os mismatch", &domain.Requirements{MemoryMB: i64(1), OS: str("windows")}, telemetryBound, nil, nil, domain.RefusalOS},
		{"arch mismatch", &domain.Requirements{OS: str("linux"), Arch: str("arm64")}, telemetryBound, nil, nil, domain.RefusalArch},
		{"os and arch match", &domain.Requirements{MemoryMB: i64(1), OS: str("linux"), Arch: str("amd64")}, telemetryBound, nil, nil, domain.RefusalNone},
		// Rule 3.
		{"checks_resources missing", memReq(1), with(func(w *domain.PlacementWorker) { w.ChecksResources = false }), nil, nil, domain.RefusalChecksResources},
		// Rule 5 inputs.
		{"NULL memory_available", memReq(1), with(func(w *domain.PlacementWorker) { w.Node.Telemetry.MemoryAvailableBytes = nil }), nil, nil, domain.RefusalTelemetry},
		{"no telemetry", memReq(1), with(func(w *domain.PlacementWorker) { w.Node.Telemetry = nil }), nil, nil, domain.RefusalTelemetry},
		{"stale telemetry (expires_at = now)", memReq(1), with(func(w *domain.PlacementWorker) { w.Node.Telemetry.ExpiresAt = now }), nil, nil, domain.RefusalTelemetry},
		{"fresh telemetry (expires_at = now + 1ns)", memReq(1), with(func(w *domain.PlacementWorker) { w.Node.Telemetry.ExpiresAt = now.Add(time.Nanosecond) }), nil, nil, domain.RefusalNone},

		// Rule 6.
		{"memory decline on this node by another worker", memReq(1), telemetryBound, nil, cool(domain.DeclineMemory, "w2", "n1", live), domain.RefusalCooldown},
		{"memory decline on another node", memReq(1), telemetryBound, nil, cool(domain.DeclineMemory, "w1", "n2", live), domain.RefusalNone},
		{"probe_unknown decline by this worker", memReq(1), telemetryBound, nil, cool(domain.DeclineProbeUnknown, "w1", "n1", live), domain.RefusalCooldown},
		{"probe_unknown decline by another worker on the node", memReq(1), telemetryBound, nil, cool(domain.DeclineProbeUnknown, "w2", "n1", live), domain.RefusalNone},
		{"container_unavailable decline by this worker", memReq(1), telemetryBound, nil, cool(domain.DeclineContainerUnavailable, "w1", "n1", live), domain.RefusalCooldown},
		{"container_unavailable decline by another worker on the node", memReq(1), telemetryBound, nil, cool(domain.DeclineContainerUnavailable, "w2", "n1", live), domain.RefusalNone},
		{"cool-down ended exactly", memReq(1), telemetryBound, nil, cool(domain.DeclineMemory, "w1", "n1", now.Add(-time.Minute)), domain.RefusalNone},
		{"cool-down on a constraint-only job", &domain.Requirements{OS: str("linux")}, telemetryBound, nil, cool(domain.DeclineProbeUnknown, "w1", "n1", live), domain.RefusalCooldown},

		// Rule 0 and constraint-only jobs.
		{"no requirements on a legacy worker", nil, func() domain.PlacementWorker { return domain.PlacementWorker{WorkerID: "legacy"} }, &notConfigured, nil, domain.RefusalNone},
		{"empty requirements on a legacy worker", &domain.Requirements{}, func() domain.PlacementWorker { return domain.PlacementWorker{WorkerID: "legacy"} }, &notConfigured, nil, domain.RefusalNone},
		{"constraint-only on a legacy worker", &domain.Requirements{OS: str("linux")}, func() domain.PlacementWorker { return domain.PlacementWorker{WorkerID: "legacy"} }, nil, nil, domain.RefusalCapacityUnknown},
		{"constraint-only skips rules 3 to 5", &domain.Requirements{OS: str("linux"), Arch: str("amd64")}, with(func(w *domain.PlacementWorker) {
			w.ChecksResources = false
			w.Node.Hardware.MemoryTotalBytes = nil
			w.Node.Telemetry = nil
			w.Node.ReservationsMB = 1 << 40
		}), &notConfigured, nil, domain.RefusalNone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mem := headroom
			if c.mem != nil {
				mem = *c.mem
			}
			ok, got := domain.Admit(domain.AdmissionInput{
				Requirements: c.req, Worker: c.worker(), Declines: c.dec, Memory: mem, Cooldown: time.Minute, Now: now,
			})
			if got != c.want || ok != (c.want == domain.RefusalNone) {
				t.Fatalf("Admit = (%v, %q), want refusal %q", ok, got, c.want)
			}
		})
	}
}

// refReserveMB is an independent reading of Section 5.2: reserve computed in bytes, then rounded up.
func refReserveMB(total, minMB, pct int64) int64 {
	pctBytes := total * pct / 100
	if total*pct%100 != 0 {
		pctBytes++
	}
	r := max(minMB*mib, pctBytes)
	if r%mib != 0 {
		return r/mib + 1
	}
	return r / mib
}

func TestAdmission_NeverAdmitsWhatStaticRefuses(t *testing.T) {
	const seed = 20261203 // fixed, so a failure reproduces
	t.Logf("seed %d", seed)
	rng := rand.New(rand.NewSource(seed))
	refusedByStatic := 0
	for i := 0; i < 1000; i++ {
		total := rng.Int63n(64*1024*mib) + rng.Int63n(mib)
		mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: rng.Int63n(4096), ReservePercent: rng.Int63n(100)}
		w := baseWorker(0)
		w.Node.Hardware.MemoryTotalBytes = i64(total)
		w.Node.Active = []domain.ActiveDemand{{MemoryMB: rng.Int63n(8192), StartedAt: now.Add(-time.Duration(rng.Int63n(int64(time.Minute))))}}
		w.Node.ReservationsMB = rng.Int63n(4096)
		// Any telemetry value, including more available memory than the hardware total.
		w.Node.Telemetry.MemoryAvailableBytes = i64(rng.Int63n(2*total + 1))
		d := 1 + rng.Int63n(32*1024)

		reserved := w.Node.Active[0].MemoryMB + w.Node.ReservationsMB
		staticRefuses := reserved+d > total/mib-refReserveMB(total, mem.MinFreeReserveMB, mem.ReservePercent)
		ok, why := domain.Admit(domain.AdmissionInput{Requirements: memReq(d), Worker: w, Memory: mem, Cooldown: time.Minute, Now: now})
		if staticRefuses {
			refusedByStatic++
			if ok {
				t.Fatalf("iteration %d: admitted what the static rule refuses (total %d B, reserved %d, d %d, mem %+v)", i, total, reserved, d, mem)
			}
		} else if why == domain.RefusalStatic {
			t.Fatalf("iteration %d: refused by static, but the reference admits (total %d B, reserved %d, d %d, mem %+v)", i, total, reserved, d, mem)
		}
	}
	if refusedByStatic < 100 {
		t.Fatalf("only %d of 1000 iterations exercised a static refusal; the generator is too weak", refusedByStatic)
	}
	t.Logf("static refusals: %d of 1000", refusedByStatic)
}

func TestReserve_MaxOfMinAndPercent(t *testing.T) {
	cases := []struct {
		name            string
		total, min, pct int64
		want            int64
	}{
		{"min wins", 16384 * mib, 2048, 10, 2048},     // 10% = 1638.4
		{"percent wins", 16384 * mib, 1024, 15, 2458}, // 15% = 2457.6 -> 2458
		{"equal", 10240 * mib, 1024, 10, 1024},        // 10% = 1024 exactly
		{"percent zero", 16384 * mib, 512, 0, 512},    //
		{"min zero", 16384 * mib, 0, 25, 4096},        //
		{"both zero", 16384 * mib, 0, 0, 0},           //
		{"rounded up in MiB", 10 * mib, 0, 15, 2},     // 1.5 MiB -> 2
		{"one byte rounds up", 100*mib + 1, 0, 1, 2},  // 1 MiB + 0.01 B -> 2
		{"NULL-ish zero total", 0, 7, 50, 7},          //
		{"largest inputs, no overflow", domain.MaxNodeBytes, domain.MaxMemoryMinFreeReserveMB, domain.MaxMemoryReservePercent, refReserveMB(domain.MaxNodeBytes, domain.MaxMemoryMinFreeReserveMB, 99)},
	}
	for _, c := range cases {
		h := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: c.min, ReservePercent: c.pct}
		if got := h.ReserveMB(c.total); got != c.want {
			t.Errorf("%s: ReserveMB(%d) with min %d, %d%% = %d, want %d", c.name, c.total, c.min, c.pct, got, c.want)
		}
	}
}

func TestRequirements_Validate(t *testing.T) {
	long := strings.Repeat("a", domain.MaxOSArchBytes)
	cases := []struct {
		name string
		r    domain.Requirements
		ok   bool
	}{
		{"empty", domain.Requirements{}, true},
		{"memory 1", domain.Requirements{MemoryMB: i64(1)}, true},
		{"memory max", domain.Requirements{MemoryMB: i64(1<<31 - 1)}, true},
		{"memory 0", domain.Requirements{MemoryMB: i64(0)}, false},
		{"memory -1", domain.Requirements{MemoryMB: i64(-1)}, false},
		{"memory max + 1", domain.Requirements{MemoryMB: i64(1 << 31)}, false},
		{"os 32 bytes", domain.Requirements{OS: str(long)}, true},
		{"os 33 bytes", domain.Requirements{OS: str(long + "a")}, false},
		{"os empty", domain.Requirements{OS: str("")}, false},
		{"os upper case", domain.Requirements{OS: str("Linux")}, false},
		{"arch ok", domain.Requirements{Arch: str("arm64")}, true},
		{"arch bad char", domain.Requirements{Arch: str("x86-64")}, false},
	}
	for _, c := range cases {
		err := c.r.Validate()
		if (err == nil) != c.ok {
			t.Errorf("%s: Validate() = %v, want ok=%v", c.name, err, c.ok)
		}
		if err != nil && !errors.Is(err, domain.ErrInvalidRequest) {
			t.Errorf("%s: error %v is not ErrInvalidRequest", c.name, err)
		}
	}
}

func TestPlacement_Vocabulary(t *testing.T) {
	got := []string{
		string(domain.AttemptDeclined), string(domain.JobEventDeclined), string(domain.JobEventUnplaceable),
		string(domain.DeclineMemory), string(domain.DeclineProbeUnknown),
		string(domain.FailureUnplaceable), string(domain.FailureNotAdmitted), string(domain.FailureDeclinedCap),
		string(domain.UnplaceableNotConfigured), string(domain.UnplaceableNoNode), string(domain.UnplaceableOS),
		string(domain.UnplaceableArch), string(domain.UnplaceableMemory), string(domain.UnplaceableNotAdmitted),
	}
	want := []string{
		"DECLINED", "JOB_DECLINED", "JOB_UNPLACEABLE", "memory", "probe_unknown",
		"unplaceable", "not_admitted", "declined_cap",
		"not_configured", "no_node", "os", "arch", "memory", "not_admitted",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("vocabulary = %v, want %v", got, want)
	}
	for r, ok := range map[domain.DeclineReason]bool{"memory": true, "probe_unknown": true, "container_unavailable": true, "": false, "Memory": false, "cpu": false, "Container_unavailable": false} {
		if r.Valid() != ok {
			t.Errorf("DeclineReason(%q).Valid() = %v, want %v", r, !ok, ok)
		}
	}
}

func TestHoldable_Table(t *testing.T) {
	node := func(os, arch string, totalMB *int64) *domain.NodeSnapshot {
		h := &domain.NodeHardware{OS: os, Arch: arch}
		if totalMB != nil {
			h.MemoryTotalBytes = i64(*totalMB * mib)
		}
		return &domain.NodeSnapshot{NodeID: os + "/" + arch, Hardware: h}
	}
	worker := func(n *domain.NodeSnapshot, checks bool) domain.PlacementWorker {
		return domain.PlacementWorker{WorkerID: "w", ChecksResources: checks, Node: n}
	}
	big := i64(16384) // offers 16384 - 1639 = 14745 MiB
	linux := worker(node("linux", "amd64", big), true)
	// A node whose telemetry is stale, shows nothing available, and is fully reserved by busy attempts.
	busy := node("linux", "amd64", big)
	// Stale on any clock (mutation V14 compared with time.Now and survived a sample stale only
	// relative to the test's fixed now).
	epoch := time.Unix(0, 0)
	busy.Telemetry = &domain.TelemetrySample{SampledAt: epoch, ExpiresAt: epoch.Add(time.Second), MemoryAvailableBytes: i64(0)}
	busy.TelemetryInterval = 10 * time.Second
	busy.Active = []domain.ActiveDemand{{MemoryMB: 16384, StartedAt: now}}
	busy.ReservationsMB = 1 << 30

	cases := []struct {
		name    string
		req     *domain.Requirements
		workers []domain.PlacementWorker
		mem     *domain.MemoryHeadroom
		reason  domain.UnplaceableReason // "" = holdable
		detail  string                   // substring
	}{
		{"no requirements, no workers", nil, nil, nil, "", ""},
		{"not configured", memReq(1), []domain.PlacementWorker{linux}, &domain.MemoryHeadroom{}, domain.UnplaceableNotConfigured, "not configured"},
		{"no present worker", memReq(1), nil, nil, domain.UnplaceableNoNode, "no worker for task type t1 reports node hardware and checks resources"},
		{"legacy worker never satisfies demand", memReq(1), []domain.PlacementWorker{worker(nil, true)}, nil, domain.UnplaceableNoNode, ""},
		{"legacy worker never satisfies os", &domain.Requirements{OS: str("linux")}, []domain.PlacementWorker{worker(nil, false)}, nil, domain.UnplaceableNoNode, "reports node hardware"},
		{"node without hardware row", memReq(1), []domain.PlacementWorker{worker(&domain.NodeSnapshot{NodeID: "x"}, true)}, nil, domain.UnplaceableNoNode, ""},
		{"checks_resources false never satisfies demand", memReq(1), []domain.PlacementWorker{worker(node("linux", "amd64", big), false)}, nil, domain.UnplaceableNoNode, "and checks resources"},
		{"checks_resources false holds a constraint-only job", &domain.Requirements{OS: str("linux")}, []domain.PlacementWorker{worker(node("linux", "amd64", nil), false)}, nil, "", ""},
		{"os", &domain.Requirements{OS: str("windows"), MemoryMB: i64(1 << 20)}, []domain.PlacementWorker{linux, worker(node("darwin", "arm64", big), true)}, nil, domain.UnplaceableOS, "needs os windows; present nodes report darwin, linux"},
		{"arch narrows after os", &domain.Requirements{OS: str("linux"), Arch: str("arm64"), MemoryMB: i64(1 << 20)}, []domain.PlacementWorker{linux, worker(node("darwin", "arm64", big), true)}, nil, domain.UnplaceableArch, "needs arch arm64; matching nodes report amd64"},
		{"memory after os and arch", &domain.Requirements{OS: str("linux"), Arch: str("amd64"), MemoryMB: i64(14746)}, []domain.PlacementWorker{linux, worker(node("darwin", "amd64", i64(1<<20)), true)}, nil, domain.UnplaceableMemory, "needs 14746 MiB; largest matching node offers 14745 MiB after its reserve"},
		{"exact fit holdable", memReq(14745), []domain.PlacementWorker{linux}, nil, "", ""},
		{"1 MiB over not holdable", memReq(14746), []domain.PlacementWorker{linux}, nil, domain.UnplaceableMemory, "offers 14745 MiB"},
		{"NULL total not holdable", memReq(1), []domain.PlacementWorker{worker(node("linux", "amd64", nil), true)}, nil, domain.UnplaceableMemory, "no matching node reports its memory total"},
		{"stale telemetry and full reservations do not change the verdict; busy worker counts", memReq(14745), []domain.PlacementWorker{worker(busy, true)}, nil, "", ""},
		{"busy node, 1 MiB over still memory", memReq(14746), []domain.PlacementWorker{worker(busy, true)}, nil, domain.UnplaceableMemory, "offers 14745 MiB"},
		{"many values listed at most four", &domain.Requirements{OS: str("zz")}, []domain.PlacementWorker{
			worker(node("a", "x", nil), false), worker(node("b", "x", nil), false), worker(node("c", "x", nil), false),
			worker(node("d", "x", nil), false), worker(node("e", "x", nil), false), worker(node("a", "y", nil), false),
		}, nil, domain.UnplaceableOS, "present nodes report a, b, c, d, ..."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mem := headroom
			if c.mem != nil {
				mem = *c.mem
			}
			got := domain.Holdable(c.req, "t1", c.workers, mem)
			if got.Holdable != (c.reason == "") || got.Reason != c.reason || !strings.Contains(got.Detail, c.detail) {
				t.Fatalf("Holdable = %+v, want reason %q with detail containing %q", got, c.reason, c.detail)
			}
			if got.Holdable && got.Detail != "" {
				t.Fatalf("holdable result carries a detail: %q", got.Detail)
			}
		})
	}

	// A long detail is cut to 256 bytes, on a UTF-8 boundary.
	for _, tt := range []string{strings.Repeat("a", 300), strings.Repeat("é", 150)} {
		got := domain.Holdable(memReq(1), tt, nil, headroom)
		if len(got.Detail) > domain.MaxUnplaceableDetailBytes || len(got.Detail) < domain.MaxUnplaceableDetailBytes-1 || !utf8.ValidString(got.Detail) {
			t.Errorf("detail of %d bytes (valid UTF-8 %v), want cut to %d", len(got.Detail), utf8.ValidString(got.Detail), domain.MaxUnplaceableDetailBytes)
		}
	}
}

func TestUsedAttempts_BudgetAndBackoff(t *testing.T) {
	p := domain.DefaultRetryPolicy()
	rnd := func() float64 { return 0.5 }
	for _, declines := range []int{0, 1, 4, 5} {
		attemptNo := declines + 1 // N declines, then this attempt fails
		used := domain.UsedAttempts(attemptNo, declines)
		if used != 1 {
			t.Fatalf("%d declines: used = %d, want 1", declines, used)
		}
		if got, want := domain.ResolveFailure(domain.StateRunning, domain.ClassTransient, used, p.DefaultMaxAttempts),
			domain.ResolveFailure(domain.StateRunning, domain.ClassTransient, 1, p.DefaultMaxAttempts); got != want || !got.Retry {
			t.Errorf("%d declines: resolution %+v, want %+v (retry as on attempt 1)", declines, got, want)
		}
		if got, want := domain.ComputeBackoff(p, used, rnd), domain.ComputeBackoff(p, 1, rnd); got != want {
			t.Errorf("%d declines: backoff %v, want backoff(1) = %v", declines, got, want)
		}
	}
	// The raw attempt number would be wrong: 4 declines then a failure on attempt 5 exhausts a budget of 3.
	if r := domain.ResolveFailure(domain.StateRunning, domain.ClassTransient, 5, 3); r.Retry {
		t.Fatalf("raw attempt_no 5 of 3 retried: %+v", r)
	}
	if domain.ComputeBackoff(p, 5, rnd) == domain.ComputeBackoff(p, 1, rnd) {
		t.Fatal("backoff(5) equals backoff(1); the test cannot tell used from raw attempts")
	}
}

func TestJobTransition_PlacementEdges(t *testing.T) {
	for _, e := range []struct {
		from, to domain.JobState
		ok       bool
	}{
		{domain.StateRunning, domain.StateQueued, true},  // decline
		{domain.StateQueued, domain.StateFailed, true},   // unplaceable or not_admitted deadline
		{domain.StateRetrying, domain.StateFailed, true}, // existed before V2-3a
		// Neighbours that stay illegal.
		{domain.StateCancelRequested, domain.StateQueued, false},
		{domain.StateRetrying, domain.StateQueued, false},
		{domain.StateQueued, domain.StateRetrying, false},
		{domain.StateQueued, domain.StateSucceeded, false},
		{domain.StateQueued, domain.StateQueued, false},
		{domain.StateFailed, domain.StateQueued, false},
		{domain.StateSubmitted, domain.StateFailed, false},
		{domain.StateRunning, domain.StateSubmitted, false},
	} {
		if got := domain.IsValidJobTransition(e.from, e.to); got != e.ok {
			t.Errorf("%s -> %s valid = %v, want %v", e.from, e.to, got, e.ok)
		}
	}
}
