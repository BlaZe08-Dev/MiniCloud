# V2-3d2b fix round 2 (Claude)

**Branch** `agent/claude/V2-3d2b-fix2`, from `origin/main` at `94562bc` ("Merge pull request #96"). **Tip** this report's commit, on top of `7c0243a`. **Final `make gate` on `7c0243a`:** PASS 794 / SKIP 221 / FAIL 0, `DB COVERAGE OK: 559` (baseline 791 / 221 / 0 and 559; +3 new tests). **test-db** 338/0/0, **test-security** 84/0/0, **test-compat** v1.3.0 and v1.2.0 PASS, all on the first run (no flakes). **Mutants:** 8, all KILLED (M25 on 100 of 100 runs, with and without `-race`). **Old coordinator check:** F-V2-3d2b-audit-1 **not reproduced**: a worker built from `94562bc` registers and runs a job to SUCCEEDED against real `v1.3.0` and `v1.2.0` coordinators (details below). **Open questions:** 1.

Labels: **[Decided]** = fixed by 83b or the orchestrator, or measured; **[Proposed]** = my choice.

## Commits

- `7c0243a` fix(worker): count copies of one attempt in the check record; assert the escaped decline path; checkMu barrier test
- this report

Files: `internal/worker/resource_check.go` (production, item 2 only), `internal/worker/resource_check_test.go` (item 1), `internal/worker/resource_check_fix2_test.go` (new, items 2 and 3). `docs/agents/TASKS.md` untouched.

## 1. F-2: the decline path is asserted [Decided: orchestrator]

`TestWorker_Decline_Delivery` now runs each of its 17 status rows twice, once per id pair, and asserts `r.URL.EscapedPath()` on the one decline request of every row, plus 0 executor calls (as before):

| job id | attempt id | expected path |
|---|---|---|
| `job/1` | `att/1` | `/v1/jobs/job%2F1/attempts/att%2F1/decline` |
| `job 1%` | `att 1%` | `/v1/jobs/job%201%25/attempts/att%201%25/decline` |

The old test used `job 1` for the job id. A space is re-escaped by `url.URL.EscapedPath()`, so the path matched whether or not the job id was escaped. A `/` is not re-escaped, so `job/1` catches it. The lease token in the body and in the fallback `/result` is `tok-<attempt id>`.

| Mutant | Result | Failing output |
|---|---|---|
| F2-job: `url.PathEscape(asg.JobID)` → `asg.JobID` | KILLED | `resource_check_test.go:512: decline path "/v1/jobs/job/1/attempts/att%2F1/decline", want "/v1/jobs/job%2F1/attempts/att%2F1/decline"` |
| F2-att: `url.PathEscape(asg.AttemptID)` → `asg.AttemptID` | KILLED | `resource_check_test.go:512: decline path "/v1/jobs/job%2F1/attempts/att/1/decline", want "/v1/jobs/job%2F1/attempts/att%2F1/decline"` |

## 2. F-3: copies of one attempt [Decided: orchestrator]

`checkRecord` is now `{demandMB, at, copies}`. When a check passes, it writes `{demand, receivedAt, previous copies + 1}`: a second copy of a running attempt adds a copy, not a second demand. The rule that an attempt does not count itself (`id != asg.AttemptID`) is unchanged. `forgetCheck` decrements the count and deletes the entry at zero; it is still a no-op when there is no entry. A copy that declines records nothing and decrements nothing, as before (`forgetCheck` is deferred only after a pass).

Tests (`resource_check_fix2_test.go`):
- `TestWorker_Check_DuplicateAttempt_StillCounted`: this is the audit probe's idea in my own form. Worker 1000 MiB, reserve 100. Two copies of `dup` (600 MiB) run, each held by its own gate. The first ends and the record stays (1). A concurrent `other` (600 MiB) declines `memory` (0 extra executions). The second ends and no record is left (0).
- `TestWorker_Check_DuplicateAttempt_RecordRemovedOnEveryExit`: two copies of one attempt, ended by `success`, `panic`, `lost lease` (renew 409, no `/result`), or `second declines` (the probe drops to 0 before copy 2, which declines `memory`). Records while running: 1. After both end: 0.

