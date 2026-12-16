Task: V3-3-ADR
Branch: agent/claude/V3-3-ADR
Work tip (last commit before this report): 9fccfc1
Date: 2026-12-16

# Handoff V3-3-ADR

Branch / last commit: `agent/claude/V3-3-ADR`, based on `origin/main` `e881a2b`; work tip `9fccfc1`.

What changed (by package):
- `docs/adr/0026-node-agent-evolution.md` (`ff38eea`): new ADR, Status **Proposed**, design only.
- `docs/agents/TASKS.md` (`9fccfc1`): V3-3-ADR row and entry, added at the end (6 lines added, 0 removed).
- No Go code, no migration, no other ADR or document edited. Changes to other documents are listed as AM-1 to AM-6 (ADR Section 14).

Summary of the design:
- The Node Agent is the `cmd/worker` binary evolved, one process = one worker identity (no second daemon; settings unchanged).
- V3-3 adds (recommended scope, OD-47 A): version stamping in `make build`; a local worker-ID lock; a coordinator-side drain (`mc admin worker drain/undrain`, admin scope, audited) that uses the existing `DRAINING` status (no migration); an agent that stops polling while drained; and a mixed-fleet test script for the exit criterion.
- Old workers: v1.4.0 works unchanged in `off`; in `on` it fails closed (TLS error or 401, nothing written). "Old" in the `on` test means the V3-2-era worker.
- The coordinator does not need to tell old from new in V3-3: every V3-3 behaviour is enforced on the coordinator, and the only wire additions (`draining` in the heartbeat response, 204 on poll for a drained worker) are harmless to a v1.4.0 worker (confirmed by code reading of tag `v1.4.0`).

FLAKY-6 open question (ADR Section 2.3), confirmed by code reading: `startNode` does **not** treat a stop during startup as an error. A cancelled context during its synchronous node registration becomes `outRetry`, and `startNode` returns nil; `Run` then returns nil from the cancelled `register` (FLAKY-6 fix). Only side effect: a container-enabled worker logs a misleading self-check warning on the way out (gap G9). No test covers the path; a planned test is in ADR Section 11.

Gaps found (ADR Section 2.4), each confirmed by code reading unless marked:
- G1 `version` cannot tell builds apart: `internal/version/version.go:9` defaults to `v1.4.0` and `make build` sets no `-ldflags`.
- G2 no graceful drain: SIGTERM cancels running attempts.
- G3 `DRAINING` is in the schema CHECK and domain but never set; heartbeat SQL forces `HEALTHY` (`internal/storage/postgres/repository.go:511`).
- G4 two processes with the same worker ID on one machine: the second one's container startup reaper would remove the first one's running containers (consequence inferred).
- G5 node reporting runs once per process, so N processes on a machine send N telemetry streams.
- G6 capabilities are fixed at start (ADR-0024 Section 8.1).
- G7 an old worker cannot work in `on`.
- G8 `docs/protocol.md` section 6.4 says mixed versions are unsupported, which contradicts the V3-3 exit criterion (AM-1).
- G9 the misleading log line on a stop during startup (inferred).
- G10 OD-07 is still listed as open, although the roadmap decides it (AM-2).
- G11 no local health surface.

Owner questions (ADR Section 15), with recommendations:
- OD-20 (existing): worker identities per agent process. Recommend **A**: one per process, several processes per machine.
- OD-47: V3-3 scope. Recommend **A**: minimal (stamping, lock, drain, mixed-fleet proof).
- OD-48: must `on` refuse old workers? Recommend **B**: yes (this is already the behaviour), plus a clear sampled log line. Option C, a plain-HTTP legacy listener, would undo V3-2.
- OD-49: drain mechanism and availability. Recommend **A**: coordinator-side, `on` only.
- OD-50: does drain survive re-registration? Recommend **B**: yes, only `undrain` clears it.
- OD-51: upgrade with running containers. Recommend **A**: drain first, no re-adoption.

