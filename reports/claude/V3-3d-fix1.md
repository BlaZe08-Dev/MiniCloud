Task: V3-3d-fix1
Branch: agent/claude/V3-3d-fix1
Work tip (last commit before this report): ae6ebed
Date: 2026-12-16

# Handoff V3-3d-fix1
Branch / last commit: `agent/claude/V3-3d-fix1`, based on `origin/main` `3698389` (V3-3d merged); work tip `ae6ebed`.

**Result:** F-V3-3d-audit-1 is fixed. SIGTERM, SIGHUP or SIGINT to the PID that `make test-mixed-fleet` started now removes the processes, schemas, worktree and temp directory. The coordinators and workers still do not hold the heavy lock. One full clean run and `make gate` pass.

## What changed
- `scripts/test-mixed-fleet.sh`: the lock is taken on fd 9 of the script's own shell instead of by a `flock -o` parent, so the PID make started is the one with the traps. The coordinators, the workers and the nested control (b) run start with `9>&-`. SIGHUP joins SIGINT and SIGTERM in the trap. The reason is in the script comment.
- `docs/testing-postgres.md`: one sentence on signals.
- `docs/agents/TASKS.md`: row and entry.

## Design decisions
- **Lock on a descriptor, not signal forwarding.** It leaves one PID and no forwarding code.
- **The wait for the lock runs in the background with `wait`.** Bash runs a trap during `wait` but not during a foreground command. Otherwise a signal while queued would leave a `flock` process in the queue.
- **`SECONDS=0` after the lock**, so the printed time still excludes the wait, as before.

## Evidence (executed; output pasted from the log files)
Each signal went to the script's PID about 1 s after the `on` step began. A throwaway script outside the repository did this. The `fix1-A/B/C` worktrees in the listings are the mutants' own, removed afterwards.

### SIGTERM (first batch, at `c4cd873`)
```
signal SIGTERM at:    worker v32-1: version v1.4.0, HEALTHY, slots 2
target: 1575365 1575340 bash ./scripts/test-mixed-fleet.sh (make is 1575340)
before: processes
1575340 make test-mixed-fleet
1575365 bash ./scripts/test-mixed-fleet.sh
1579045 /home/neelesh/mc-mut-claude/mixed-1575365/bin/coordinator
1579088 /home/neelesh/mc-mut-claude/mixed-1575365/bin/worker-v32
1579089 /home/neelesh/mc-mut-claude/mixed-1575365/bin/worker
before: holders of the lock file:
  fd 9 1575365 bash ./scripts/test-mixed-fleet.sh
make exit 2 after 2 s
after: processes:
  none
after: worktrees:
  none
after: ~/mc-mut-claude entries:
  none
after: schemas:
  none
after: lock is free
```

### SIGHUP
```
signal SIGHUP at:    jobs with two successful attempts (whole schema): 0
target: 1636747 1636723 bash ./scripts/test-mixed-fleet.sh (make is 1636723)
before: processes
1636723 make test-mixed-fleet
1636747 bash ./scripts/test-mixed-fleet.sh
1640186 /home/neelesh/mc-mut-claude/mixed-1636747/bin/coordinator
1640229 /home/neelesh/mc-mut-claude/mixed-1636747/bin/worker-v32
1640230 /home/neelesh/mc-mut-claude/mixed-1636747/bin/worker
before: holders of the lock file:
  fd 9 1636747 bash ./scripts/test-mixed-fleet.sh
  fd 9 1640487 sleep 5
make exit 2 after 3 s
after: processes:
  none
after: worktrees:
/home/neelesh/mc-mut-claude/fix1-A  c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-B  c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-C  c4cd873 (detached HEAD)
after: ~/mc-mut-claude entries:
  none
after: schemas:
  none
after: lock is free
after: holders of the lock file:
  none
```

### SIGINT
```
signal SIGINT at:    worker v32-1: version v1.4.0, HEALTHY, slots 2
target: 1658496 1658472 bash ./scripts/test-mixed-fleet.sh (make is 1658472)
before: processes
1658472 make test-mixed-fleet
1658496 bash ./scripts/test-mixed-fleet.sh
1661988 /home/neelesh/mc-mut-claude/mixed-1658496/bin/coordinator
1662031 /home/neelesh/mc-mut-claude/mixed-1658496/bin/worker-v32
1662032 /home/neelesh/mc-mut-claude/mixed-1658496/bin/worker
before: holders of the lock file:
  fd 9 1658496 bash ./scripts/test-mixed-fleet.sh
make exit 2 after 1 s
after: processes:
  none
after: worktrees:
/home/neelesh/mc-mut-claude/fix1-A  c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-B  c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-C  c4cd873 (detached HEAD)
after: ~/mc-mut-claude entries:
  none
after: schemas:
  none
after: lock is free
after: holders of the lock file:
  none
```

