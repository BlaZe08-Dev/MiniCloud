package domain_test

import (
	"math/big"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

func strPtr(s string) *string { return &s }
func i64Ptr(v int64) *int64   { return &v }

// Attack 1: Rounding & overflow with largest allowed values and exact rational arithmetic.
func TestAuditV23a_RoundingAndOverflow(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	// Largest allowed values: total = MaxNodeBytes (2^53 - 1), percent = 99,
	// minFree = MaxMemoryMinFreeReserveMB, demand = MaxRequirementMemoryMB.
	memMax := domain.MemoryHeadroom{
		Configured:       true,
		MinFreeReserveMB: domain.MaxMemoryMinFreeReserveMB,
		ReservePercent:   domain.MaxMemoryReservePercent,
	}
	res := memMax.ReserveMB(domain.MaxNodeBytes)
	// Exact: max(MaxMemoryMinFreeReserveMB, ceil((2^53-1)*99/100)/MiB) = MaxMemoryMinFreeReserveMB
	if res != domain.MaxMemoryMinFreeReserveMB {
		t.Fatalf("ReserveMB(MaxNodeBytes, maxMin, 99%%) = %d, want %d", res, domain.MaxMemoryMinFreeReserveMB)
	}

	// Largest percent-only reserve: total = MaxNodeBytes, percent = 99, minFree = 0.
	memPct := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 0, ReservePercent: 99}
	resPct := memPct.ReserveMB(domain.MaxNodeBytes)
	if resPct <= 0 || resPct > domain.FloorMiB(domain.MaxNodeBytes)+1 {
		t.Fatalf("ReserveMB(MaxNodeBytes, 0, 99%%) overflow or out of range: %d", resPct)
	}

	// Compare Admit against exact rational arithmetic (math/big.Rat) on boundary cases
	// where total/avail/reserve are not multiples of MiB or 100.
	totalBytes := int64(1024*domain.MiB + domain.MiB - 1) // 1024.999999 MiB
	availBytes := int64(512*domain.MiB + domain.MiB - 1)  // 512.999999 MiB
	headroom := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 100, ReservePercent: 17}

	// Exact rational reserve in MiB: max(100, (totalBytes * 17 / 100) / MiB)
	exactPctMiB := new(big.Rat).Quo(
		new(big.Rat).Mul(big.NewRat(totalBytes, 1), big.NewRat(17, 100)),
		big.NewRat(domain.MiB, 1),
	)
	exactReserve := big.NewRat(100, 1)
	if exactPctMiB.Cmp(exactReserve) > 0 {
		exactReserve = exactPctMiB
	}
	exactTotalMiB := new(big.Rat).Quo(big.NewRat(totalBytes, 1), big.NewRat(domain.MiB, 1))
	exactAvailMiB := new(big.Rat).Quo(big.NewRat(availBytes, 1), big.NewRat(domain.MiB, 1))
	exactStaticCap := new(big.Rat).Sub(exactTotalMiB, exactReserve)
	exactTelemCap := new(big.Rat).Sub(exactAvailMiB, exactReserve)

	// Sweep demand around both static and telemetry caps.
	for d := int64(330); d <= 860; d++ {
		in := domain.AdmissionInput{
			Requirements: &domain.Requirements{MemoryMB: i64Ptr(d)},
			Worker: domain.PlacementWorker{
				WorkerID:        "w1",
				ChecksResources: true,
				Node: &domain.NodeSnapshot{
					NodeID: "n1",
					Hardware: &domain.NodeHardware{
						OS:               "linux",
						Arch:             "amd64",
						MemoryTotalBytes: i64Ptr(totalBytes),
					},
					Telemetry: &domain.TelemetrySample{
						SampledAt:            now.Add(-5 * time.Second),
						ExpiresAt:            now.Add(25 * time.Second),
						MemoryAvailableBytes: i64Ptr(availBytes),
					},
					TelemetryInterval: 10 * time.Second,
				},
			},
			Memory: headroom,
			Now:    now,
		}
		ok, _ := domain.Admit(in)
		dRat := big.NewRat(d, 1)
		exactOK := dRat.Cmp(exactStaticCap) <= 0 && dRat.Cmp(exactTelemCap) <= 0
		if ok && !exactOK {
			t.Fatalf("Admit admitted demand=%d where exact real arithmetic refuses", d)
		}
	}
}

