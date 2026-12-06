Task: BENCH-FIX-2 (make `mcbench` safe to run and re-run)
Branch: agent/claude/BENCH-FIX-2
Base: `origin/main` at `b88da34` (fetched at start)
Work tip (last commit before this report): de22ab3
Date: 2026-12-06

# Handoff BENCH-FIX-2

**Summary.** `mcbench` now handles three things it did not before:
- It refuses to start a run whose result file already exists, and it never overwrites a file.
- It names s6 `-real` results `s6-real-<date>-<commit>`.
- On SIGINT or SIGTERM it stops the coordinator and workers it started, removes its temporary directory, writes no result and exits 1.

`CheckOutDir` now resolves symlinks, so a symlink into `docs/benchmarks` is refused for `-dry-run`. Item 4 is done: a coordinator that dies during a run ends that run at once. Nothing under `internal/**` changed. No ADR was edited, and nothing s1 to s6 measure changed. The JSON is unchanged.

**Gates (executed):**
- Baseline `make gate` on `b88da34`: PASS 834 / SKIP 224 / FAIL 0, `DB COVERAGE OK: 567`.
- Final `make gate` on `de22ab3`: PASS 840 / SKIP 224 / FAIL 0, `DB COVERAGE OK: 567`. The +6 are the 6 new tests.
- `go test ./cmd/mcbench -race -count=5`: PASS 250 / FAIL 0.

**Mutants:** 10, all killed by a named test. No benchmark run and no dry run was made.

Labels: **[Decided]** = shipped code, the task files (90a/90b), or something I ran. **[Proposed]** = my choice.

## Commits

- `fd68c52` fix(mcbench): never overwrite a result, clean up on SIGINT/SIGTERM, resolve symlinks in CheckOutDir
- `de22ab3` docs(tasks): BENCH-FIX-2 row and entry

## What changed (by file)

- `cmd/mcbench/main.go`:
  - `resultBase`, `checkResultFree`, `writeNew` (O_EXCL), `runScenario` (the old switch, moved unchanged) and `errInterrupted`.
  - `run` now computes the name and checks it before the cluster starts. It runs the scenario in a goroutine and `select`s on: done, `signal.NotifyContext` (SIGINT, SIGTERM), or the coordinator exiting.
  - `startCluster` takes a `ctx` and returns an `exited` channel. `startClusterFn` is a variable so tests can use a fake cluster. [Decided]
- `cmd/mcbench/s6.go`: `CheckOutDir` resolves the nearest existing ancestor with `filepath.EvalSymlinks` before the `docs/benchmarks` check. [Decided]
- `cmd/mcbench/benchfix2_test.go` (new): 6 tests, listed below.
- `docs/agents/TASKS.md`: my Active row and entry.

## Design decisions and deviations

1. **Name and check [Decided: 90a item 1].** The name is computed once, before the run, and is also used for the write. A run that crosses midnight therefore keeps the date it was checked under [Proposed]. The check runs only when `-out` is given, because without `-out` the output goes to a new, empty temporary directory. Either `.json` or `.md` existing is enough to refuse, and the message names the full path. Nothing is deleted or renamed.
2. **`writeNew` with O_EXCL [Proposed].** This guards against a second run that finishes between the check and the write. A known gap: if only `.md` appears in that window, the `.json` is already written and the run then fails.
3. **`-real` marker [Decided: 90a].** `s6` with `-real` becomes `s6-real-<date>-<commit>`. Simulated s6 and s1 to s5 keep `<scenario>-<date>-<commit7>`. `-real` passed to s1 to s5 does not change their name.
4. **Signals [Decided: 90a item 2, 90b].** On a signal, `run` returns `errInterrupted` at once, and the existing defers clean up: `stop()` first, then `os.RemoveAll(stateRoot)`. `main` prints the one line `mcbench: interrupted; the coordinator and workers were stopped and no result was written` and exits 1. The scenario goroutine is abandoned and ends with the process. The scenario functions take no context, and giving them one would be a larger change [Proposed]. A signal during `startCluster`'s two wait loops (up to 15 s each) ends the wait. A signal that lands right after startup is caught by the `ctx.Err()` check before the scenario starts.
5. **Item 4: coordinator death [Decided: done; it was small].** `startCluster` already waited on the coordinator in a goroutine, so that channel is now returned and is a third `select` case. The run fails with "the coordinator exited during the run; no result was written".
6. **Pre-existing bug fixed in `stop()` [Decided: read in the code].** `startCluster` called `coord.Wait()` in a goroutine at startup, and `stop()` called `Wait()` again. A second `Wait` returns at once with an error, so `stop()` never really waited for the coordinator and never killed it after the 5 s limit. Now each process has one `Wait` goroutine and a channel, which both `stop()` and `exited` use. This was needed for item 2: "stop the coordinator" has to mean stopped.
7. **`CheckOutDir` [Decided: 90a item 3].** It walks up from the absolute path until `EvalSymlinks` succeeds, then joins the rest of the path back on. This covers a link to `docs/benchmarks`, a path below such a link that does not exist yet, and a linked parent (`repolink/docs/benchmarks/new`). An error other than "not exist" is returned, which refuses the dry run (fail closed). Real runs are still allowed anywhere, as before.

