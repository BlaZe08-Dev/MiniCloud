Task: V2-3a-audit — independent audit of V2-3a
Branch: agent/gemini/V2-3a-audit (based on origin/main at 76083d2)
Work tip (last commit before this report): 8991bb2
Date: 2026-12-03

# Review V2-3a

Labels: **Decided** = owner answer, accepted ADR, task spec, or merged code; **Proposed** = auditor reading or finding, binding only once the orchestrator accepts it. Evidence labels follow AGENTS.md section 2.

## Verdict

**PASS** [Proposed]

All V2-3a domain and config code on `origin/main` (`76083d2`) and the AM-4 amendment in `docs/adr/0022-node-capability-model.md` match ADR-0023 Sections 4.1, 5.1–5.3, 6.1.1, 6.1.2, 7.1, 7.2, 10, and 16, as well as the owner-decided cool-down default scaling. All 9 attacks in the audit list passed without revealing any blocker, major, or minor defect.

## Findings

No findings [Proposed].

| ID | Severity | File:line | Claim | Evidence | Executed or read | Smallest fix |
|---|---|---|---|---|---|---|
| — | — | — | None | — | — | — |

## Attack table

| # | Attack | Result | Evidence | Label |
|---|---|---|---|---|
| 1 | **Rounding & overflow:** largest allowed values (`MaxNodeBytes`, `MaxMemoryMinFreeReserveMB`, `MaxMemoryReservePercent=99`) and exact rational arithmetic (`math/big.Rat`) vs `Admit` | **Passed** — no overflow; `Admit` never admits where exact real-number arithmetic refuses (`FloorMiB` floors, `ReserveMB` ceils in bytes then MiB) | `TestAuditV23a_RoundingAndOverflow` (`internal/domain/zz_audit_v23a_test.go:16-94`, **executed**, PASS) | **Decided** (ADR-0023 Section 5.2) |
| 2 | **Rule order:** constraint-only job (`os`/`arch`, no `memory_mb`) skips rules 3–5; demand job cannot skip rule 3 | **Passed** — `if demand { ... }` (`internal/domain/placement.go:268-285`) guards rules 3–5 and checks `!in.Worker.ChecksResources` first | `TestAuditV23a_RuleOrder` (`internal/domain/zz_audit_v23a_test.go:97-143`, **executed**, PASS); **confirmed by code reading** (`internal/domain/placement.go:268-285`) | **Decided** (ADR-0023 Section 5.2) |
| 3 | **Stale telemetry:** `ExpiresAt == Now`, `ExpiresAt < SampledAt`, nil `MemoryAvailableBytes` | **Passed** — `!t.ExpiresAt.After(in.Now)` and `t.MemoryAvailableBytes == nil` refuse with `RefusalTelemetry` (`internal/domain/placement.go:281-284`) | `TestAuditV23a_StaleTelemetry` (`internal/domain/zz_audit_v23a_test.go:146-190`, **executed**, PASS) | **Decided** (ADR-0023 Section 5.2) |
| 4 | **Recent window:** cut-off boundary (`sampledAt - interval`), `StartedAt > SampledAt`, zero `TelemetryInterval` | **Passed** — `a.StartedAt.After(cutoff)` (`internal/domain/placement.go:194-199`) excludes exact cut-off, includes post-sample claims, and handles 0 interval | `TestAuditV23a_RecentWindow` (`internal/domain/zz_audit_v23a_test.go:193-223`, **executed**, PASS) | **Decided** (ADR-0023 Section 5.3) |
| 5 | **Cool-down scope:** `memory` decline on same node from another worker; `probe_unknown` decline from same worker on another node; exact boundary `now - cooldown` | **Passed** — node-scoped for `memory`, worker-scoped for `probe_unknown`, strict `c.FinishedAt.After(since)` (`internal/domain/placement.go:287-296`) | `TestAuditV23a_CooldownScope` (`internal/domain/zz_audit_v23a_test.go:226-277`, **executed**, PASS) | **Decided** (ADR-0023 Section 7.2, OV-8) |
| 6 | **`Holdable`:** reads no telemetry/reservations; stage order; multibyte UTF-8 detail clamped to ≤ 256 bytes without splitting runes | **Passed** — `Holdable` (`internal/domain/placement.go:313-371`) reads only `NodeHardware`, `ChecksResources`, and `MemoryHeadroom`; `clampDetail` (`378-387`) backs up to `utf8.RuneStart` | `TestAuditV23a_HoldableMultibyteClamp` (`internal/domain/zz_audit_v23a_test.go:280-313`, **executed**, PASS); **confirmed by code reading** (`internal/domain/placement.go:313-387`) | **Decided** (ADR-0023 Sections 6.1.1, 6.1.2) |
| 7 | **Config:** empty value next to set values; `Dynamic` case; percent 99/100; cool-down edges with 1 s, 30 s, 31 s, 5 m (unset & explicit); timeout 0, 59 s, 168 h + 1 s | **Passed** — `loadResourceMemory` (`internal/config/config.go:375-403`) treats `""` as unset and requires exact `"dynamic"`; `validatePlacement` (`417-432`) and unset scaling (`229-233`) enforce all bounds | `TestConfig_ResourceHeadroom_Validation` and `TestConfig_PlacementSettings_Validation` (`internal/config/placement_config_test.go:44-154`, **executed**, PASS); **confirmed by code reading** (`internal/config/config.go:225-233,375-432`) | **Decided** (ADR-0023 Section 10 & owner decision 2026-12-03) |
| 8 | **Transitions:** only `QUEUED -> FAILED` and `RUNNING -> QUEUED` added; all other new pairs refused | **Passed** — exhaustive 9×9 matrix matches pre-V2-3a edges plus only those two edges | `TestAuditV23a_TransitionsExactSet` (`internal/domain/zz_audit_v23a_test.go:316-349`, **executed**, PASS); **confirmed by code reading** (`git diff 76083d2^1..76083d2 -- internal/domain/transition.go`) | **Decided** (ADR-0023 Sections 6.1.5, 7.1) |
| 9 | **AM-4 text:** every statement matches ADR-0023 and claims no more | **Passed** — `docs/adr/0022-node-capability-model.md:893-901` matches ADR-0023 Sections 5.1, 5.2, 7, 14 (AM-4), and 16 | **confirmed by code reading** (`docs/adr/0022-node-capability-model.md:893-901` vs `docs/adr/0023-resource-aware-placement.md`) | **Decided** (ADR-0023 Section 14, AM-4) |

## Gate counts

- Baseline (`origin/main` at `76083d2`, **executed**): `make gate` -> `PASS 611 SKIP 144 FAIL 0`, `DB COVERAGE OK: 265 database skips, each in exactly one target`.
- With probe tests (`8991bb2`, **executed**):
  - `go test -v -race -count=1 -run 'TestAuditV23a|TestConfig_ResourceHeadroom|TestConfig_PlacementSettings' ./internal/domain/... ./internal/config/...` -> PASS (7 new probe tests + 2 config test suites).
  - `make gate` -> `PASS 618 SKIP 144 FAIL 0`, `DB COVERAGE OK: 265 database skips, each in exactly one target`.
- `git diff --stat origin/main`: `internal/domain/zz_audit_v23a_test.go` and `reports/gemini/V2-3a-audit.md` only.