// Attack 2: Rule order — constraint-only jobs skip rules 3..5; demand jobs cannot skip rule 3.
func TestAuditV23a_RuleOrder(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	// Constraint-only job: ChecksResources=false, MemoryTotalBytes=nil, Telemetry=nil, Memory.Configured=false.
	ok, refusal := domain.Admit(domain.AdmissionInput{
		Requirements: &domain.Requirements{OS: strPtr("linux"), Arch: strPtr("amd64")},
		Worker: domain.PlacementWorker{
			WorkerID:        "w1",
			ChecksResources: false,
			Node: &domain.NodeSnapshot{
				NodeID:   "n1",
				Hardware: &domain.NodeHardware{OS: "linux", Arch: "amd64"},
			},
		},
		Memory: domain.MemoryHeadroom{Configured: false},
		Now:    now,
	})
	if !ok || refusal != domain.RefusalNone {
		t.Fatalf("constraint-only job: got (%v, %q), want (true, %q)", ok, refusal, domain.RefusalNone)
	}

	// Demand job with ChecksResources=false must be refused at rule 3 even with huge capacity and fresh telemetry.
	ok, refusal = domain.Admit(domain.AdmissionInput{
		Requirements: &domain.Requirements{MemoryMB: i64Ptr(1), OS: strPtr("linux"), Arch: strPtr("amd64")},
		Worker: domain.PlacementWorker{
			WorkerID:        "w1",
			ChecksResources: false,
			Node: &domain.NodeSnapshot{
				NodeID: "n1",
				Hardware: &domain.NodeHardware{
					OS:               "linux",
					Arch:             "amd64",
					MemoryTotalBytes: i64Ptr(64 * 1024 * domain.MiB),
				},
				Telemetry: &domain.TelemetrySample{
					SampledAt:            now.Add(-time.Second),
					ExpiresAt:            now.Add(time.Minute),
					MemoryAvailableBytes: i64Ptr(64 * 1024 * domain.MiB),
				},
			},
		},
		Memory: domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 100, ReservePercent: 10},
		Now:    now,
	})
	if ok || refusal != domain.RefusalChecksResources {
		t.Fatalf("demand job without checks_resources: got (%v, %q), want (false, %q)", ok, refusal, domain.RefusalChecksResources)
	}
}

// Attack 3: Stale telemetry boundaries and nil MemoryAvailableBytes.
func TestAuditV23a_StaleTelemetry(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	baseIn := func(tel *domain.TelemetrySample) domain.AdmissionInput {
		return domain.AdmissionInput{
			Requirements: &domain.Requirements{MemoryMB: i64Ptr(100)},
			Worker: domain.PlacementWorker{
				WorkerID:        "w1",
				ChecksResources: true,
				Node: &domain.NodeSnapshot{
					NodeID: "n1",
					Hardware: &domain.NodeHardware{
						OS:               "linux",
						Arch:             "amd64",
						MemoryTotalBytes: i64Ptr(10 * 1024 * domain.MiB),
					},
					Telemetry: tel,
				},
			},
			Memory: domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 100, ReservePercent: 10},
			Now:    now,
		}
	}

	// ExpiresAt == Now -> stale (refused).
	if ok, r := domain.Admit(baseIn(&domain.TelemetrySample{
		SampledAt:            now.Add(-30 * time.Second),
		ExpiresAt:            now,
		MemoryAvailableBytes: i64Ptr(8 * 1024 * domain.MiB),
	})); ok || r != domain.RefusalTelemetry {
		t.Fatalf("ExpiresAt == Now: got (%v, %q), want (false, telemetry)", ok, r)
	}

	// Nil MemoryAvailableBytes -> refused.
	if ok, r := domain.Admit(baseIn(&domain.TelemetrySample{
		SampledAt:            now.Add(-5 * time.Second),
		ExpiresAt:            now.Add(25 * time.Second),
		MemoryAvailableBytes: nil,
	})); ok || r != domain.RefusalTelemetry {
		t.Fatalf("nil MemoryAvailableBytes: got (%v, %q), want (false, telemetry)", ok, r)
	}

	// ExpiresAt before SampledAt, with Now after ExpiresAt -> refused.
	if ok, r := domain.Admit(baseIn(&domain.TelemetrySample{
		SampledAt:            now.Add(-5 * time.Second),
		ExpiresAt:            now.Add(-10 * time.Second),
		MemoryAvailableBytes: i64Ptr(8 * 1024 * domain.MiB),
	})); ok || r != domain.RefusalTelemetry {
		t.Fatalf("ExpiresAt < SampledAt (expired): got (%v, %q), want (false, telemetry)", ok, r)
	}
}