## Tests added (`cmd/mcbench/benchfix2_test.go`)

- `TestRun_RefusesExistingResultBeforeStart`: for `.json` and for `.md`, a file already in `-out` with this run's name makes `run` fail with an error naming the path. The fake cluster is never started, the file's bytes are unchanged, and nothing else is in the directory.
- `TestWriteNew_NeverOverwrites`: a second `writeNew` to the same path fails, and the content stays "first".
- `TestResultBase_KeptNamesAndRealMarker`:
  - Every kept `s1`–`s4` JSON in `docs/benchmarks/` (at least 4) is rebuilt exactly by `resultBase`, with `real` both false and true.
  - s5 gives `s5-20261130-a5192b1`. The kept s5 files carry a hand-added `-2s-jobs` style part, which the program has never written.
  - s6 gives `s6-...` when simulated and `s6-real-...` with `-real`.
- `TestRun_SignalStopsClusterRemovesTempAndWritesNothing`: a full `run` of `s6 -real -nodes 1` with a fake cluster. The fake writes `node_id` as a real worker would. The coordinator is an httptest server that sends SIGINT to the test process on the first request and then hangs. The test asserts:
  - the error says interrupted and no result was written;
  - the fake saw the node state root exist, and stop ran;
  - `$TMPDIR` (a `t.TempDir`) and `-out` are empty afterwards.
- `TestRun_CoordinatorExitEndsRun` (item 4): the same setup, but with no signal and an `exited` channel that is already closed. The run ends with "coordinator exited", stop ran, and `$TMPDIR` and `-out` are empty.
- `TestCheckOutDir_Symlinks`: inside a temp copy of the layout (`repo/docs/benchmarks`), `-dry-run` is refused at `bm` (a link to it), at `bm/new/sub`, at `repolink/docs/benchmarks` and at `repolink/docs/benchmarks/new`. A real run is allowed at all four. A dry run is allowed at a normal directory, at a link elsewhere, at a path below that link, and at a missing path.

The audit probe `TestAudit_V23e_Attack3_CheckOutDir` still passes. Its symlink case no longer logs the FINDING line, because the symlink is now refused.

## Mutants [Decided: run with a script that applies each mutant, runs the named test and restores the file]