### SIGTERM to make itself
```
signal SIGTERM at:    jobs with two successful attempts (whole schema): 0
target: 1622899 1622896 make test-mixed-fleet (make is 1622899)
before: processes
1622899 make test-mixed-fleet
1622923 bash ./scripts/test-mixed-fleet.sh
1626702 /home/neelesh/mc-mut-claude/mixed-1622923/bin/coordinator
1626747 /home/neelesh/mc-mut-claude/mixed-1622923/bin/worker-v32
1626748 /home/neelesh/mc-mut-claude/mixed-1622923/bin/worker
before: holders of the lock file:
  fd 9 1622923 bash ./scripts/test-mixed-fleet.sh
  fd 9 1627009 sleep 5
make exit 143 after 3 s
after: processes:
  none
after: worktrees:
  none
after: ~/mc-mut-claude entries:
  none
after: schemas:
  none
after: lock is free
```

### SIGTERM while waiting for the lock
```
before:
1795242 1795219 bash ./scripts/test-mixed-fleet.sh
1795250 1795242 flock 9
make exit 2
after: flock 9 processes:
  none
the other holder still has the lock
ok:     go version go1.27.4
./scripts/test-mixed-fleet.sh
== waiting for ~/.minicloud-heavy.lock
make: *** [Makefile:212: test-mixed-fleet] Error 130
```

### Mutant A: the script before this fix (`origin/main`), SIGTERM: leftovers
```
signal SIGTERM at:    worker v32-1: version v1.4.0, HEALTHY, slots 2
target: 1681110 1681056 flock -o /home/neelesh/.minicloud-heavy.lock ./scripts/test-mixed-fleet.sh v1.4.0 e881a2b (make is 1681056)
before: processes
1681056 make test-mixed-fleet
1681110 flock -o /home/neelesh/.minicloud-heavy.lock ./scripts/test-mixed-fleet.sh v1.4.0 e881a2b
1681119 bash ./scripts/test-mixed-fleet.sh v1.4.0 e881a2b
1684978 /home/neelesh/mc-mut-claude/mixed-1681119/bin/coordinator
1685022 /home/neelesh/mc-mut-claude/mixed-1681119/bin/worker-v32
1685023 /home/neelesh/mc-mut-claude/mixed-1681119/bin/worker
before: holders of the lock file:
  fd 3 1681110 flock -o /home/neelesh/.minicloud-heavy.lock ./scripts/test-mixed-fleet.sh v1.4.0 e881a2b
make exit 2 after 0 s
after: processes:
1681119 bash ./scripts/test-mixed-fleet.sh v1.4.0 e881a2b
1684978 /home/neelesh/mc-mut-claude/mixed-1681119/bin/coordinator
1685022 /home/neelesh/mc-mut-claude/mixed-1681119/bin/worker-v32
1685023 /home/neelesh/mc-mut-claude/mixed-1681119/bin/worker
1691745 bash ./scripts/test-mixed-fleet.sh v1.4.0 e881a2b
1691748 /home/neelesh/mc-mut-claude/mixed-1681119/bin/mc admin worker drain new-2 --wait --timeout 30s
after: worktrees:
/home/neelesh/mc-mut-claude/fix1-A            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-B            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-C            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/mixed-1681119-wt  c4cd873 (detached HEAD)
after: ~/mc-mut-claude entries:
mixed-1681119
mixed-1681119-wt
after: schemas:
mixed_1681119_off
mixed_1681119_on
after: lock is free
after: holders of the lock file:
  none
(leftovers of run 1681119 removed by hand)
```

