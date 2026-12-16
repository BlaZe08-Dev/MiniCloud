# Review V3-3a

Commit reviewed: `fe0ae97` (`origin/agent/gemini/V3-3a`; code tip `c038ebe`). `origin/main` merged right after
branching: `Already up to date.`

Verdict: **APPROVED WITH FINDINGS.** 0 blocker, 0 major, 3 minor, 3 notes, 2 nits. None needs a fix before merge,
but F-2 and F-3 change startup behaviour for configurations that worked before, and the owner should accept or
reject them.

All four parts of the spec are there and work. Version stamping is correct. The lock is taken before every path that
touches the state directory or the container reaper. The G9 early return skips nothing that must run. The
startup-stop test closes the FLAKY-6 item. All 3 specified mutants fail their tests when I re-run them. The new tests
pass 100 times under `-race`.

Method: code reading of `git diff a5d2533..fe0ae97` plus the surrounding code (`internal/worker/enroll.go`,
`node.go`, `container.go`, `internal/platform/nodeid*.go`). I re-ran the mutants and one extra mutant in the audit
worktree and reverted each with `git checkout`. I built old (`a5d2533`) and new worker binaries and ran them with
`env -i` against a closed port. Host: Linux 7.0.0-44-generic, Go 1.27.4.

## Checks

### 1. Lock placement: correct

`Agent.Run` takes the lock at `internal/worker/client.go:257-269`. That is before `setupTLS` (`:274`),
`waitApproved`, `certRenewLoop`, `startNode` (`:293`) and `startContainer` (`:303`). The startup reaper runs only
inside `startContainer` → `container.AdvertisedTasks` → `SelfCheck` → `ReapStartup`
(`internal/executor/container/selfcheck.go:95`; no other caller in the repository). Re-registration after 404 and
certificate renewal happen inside `Run` after the lock. `defer lock.Close()` is the first defer after `cancel`,
so it runs after the reaper's wait function, the heartbeat wait and the attempt drain (LIFO). The lock outlives
everything that uses the state directory.

The one path without the lock is `worker enroll` (`cmd/worker/main.go:74`, `worker.Enroll`). It writes `node-id`,
`node.key` and `node.crt`, but it runs no reaper and holds no worker ID. ADR-0026 Section 6.3 covers worker
processes only, so this is outside scope. `enroll --force` while a worker runs was already possible before V3-3a.

### 2. `usesStateDir` vs `nodeStateDir`: see F-2

`usesStateDir` (`client.go:229`) is `NodeReportingEnabled || https URL || ContainerEnabled`, which is the ADR 6.3
wording. The rest of the code uses the state directory under narrower conditions:
- node reporting: `startNode` (`node.go:75`);
- `https`: `setupTLS` → `NodeCredFiles`, and only when `MINICLOUD_NODE_CERT_FILE`/`KEY_FILE` are not both set
  (`enroll.go:41-44`);
- container: `startContainer` needs the directory only after `ContainerTask` returned non-nil, which requires
  mTLS (`container.go:52-56`).

So an `http` worker with `MINICLOUD_WORKER_CONTAINER_ENABLED=true` needed no state directory before V3-3a, because
the container task is never built there. It needs one now. See F-2.

### 3. `acquireWorkerLock`

- `MkdirAll(stateDir, 0700)` (`workerlock_linux.go:15`): new directories get the same mode as
  `prepareStateDir` (`nodeid.go:138-141`). The lock runs first, so `prepareStateDir` later finds an existing
  directory and skips its `chmodNewDir`. With any normal umask the result is still 0700, so nothing changes.
  The lock does not apply `inspectExistingDir`'s permission and owner checks. See F-4.
- Symlinks: `Lstat` refuses a symlinked state directory (`:18-23`), and `O_NOFOLLOW` refuses a symlinked lock file
  (`:26`). Both match `inspectExistingDir`. Symlinks in parent components are allowed, as in `nodeid.go`.