| Mutant | Result | Failing output |
|---|---|---|
| F3-old: the whole file restored from `94562bc` (no count, the old behaviour) | KILLED | `resource_check_fix2_test.go:45: records after the first copy ended = 0, want 1 (the second copy still runs)` and `resource_check_fix2_test.go:49: other: declines [] executions 3, want [memory] and 2 (recent demand undercounted)` |
| F3-nocount: `forgetCheck` always deletes (`if false {`) | KILLED | `resource_check_fix2_test.go:45: records after the first copy ended = 0, want 1 (the second copy still runs)` |
| F3-nodecrement: `if r.copies--; r.copies > 0` → `if r.copies > 0` | KILLED | `resource_check_fix2_test.go:54: records after both copies ended = 1, want 0` |
| F3-deleteatone: `r.copies > 0` → `r.copies > 1` | KILLED | `resource_check_fix2_test.go:45: records after the first copy ended = 0, want 1 (the second copy still runs)` |

The F3-nocount and F3-deleteatone lines are from the first run, when line 45 was still a `Fatalf`. I changed line 45 to `Errorf` so that the old code also shows the undercount itself (line 49); F3-old was rerun after that change.

## 3. M25: the `checkMu` barrier test [Decided: orchestrator; one deviation, [Proposed]]

`TestWorker_Check_CheckMu_Barrier` uses a `gateProbe` whose first `Telemetry` call closes `inside` and then blocks on `gate`. The test:
1. Starts A (500 MiB, room for one: 1000 − 100) and waits for `inside`.
2. Starts B (500 MiB) and checks that after 200 ms B has not returned, the probe has completed 0 calls, and there are 0 declines and 0 executions.
3. Releases the gate. A runs, B declines `memory`, and the probe has 2 calls. Exactly one attempt passes.

`TestWorker_Check_OwnRecent_TwoArrivingTogether` is kept as is.

**Deviation [Proposed]:** 83b says "assert B has not entered the probe … without the lock B enters the probe at once". With the lock removed, B does not enter the probe: the `probeBusy` guard in `sampleMemory` makes B fail at once with `errProbeBusy` and decline `probe_unknown`. A probe-only assertion would therefore pass on the mutant. The test also asserts that B has not returned and has sent nothing. That assertion is what kills the mutant, every time.

| Mutant | Runs | Result |
|---|---|---|
| M25: `a.checkMu.Lock(); defer a.checkMu.Unlock()` removed from `finalCheck` | `-count=100` | KILLED 100 / 100 (`--- FAIL` 100, `--- PASS` 0) |
| same | `-race -count=100` | KILLED 100 / 100 |

Failing output: `resource_check_fix2_test.go:153: B returned while A held the check (declines [probe_unknown])`.

On the real code, `TestWorker_Check_CheckMu_Barrier` passes `-count=100` (20.1 s) and `-race -count=100` (21.4 s).

## Numbers (all executed, one after the other, never together)

| Check | Baseline `94562bc` (clean worktree `~/mc-base-claude`) | Final `7c0243a` |
|---|---|---|
| `make gate` | PASS 791 / SKIP 221 / FAIL 0, `DB COVERAGE OK: 559` | PASS 794 / SKIP 221 / FAIL 0, `DB COVERAGE OK: 559` |
| `make test-db` | 338 / 0 / 0 | 338 / 0 / 0 |
| `make test-security` | 84 / 0 / 0 | 84 / 0 / 0 |
| `make test-compat` v1.3.0 | PASS | PASS |
| `make test-compat` v1.2.0 | PASS | PASS |