### Mutant B: no cleanup on the signal path (`trap 'trap - EXIT; exit 130' INT TERM HUP`), SIGTERM: leftovers
```
signal SIGTERM at:    worker v32-1: version v1.4.0, HEALTHY, slots 2
target: 1705547 1705458 bash ./scripts/test-mixed-fleet.sh (make is 1705458)
before: processes
1705458 make test-mixed-fleet
1705547 bash ./scripts/test-mixed-fleet.sh
1709758 /home/neelesh/mc-mut-claude/mixed-1705547/bin/coordinator
1709801 /home/neelesh/mc-mut-claude/mixed-1705547/bin/worker-v32
1709802 /home/neelesh/mc-mut-claude/mixed-1705547/bin/worker
before: holders of the lock file:
  fd 9 1705547 bash ./scripts/test-mixed-fleet.sh
make exit 2 after 1 s
after: processes:
1709758 /home/neelesh/mc-mut-claude/mixed-1705547/bin/coordinator
1709801 /home/neelesh/mc-mut-claude/mixed-1705547/bin/worker-v32
1709802 /home/neelesh/mc-mut-claude/mixed-1705547/bin/worker
after: worktrees:
/home/neelesh/mc-mut-claude/fix1-A            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-B            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-C            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/mixed-1705547-wt  c4cd873 (detached HEAD)
after: ~/mc-mut-claude entries:
mixed-1705547
mixed-1705547-wt
after: schemas:
mixed_1705547_off
mixed_1705547_on
after: lock is free
after: holders of the lock file:
  none
(leftovers of run 1705547 removed by hand)
```

### Mutant C: `start` without `9>&-`, SIGKILL: the coordinator and workers keep the lock
```
signal SIGKILL at:    worker v32-1: version v1.4.0, HEALTHY, slots 2
target: 1751772 1751741 bash ./scripts/test-mixed-fleet.sh (make is 1751741)
before: processes
1751741 make test-mixed-fleet
1751772 bash ./scripts/test-mixed-fleet.sh
1755649 /home/neelesh/mc-mut-claude/mixed-1751772/bin/coordinator
1755691 /home/neelesh/mc-mut-claude/mixed-1751772/bin/worker-v32
1755692 /home/neelesh/mc-mut-claude/mixed-1751772/bin/worker
before: holders of the lock file:
  fd 9 1751772 bash ./scripts/test-mixed-fleet.sh
  fd 9 1755649 /home/neelesh/mc-mut-claude/mixed-1751772/bin/coordinator
  fd 9 1755691 /home/neelesh/mc-mut-claude/mixed-1751772/bin/worker-v32
  fd 9 1755692 /home/neelesh/mc-mut-claude/mixed-1751772/bin/worker
make exit 2 after 0 s
after: processes:
1755649 /home/neelesh/mc-mut-claude/mixed-1751772/bin/coordinator
1755691 /home/neelesh/mc-mut-claude/mixed-1751772/bin/worker-v32
1755692 /home/neelesh/mc-mut-claude/mixed-1751772/bin/worker
1762161 bash ./scripts/test-mixed-fleet.sh
1762164 /home/neelesh/mc-mut-claude/mixed-1751772/bin/mc admin worker drain new-2 --wait --timeout 30s
after: worktrees:
/home/neelesh/mc-mut-claude/fix1-A            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-B            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-C            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/mixed-1751772-wt  c4cd873 (detached HEAD)
after: ~/mc-mut-claude entries:
mixed-1751772
mixed-1751772-wt
after: schemas:
mixed_1751772_off
mixed_1751772_on
after: lock is HELD
after: holders of the lock file:
  fd 9 1755649 /home/neelesh/mc-mut-claude/mixed-1751772/bin/coordinator
  fd 9 1755691 /home/neelesh/mc-mut-claude/mixed-1751772/bin/worker-v32
  fd 9 1755692 /home/neelesh/mc-mut-claude/mixed-1751772/bin/worker
(leftovers of run 1751772 removed by hand)
```

### Fixed script, SIGKILL, to compare with mutant C
```
signal SIGKILL at:    worker v32-1: version v1.4.0, HEALTHY, slots 2
target: 1728870 1728845 bash ./scripts/test-mixed-fleet.sh (make is 1728845)
before: processes
1728845 make test-mixed-fleet
1728870 bash ./scripts/test-mixed-fleet.sh
1732485 /home/neelesh/mc-mut-claude/mixed-1728870/bin/coordinator
1732529 /home/neelesh/mc-mut-claude/mixed-1728870/bin/worker-v32
1732530 /home/neelesh/mc-mut-claude/mixed-1728870/bin/worker
before: holders of the lock file:
  fd 9 1728870 bash ./scripts/test-mixed-fleet.sh
make exit 2 after 0 s
after: processes:
1732485 /home/neelesh/mc-mut-claude/mixed-1728870/bin/coordinator
1732529 /home/neelesh/mc-mut-claude/mixed-1728870/bin/worker-v32
1732530 /home/neelesh/mc-mut-claude/mixed-1728870/bin/worker
1739291 bash ./scripts/test-mixed-fleet.sh
1739293 /home/neelesh/mc-mut-claude/mixed-1728870/bin/mc admin worker drain new-2 --wait --timeout 30s
after: worktrees:
/home/neelesh/mc-mut-claude/fix1-A            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-B            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/fix1-C            c4cd873 (detached HEAD)
/home/neelesh/mc-mut-claude/mixed-1728870-wt  c4cd873 (detached HEAD)
after: ~/mc-mut-claude entries:
mixed-1728870
mixed-1728870-wt
after: schemas:
mixed_1728870_off
mixed_1728870_on
after: lock is HELD
after: holders of the lock file:
  none
(leftovers of run 1728870 removed by hand)
```