What I could not decide:
- Every OD above (the owner's).
- Whether per-process telemetry (G5) costs anything measurable: no measurement exists.
- OD-25 (first non-Linux target) is unchanged; the lock is Linux-only behind the platform adapter.
- Whether `off` survives V3-4 (ADR-0025 Section 17). The `off` half of the mixed-fleet test assumes it does.

Design decisions and deviations from the task spec:
- OD-20 is kept under its existing number rather than renumbered, because it is the same open question. New questions are OD-47 to OD-51 (OD-46 is the last used on main, checked by grep).
- The drain timeout question is answered inside OD-49 and OD-51 (the coordinator never cancels on drain; each attempt is already bounded by `timeout_seconds`), not as its own OD. Wanting the coordinator to cancel at a deadline is OD-50 C plus a cancel step.

Tests added: none (design only). Every test in ADR Section 11 is a planned test.

Commands run + real output:
- `make test-docs`:
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.890s
```
- `make gate` (tail):
```
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 799 database skips, each in exactly one target
PASS 1024 SKIP 258 FAIL 0
...
GATE PASSED (258 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
- `make test-db` was not run: no persistence was touched.

Known gaps / TODOs:
- AM-1 to AM-6 are not applied (they belong to slices V3-3b and V3-3e and to acceptance).
- The mixed-fleet script's `on` step sets `SSL_CERT_FILE` for the v1.4.0 worker. That this env var is honoured by the v1.4.0 binary's default HTTP client on Linux is inferred from Go's documented behaviour, not run.

Open questions for the orchestrator:
- Should G9 (misleading self-check log on a stop during startup) and the missing `startNode` cancellation test go into slice V3-3a as the ADR proposes, or into a separate small task?

Security review:
- Assumptions challenged: that an old worker could be bridged into `on`. It cannot without a plain-HTTP side door (reverses ADR-0025 Section 3.3); kept as OD-48 C with that consequence. That drain needs a migration: it does not, since the CHECK already allows `DRAINING` (confirmed by code reading). That a drained worker loses its running attempts: it does not, since renew, commit and decline check no worker status (confirmed by code reading).
- Threats designed (ADR Section 9, N1 to N5): admin-token drain DoS (drain cancels nothing, so it is reversible); a node clearing its own drain (no node route writes status); worker-ID reuse to reap containers (local lock); old worker in `on` (fails closed); a forgotten drain.
- Not tested: everything (design only; evidence label for each design claim is "designed, not executed"; code facts are "confirmed by code reading").
- Findings: none against shipped code beyond the gaps above. G4 is the most significant: inferred, not reproduced. Proposed severity is minor, because it needs two processes misconfigured with the same `MINICLOUD_WORKER_ID` on one machine under one OS account.

## Fix round 1 (V3-3-ADR-fix1)

Branch `agent/claude/V3-3-ADR`. Merged `origin/agent/gemini/V3-3-ADR-audit` (fast-forward to `046aeea`), then `origin/main` (already up to date). Docs only, no Go code.

What changed in `docs/adr/0026-node-agent-evolution.md`:
- Status **Accepted** (2026-12-16). Owner answers recorded in Section 15 as "Owner answer, 2026-12-16", by meaning: OD-20 A (one identity per process, several processes per machine), OD-47 B (minimal scope plus capability refresh without restart), OD-48 B (old workers refused in `on`, plus a diagnostic log line), OD-49 A (coordinator-side drain, admin command, `on` only), OD-50 B (drain survives re-registration; only `undrain` clears it), OD-51 A (drain first, no adoption). Every section that said "depends on OD-n" or "unless OD-n B" now cites the answer as `[Decided: owner OD-n]`. New label `[Decided: owner OD-n]`. Section 16 still lists the open items (OD-07 closure via AM-2, OD-25, G5 cost, `off` after V3-4, the new placeholder numbers).
- Section 3.2: capability refresh (G6) moved from "Later" to "V3-3". G6 row points to Section 8a and slice V3-3c2.
- New **Section 8a, capability refresh** (Proposed unless it cites code):
  - Hazard found (confirmed by code reading): `SelfCheck` calls `ReapStartup` as item 8 (`internal/executor/container/selfcheck.go:95`), which removes every managed container with this worker ID (`internal/executor/container/reaper.go:82`, `:98`). Re-running `SelfCheck` as-is on a timer would remove the agent's own running containers. The refresh therefore runs items 1 to 7 only. The one exception is the first passing check of a process that has never advertised `container`, because no container attempt of that process can exist yet.
  - Timer `MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL`: default 5 min, 30 s to 1 h (placeholder). Read only with the container task enabled.
  - Re-registers through the existing `POST /v1/workers/register` (an upsert that replaces `supported_tasks`), only when the result changes. Adding takes one passing check; withdrawing takes two failing checks in a row (placeholder). No new route; an additive route is rejected, with the reasons in the ADR.
  - Withdraw while a container attempt runs: safe, confirmed by code reading. Renew, commit and decline never read `supported_tasks` or worker status. Task support is checked only when an attempt is created. The claim locks the worker row `FOR UPDATE` (`internal/storage/postgres/assignment.go:1085`), so a poll and the re-registration are serialized. The agent keeps the task in its registry, so an attempt that a racing poll still delivers runs or declines as today. So **no new owner question**.
  - One non-safety gap: an open reservation of a `container` job is not revoked by `assignRevoke` (`assignment.go:188`, in memory `inmemory_assignment.go:133`) and would lapse with a counted lapse. Proposed: revoke it uncounted with `reason: "task_withdrawn"`.
  - Interactions: a drained worker that regains `container` stays drained (the `UpsertWorker` `CASE`, so V3-3c2 depends on V3-3b). Also covered: the worker-ID lock, `off` (no container task, so no refresh) and `on`. Old workers are unaffected: their responses do not change. Logs are defined; no audit row is written.
  - Tests: unit with a fake checker and the fake clock; config; `make test-db` conformance; and a `make test-docker` positive control. That control goes through the T1 wrapper and does not touch the `mcworker` daemon. It points `DockerPath` at a symlink in the test's temp directory, which it removes and recreates. A mutant that reaps on every refresh must kill the running `sleep` container.
- Security: old-worker diagnostic log line (OD-48 B), following the ADR-0025 Section 9.1 authentication-failure log rule; threats N6 (the refresh reaps its own containers) and N7 (re-registration churn).
- Slices: V3-3c2 added (capability refresh); V3-3f removed. Order: V3-3a ∥ V3-3b, then V3-3c and V3-3c2, then V3-3d, then V3-3e. AM-7 added (ADR-0024 Section 8.1, last paragraph).
- Audit F-1: Section 2.3 now quotes "container self-check failed; not advertising the container task" at `internal/executor/container/selfcheck.go:162`.
- Audit F-2: the V3-3b slice row notes that `internal/api/auth_routes_internal_test.go:62-63` counts routes (32 becomes 34).

`docs/agents/TASKS.md`: a fix-round line in the V3-3-ADR entry.

New owner questions: none. The two new numbers (refresh interval and bounds; withdraw after two failures) are labelled [Proposed; placeholder].

Evidence (executed):
- `make test-docs`:
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.810s
```
- `make gate` (tail):
```
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 799 database skips, each in exactly one target
PASS 1024 SKIP 258 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	2.147s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 799 database skips, each in exactly one target
GATE PASSED (258 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
exit=0
```
- Every test in Section 8a and Section 11 is a planned test (designed, not executed). `make test-db` and `make test-docker` were not run: no code changed.