- EINTR loop (`:41-45`): harmless. A non-blocking `flock` practically never returns EINTR, and the loop cannot
  spin, because any other result ends it.
- The lock file is never deleted, which is correct for `flock`. If one process unlinked the file while a second
  had it open, a third could create a new inode and lock that, so two holders would exist. A file that stays
  is the standard pattern. A stale file is harmless because the kernel releases the lock when the descriptor
  closes or the process dies.
- ID validation: `ValidWorkerID` (`workerlock.go:14-26`) is byte-for-byte the same rule as `api.isValidIdentifier`
  (`internal/api/handlers.go:58,64-76`): 1 to 128 bytes of `[A-Za-z0-9_-]`. It is a copy, not a shared function,
  because `platform` cannot import `api`. No test ties the two together (nit, not numbered).
- Error on a duplicate: `worker id "w-lock-1" is already locked (<path>): another worker process with this ID is
  running`. It names the ID and the file, as the spec requires.

### 4. G9 early return: skips nothing needed

`container.go:46-48` returns the no-op `wait` before `ContainerTask`. On that path no reaper goroutine has been
started, the task is not registered, and nothing needs stopping, so the no-op is the right wait function. The only
log it suppresses besides the self-check line is the "container task is not built" warning for an `http` worker.
That warning has no value on a stop anyway. There is a race window: a stop that arrives after the check and
before `AdvertisedTasks` still logs the line. The ADR asks only for the cancelled-at-entry case. Note, no action.

### 5. Makefile

- `build` stamps all four binaries (`Makefile:11-14`). `run-coordinator`, `run-worker`, `demo` and `bench` depend
  on `build`.
- The other `go build` calls are `scripts/gate.sh:36` (`go build ./...`, a compile check that keeps no output),
  `scripts/test-compat.sh:64-65` (old and new `migrate`/`coordinator` for a schema test; the version is not
  read), and integration tests that build binaries in a temp directory. None of these binaries is shipped or
  reports a version to an operator, so leaving them unstamped is correct. `test-docker` builds test binaries
  with its own `-ldflags` (`Makefile:187`). Note, no action.
- Measured in the audit worktree with `go version -m bin/<b>`:
  - clean tree: all four binaries show `Version=v1.4.0-313-gfe0ae97`;
  - after editing `internal/version/version.go`: `v1.4.0-313-gfe0ae97-dirty`. `--dirty` works from a linked
    worktree and ignores untracked files (`.env` and `bin/` are not counted);
  - `VERSION=custom-1 make build` gives `custom-1`, and `make build VERSION=cli-2` gives `cli-2`. See F-7.
- The stamped value reaches the coordinator in `POST /v1/workers/register` `version` (`client.go:533`) and
  `agent_version` (`node.go:191`). No binary has a `--version` flag; the report says so.

### 6. Tests

- 100 runs under `-race`: `go test -race -count=100 -run 'TestWorker_WorkerIDLock_InRun|TestWorker_StartNodeCancelledDuringRegistrationReturnsNil|TestWorker_G9_CancelledStartDoesNotLogSelfCheckFailure' ./internal/worker/`
  gives `ok 18.884s`. `go test -race -count=100 -run 'WorkerLock|ValidWorkerID|AcquireWorkerLock' ./internal/platform/`
  gives `ok 102.776s`.
- The platform run takes about 1 s per iteration. That is the race runtime's default `atexit_sleep_ms=1000` in the
  child process, not the code. `ChildProcessExit` takes 0.00 s without `-race` and 0.01 s with
  `GORACE=atexit_sleep_ms=0`.
- No processes are left over: `pgrep -f 'platform\.test|worker\.test'` finds nothing after the runs.
- The child test is hermetic. It uses `t.TempDir()` and a test-only environment variable, runs no fixed paths, and
  starts the child as `os.Executable()` with `-test.run=^TestWorkerLock_ChildHelper$`. A `t.Cleanup` closes stdin
  and waits for the child on every exit path. See F-6 for what the test does not prove.
