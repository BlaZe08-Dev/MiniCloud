Task: BENCH-FIX-2-audit (audit BENCH-FIX-2 with real binaries, race tests, and mutation proofs)
Branch: agent/gemini/BENCH-FIX-2-audit
Work tip (last commit before this report): 4f1ec01
Date: 2026-12-06

# Review BENCH-FIX-2

Commit reviewed: `64a11cf` (PR #105 merge of `agent/claude/BENCH-FIX-2`, work tip `de22ab3`)
Verdict: **APPROVE**

Labels: **[Decided]** = shipped code, real command output, or files read. **[Proposed]** = auditor judgment.

## Findings

- **F-BENCH-FIX-2-audit-1 (Info)** — Concurrent `.md` creation between `checkResultFree` and `writeNew` leaves an orphan `.json` [Decided]. Repro in Attack 6d: `mcbench` wrote `s2-20261206-64a11cf.json` (18335 bytes) before failing on `writeNew` for `.md` (`file exists`), leaving the pre-existing `.md` (9 bytes) untouched. Documented by the builder as a known gap; acceptable [Proposed].
- **F-BENCH-FIX-2-audit-2 (Info)** — Sending `SIGINT` immediately after workers register in `s6 -real` can hit `mcbench: get node: HTTP 404` before `RunS6Real` enters its polling loop [Decided]. Observed in Attack 4 when `SIGINT` arrived at the instant `pgrep -cx worker` reached 2; pre-existing `s6.go` startup behaviour, and `stop()` + `os.RemoveAll` still cleaned up all processes and temp directories with no result written [Decided].

## Handoff claims re-run

1. `make gate` on `64a11cf`: builder claimed `PASS 840 SKIP 224 FAIL 0`, `DB COVERAGE OK: 567`. Re-run on `64a11cf`: `DB COVERAGE OK: 567 database skips, each in exactly one target`, `PASS 840 SKIP 224 FAIL 0`. **Match: yes.** [Decided]
2. `go test ./cmd/mcbench -race -count=5 -json`: builder claimed `{'pass': 250}`. Re-run on `64a11cf`: `{'pass': 250}` (`ok ... 7.921s`). **Match: yes.** [Decided]
3. Mutants: re-ran 8 of the builder's 10 mutants (M1, M2, M3, M4, M6, M8, M9, M10) plus 1 new audit mutant (AM7) in `~/mc-mut-gemini`; all 9 were killed by named tests. **Match: yes.** [Decided]

## Attacks (1–14)

### 1. Scope
- **What I did:** Ran `git diff --stat 099fed3..64a11cf`.
- **Real output:**
```
 cmd/mcbench/benchfix2_test.go | 256 ++++++++++++++++++++++++++++++++++++++++++
 cmd/mcbench/main.go           | 167 ++++++++++++++++++++-------
 cmd/mcbench/s6.go             |  16 +++
 docs/agents/TASKS.md          |   7 +-
 reports/claude/BENCH-FIX-2.md | 128 +++++++++++++++++++++
 5 files changed, 531 insertions(+), 43 deletions(-)
```
- **Result:** Nothing found. Nothing under `internal/**`, no `go.mod` change, no change to what s1–s6 measure or to JSON fields. [Decided]

### 2. Real cleanup on SIGINT and SIGTERM
- **What I did:** Built `bin/mcbench`, `bin/coordinator`, `bin/worker` and ran `./bin/mcbench -scenario s6 -real -nodes 2 -node-interval 2s -script 1 -script-duration 60s -never-fit 0 -db-url "$URL" -allowed-db minicloud_gemini_test -bin-dir ./bin -out "$OUT" -dry-run -max-load 100`. Sent `SIGINT`, then repeated with `SIGTERM`, after 1 coordinator and 2 workers were running.
- **Real output:**
```
=== Attack 2: SIGINT ===
before signal: coord=1 worker=2 tmp=1
exit_code=1
mcbench: interrupted; the coordinator and workers were stopped and no result was written
after signal: coord=0 worker=0 tmp=0 out_files=0
=== Attack 2: SIGTERM ===
before signal: coord=1 worker=2 tmp=1
exit_code=1
mcbench: interrupted; the coordinator and workers were stopped and no result was written
after signal: coord=0 worker=0 tmp=0 out_files=0
```
- **Result:** Nothing found. Both signals stopped coordinator and workers, removed `/tmp/mcbench-nodes-*`, wrote nothing to `-out`, printed the one `interrupted` line, and exited 1. [Decided]

### 3. Signal during startup
- **What I did:** Sent `SIGINT` 0.15s after start (Attack 3) and 0.03s after start (Attack 3b) before the cluster finished startup.
- **Real output:**
```
=== Attack 3: Signal during startup (SIGINT) ===
before signal: coord=1 worker=2
exit_code=1
mcbench: interrupted; the coordinator and workers were stopped and no result was written
after signal: coord=0 worker=0 tmp=0 out_files=0
=== Attack 3b: Signal right after start (30ms) ===
exit_code=1
mcbench: interrupted; the coordinator and workers were stopped and no result was written
after signal: coord=0 worker=0 tmp=0 out_files=0
```
- **Result:** Nothing found. [Decided]

### 4. Second signal
- **What I did:** Sent two `SIGINT`s 20ms apart during an active `s6 -real` run (after waiting 2s post-registration).
- **Real output:**
```
=== Attack 4b: Two SIGINTs 20ms apart mid-run ===
exit_code=1
mcbench: interrupted; the coordinator and workers were stopped and no result was written
after signals: coord=0 worker=0 tmp=0 out_files=0
```
(Also in Attack 4, when `SIGINT` was sent immediately at worker registration and a second `SIGINT` 1s later, `mcbench` had already exited with `mcbench: get node: HTTP 404` and cleaned up all processes/temps — logged as Info finding F-BENCH-FIX-2-audit-2.)
- **Result:** Nothing found (second `SIGINT` during `stop()` does not wedge or leave processes running). [Decided]

### 5. Coordinator killed mid-run
- **What I did:** Started `s6 -real -nodes 2` and ran `kill -9` on the `coordinator` PID once workers were up.
- **Real output:**
```
=== Attack 5: Coordinator killed (kill -9) mid-run ===
killing coordinator PID=1691724
exit_code=1 elapsed=0s
mcbench: the coordinator exited during the run; no result was written
after kill -9: coord=0 worker=0 tmp=0 out_files=0
```
- **Result:** Nothing found. Ended in 0s (vs. waiting out `-script-duration` in `F-V2-3e-audit-2`), stopped workers, removed temp dir, wrote no result. [Decided]

### 6. Overwrite
- **What I did:** Ran `s2` twice into the same `-out` (6a), removed `.json` leaving only `.md` (6b), placed a dangling symlink at the `.json` path (6c), and created `.md` mid-run (6d).
- **Real output:**
```
=== Attack 6a: Run s2 twice into /tmp/mcbench-audit-a6.HmM3ud ===
first run exit=0
... s2-20261206-64a11cf.json (13808 bytes), s2-20261206-64a11cf.md (1715 bytes)
second run exit=1
mcbench: refusing to run: result file /tmp/mcbench-audit-a6.HmM3ud/s2-20261206-64a11cf.json already exists (move it or use another -out)
hash_match=yes
=== Attack 6b: Only .md exists ===
only-md exit=1
mcbench: refusing to run: result file /tmp/mcbench-audit-a6.HmM3ud/s2-20261206-64a11cf.md already exists (move it or use another -out)
=== Attack 6c: Dangling symlink at result name ===
dangling-symlink exit=1
mcbench: refusing to run: result file /tmp/mcbench-audit-a6.HmM3ud/s2-20261206-64a11cf.json already exists (move it or use another -out)
=== Attack 6d: Create .md while run is in progress ===
raced-md exit=1
mcbench: open /tmp/mcbench-audit-a6.HmM3ud/s2-20261206-64a11cf.md: file exists
... s2-20261206-64a11cf.json (18335 bytes), s2-20261206-64a11cf.md (9 bytes)
```
- **Result:** 6a–6c refused before starting; first file bytes unchanged. 6d left an orphan `.json` (documented known gap; F-BENCH-FIX-2-audit-1 Info). [Decided]

### 7. Names
- **What I did:** Verified `resultBase` in `TestAudit_BENCHFIX2_Attack7_Names` and `TestResultBase_KeptNamesAndRealMarker`.
- **Result:** Nothing found. `s1`–`s5` are unaffected by `-real` and match kept `s1`–`s4` names in `docs/benchmarks/`; `s6` simulated is `s6-<date>-<commit7>` and `s6 -real` is `s6-real-<date>-<commit7>`. [Decided]

### 8. Symlink guard
- **What I did:** Ran `./bin/mcbench -dry-run` against a symlink to `docs/benchmarks`, a missing subdir under it, a linked repo parent, relative `docs/benchmarks`, `./docs/benchmarks`, `cmd/../docs/benchmarks`, and a symlink to `/tmp/.../other`. Also added `TestAudit_BENCHFIX2_Attack8_CheckOutDirRelativeAndDotDot` (including `"real run"` allowed).
- **Real output:**
```
path=/tmp/mcbench-audit-a8.eteDFg/bm rc=1 msg=mcbench: refusing to write a dry run under docs/benchmarks/ (/home/neelesh/MiniCloud-gemini/docs/benchmarks): only real runs the owner keeps go there
path=/tmp/mcbench-audit-a8.eteDFg/bm/new/sub rc=1 msg=mcbench: refusing to write a dry run under docs/benchmarks/ (/home/neelesh/MiniCloud-gemini/docs/benchmarks/new/sub): only real runs the owner keeps go there
path=/tmp/mcbench-audit-a8.eteDFg/repo/docs/benchmarks rc=1 msg=mcbench: refusing to write a dry run under docs/benchmarks/ (/home/neelesh/MiniCloud-gemini/docs/benchmarks): only real runs the owner keeps go there
path=docs/benchmarks rc=1 msg=mcbench: refusing to write a dry run under docs/benchmarks/ (/home/neelesh/MiniCloud-gemini/docs/benchmarks): only real runs the owner keeps go there
path=./docs/benchmarks rc=1 msg=mcbench: refusing to write a dry run under docs/benchmarks/ (/home/neelesh/MiniCloud-gemini/docs/benchmarks): only real runs the owner keeps go there
path=cmd/../docs/benchmarks rc=1 msg=mcbench: refusing to write a dry run under docs/benchmarks/ (/home/neelesh/MiniCloud-gemini/docs/benchmarks): only real runs the owner keeps go there
oklink rc=0 files=s2-20261206-64a11cf.json s2-20261206-64a11cf.md
```
- **Result:** Nothing found. [Decided]

### 9. `stop()` fix
- **What I did:** Read `cmd/mcbench/main.go` lines 348–370 (`c.Wait()` called once per process in `start`, `stop` sends `SIGTERM` in reverse order, waits 5s per process, then `Kill()` + `<-waited[i]`). Tested with a real `worker` shell script that traps `SIGTERM`.
- **Real output:**
```
=== Attack 9: Real worker ignoring SIGTERM ===
started: coord=1 worker=1
exit_code=1 elapsed=6s
mcbench: interrupted; the coordinator and workers were stopped and no result was written
after stop: coord=0 worker=0 out_files=0
```
- **Result:** Nothing found. `stop()` fell back to `SIGKILL` after 5s and reaped both processes. [Decided]

### 10. Goroutine and race
- **What I did:** Read `select` in `run` (`cmd/mcbench/main.go` lines 177–194), ran `go vet ./...` and `go test ./cmd/mcbench -race -count=5`.
- **Result:** Nothing found. `close(done)` happens-before reading `series`, `notes`, `err`; on `ctx.Done()` or `coordExited`, `run` returns without reading them or writing any file. `go test ./cmd/mcbench -race -count=5`: `{'pass': 270}` (`ok ... 1.633s` for audit tests, `7.921s` for baseline suite). [Decided]

### 11. No result on interrupt or failure
- **What I did:** Verified `out_files=0` in Attacks 2, 3, 3b, 4, 4b, 5, 9, and `assertEmptyDir(t, out, "result")` in unit tests.
- **Result:** Nothing found. [Decided]

### 12. Honesty
- **What I did:** Re-ran `make gate` (`PASS 840 SKIP 224 FAIL 0`, `DB COVERAGE OK: 567`), `go test ./cmd/mcbench -race -count=5 -json` (`{'pass': 250}`), and 8 of the builder's 10 mutants in `~/mc-mut-gemini`.
- **Result:** Nothing found. Every claim in `reports/claude/BENCH-FIX-2.md` matched. [Decided]

### 13. Guards unchanged
- **What I did:** Diffed `cmd/mcbench/` for `CheckIdle`, `CheckDatabaseURL`, `CheckLoopbackURL`, `maxLoad`, `allowedDB`.
- **Result:** Nothing found; all three guards are unchanged. [Decided]

### 14. Docs
- **What I did:** Checked `docs/agents/TASKS.md` for conflict markers and `BENCH-FIX-2` row/entry.
- **Result:** Nothing found; one `BENCH-FIX-2` row and one entry, no conflict markers. [Decided]

## Mutation testing (in `~/mc-mut-gemini`, 9 killed)

| # | Mutant | Killed by | Result |
|---|---|---|---|
| AM1 (M1) | remove `checkResultFree` | `TestRun_RefusesExistingResultBeforeStart` | KILLED (`--- FAIL: TestRun_RefusesExistingResultBeforeStart (0.03s)`) |
| AM2 (M2) | `O_EXCL` -> `O_TRUNC` in `writeNew` | `TestWriteNew_NeverOverwrites` | KILLED (`--- FAIL: TestWriteNew_NeverOverwrites (0.00s)`) |
| AM3 (M3) | remove `s6-real` marker | `TestAudit_BENCHFIX2_Attack7_Names` | KILLED (`--- FAIL: TestAudit_BENCHFIX2_Attack7_Names (0.00s)`) |
| AM4 (M6) | `EvalSymlinks` -> `Abs` in `CheckOutDir` | `TestCheckOutDir_Symlinks` | KILLED (`--- FAIL: TestCheckOutDir_Symlinks (0.00s)`) |
| AM5 (M10) | no ancestor walk in `CheckOutDir` | `TestCheckOutDir_Symlinks` | KILLED (`--- FAIL: TestCheckOutDir_Symlinks (0.00s)`) |
| AM6 (M9) | `coordExited` not assigned | `TestRun_CoordinatorExitEndsRun` | KILLED (`--- FAIL: TestRun_CoordinatorExitEndsRun (20.02s)`) |
| AM7 | `os.Lstat` -> `os.Stat` in `checkResultFree` | `TestAudit_BENCHFIX2_Attack6_DanglingSymlinkRefused` | KILLED (`--- FAIL: TestAudit_BENCHFIX2_Attack6_DanglingSymlinkRefused (0.00s)`) |
| AM8b (M8) | remove `ctx.Done` case from `select` | `TestRun_SignalStopsClusterRemovesTempAndWritesNothing` | KILLED (`--- FAIL: TestRun_SignalStopsClusterRemovesTempAndWritesNothing (20.02s)`) |
| AM9 (M4) | remove `defer stop()` | `TestAudit_BENCHFIX2_Attack10_SignalRightAfterStartup` | KILLED (`--- FAIL: TestAudit_BENCHFIX2_Attack10_SignalRightAfterStartup (0.07s)`) |

## Tests added and final gate

- Added `cmd/mcbench/zz_audit_benchfix2_test.go` (4 tests: `TestAudit_BENCHFIX2_Attack7_Names`, `TestAudit_BENCHFIX2_Attack8_CheckOutDirRelativeAndDotDot`, `TestAudit_BENCHFIX2_Attack6_DanglingSymlinkRefused`, `TestAudit_BENCHFIX2_Attack10_SignalRightAfterStartup`).
- Updated `docs/agents/TASKS.md` with `BENCH-FIX-2-audit` row and entry.
- Final `make gate` on `4f1ec01`:
```
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 567 database skips, each in exactly one target
PASS 844 SKIP 224 FAIL 0
```
