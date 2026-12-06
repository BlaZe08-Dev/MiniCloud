package domain_test

import (
	"math"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// TestDomain_MemoryFits_BoundaryThroughAdmit runs one boundary table through MemoryFits and through
// Admit rule 5 (baseWorker: reserve 1639 MiB, recent 500 MiB), so the worker's test and the
// coordinator's cannot drift.
func TestDomain_MemoryFits_BoundaryThroughAdmit(t *testing.T) {
	const reserve, recent = 1639, 500
	cases := []struct {
		name   string
		avail  int64 // bytes
		demand int64
		fits   bool
	}{
		{"fits at equality", 12000 * mib, 9861, true},
		{"one MiB short fails", 12000 * mib, 9862, false},
		{"bytes round down: 1 byte under the next MiB", 12001*mib - 1, 9862, false},
		{"bytes round down: exactly the next MiB", 12001 * mib, 9862, true},
		{"smallest demand fits", (reserve + recent + 1) * mib, 1, true},
		{"smallest demand, one byte short", (reserve+recent+1)*mib - 1, 1, false},
		{"nothing available", 0, 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := domain.MemoryFits(c.avail, reserve, recent, c.demand); got != c.fits {
				t.Fatalf("MemoryFits = %v, want %v", got, c.fits)
			}
			w := baseWorker(0)
			w.Node.Telemetry.MemoryAvailableBytes = i64(c.avail)
			ok, refusal := domain.Admit(domain.AdmissionInput{Requirements: memReq(c.demand), Worker: w, Memory: headroom, Now: now})
			want := domain.RefusalNone
			if !c.fits {
				want = domain.RefusalTelemetry
			}
			if ok != c.fits || refusal != want {
				t.Fatalf("Admit = %v %q, want %v %q", ok, refusal, c.fits, want)
			}
		})
	}
}

// TestDomain_MemoryFits_OutOfRangeNeverWraps: hostile inputs fail closed instead of wrapping into a pass.
func TestDomain_MemoryFits_OutOfRangeNeverWraps(t *testing.T) {
	const big = int64(1) << 40
	cases := []struct {
		name                           string
		avail, reserve, recent, demand int64
		fits                           bool
	}{
		{"reserve at the bound", math.MaxInt64, big, 0, 1, true},
		{"recent at the bound", math.MaxInt64, 0, big, 1, true},
		{"negative reserve", 100 * mib, -1, 0, 1, false},
		{"negative reserve that would add room", 0, math.MinInt64 + 1, 0, 1, false},
		{"reserve above 2^40", math.MaxInt64, big + 1, 0, 1, false},
		{"reserve 2^62", math.MaxInt64, 1 << 62, 0, 1, false},
		{"negative recent", 100 * mib, 0, -1, 1, false},
		{"recent above 2^40", math.MaxInt64, 0, big + 1, 1, false},
		{"recent max int64", math.MaxInt64, 0, math.MaxInt64, 1, false},
		{"negative available", -1, 0, 0, 0, false},
		{"min int64 available", math.MinInt64, 0, 0, math.MinInt64, false},
		{"huge available, huge demand", math.MaxInt64, 0, 0, math.MaxInt64, false},
	}
	for _, c := range cases {
		if got := domain.MemoryFits(c.avail, c.reserve, c.recent, c.demand); got != c.fits {
			t.Errorf("%s: MemoryFits(%d, %d, %d, %d) = %v, want %v", c.name, c.avail, c.reserve, c.recent, c.demand, got, c.fits)
		}
	}
}

func TestDomain_WorkerMemoryCheck_Table(t *testing.T) {
	cases := []struct {
		name                    string
		avail                   *int64
		reserve, recent, demand int64
		ok                      bool
		reason                  domain.DeclineReason
	}{
		{"nil available is probe_unknown", nil, 0, 0, 1, false, domain.DeclineProbeUnknown},
		{"fits at equality", i64(1000 * mib), 100, 200, 700, true, ""},
		{"one MiB short is memory", i64(1000 * mib), 100, 200, 701, false, domain.DeclineMemory},
		{"bytes round down", i64(1001*mib - 1), 100, 200, 701, false, domain.DeclineMemory},
		{"reserve is subtracted", i64(1000 * mib), 101, 200, 700, false, domain.DeclineMemory},
		{"recent is subtracted", i64(1000 * mib), 100, 201, 700, false, domain.DeclineMemory},
		{"out of range reserve is memory, not a pass", i64(math.MaxInt64), -1, 0, 1, false, domain.DeclineMemory},
	}
	for _, c := range cases {
		ok, reason := domain.WorkerMemoryCheck(c.avail, c.reserve, c.recent, c.demand)
		if ok != c.ok || reason != c.reason {
			t.Errorf("%s: got %v %q, want %v %q", c.name, ok, reason, c.ok, c.reason)
		}
	}
}
