package domain_test

import (
	"math"
	"math/big"
	"math/rand"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

func bigMemoryFitsRef(avail, reserve, recent, demand int64) bool {
	if avail < 0 || reserve < 0 || reserve > (1<<40) || recent < 0 || recent > (1<<40) {
		return false
	}
	bAvail := big.NewInt(avail)
	bMiB := big.NewInt(domain.MiB)
	floor := new(big.Int).Quo(bAvail, bMiB)
	floor.Sub(floor, big.NewInt(reserve))
	floor.Sub(floor, big.NewInt(recent))
	return floor.Cmp(big.NewInt(demand)) >= 0
}

func TestAudit_V23d2b_Attack1_OneMemoryTestThreeCallers(t *testing.T) {
	boundaries := []int64{
		math.MinInt64, -(1 << 62), -(1 << 53), -(1 << 43), -(1 << 40),
		-domain.MiB, -(domain.MiB - 1), -1,
		0, 1, domain.MiB - 1, domain.MiB,
		1 << 40, (1 << 40) + 1,
		1 << 43, (1 << 43) + 1,
		1 << 53, domain.MaxNodeBytes,
		1 << 62, math.MaxInt64,
	}

	// 1. Exhaustive boundary Cartesian product for MemoryFits and WorkerMemoryCheck.
	for _, avail := range boundaries {
		for _, reserve := range boundaries {
			for _, recent := range boundaries {
				for _, demand := range boundaries {
					want := bigMemoryFitsRef(avail, reserve, recent, demand)
					got := domain.MemoryFits(avail, reserve, recent, demand)
					if got != want {
						t.Fatalf("MemoryFits(%d, %d, %d, %d) = %v, want %v", avail, reserve, recent, demand, got, want)
					}
					a := avail
					ok, reason := domain.WorkerMemoryCheck(&a, reserve, recent, demand)
					if ok != want || (want && reason != "") || (!want && reason != domain.DeclineMemory) {
						t.Fatalf("WorkerMemoryCheck(&%d, %d, %d, %d) = (%v, %q), want (%v, ...)", avail, reserve, recent, demand, ok, reason, want)
					}
				}
			}
		}
	}
	if ok, reason := domain.WorkerMemoryCheck(nil, 0, 0, 1); ok || reason != domain.DeclineProbeUnknown {
		t.Fatalf("WorkerMemoryCheck(nil) = (%v, %q), want (false, probe_unknown)", ok, reason)
	}

	// 2. Differential property test over 1,000,000 random inputs.
	rng := rand.New(rand.NewSource(0x563233643262))
	pick := func() int64 {
		switch rng.Intn(5) {
		case 0:
			return boundaries[rng.Intn(len(boundaries))]
		case 1:
			return int64(rng.Int63n(1 << 44))
		case 2:
			return -int64(rng.Int63n(1 << 44))
		case 3:
			return int64(rng.Uint64())
		default:
			return int64(rng.Int63n(1<<32)) - (1 << 31)
		}
	}
	for i := 0; i < 1_000_000; i++ {
		avail := pick()
		reserve := pick()
		recent := pick()
		demand := pick()
		want := bigMemoryFitsRef(avail, reserve, recent, demand)
		got := domain.MemoryFits(avail, reserve, recent, demand)
		if got != want {
			t.Fatalf("iter %d: MemoryFits(%d, %d, %d, %d) = %v, want %v", i, avail, reserve, recent, demand, got, want)
		}
		a := avail
		ok, reason := domain.WorkerMemoryCheck(&a, reserve, recent, demand)
		if ok != want || (want && reason != "") || (!want && reason != domain.DeclineMemory) {
			t.Fatalf("iter %d: WorkerMemoryCheck(%d, %d, %d, %d) = (%v, %q)", i, avail, reserve, recent, demand, ok, reason)
		}
	}

	// 3. Admit rule 5 vs old inline formula (git show a9802eb:internal/domain/placement.go).
	now := time.Unix(1700000000, 0).UTC()
	admitBoundaries := []int64{
		-domain.MiB, -1, 0, 1, domain.MiB - 1, domain.MiB,
		512 * domain.MiB, 1024 * domain.MiB,
		1 << 40, 1 << 43, domain.MaxNodeBytes,
	}
	for _, avail := range admitBoundaries {
		for _, total := range []int64{1 << 30, 16 << 30, domain.MaxNodeBytes} {
			for _, resMB := range []int64{0, 256, 1024} {
				for _, recMB := range []int64{0, 128, 1024} {
					for _, demMB := range []int64{1, 128, 1024, domain.MaxRequirementMemoryMB} {
						if resMB+demMB > domain.FloorMiB(total) {
							continue // rule 4 would refuse first
						}
						mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: resMB}
						tot := total
						av := avail
						snap := &domain.NodeSnapshot{
							NodeID:            "n1",
							Hardware:          &domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: &tot},
							Telemetry:         &domain.TelemetrySample{SampledAt: now, ExpiresAt: now.Add(time.Minute), MemoryAvailableBytes: &av},
							TelemetryInterval: 10 * time.Second,
							ReservationsMB:    recMB,
						}
						// Ensure rule 4 passes so rule 5 is exercised.
						if snap.ReservedMB()+demMB > domain.FloorMiB(tot)-mem.ReserveMB(tot) {
							continue
						}
						in := domain.AdmissionInput{
							Requirements: &domain.Requirements{MemoryMB: &demMB},
							Worker:       domain.PlacementWorker{WorkerID: "w1", ChecksResources: true, Node: snap},
							Memory:       mem,
							Cooldown:     time.Minute,
							Now:          now,
						}
						gotOK, gotRef := domain.Admit(in)
						oldRefused := domain.FloorMiB(av)-mem.ReserveMB(tot)-snap.RecentMB(now) < demMB
						if gotOK == oldRefused || (oldRefused && gotRef != domain.RefusalTelemetry) {
							t.Fatalf("Admit mismatch avail=%d total=%d res=%d rec=%d dem=%d: got (%v, %q), oldRefused=%v",
								av, tot, resMB, recMB, demMB, gotOK, gotRef, oldRefused)
						}
					}
				}
			}
		}
	}
}