The `flock -n` try here said HELD, and the listing right after it showed no holder. No coordinator or worker had fd 9 (the "before" list). The likely holder is the `mc ... drain --wait` pipeline that was still ending (inferred).

### Three earlier test runs that did not count
- **First SIGHUP run:** cleanup was complete, but `flock -n` said HELD. Another worktree's `flock ... make gate` was queued on the lock (it is in that run's "before" list) and most likely took it. The harness did not print the holder then, so I added that and repeated the run (above).
- **First SIGINT run:** the script ignored the signal and ran to a normal exit 0. The harness started make with `&` from a script, and bash makes such jobs ignore SIGINT. The repeat used `env --default-signal=INT`.
- The first lock-wait run also did not count: the lock was already taken when the signal arrived. The run above held the lock for 60 s.

### Full clean run at `ae6ebed`
```
ok:     go version go1.27.4
./scripts/test-mixed-fleet.sh
== waiting for ~/.minicloud-heavy.lock
== test-mixed-fleet: database minicloud_claude_test, temp /home/neelesh/mc-mut-claude/mixed-1796282
   old v1.4.0 = 3a8b91b7e5556cae4435845eca239914174f7577
   v32 e881a2b = e881a2b268c6c3e09489468a9059fe765a7816b7
   new v1.4.0-364-gae6ebed = ae6ebedf456f0984ab216d156069c34d1eab932d
Build complete. Executables located in /home/neelesh/mc-mut-claude/mixed-1796282/bin/
-- go version -m worker-old
   build vcs.revision=3a8b91b7e5556cae4435845eca239914174f7577
   build vcs.modified=false
-- go version -m worker-v32
   build vcs.revision=e881a2b268c6c3e09489468a9059fe765a7816b7
   build vcs.modified=false
-- go version -m worker
   build -ldflags="-X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=v1.4.0-364-gae6ebed"
   build vcs.revision=ae6ebedf456f0984ab216d156069c34d1eab932d
   build vcs.modified=false
== off: v1.4.0 worker old-1 and new agent new-1
   migrate: Successfully applied 16 migration(s).
   worker new-1: version v1.4.0-364-gae6ebed, HEALTHY, slots 2
   worker old-1: version v1.4.0, HEALTHY, slots 2
   jobs:     SUCCEEDED|40
   attempts: new-1|COMPLETED|20 old-1|COMPLETED|20
   jobs with two successful attempts (whole schema): 0
   still HEALTHY 5 s later (worker timeout 3 s): old-1 new-1
-- SIGKILL old-1 while it runs sleep jobs
   running on old-1 when killed: 2 job(s)
   jobs:     SUCCEEDED|4
   attempts: new-1|COMPLETED|4 old-1|LOST|2
   jobs with two successful attempts (whole schema): 0
   job_42_2ea8813d0b88|1|old-1|LOST|LEASE_EXPIRED
   job_42_2ea8813d0b88|2|new-1|COMPLETED|-
   job_44_a6210a1f7974|1|old-1|LOST|LEASE_EXPIRED
   job_44_a6210a1f7974|2|new-1|COMPLETED|-
PASS off
== on: V3-2 worker v32-1 and new agent new-2 under one node certificate
   migrate: Successfully applied 16 migration(s).
   one node enrolled and approved
   worker new-2: version v1.4.0-364-gae6ebed, HEALTHY, slots 2
   worker v32-1: version v1.4.0, HEALTHY, slots 2
   jobs:     SUCCEEDED|40
   attempts: new-2|COMPLETED|19 v32-1|COMPLETED|21
   jobs with two successful attempts (whole schema): 0
   still HEALTHY 5 s later (worker timeout 3 s): v32-1 new-2
-- drain new-2 while it runs sleep jobs
   mc: worker drained: new-2
   running on new-2 when drained: 2 job(s); attempts on new-2 so far: 21
   mc: worker drained: new-2
   mc: worker drained and idle: new-2
   jobs:     SUCCEEDED|14
   attempts: new-2|COMPLETED|2 v32-1|COMPLETED|12
   jobs with two successful attempts (whole schema): 0
   attempts on new-2 after the drain: 21
   new-2 log: {"time":"2026-12-16T17:42:10.001367375+05:30","level":"INFO","msg":"worker drained by the coordinator; running attempts continue","worker_id":"new-2"}
   new-2 log: {"time":"2026-12-16T17:42:13.836976557+05:30","level":"INFO","msg":"worker drained and idle; safe to stop","worker_id":"new-2"}
   mc: worker undrained: new-2
   jobs:     SUCCEEDED|8
   attempts: new-2|COMPLETED|2 v32-1|COMPLETED|6
   jobs with two successful attempts (whole schema): 0
-- v1.4.0 worker old-2 against auth on, the CA trusted through SSL_CERT_FILE for it alone
   old-2 exit code 1: {"time":"2026-12-16T17:42:17.168016514+05:30","level":"ERROR","msg":"worker agent terminated with error","err":"failed to register worker: registration returned HTTP status 401"}
   rows for old-2 in GET /v1/workers: 0
   coordinator log: {"time":"2026-12-16T17:42:17.167709571+05:30","level":"WARN","msg":"worker request without a node certificate (pre-V3-2 worker?)","count":1,"route":"POST /v1/workers/register","remote":"127.0.0.1:33190"}
PASS on
== control (b): the off step against a coordinator that refuses unknown worker versions
   |    deliberate break, in /home/neelesh/mc-mut-claude/mixed-1800593-wt only:
   |      diff --git a/internal/api/handlers.go b/internal/api/handlers.go
   |      index 0f49704..446f2cc 100644
   |      --- a/internal/api/handlers.go
   |      +++ b/internal/api/handlers.go
   |      @@ -23,0 +24 @@ import (
   |      +	"github.com/BlaZe08-Dev/MiniCloud/internal/version"
   |      @@ -589,0 +591,7 @@ func (h *Handler) HandleWorkerHeartbeat(w http.ResponseWriter, r *http.Request)
   |      +	ws, _ := h.coord.ListWorkers(r.Context())
   |      +	for _, k := range ws {
   |      +		if k.ID == workerID && k.Version != version.Version {
   |      +			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "unknown worker version")
   |      +			return
   |      +		}
   |      +	}
   | FAIL off: old-1 is not HEALTHY after the worker timeout (its heartbeats are not accepted): {"time":"2026-12-16T17:42:24.308712625+05:30","level":"WARN","msg":"heartbeat failed","worker_id":"old-1","err":"heartbeat returned status 400"}
   exit code 1
   this tree is unchanged (git status)
PASS: test-mixed-fleet (v1.4.0, e881a2b and v1.4.0-364-gae6ebed) in 51 s
```