| # | Mutant | Killed by | Failure seen |
|---|---|---|---|
| M1 | overwrite pre-check removed | `TestRun_RefusesExistingResultBeforeStart` | `.json: err = invalid argument, want a refusal naming .../s1-20261206-...json` (the fake cluster was reached) |
| M2 | `writeNew` uses O_TRUNC instead of O_EXCL | `TestWriteNew_NeverOverwrites` | `writeNew overwrote an existing file` |
| M3 | `-real` marker removed | `TestResultBase_KeptNamesAndRealMarker` | `s6 names: simulated "s6-20261206-cb13a81", real "s6-20261206-cb13a81"` |
| M4 | `defer stop()` removed (cluster not stopped) | `TestRun_SignalStopsClusterRemovesTempAndWritesNothing` | `the cluster was not stopped` |
| M5 | `defer os.RemoveAll(stateRoot)` removed | `TestRun_SignalStopsClusterRemovesTempAndWritesNothing` | `temporary directories: ... is not empty: [d mcbench-nodes-...` |
| M6 | `EvalSymlinks` replaced by `Abs` | `TestCheckOutDir_Symlinks` | `dry run accepted at .../bm (resolves under docs/benchmarks)` |
| M7 | the signal case does not return (the run goes on to write a result) | `TestRun_SignalStopsClusterRemovesTempAndWritesNothing` | `err = invalid result: environment record incomplete (postgres_version), want the interrupted error` |
| M8 | the signal case removed from the `select` | `TestRun_SignalStopsClusterRemovesTempAndWritesNothing` | `run did not return within 20s` |
| M9 | the `exited` channel not kept (`coordExited` stays nil) | `TestRun_CoordinatorExitEndsRun` | `run did not return within 20s` |
| M10 | no walk to the nearest existing ancestor | `TestCheckOutDir_Symlinks` | `dry run accepted at .../bm/new/sub (resolves under docs/benchmarks)` |

The first M9 I tried (`case <-coordExited` → `case <-make(chan struct{})`) did not compile, so it did not count as a kill; I replaced it with the version above. In this test environment, M7's result is not written because result validation fails first (no Postgres version), so the kill comes from the error assertion, not from the empty `-out` assertion.

## Commands run and real output

```
$ make gate            # at start, on b88da34
ok:     DB COVERAGE OK: 567 database skips, each in exactly one target
PASS 834 SKIP 224 FAIL 0
GATE PASSED (224 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)

$ go test ./cmd/mcbench -race -count=5 -json   # counted pass/fail/skip events
exit 0
{'pass': 250}

$ make gate            # at end, on de22ab3
ok:     DB COVERAGE OK: 567 database skips, each in exactly one target
PASS 840 SKIP 224 FAIL 0
GATE PASSED (224 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

`gofmt -l cmd/mcbench` printed nothing, and `go vet ./cmd/mcbench` passed. No `tests/*.list` change was needed, because the new tests use no database.

## Known gaps

- The real `startCluster` (binaries and processes) is not unit-tested, including its new `ctx` checks and the single-`Wait` `stop()`. Only the fake cluster is tested. [Decided]
- After a signal, the defers run while `NotifyContext` is still active. A second Ctrl-C during `stop()` is therefore swallowed, and `stop()` takes at most 5 s per process before it kills. [Decided: read in the code]
- The abandoned scenario goroutine may still send HTTP requests to the coordinator while it is being stopped. They fail, and the process then exits. [Decided]
- If `.md` appears between the check and the write, an orphan `.json` is left (see design point 2). [Proposed: acceptable]

## Open questions

1. Should the kept s5 file names (`s5-2s-jobs-...`, renamed by hand) be produced by the program, for example from `-node-interval` and `-load`? This is out of scope here, because 90a says to leave s1 to s5 unchanged. [Proposed]
2. Should the `docs/benchmarks/README.md` naming section mention `s6-real-...`? I did not edit it, because it is not in 90a's file list. [Proposed]

## Security review

- **Assumptions challenged:**
  - Could a symlink, a linked parent, or a missing path under a link get past the dry-run guard? `TestCheckOutDir_Symlinks` covers all three. [Decided]
  - Can a result be overwritten through a symlinked result file? `checkResultFree` uses `Lstat`, so a dangling symlink at the name also counts as "exists". O_EXCL also refuses to follow a symlink at the final path. [Decided: Go/POSIX semantics, not separately tested]
- **Attacks tried:**
  - re-running with the same name (refused before start);
  - SIGINT during a run (cleanup, no result);
  - a coordinator that dies (run ends);
  - four symlink layouts.
- **Not tested:** SIGTERM separately (it uses the same `NotifyContext` call as SIGINT); a real coordinator and real workers; TOCTOU races on `-out`.
- **Findings:** the pre-existing double-`Wait` in `stop()` (design point 6). Severity low. It meant that stop never confirmed the coordinator had exited and never killed it. It is fixed here. [Decided: read in the code; covered only through the fake]
- The `-max-load` check, the database guard and the loopback guard are unchanged.
