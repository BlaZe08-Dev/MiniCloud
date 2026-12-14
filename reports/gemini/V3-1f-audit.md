Task: V3-1f-audit
Branch: agent/gemini/V3-1f-audit
Work tip (last commit before this report): d19a805
Date: 2026-12-14

# Review V3-1f

Commit reviewed: `4c9bdbd` (`origin/agent/claude/V3-1f`, work tip `3eabc58`), merged with `origin/main` (`9b07890`, containing `V3-1e`) at `fdcf945`, plus `d19a805` (`docs/agents/TASKS.md`).
Verdict: **APPROVE**

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `gofmt -l .` | `test -z "$(gofmt -l .)"` | empty, exit 0 | yes |
| `go vet ./...` & `go vet -tags docker ./...` & `go build ./...` | same | clean, exit 0 | yes |
| `make test-docs` | `make test-docs` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.738s` | yes |
| `make gate` | `make gate` | `PASS 932 SKIP 241 FAIL 0`, `DB COVERAGE OK: 674 database skips, each in exactly one target`, `GATE PASSED` | yes |
| OD-30 C guard | `go list -deps ./cmd/coordinator ./cmd/worker \| grep -E 'executor/container'` | no match (`TestGuard_OD30C_BinariesDoNotImportContainerPackage` also passes in `make gate`) | yes |
| `make test-docker` | `make test-docker` | `top PASS 39 sub PASS 22 SKIP 0 FAIL 0`; container `run-87e2196c46db317b` end check clean; worker `run-316e6536d459c2cd` end check clean; exit 0 | yes |
| `TestDocker_Measure_ConcurrentOverhead` | inside `make test-docker` | `n=1`: CLI+shim Pss 39719 kB, Anonymous 14080 kB; `n=2`: Pss 56205 kB, Anonymous 28396 kB; `n=4`: Pss 85981 kB, Anonymous 56524 kB; per extra `(n=4-n=1)/3`: Pss 15420 kB, Anonymous 14148 kB | yes |
| `TestDocker_Overhead_FinalCheck` | inside `make test-docker` | `memory_mb+47`: `reason=memory available_mib=111 reserve_mib=0 recent_mib=0 demand_mib=112`, `docker calls ""`, `declines [memory]`; `memory_mb+48`: `docker calls "image\nrm\ncreate\ninspect\nstart\ninspect\nrm\n"`, `output: "ok\n"`, `declines []` | yes |
| Mutation proofs (M1, M3) | throwaway worktree `~/mc-mut-gemini` | M1 (`false && o > 0`): FAIL `TestWorker_Check_ContainerOverhead/container_fits_only_without_the_overhead:_declines` & `CountsInRecent`; M3 (`out.demMB + o`): FAIL `TestWorker_Check_ContainerOverhead_NoWrap` (`declines [] executions 1, want [memory] and 0`) | yes |

## Audit checks

1. **Production change:**
   - Verified via `git diff --stat 8b36b64..4c9bdbd -- ':!reports/' ':!docs/agents/TASKS.md'`: only `internal/worker/resource_check.go` and `internal/executor/container/container.go` (`ContainerOverheadMB = 48` and `(*Task).HostOverheadMB() int64`) are production changes.
   - `grep -rn 'HostOverheadMB\|hostOverhead' internal/ cmd/ tests/` confirms only `container.Task` implements `HostOverheadMB()` in production (`ovSpy` in `internal/worker/resource_check_overhead_test.go` is test-only).
   - Other tasks' demand is unchanged: guarded by `TestWorker_Check_ContainerOverhead/other_task_at_exact_fit:_runs_(no_overhead)` and `other_task_one_MiB_short:_declines`.
   - Addition saturates (`min(out.demMB, math.MaxInt64-o) + o`) and cannot wrap for any `o > 0` and `demMB >= 1`: guarded by `TestWorker_Check_ContainerOverhead_NoWrap` and mutation M3.
   - Non-positive overhead never lowers demand (`if o := h.HostOverheadMB(); o > 0`): guarded by `TestWorker_Check_ContainerOverhead/negative_overhead_does_not_lower_the_demand`.
   - OD-30 C guard passes (`go list -deps` and `make gate`).

2. **Measurement (`TestDocker_Measure_ConcurrentOverhead`):**
   - Our `make test-docker` run vs Claude's 4 runs (kB):
     - `n=1`: CLI+shim Pss `39719` (Claude: `39413`–`39901`), Anonymous `14080` (Claude: `13992`–`14340`), MemAvailable drop `-416`.
     - `n=2`: CLI+shim Pss `56205` (Claude: `54880`–`56852`), Anonymous `28396` (Claude: `28060`–`28948`), MemAvailable drop `-387996`.
     - `n=4`: CLI+shim Pss `85981` (Claude: `84644`–`85787`), Anonymous `56524` (Claude: `55048`–`56520`), MemAvailable drop `99728`.
     - Per extra `(n=4 - n=1)/3`: CLI+shim Pss `15420` (Claude: `14914`–`15354`), Anonymous `14148` (Claude: `13569`–`14161`).
   - **Is PSS from `smaps_rollup` the right measure?** Yes. `Rss` double-counts shared read-only binary text pages across concurrent CLIs and shims (`33.1 -> 66.1 -> 132.5 MB` for CLI), while `Anonymous` omits the resident shared text pages (~25.6 MiB for `n=1`) that must be in RAM for the first container. `Pss` allocates shared pages proportionally and counts private pages in full, giving the true process-side physical footprint (~39.7 MiB for `n=1`, ~15.4 MiB per extra container). `MemAvailable` is too noisy on a desktop host (-388 MB to +100 MB) to serve as the primary measure.
   - **Is 48 MiB justified for one container on this machine?** Yes. `48 MiB` (`49,152 kB`) covers the measured `n=1` `CLI+shim Pss` (~`39.7 MiB`) with ~`9.2 MiB` (~23%) headroom, and is conservative (>3x marginal) for `n > 1`.

3. **Decline path & mutation proofs:**
   - `TestDocker_Overhead_FinalCheck` (executed in `make test-docker`) confirms `memory_mb+47 MiB` declines with `reason=memory` and zero `docker` calls, while `memory_mb+48 MiB` runs the real container (`output: "ok\n"`).
   - Re-ran M1 (`false && o > 0`) and M3 (`out.demMB = out.demMB + o`, `"math"` removed) in `~/mc-mut-gemini` (removed afterwards): both failed as expected.

4. **Surviving mutant M5 (`o > 0` to `o != 0`):**
   - For **reachable production inputs**, `o > 0` and `o != 0` are equivalent because only `container.Task` implements `hostOverhead` and it returns the positive constant `ContainerOverheadMB = 48`.
   - For **arbitrary `hostOverhead` implementations (`o < 0`)**, they are **not** equivalent: with `o = -10`, `memMB = 64`, and `availMB = rcOK.MemoryReserveMB + 64` (exact fit), `o > 0` keeps `demMB = 64` and **runs**, whereas `o != 0` computes `math.MaxInt64 - (-10) + (-10)` which wraps to `math.MaxInt64` and **declines `memory`**. The existing subtest `"negative overhead does not lower the demand"` only checked `availMB = fit - 1`, which declines in both cases. Not a finding for production code (since `o > 0` is kept), just an observation on the mutant analysis.

5. **Orchestrator decisions (Proposed):**
   - **Interface route (`hostOverhead`):** Agree. Cleanly satisfies OD-30 C (`cmd/worker` does not transitively import `internal/executor/container`) while keeping `ContainerOverheadMB` beside `container.Task`.
   - **Flat 48 MiB per container:** Agree. Covers `n=1` PSS with margin and errs conservatively toward early `memory` declines at `n > 1`; revisiting with real workloads in V3-2 is the right time to evaluate a base + marginal split.

## Findings

None.

## Attacks attempted that did NOT find issues

- Checked `math.MaxInt64` boundary saturation in `finalCheck` (`M3` mutation proof + code inspection of `min(out.demMB, math.MaxInt64-o) + o`).
- Checked OD-30 C binary dependency isolation (`go list -deps ./cmd/coordinator ./cmd/worker` + `make gate`).
- Checked non-container tasks are unaffected (`other_task_at_exact_fit:_runs_(no_overhead)`).
- Checked real decline path emits zero `docker` calls (`TestDocker_Overhead_FinalCheck`).

## Tests added

None (all checks already covered by Claude's suite and verified via re-run + mutation proofs).
