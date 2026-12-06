Task: V2-3e-audit (Audit of `mcbench -scenario s6`, PR #99)
Branch: agent/gemini/V2-3e-audit
Work tip (last commit before this report): d0c2ffd
Date: 2026-12-06

# Review V2-3e

- **Commit reviewed:** `origin/main` at `f6571a0` (PR #99, merge of `agent/claude/V2-3e` work tip `8f4d25b` and report `8671afd`).
- **Verdict:** **APPROVE** (no Blocker; 2 Minor and 2 Info findings documented below, none requiring a fix round for V2-3e).

## Handoff claims re-run

| Claim (`reports/claude/V2-3e.md`) | Command | Real output | Match |
|---|---|---|---|
| `make gate` on `f6571a0` | `make gate` | `PASS 821 SKIP 224 FAIL 0`, `DB COVERAGE OK: 562` | Yes |
| `go test ./cmd/mcbench -race -count=5` on `f6571a0` | `go test ./cmd/mcbench -race -count=5` | `ok github.com/BlaZe08-Dev/MiniCloud/cmd/mcbench 1.201s` (32 × 5 = 160) | Yes |
| `make gate` with audit probes (`d0c2ffd`) | `make gate` | `PASS 830 SKIP 224 FAIL 0`, `DB COVERAGE OK: 562` (+9 audit probes) | Yes |
| `go test ./cmd/mcbench -race -count=5 -v` (`d0c2ffd`) | `go test ./cmd/mcbench -race -count=5 -v` | `RACE5_EXIT=0`, `PASS 205 FAIL 0` (41 × 5 = 205) | Yes |

## Findings

- **F-V2-3e-audit-1 (Minor, no fix round required; [Decided: executed]):** `cmd/mcbench/s6.go:114` (`CheckOutDir`) uses `filepath.Abs(dir)` without `filepath.EvalSymlinks`, so a symlink pointing to `docs/benchmarks` bypasses the `-dry-run` guard (`TestAudit_V23e_Attack3_CheckOutDir`: `CheckOutDir("/tmp/.../bm-link" -> ".../docs/benchmarks", "dry run")` returned `nil`). Suggested fix if desired later: resolve symlinks on the target or its existing parent before checking `/docs/benchmarks/`.
- **F-V2-3e-audit-2 (Minor, pre-existing in `cmd/mcbench/main.go:141-144`, no fix round required; [Decided: executed]):** `mcbench` does not catch `SIGINT` or `SIGTERM`, so `defer stop()` does not run on signal. Interrupting `mcbench` mid-run left `coordinator` running as an orphan process (`SIGINT` rc `-2`, `SIGTERM` rc `-15`, `ps -eo pid,ppid,comm` showed `coordinator` reparented to PPID `3055`). Also, killing `coordinator` mid-run (`SIGKILL`) does not abort `runSim`'s submit loop early: it records up to 50 submit errors until `ScriptDuration` expires, then fails in `collectJobs` (no half-written result file).
- **F-V2-3e-audit-3 (Info, no fix round; [Decided: executed]):** `heldSet` (`cmd/mcbench/s6.go:306-343`) has no `copies` counter, unlike `internal/worker/resource_check.go:35,157,171` (V2-3d2b fix round 2). `TestAudit_V23e_Attack5_HeldSetVsRealWorker` shows `heldSet.Release` deletes the single entry even if two copies of one `attempt_id` were recorded (`0 MiB` vs `600 MiB` on the real worker). Does not affect s6 in practice because s6 holds attempts for `-job-ms` (2 s) well within lease TTL.
- **F-V2-3e-audit-4 (Info, no fix round; [Decided: executed]):** Script 3 `AvailMB` (`cmd/mcbench/s6.go:175`) clamps at `0` (`max(v, 0)`) but not at `NodeMemMB`; when `-job-mb` is near `UsableMB()` and `-edge-amp-mb > 0`, `AvailMB` can exceed `NodeMemMB` (`TestAudit_V23e_Attack6_Scripts`: `4210 > 4096` at `JobMB=UsableMB()`, `EdgeAmpMB=128`). Also `ExceedsDeclines(0, 0)` returns `false`, so a script-3 run with `0` demand claims would not trigger `(b)`'s `>5%` check.

## The 15 attacks

1. **Scope [Decided: executed]:** Nothing found. `git diff --stat 0a94405 f6571a0` touches only `Makefile` (+2), `cmd/mcbench/{client.go,main.go,report.go,s6.go,s6_test.go,s6run.go,scenarios.go}`, `docs/agents/TASKS.md`, `docs/benchmarks/README.md`, and `reports/claude/V2-3e.md`. Nothing under `internal/**`, no `go.mod`/`go.sum`, no migration.
2. **s1 to s5 unchanged [Decided: executed]:** Nothing found. `TestAudit_V23e_Attack2_CoordinatorEnvS1ToS5` verifies `coordinatorEnv` for s1–s4 and s5 byte-for-byte. Short `-dry-run` runs of s1 (`-m 5 -repeats 1`) and s5 (`-node-interval 2s -duration 6s -poll 200ms`) produced JSON with identical top-level keys and `params` keys to `docs/benchmarks/s1-20261119-deaa293.json` and `docs/benchmarks/s5-2s-none-20261130-a5192b1.json` (only `source` is `"dry run"`).
3. **Guards [Decided: executed]:** `F-V2-3e-audit-1` (symlink bypasses `CheckOutDir`). `TestAudit_V23e_Attack3_CheckOutDir` confirms `docs/benchmarks`, `docs/benchmarks/`, `./docs/benchmarks`, `docs/../docs/benchmarks`, `docs/benchmarks/.`, `docs/benchmarks/sub`, absolute path, and relative path from `docs/` are all refused for `"dry run"` and allowed for `"real run"`. CLI checks confirmed `-coordinator-url http://example.com` and `-allowed-db minicloud_test` are refused before any s6 code.
4. **Verdict against the domain [Decided: executed]:** Nothing found. `TestAudit_V23e_Attack4_VerdictDifferential` tests `Verdict` against an independent model of ADR-0023 Section 5.2 rules 4 and 5 across 12 boundary cases and 10,000 random inputs, plus `domain.Admit` where applicable, with 0 differences.
5. **`heldSet` against the real worker [Decided: executed]:** `F-V2-3e-audit-3` (no `copies` counter for duplicate `attempt_id`). `TestAudit_V23e_Attack5_HeldSetVsRealWorker` drives `worker.Agent.Run` with `SetProbeFactory` against `httptest.Server` and confirms `heldSet.Check` matches `Agent` accept/decline (`memory`) decisions and `recent` expiration across interval boundaries. Both `s6.go:318` and `internal/worker/resource_check.go:150` use strict `r.at.After(cutoff)`.
6. **Scripts [Decided: executed]:** `F-V2-3e-audit-4` (Script 3 unclamped above `NodeMemMB`). `TestAudit_V23e_Attack6_Scripts` verifies Script 1 flat, Script 2 noise within `[-ReserveMB/2, +ReserveMB/2]` (including `ReserveMB=0`), Script 4 dip for 1 interval with 1 report landing in it even when `ScriptDuration` is not a multiple of `2*Interval`, Script 5 stopping at `StepAt` and falling to `ReserveMB` within 1 interval, and no negative or overflowing `memory_available_bytes` up to `MaxNodeBytes/MiB`.
7. **Counters [Decided: executed]:** Nothing found. `TestAudit_V23e_Attack7_CountersEdgeInputs` covers empty, 1-report, warm-up-only, warm-up-boundary flip (`AtMS == warmMS`), `?` eligibility before first report, ties in `started_at` (`sort.SliceStable`), `N < 20` (`Percentile(19, 95) == 19`), and `step=0`/`nodes=0` in `BalanceSpread`.
8. **Signals [Decided: executed]:** Nothing found (see `F-V2-3e-audit-4` note on `0/0`). `TestAudit_V23e_Attack8_ComputeSignalsExhaustive` exhaustively tests all combinations of scripts 1–3 run/not-run, flips, attributed switches, `>5%` vs `5.00%`, and cap failures, and verifies the placeholder and no-design disclaimer lines.
9. **Simulated worker (`handle`) [Decided: executed]:** Nothing found. `TestAudit_V23e_Attack9_HandleErrors` confirms non-200 decline replies (409, 404, 500) record `Err` and `CapFail=false` without hanging, and failed `/result` records an error and releases the hold. `grep -rn "lease_token"` on both `simall` and `real3` dry-run outputs found zero matches. `r.hold.Wait()` drains all held jobs before `runSim` returns.
10. **End to end, simulated [Decided: executed]:** Nothing found. Dry run of `-script all -never-fit 2 -unplaceable-timeout 1m -node-interval 1s -script-duration 60s -max-load 8 -dry-run` on `minicloud_gemini_test` exited `0`, wrote JSON and markdown, printed OV-13 signals (`smoothing not needed by these signals`), left 0 non-terminal jobs (`1604 SUCCEEDED`, `104 CANCELLED`, `2 FAILED`), 0 orphan `coordinator`/`worker` processes, and added 3 workers (`<run>-s6w1..3`) and 18 nodes (3 per sub-run). Note: `CheckS6Flags` enforces `ScriptDuration >= Cooldown()` (`max(60s, 2*Interval)`), so `60s` is the shortest allowed duration.
11. **End to end, `-real` [Decided: executed]:** Nothing found. Dry run of `-real -nodes 3 -node-interval 1s -script-duration 60s -never-fit 0 -max-load 8 -dry-run` on `minicloud_gemini_test` exited `0`, all 3 workers reported nodes, 240 jobs `SUCCEEDED` (`0 DECLINED`, `0 FAILED`), balance spread and TTP computed, 0 orphan processes, 0 leftover `/tmp/mcbench-nodes-*` temp dirs.
12. **Failure handling [Decided: executed]:** `F-V2-3e-audit-2` (`SIGINT`/`SIGTERM` leave orphan `coordinator`, and killed coordinator mid-run waits out `ScriptDuration`). `-max-load 0.001` refused before starting anything (`1-minute load average 1.33 exceeds --max-load 0.00`). Port in use and unmigrated `minicloud_gemini_test` both exited with the message directing the user to `make db-up` / the migrator (own DB re-migrated to 9 afterwards).
13. **Honesty of the measures [Decided: executed]:** Nothing found. Cool-down hits, 3 coordinator cost series, and `-real` decline reasons are explicitly reported as "not measured" with no fabricated zeros. `TestAudit_V23e_Attack13_BalanceSpreadHandMade` verifies 100 ms sampling offset by 50 ms on a hand-made span.
14. **Docs [Decided: executed]:** Nothing found. `docs/benchmarks/README.md`, `Makefile` comment, and `docs/agents/TASKS.md` match the code and flags, with no numbers recorded. The owner's two commands in `reports/claude/V2-3e.md` match `make bench` syntax.
15. **Builder's questions and decisions [Decided: code reading & executed]:**
    - **D1 (lag):** Agree (`s6.go:193-200`, `s6run.go:296,352`).
    - **D2 (verdict):** Agree (`s6.go:221-223`; matches `domain.Admit` over 10,000 random inputs).
    - **D3 (third verdict):** Agree (`s6.go:411,450-451`; necessary for non-complementary cases).
    - **D4 (switches):** Agree (`s6run.go:659-660`; raw/attributed/rotation printed side by side).
    - **D5 (constants):** Agree (`s6.go:125,134,137,140,163`, `s6run.go:679`; keep until first real run).
    - **D6 (`idle_check`):** Agree (`cmd/mcbench/main.go:125`; confirmed in `-real -nodes 3` dry run where `load before 1.88` with `-max-load 8` printed `idle check passed (max-load 8.00)`). Separate task `BENCH-FIX-1`.
    - **Exactly-5% edge:** Agree (`s6.go:405`: `declines*100 > 5*claims`); acceptable as built.
    - **Contradictions in `reports/claude/V2-3e.md`:** None found.

## Mutants (executed in throwaway worktree `~/mc-mut-gemini` at `d0c2ffd`, then removed)

| # | Mutant | Killed by | Result |
|---|---|---|---|
| M3 | `PostSample` posts `Live` instead of `Telemetry` | `TestS6Telemetry_PostsScriptedReport` | KILLED |
| M6 | `recentLocked` includes `exclude` (`id != exclude \|\| id == exclude`) | `TestHeldSet_RecentIsOtherAttemptsWithinOneInterval` | KILLED |
| M7 | `recentLocked` window `2 * interval` | `TestHeldSet_RecentIsOtherAttemptsWithinOneInterval` | KILLED |
| M16 | `const noisePhase = 0` (nodes in phase) | `TestS6Script_SeedAndPhase` | KILLED |
| M17 | `rec.CapFail = state == "FAILED" && false` | `TestS6Worker_CapFailureFromDeclineReply` | KILLED |
| M19 | `ComputeSignals` drops `flip2` (`case exceeded:`) | `TestComputeSignals_Boundaries` | KILLED |
| A1 | `CountFlips` uses `s.AtMS <= warmMS` (skips boundary) | `TestAudit_V23e_Attack7_CountersEdgeInputs` | KILLED |
| A2 | `EligibleAt` sets `c = '1'` when `s.AtMS > atMS` | `TestAudit_V23e_Attack7_CountersEdgeInputs` | KILLED |
| A3 | `BalanceSpread` appends `lo - lo` instead of `hi - lo` | `TestAudit_V23e_Attack13_BalanceSpreadHandMade` | KILLED |
| A4 | `ComputeSignals` signal (a) ignores `Attributed` | `TestAudit_V23e_Attack8_ComputeSignalsExhaustive` | KILLED |
| A5 | `s6CoordinatorEnv` hardcodes `UNPLACEABLE_TIMEOUT=0s` | `TestCoordinatorEnv_S1toS5Unchanged` | KILLED |
| A6 | `CheckOutDir` skips `filepath.Abs(dir)` | `TestAudit_V23e_Attack3_CheckOutDir` | KILLED |

## Probe file added

- `cmd/mcbench/zz_audit_v23e_test.go` (9 tests: `TestAudit_V23e_Attack2_CoordinatorEnvS1ToS5`, `Attack3_CheckOutDir`, `Attack4_VerdictDifferential`, `Attack5_HeldSetVsRealWorker`, `Attack6_Scripts`, `Attack7_CountersEdgeInputs`, `Attack8_ComputeSignalsExhaustive`, `Attack9_HandleErrors`, `Attack13_BalanceSpreadHandMade`).