After it:
```
clean run exit 0
entries in ~/mc-mut-claude: 0
schemas left: 0
```

### `flock ~/.minicloud-heavy.lock make gate` at `ae6ebed`, exit 0
```
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 812 database skips, each in exactly one target
PASS 1047 SKIP 259 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	2.649s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 812 database skips, each in exactly one target
GATE PASSED (259 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

`make test-db`, `make test-security` and `make test-docker` were not run: no Go code changed. `make test-docs` is run again after this report, before the push.

## Known gaps
- **Cleanup starts when the current foreground command ends.** Measured: 1 to 3 s. By code reading, the longest waits are a Go build, the 20 s limit on `old-2`, the 30 s drain wait and the nested control (b) run. A `timeout -k` with a short kill delay can still cut the cleanup off.
- **SIGKILL** still skips the cleanup, as before. New: the foreground command running at that moment can hold the lock until it ends.
- **SIGPIPE** (the reader of the output goes away) is not trapped. The audit saw it end the script without cleanup; the task lists only TERM, INT and HUP, so I left it.
- **A script started with `&` from another script ignores SIGINT.** Bash cannot trap a signal that was ignored at start. SIGTERM works there.
- Signals during the nested control (b) run were not tested.
- No automated test guards this; `tests/` is not owned by this task.

## Open questions for the orchestrator
None.

## Security review
- Attack tried: leaving the shared lock held by orphaned coordinators and workers (mutant C). The fixed script does not allow it (executed).
- The lock file is opened for append and nothing is written to it (confirmed by code reading). No change to secrets, URLs or the database guard.
- Findings: none new.