// Attack 4: Recent window boundary, StartedAt after SampledAt, and zero TelemetryInterval.
func TestAuditV23a_RecentWindow(t *testing.T) {
	sampledAt := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	interval := 10 * time.Second

	snap := &domain.NodeSnapshot{
		NodeID:            "n1",
		TelemetryInterval: interval,
		ReservationsMB:    50,
		Active: []domain.ActiveDemand{
			{MemoryMB: 100, StartedAt: sampledAt.Add(-interval)},       // exactly at cutoff: NOT counted
			{MemoryMB: 200, StartedAt: sampledAt.Add(-interval + 1)},   // 1ns inside window: counted
			{MemoryMB: 400, StartedAt: sampledAt.Add(2 * time.Second)}, // after SampledAt: counted
		},
	}
	if got, want := snap.RecentMB(sampledAt), int64(50+200+400); got != want {
		t.Fatalf("RecentMB(10s interval) = %d, want %d", got, want)
	}

	// Zero TelemetryInterval: cutoff == sampledAt; only attempts strictly after sampledAt count.
	snapZero := &domain.NodeSnapshot{
		NodeID:            "n1",
		TelemetryInterval: 0,
		ReservationsMB:    50,
		Active: []domain.ActiveDemand{
			{MemoryMB: 100, StartedAt: sampledAt},
			{MemoryMB: 400, StartedAt: sampledAt.Add(time.Nanosecond)},
		},
	}
	if got, want := snapZero.RecentMB(sampledAt), int64(50+400); got != want {
		t.Fatalf("RecentMB(0 interval) = %d, want %d", got, want)
	}
}

// Attack 5: Cool-down scope and exact boundary.
func TestAuditV23a_CooldownScope(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	cooldown := time.Minute
	base := func(declines []domain.DeclineRecord) domain.AdmissionInput {
		return domain.AdmissionInput{
			Requirements: &domain.Requirements{MemoryMB: i64Ptr(100)},
			Worker: domain.PlacementWorker{
				WorkerID:        "w1",
				ChecksResources: true,
				Node: &domain.NodeSnapshot{
					NodeID: "n1",
					Hardware: &domain.NodeHardware{
						OS:               "linux",
						Arch:             "amd64",
						MemoryTotalBytes: i64Ptr(10 * 1024 * domain.MiB),
					},
					Telemetry: &domain.TelemetrySample{
						SampledAt:            now.Add(-5 * time.Second),
						ExpiresAt:            now.Add(25 * time.Second),
						MemoryAvailableBytes: i64Ptr(8 * 1024 * domain.MiB),
					},
				},
			},
			Declines: declines,
			Memory:   domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 100, ReservePercent: 10},
			Cooldown: cooldown,
			Now:      now,
		}
	}

	// memory decline on same node from another worker -> refused.
	if ok, r := domain.Admit(base([]domain.DeclineRecord{
		{WorkerID: "w2", NodeID: "n1", Reason: domain.DeclineMemory, FinishedAt: now.Add(-30 * time.Second)},
	})); ok || r != domain.RefusalCooldown {
		t.Fatalf("memory decline on same node by w2: got (%v, %q), want (false, cooldown)", ok, r)
	}

	// probe_unknown decline from same worker on another node -> refused.
	if ok, r := domain.Admit(base([]domain.DeclineRecord{
		{WorkerID: "w1", NodeID: "n2", Reason: domain.DeclineProbeUnknown, FinishedAt: now.Add(-30 * time.Second)},
	})); ok || r != domain.RefusalCooldown {
		t.Fatalf("probe_unknown decline by w1 on n2: got (%v, %q), want (false, cooldown)", ok, r)
	}

	// Exact boundary: FinishedAt == now - cooldown -> cool-down ended, admitted.
	if ok, r := domain.Admit(base([]domain.DeclineRecord{
		{WorkerID: "w2", NodeID: "n1", Reason: domain.DeclineMemory, FinishedAt: now.Add(-cooldown)},
	})); !ok || r != domain.RefusalNone {
		t.Fatalf("exact boundary now - cooldown: got (%v, %q), want (true, %q)", ok, r, domain.RefusalNone)
	}
}