- Mutants, each applied in the audit worktree and reverted:

| Mutant | Test | Result |
|---|---|---|
| M1 `if false && a.usesStateDir()` (`client.go:257`) | `TestWorker_WorkerIDLock_InRun` | FAIL: `duplicate Run err = <nil>, want error naming w-lock-1 and .../worker-w-lock-1.lock` |
| M2 `return n, ctx.Err()` (`node.go:103`) | `TestWorker_StartNodeCancelledDuringRegistrationReturnsNil` | FAIL: `Run = context canceled, want nil on stop during startNode` |
| M3 remove the `ctx.Err()` early return (`container.go:46-48`) | `TestWorker_G9_CancelledStartDoesNotLogSelfCheckFailure` | FAIL (`cancelled_start_absent`) |
| M4 (mine) move the whole lock block to just before `register`, after `startContainer` | all three V3-3a worker tests, `-count=3` | **survives**: `ok 1.543s`. See F-1 |

### 7. Gates

See the end of this document.

## Findings

### F-1 (minor): no test pins the lock before the container startup reaper

G4 exists because a second process's startup reaper removes the first process's containers (ADR-0026 Section 2.4).
The code orders the steps correctly (check 1), but M4 shows that no test would notice if the lock moved after
`startContainer`. The duplicate-ID test `TestWorker_WorkerIDLock_InRun` has a comment saying the duplicate "must be
refused before node/worker registration", but it only asserts the error. The ADR Section 11 mutant ("skip the
lock") is covered, so this goes beyond the ADR's minimum.

A cheap fix: in the duplicate run, use an `httptest` handler that counts requests and assert it saw zero. That would
also kill M4, because node registration comes before `startContainer`.

### F-2 (minor): an `http` worker with the container setting now needs a state directory and refuses to start without one

Before V3-3a, `MINICLOUD_WORKER_CONTAINER_ENABLED=true` with an `http` URL logged "the container task is not built"
and ran the in-process tasks. Now `Run` resolves and creates a state directory first. I reproduced this with real
binaries, using `env -i` and no `HOME`:

```
worker-base (a5d2533): WARN "MINICLOUD_WORKER_CONTAINER_ENABLED is true but the worker does not use mTLS ...; the container task is not built"
                       then ERROR "failed to register worker: Post ..." (nothing listening; expected)
worker-new  (fe0ae97): ERROR "no node state directory can be resolved (set MINICLOUD_NODE_STATE_DIR): cannot resolve the home
                       directory for the default node state directory ~/.minicloud (set MINICLOUD_NODE_STATE_DIR): $HOME is not defined"
```

With `HOME` set, the new binary creates `~/.minicloud/` (0700) and `worker-w-x.lock` (0600) for a worker that
never builds the container task and never runs a reaper.

Is this acceptable? ADR-0026 Section 6.3 literally says "or the container task enabled", so the code follows the
text. But Section 12 promises that "the lock only adds a refusal for a duplicate ID", and this is a second new
refusal. The lock protects nothing here, because without mTLS there is no reaper.

The error message has two problems. It says "(set MINICLOUD_NODE_STATE_DIR)" twice, once from `nodeStateDir` and
once from `DefaultStateDir`. It also does not say why a state directory is needed (node reporting is off), so an
operator cannot tell that the container setting caused it. The node-reporting case gets a prefix (`client.go:260`);
the container and `https` cases do not.

Options for the owner:
- (a) Take the lock for containers only when `ContainerTask(a.cfg, …)` would be built (`https` plus the setting).
  Then only `https` or node reporting can trigger the lock, and both needed the directory already.
- (b) Accept the change and add a cause prefix to the error.

A related nit in the same situation: with node reporting off, `startNode` logs "MINICLOUD_NODE_STATE_DIR is ignored
because MINICLOUD_NODE_REPORTING_ENABLED is not true" (`node.go:76-77`). The lock now uses that directory, so the
log line is false when the container setting is on.