Also: `go test ./internal/worker -race -count=20 -run 'TestWorker_Decline_Delivery|TestWorker_Check_DuplicateAttempt|TestWorker_Check_CheckMu_Barrier|TestWorker_Check_OwnRecent|TestWorker_Check_RecordRemovedOnEveryExit'` passed (8.9 s). No known flake showed up, so nothing was rerun. `make test-outage` was not run, as instructed.

## Old-coordinator check for F-V2-3d2b-audit-1 (report only; no change) [Decided: measured]

Script (scratchpad, not committed): for each tag, a throwaway worktree `~/mc-oldcoord-claude/wt-<tag>` outside the repo; `go build` of that tag's `cmd/coordinator` and `cmd/migrate`; the tag's migrations applied to a fresh schema `oldcoord_<tag>_<pid>` in `minicloud_claude_test`; the coordinator started with `MINICLOUD_STORAGE_DRIVER=postgres` on `127.0.0.1`. The worker is `cmd/worker` built from `~/mc-base-claude` at `94562bc`, run with `MINICLOUD_NODE_REPORTING_ENABLED=false` and 1 slot. The schema and worktree were removed afterwards.

| | v1.3.0 | v1.2.0 |
|---|---|---|
| `curl` POST `/v1/workers/register` with the new body by hand, including `"executes_concurrently":true,"checks_resources":false` | `HTTP 200` `{"heartbeat_interval_seconds":2,"status":"REGISTERED"}` | `HTTP 200` `{"heartbeat_interval_seconds":2,"status":"REGISTERED"}` |
| worker log | `worker successfully registered with coordinator`, then `executing job assignment` and `result successfully committed` (exit 0) | same |
| echo job submitted | `SUCCEEDED` | `SUCCEEDED` |
| coordinator log | `worker registered` for both | same |

Code reading agrees. In `v1.3.0`, `HandleRegisterWorker` uses `decodeJSONBody`, which is `jsonv2.UnmarshalRead` with `json.DefaultOptionsV1()` and `AllowDuplicateNames(false)`: no reject-unknown option (`handlers.go:111`, `:389`). `v1.2.0` uses a plain `json.NewDecoder(r.Body).Decode` (`handlers.go:344`). `git grep DisallowUnknownFields` finds nothing in `internal/api` at either tag. A 400 from either tag on register would carry `MALFORMED_JSON` or a validation code. The audit quotes only the worker's `HTTP status 400`, so the body it got is unknown.

My first attempt at this check failed on my own script: I appended `?search_path=` to a URL that already had `?sslmode=disable`, so the coordinator could not start and the worker got `connection refused`. After I fixed the separator, the runs above came out as shown. This is not the audit's failure (theirs was a 400, mine a refused connection), but a wrong database URL or a coordinator built from another commit could explain a non-200 there. That is a guess, not verified.

## Decided myself [Proposed]

- The barrier test asserts "B has not returned, called no probe and sent nothing", not only "B has not entered the probe". Reason: see item 3.
- A second copy of a running attempt still overwrites the record's demand and receipt time with its own, as the old code did. Only the copy count is new. The demand is the same for one attempt id. The newer receipt time keeps the record in the recent window longer, which errs toward counting it.
- `TestWorker_Decline_Delivery` keeps its 17 status rows and runs each with both id pairs (34 subtests), rather than adding one separate path test.

## Open questions

1. F-V2-3d2b-audit-1: I could not reproduce the 400 with real `v1.3.0` and `v1.2.0` binaries and a worker from `94562bc`. Which worker binary and coordinator URL did the audit use, and what body did the 400 carry? `postRegister` is unchanged, as instructed.

## Not checked

- `make test-outage` (owner only).
- The old-coordinator check with node reporting on (`checks_resources` true, `node_id` sent): only reporting off was run, as in the audit.
- `zz_audit_v23d2b_test.go` from the audit branch was not run here; its duplicate-attempt idea is covered by `TestWorker_Check_DuplicateAttempt_StillCounted`.
