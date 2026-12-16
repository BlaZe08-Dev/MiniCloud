Task: V3-3a-audit
Branch: agent/claude/V3-3a-audit
Work tip (last commit before this report): 134ae6f
Date: 2026-12-16

# Report V3-3a-audit

Audited: `origin/agent/gemini/V3-3a` at `fe0ae97`. `origin/main` merged right after branching: already up to date.
Full review: `docs/agents/reviews/V3-3a-audit.md`.

## Verdict

**APPROVED WITH FINDINGS.** 0 blocker, 0 major, 3 minor, 3 notes, 2 nits. No code fix is required before merge.
The owner should decide on F-2 and F-3, which change startup behaviour.

## Findings

- **F-1 (minor):** no test pins the lock before the container startup reaper. My extra mutant moved the whole lock
  block to after `startContainer`, and all three V3-3a worker tests still pass (`ok 1.543s`, `-count=3`). Fix:
  assert that the duplicate run sent zero requests.
- **F-2 (minor):** an `http` worker with `MINICLOUD_WORKER_CONTAINER_ENABLED=true` now needs a resolvable state
  directory and refuses to start without one. It also creates `~/.minicloud/worker-<id>.lock`, although on `http`
  the container task is never built and no reaper runs. Reproduced with real binaries under `env -i`: `a5d2533`
  starts and warns, `fe0ae97` exits with `no node state directory can be resolved (set MINICLOUD_NODE_STATE_DIR):
  ... (set MINICLOUD_NODE_STATE_DIR): $HOME is not defined`. The hint appears twice, and the message does not name
  the cause. Related: `startNode`'s "MINICLOUD_NODE_STATE_DIR is ignored" log is now false in that setup.
- **F-3 (minor):** `workerlock_other.go` refuses startup on non-Linux systems. The probe pattern degrades instead.
  A darwin or freebsd worker with `https` or node reporting no longer starts (both cross-build). `syscall.Flock`
  exists there, so a `unix` build tag would make the lock work.
- **F-4 (note):** the lock accepts a state directory with any mode or owner (measured: 0777 accepted). This
  matters only for `https` with node reporting off, and the same was already true for `node.key`. Gemini made the
  choice deliberately.
- **F-5 (note):** `worker enroll` writes the state directory without the lock. Outside ADR 6.3, not new.
- **F-6 (nit):** the child-process test calls `Close` through `defer` and exits normally, so it never isolates
  release after a crash. Its comment says otherwise.
- **F-7 (nit):** `VERSION ?=` picks up a generic `VERSION` environment variable.
- **F-8 (note):** `test-compat`, `gate.sh` and integration builds are unstamped. That is correct, because none of
  those binaries is shipped.

## Checks that passed (evidence in the review)

- The lock is taken at `client.go:257-269`, before `setupTLS`, `waitApproved`, renewal, `startNode` and
  `startContainer`/`ReapStartup`. It is released last (LIFO defers).
- The EINTR loop, the never-deleted lock file (correct for `flock`), `O_NOFOLLOW` and `Lstat`, and mode 0600 all
  check out. `ValidWorkerID` is the same rule as `api.ValidIdentifier`.
- The G9 early return skips no reaper and no wait function.
- Makefile: `v1.4.0-313-gfe0ae97` on all four binaries, `-dirty` from the worktree, and the `VERSION` override
  works from both the environment and the command line.
- The 3 specified mutants (skip lock, `return n, ctx.Err()`, drop the G9 return) all fail their tests.
- 100 runs each under `-race`: worker tests `ok 18.884s`, platform tests `ok 102.776s`. The 1 s per platform
  iteration is the race runtime's `atexit_sleep_ms` in the child process, not the code. No processes are left
  over.

## Process note

My two `-count=100` runs were **not** under `flock ~/.minicloud-heavy.lock`. AGENTS.md section 5 counts
`-count` above 20 as heavy. I noticed after they had finished. They took 19 s and 103 s and touched no database or
Docker.

## Gates

- `flock ~/.minicloud-heavy.lock make gate`: exit 0. gofmt, vet, build and test-docs ok; `go test -v -race -count=1 ./...` (database URL unset) `PASS 1032 SKIP 258 FAIL 0`; `DB COVERAGE OK: 799 database skips, each in exactly one target`.
- `flock ~/.minicloud-heavy.lock make test-db` (`minicloud_claude_test`): exit 0, `PASS 411 SKIP 0 FAIL 0` (top-level).
- `make test-docker` (not wrapped; it takes the lock itself): exit 0, `PASS 62 SKIP 0 FAIL 0` (40 top-level), last line `end check: no container with label io.minicloud.worker_id=w-e2e-2f7a62b9b41d184a remains`.
- `make test-docs` after the final edit: `ok`.

## Tip

Review commit `134ae6f` (branch `agent/claude/V3-3a-audit`, on top of `fe0ae97`). Audit worktree `~/mc-v33a-audit` left in place.