### F-3 (minor): the non-Linux stub refuses startup; it does not degrade like the probe

The spec asked for "a clear 'not supported' stub consistent with the existing probe pattern". The probe pattern
(`probe_other.go`) degrades: it reports `os` and `arch` and nothing else, and the worker keeps running.
`workerlock_other.go:11` instead returns an error, and `Run` returns it. So a darwin or freebsd worker with
`https` or node reporting now refuses to start, where it ran before. `GOOS=darwin` and `GOOS=freebsd`
`go build ./cmd/worker` both succeed, so those builds exist. `GOOS=windows` already fails in `internal/pki`
(`syscall.Stat_t`); that is not new.

OD-08 promises only Linux, so refusing is defensible, but it is a behaviour change that the report does not
mention. `syscall.Flock` exists on darwin and the BSDs. With a `//go:build unix` constraint on the implementation,
and a stub only for what remains, the lock would work there too.

### F-4 (note): the lock does not apply the state directory's permission and owner checks

`acquireWorkerLock` accepts an existing state directory with any mode and any owner. I measured this: a 0777
`~/.minicloud` was accepted, and the lock file was created in it. `LoadOrCreateNodeID` would refuse that directory
(`nodeid_unix.go:16-19`), but it runs only with node reporting on. With an `https` URL and reporting off, nothing
checks the directory. Another local user could then pre-create `worker-<id>.lock` and hold `flock` on it, and the
worker would refuse to start (local denial of service, no data exposure). The report explains the choice: existing
`https` tests use `t.TempDir()` with mode 0775. This was already true before V3-3a for `node.key`/`node.crt` in that
directory, so it is not new exposure. No action needed for V3-3a. A later slice could apply `inspectExistingDir` to
the lock path once those tests use 0700 directories.

### F-5 (note): `worker enroll` writes the state directory without the lock

See check 1. This is outside the scope of ADR 6.3 and not new.

### F-6 (nit): the child-process test does not isolate "released when the process dies"

The helper comment says the child exits "without calling Close explicitly if killed", but the child has
`defer lock.Close()` (`workerlock_linux_test.go:29`) and exits normally after stdin closes
(`workerlock_linux_test.go:33`). So the test proves release after `Close`, which `TestAcquireWorkerLock_Linux`
already covers, plus exit. It does not prove release after a crash. To isolate the crash case, `cmd.Process.Kill()`
the child (or have it call `os.Exit(0)` before `Close`). The kernel behaviour itself is not in doubt.

### F-7 (nit): `VERSION ?=` reads the generic `VERSION` environment variable

`?=` means a `VERSION` set in the caller's shell, for an unrelated reason, silently becomes the stamped version
(measured: `VERSION=custom-1 make build` gives `custom-1`). The override is required, but a project-specific name
(`MINICLOUD_VERSION`), or documenting the behaviour, would avoid surprises. A value with a space breaks the
`-ldflags` quoting. That is operator input, not a trust boundary.

### F-8 (note): unstamped builds outside `build`

`test-compat`, `gate.sh` and integration tests build unstamped binaries, which is correct (check 5). Recorded so the
next reader does not re-check it.

## Gates (audit worktree, tip `fe0ae97` + this review)

- `flock ~/.minicloud-heavy.lock make gate`: exit 0. gofmt, vet, build and test-docs ok; `go test -v -race -count=1 ./...` (database URL unset) `PASS 1032 SKIP 258 FAIL 0`; `DB COVERAGE OK: 799 database skips, each in exactly one target`.
- `flock ~/.minicloud-heavy.lock make test-db` (`minicloud_claude_test`): exit 0, `PASS 411 SKIP 0 FAIL 0` (top-level).
- `make test-docker` (not wrapped; it takes the lock itself): exit 0, `PASS 62 SKIP 0 FAIL 0` (40 top-level), last line `end check: no container with label io.minicloud.worker_id=w-e2e-2f7a62b9b41d184a remains`.
- `make test-docs` after the final edit: `ok`.