// Attack 6: Holdable multibyte UTF-8 clamping to <= 256 bytes without splitting a rune.
func TestAuditV23a_HoldableMultibyteClamp(t *testing.T) {
	// 3-byte UTF-8 rune '€' repeated in taskType so detail crosses 256 bytes mid-rune.
	longTaskType := strings.Repeat("€", 100) // 300 bytes
	res := domain.Holdable(
		&domain.Requirements{MemoryMB: i64Ptr(100)},
		longTaskType,
		nil,
		domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 100, ReservePercent: 10},
	)
	if res.Holdable || res.Reason != domain.UnplaceableNoNode {
		t.Fatalf("got %+v, want unholdable no_node", res)
	}
	if len(res.Detail) > domain.MaxUnplaceableDetailBytes {
		t.Fatalf("detail length %d > %d", len(res.Detail), domain.MaxUnplaceableDetailBytes)
	}
	if !utf8.ValidString(res.Detail) {
		t.Fatalf("detail is not valid UTF-8 after clamping: %q", res.Detail)
	}

	// 4-byte UTF-8 rune '🚀' repeated so detail crosses 256 bytes mid-rune.
	longTaskType4 := strings.Repeat("🚀", 80) // 320 bytes
	res4 := domain.Holdable(
		&domain.Requirements{MemoryMB: i64Ptr(100)},
		longTaskType4,
		nil,
		domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 100, ReservePercent: 10},
	)
	if len(res4.Detail) > domain.MaxUnplaceableDetailBytes {
		t.Fatalf("detail length %d > %d", len(res4.Detail), domain.MaxUnplaceableDetailBytes)
	}
	if !utf8.ValidString(res4.Detail) {
		t.Fatalf("detail is not valid UTF-8 after 4-byte clamping: %q", res4.Detail)
	}
}

// Attack 8: Exhaustive check that only QUEUED->FAILED and RUNNING->QUEUED were added to the FSM.
func TestAuditV23a_TransitionsExactSet(t *testing.T) {
	expected := map[[2]domain.JobState]bool{
		{domain.StateSubmitted, domain.StateQueued}:          true,
		{domain.StateSubmitted, domain.StateRejected}:        true,
		{domain.StateQueued, domain.StateRunning}:            true,
		{domain.StateQueued, domain.StateCancelled}:          true,
		{domain.StateQueued, domain.StateFailed}:             true, // V2-3a
		{domain.StateRunning, domain.StateSucceeded}:         true,
		{domain.StateRunning, domain.StateRetrying}:          true,
		{domain.StateRunning, domain.StateFailed}:            true,
		{domain.StateRunning, domain.StateCancelRequested}:   true,
		{domain.StateRunning, domain.StateQueued}:            true, // V2-3a
		{domain.StateCancelRequested, domain.StateCancelled}: true,
		{domain.StateCancelRequested, domain.StateSucceeded}: true,
		{domain.StateCancelRequested, domain.StateFailed}:    true,
		{domain.StateRetrying, domain.StateRunning}:          true,
		{domain.StateRetrying, domain.StateFailed}:           true,
		{domain.StateRetrying, domain.StateCancelled}:        true,
	}

	states := domain.AllJobStates()
	for _, from := range states {
		for _, to := range states {
			got := domain.IsValidJobTransition(from, to)
			want := expected[[2]domain.JobState{from, to}]
			if got != want {
				t.Errorf("IsValidJobTransition(%s, %s) = %v, want %v", from, to, got, want)
			}
		}
	}
}
