# ADR 0026: Node Agent Evolution (V3-3)

## Status

**Accepted (2026-12-16; owner answers to OD-20 and OD-47 to OD-51 recorded in Section 15; implemented 2026-12-16 in V3-3a to V3-3d, PRs #163–#167; docs closed in V3-3e).** Task V3-3-ADR (branch `agent/claude/V3-3-ADR`, based on `origin/main` at `e881a2b`), fix round 1 V3-3-ADR-fix1 (audit `docs/agents/reviews/V3-3-ADR-audit.md`). Builder: Claude Code. Auditor: Gemini.

Design only. No Go code, no migration, no setting and no test ships with this ADR. It changes no other ADR and no other document: every change to an accepted ADR, `docs/protocol.md`, `docs/post-v1/` or `docs/security/` is listed as AM-n (Section 14) and applied by the slice that implements it. The owner answered OD-20 (existing) and OD-47 to OD-51 (new) on 2026-12-16 (Section 15). Accepted covers those answers and the decisions they fix; every design detail still labelled [Proposed] stays a proposal the implementing slice may refine, and the items in Section 16 stay open.

Builds on [ADR 0004](0004-version-boundaries-and-compatibility.md) (additive `/v1`), [ADR 0014](0014-lease-model-and-expiry.md) (leases), [ADR 0017](0017-assignment-round-robin.md) (assignment, worker status), [ADR 0018](0018-ai-assisted-workflow-dispatch.md) (D1, D3), [ADR 0019](0019-worker-concurrency-semantics.md) (slots, shutdown), [ADR 0020](0020-round-robin-real-slots.md) (`executes_concurrently`), [ADR 0022](0022-node-capability-model.md) (node identity, reporting), [ADR 0023](0023-resource-aware-placement.md) (placement, telemetry, decline), [ADR 0024](0024-docker-executor.md) (container task, self-check, reapers) and [ADR 0025](0025-authentication-and-transport-security.md) (mTLS, enrollment, OD-45, scopes, audit).

### Labels

- **[Decided: owner OD-n]**: the owner's answer of 2026-12-16 (Section 15).
- **[Decided: source]**: an accepted ADR, the roadmap, `AGENTS.md`, or merged code on `origin/main` at `e881a2b` (confirmed by code reading unless marked otherwise).
- **[Proposed]**: this ADR's design choice; the implementing slice may refine it and records any change in its report.
- **[Proposed; placeholder]**: a number chosen for the design, not measured.
- **[Inferred]**: reasoning from the cited code, not run.
- A label on the first line of a section or table covers every statement in it that has no label of its own.

No number in this ADR is a measurement.

## 1. Context and problem

[Decided: `docs/roadmap.md` section 2a, row V3-3] V3-3 is "**Node Agent evolution**: extend the worker runtime (no second daemon), keep the V1 worker protocol compatible", with the exit criterion "old and new workers coexist".

[Decided: `docs/post-v1/OPEN_DECISIONS.md`] Three open decisions are tagged for V3-3: OD-07 (Node Agent deployment model), OD-20 (workers per node and agent-process model) and OD-25 (first non-Linux target). OD-13 (sandbox) is tagged V3-2 / V3-3 and is covered for the owner-only case by D2 (ADR-0018).

[Decided: ADR-0025 Section 3.5 and Section 12] V3-2 deliberately left "process model, several workers per agent, old and new workers coexisting" to V3-3, and states "Old workers against an `on` coordinator: they speak plain HTTP and fail; intended. Old and new worker coexistence is V3-3."

The problem this ADR answers: what the worker runtime must gain to be called a Node Agent in V3-3, without a second daemon, without breaking the v1.4.0 worker, and with an executable proof that old and new workers run side by side.

## 2. Baseline: the worker runtime after V3-1 and V3-2

### 2.1 What a worker process does today

[Decided: code on `e881a2b`, confirmed by code reading]

| Step | What happens | Where |
|---|---|---|
| Enrollment (separate command) | `worker enroll --token-file <f>` makes the node key locally, sends a CSR and the one-time token, writes the certificate; the node stays `pending` until `mc admin node approve` | `cmd/worker/main.go` func `runEnroll`; `internal/worker/enroll.go` func `Enroll` |
| Identity | `MINICLOUD_WORKER_ID`, else `worker_<hostname>_<pid>` (changes at every start); without an explicit ID the container task is disabled | `cmd/worker/main.go:96` and `cmd/worker/main.go:99` |
| TLS | with an `https` URL: TLS 1.3 against `MINICLOUD_CA_FILE`, the node certificate as client certificate; with node reporting on, the stored node ID must equal the certificate's | `internal/worker/enroll.go` func `setupTLS` |
| Approval wait | with mTLS, `GET /v1/enroll/status` until `approved`; nothing is registered or polled while `pending`; 401 stops the worker (`ErrNodeRejected`) | `internal/worker/enroll.go` func `waitApproved`, type `rejectWatch` |
| Certificate renewal | at two thirds of the lifetime; `Run` waits for an in-flight renewal (FLAKY-6 fix round 1) | `internal/worker/enroll.go` func `certRenewLoop`; `internal/worker/client.go:264` |
| Node reporting (opt-in) | `MINICLOUD_NODE_REPORTING_ENABLED=true`: load or create the node UUID, one synchronous `POST /v1/nodes/register`, then telemetry at the coordinator-assigned interval (1 s to 5 min) | `internal/worker/node.go` funcs `startNode`, `registerNode`, `sendTelemetry` |
| Container task | built only with mTLS and `MINICLOUD_WORKER_CONTAINER_ENABLED`; advertised only after the self-check; startup and deadline reapers | `internal/worker/container.go` func `startContainer` |
| Worker registration | `POST /v1/workers/register` with `id`, `version`, `total_slots`, `available_slots`, `supported_tasks`, `executes_concurrently: true`, `checks_resources`, optional `node_id` | `internal/worker/client.go` func `postRegister` |
| Heartbeat | every `MINICLOUD_HEARTBEAT_INTERVAL` (default 2 s); only the HTTP status is read; 404 re-registers | `internal/worker/client.go` func `sendHeartbeat` |
| Poll and execute | one slot token per poll; up to `TotalSlots` concurrent attempts; renewal at one third of the lease; final memory check and decline | `internal/worker/client.go` funcs `Run`, `runAttempt`, `ExecuteAndReport`; `internal/worker/resource_check.go` func `finalCheck` |
| Shutdown | SIGINT/SIGTERM cancels the context: polling stops, running attempts are **cancelled** and the wait is bounded by `ResultDeliveryBudget` (60 s); their leases expire and the jobs are retried | `internal/worker/client.go` func `drain`; ADR-0019 Section 2.5 |

### 2.2 What "node" and "worker" mean in the code today

- **Node** [Decided: ADR-0018 D3, ADR-0022 Section 1 C1 and Section 5]: one physical machine, identified by a random UUID kept in `<state dir>/node_id` (mode 0600). Hardware, telemetry and (V4-3) tools are separate tables.
- **Worker** [Decided: ADR-0018 D3]: the MiniCloud execution agent, one row in `workers`, at most one node through nullable `workers.node_id`. Slots belong to the worker, resources to the node (ADR-0022 C3).
- **Credential** [Decided: owner OD-45 A, ADR-0025 Section 6.1]: one per node. "Every worker process on that machine uses the node's certificate and key and registers worker IDs under it." With `on`, a worker ID is bound to the first node that registers it; another node's certificate gets 403 `WORKER_MISMATCH` (ADR-0025 Section 6.3).
- **Process** [Decided: code]: one `cmd/worker` process is exactly one worker identity. Several processes on one machine are possible today and share the node ID when they share the state directory (ADR-0022 Section 4.5). Nothing in the code hosts two worker identities in one process.

### 2.3 The FLAKY-6 open question: does `startNode` treat a stop during startup as an error?

**No.** [Decided: code, confirmed by code reading] `startNode` (`internal/worker/node.go:70`) returns an error only for startup configuration problems (no resolvable state directory, an unreadable node ID, a session ID that cannot be drawn); its doc comment says "no HTTP request has been sent" for every error. A cancelled context during the synchronous first registration makes `registerNode` return `outRetry` (the probe error at `internal/worker/node.go:185` or the transport error at `internal/worker/node.go:201`), `apply` arms the retry timer and `startNode` returns the run with a nil error (`internal/worker/node.go:102`). `Run` then reaches `register`, which with the cancelled context returns an error, and since FLAKY-6 fix round 1 `Run` returns nil for it (`internal/worker/client.go:283`). The retry timer is stopped by `defer node.stopAll()`. So a stop during startup is a clean shutdown on both paths, as in `waitApproved`.

Two side effects of a stop during startup, both cosmetic [Inferred]: `startContainer` runs between `startNode` and `register` with the cancelled context, so a container-enabled worker logs "container self-check failed; not advertising the container task" from the failed self-check (`internal/executor/container/selfcheck.go:162`, func `AdvertisedTasks`, called by `startContainer`) although nothing is wrong (gap G9); and no test covers the `startNode` path (the FLAKY-6 report says so).

### 2.4 Gaps found

| ID | Gap | Evidence | Where handled |
|---|---|---|---|
| G1 | `version` cannot tell a v1.4.0 worker from a current one: `internal/version/version.go:9` defaults to `v1.4.0` and `make build` sets no `-ldflags`, so every unreleased build reports `v1.4.0` | confirmed by code reading (`Makefile` target `build`) | Section 5.3, slice V3-3a |
| G2 | No graceful drain: the only stop is SIGTERM, which cancels running attempts (ADR-0019 Section 2.5); every upgrade or maintenance stop costs a retry of every running job | confirmed by code reading | Section 7 |
| G3 | `DRAINING` exists in the `chk_workers_status` CHECK (`internal/storage/postgres/migrations/000001_initial_schema.sql:66`) and in `internal/domain/state.go:41`, but no code path sets it (ADR-0017 C9, Q11: "no `DRAINING` path in V1"); the heartbeat sets `status = 'HEALTHY'` unconditionally (`internal/storage/postgres/repository.go:511`) and would undo it | confirmed by code reading | Section 7.2 |
| G4 | No local guard against two processes on one machine using the same worker ID. With the container task, the second process's startup reaper removes every managed container labelled with that worker ID (ADR-0024 Section 7.6 item 1; `internal/executor/container/reaper.go:82`), which includes the first process's running containers | confirmed by code reading; the consequence is [Inferred] | Section 6.3, slice V3-3a |
| G5 | Several processes on one machine each run their own node reporting: N node registrations and N telemetry streams for one node, each with its own `session_id`; the storage accepts a different session as newer (`internal/storage/postgres/nodes.go:212`), so the streams interleave and every one is accepted | confirmed by code reading | Section 8 (accepted in V3-3: owner OD-20 A) |
| G6 | Capabilities are fixed at start: `container` is advertised only after the start-time self-check; Docker that becomes usable later needs a restart, Docker that breaks later is handled by declines (ADR-0024 Section 8.1, last paragraph) | [Decided: ADR-0024 Section 8.1] | Section 8a, slice V3-3c2 (owner OD-47 B) |
| G7 | An old (v1.4.0) worker cannot work against an `on` coordinator at all (Section 5.4) | confirmed by code reading | Section 5.4 (owner OD-48 B: refused, with a diagnostic log line) |
| G8 | `docs/protocol.md` section 6.4 says coordinator and worker "deploy together as a synchronized release. Running mixed versions across release boundaries is not a supported long-term operating mode", which contradicts the V3-3 exit criterion | [Decided: `docs/protocol.md` section 6.4; roadmap V3-3 row] | AM-1 |
| G9 | A stop during startup logs a misleading container self-check warning (Section 2.3) | [Inferred] | slice V3-3a |
| G10 | `docs/post-v1/OPEN_DECISIONS.md` still lists OD-07 as open, although the roadmap row decides its direction ("extend the worker runtime, no second daemon") | [Decided: both texts] | AM-2 |
| G11 | No local health or status surface: the only view of a worker's state is its logs and `GET /v1/workers` | confirmed by code reading | Section 3.2, later |

## 3. What "Node Agent" means

### 3.1 Definition

[Proposed] The **Node Agent** is the `cmd/worker` program, evolved. It is not a new binary or process. A machine runs one or more agent processes; each process holds exactly one worker identity [Decided: owner OD-20 A]. "Agent" names the responsibilities below, not a new component.

### 3.2 Responsibilities: today, V3-3, later

`docs/post-v1/NODE_CAPABILITIES.md` section "Node Agent responsibility" lists the intended responsibilities [Decided: that document, design direction]. Their placement:

| Responsibility | Today | V3-3 | Later |
|---|---|---|---|
| Stable node identity, secure enrollment | done (ADR-0022, ADR-0025) | unchanged | |
| Capability discovery and periodic reporting | hardware at registration, telemetry on a timer (ADR-0022) | version stamping so `version` is meaningful (G1); **capability refresh without restart (G6, Section 8a)** [Decided: owner OD-47 B] | |
| Installed CLI adapter discovery, tool readiness | none | none | V4-3 (`node_tools`, ADR-0022 Section 3.5) |
| Receiving authenticated assignments | done (poll, mTLS) | unchanged | |
| Launching and supervising registered executors | in-process tasks and `container` (ADR-0024) | unchanged | AI CLI adapters: V4-2 (D2) |
| Enforcing local concurrency and resource limits | slots (ADR-0019), final memory check (ADR-0023) | unchanged; local worker-ID lock (G4) | per-tool limits: V4 |
| Drain / maintenance mode | none (G2, G3) | **coordinator-side drain**, `on` only, with agent awareness (Section 7) [Decided: owner OD-49 A] | none: a local signal-driven drain (OD-49 C) was not chosen |
| Several worker slots or identities per agent process | one identity per process | unchanged [Decided: owner OD-20 A] | only with a new owner decision on OD-20 |
| Machine-level telemetry once per machine | once per process (G5) | unchanged (OD-20 A) | only with a new owner decision on OD-20, or if V3-5 metrics show the load matters |
| Self-update | none | **none**: the owner replaces the binary; Section 7.5 is the procedure | not planned |
| Local health endpoint | none (G11) | none | V3-5 (metrics) |
| Collecting artifacts, patches | none | none | V4-1, V4-6 |

The V3-3 scope is the owner's answer to OD-47: **B**, the minimal scope plus capability refresh without restart [Decided: owner OD-47 B]. A local health endpoint (OD-47 C) is not in V3-3.

## 4. No second daemon

[Decided: roadmap V3-3 row "no second daemon"; ADR-0018 Context item 6 "Extend the worker-side runtime into a Node Agent"]

[Proposed]

- The agent is `cmd/worker`, built by the existing `make build` target into `bin/worker`. No new `cmd/` directory, no new service unit, no supervisor process.
- Every existing setting keeps its name, default and meaning (`internal/config/config.go` type `WorkerConfig`). A worker `.env` from v1.4.0 starts the V3-3 agent with today's behaviour. New settings, if any slice needs one, are optional and absent means today's behaviour.
- `worker enroll` stays a subcommand of the same binary (`cmd/worker/main.go` func `runEnroll`).
- One process, one worker identity, one `Agent` value (`internal/worker/client.go` func `NewAgent`) [Decided: owner OD-20 A].
- Capability refresh (Section 8a) is a goroutine of the same process, not a new component.

## 5. Protocol compatibility

### 5.1 Rule

[Decided: ADR-0004, `docs/protocol.md` section 5.1, `AGENTS.md` section 1 "Compatibility"] Changes within `/v1` are additive only. A v1.4.0 worker must keep working against the V3-3 coordinator in `off` mode with no change to it.

### 5.2 What V3-3 adds to `/v1`

[Proposed] All additive; no field removed, no status code changed for any request a v1.4.0 worker sends, except the one row marked below.

| Change | Old worker sees | New agent does |
|---|---|---|
| `POST /v1/admin/workers/{id}/drain`, `POST /v1/admin/workers/{id}/undrain` (new routes, `on` only [Decided: owner OD-49 A]) | nothing (it never calls them) | nothing (admin routes are for `mc`) |
| Heartbeat response gains `"draining": true` while the worker is `DRAINING` (absent otherwise, so the V1 body `{"status":"ACK"}` is byte-identical for every non-draining worker) | ignores it: v1.4.0 `sendHeartbeat` reads only the status code (confirmed by code reading of tag `v1.4.0`) | stops polling while draining (Section 7.3) |
| `POST /v1/workers/{id}/poll` for a `DRAINING` worker answers **204** (no work) instead of today's 503 `WORKER_UNHEALTHY` from the claim path | **behaviour row**: idles at `IdlePollInterval` (200 ms) silently, as for an empty queue. With 503 `WORKER_UNHEALTHY` the v1.4.0 worker would log an info line at every poll ("worker is marked unhealthy by coordinator") | does not poll while draining; a 204 is harmless if it does |
| `GET /v1/workers` shows `status: "DRAINING"` (the field exists; the value is new on the wire) | n/a (a client view) | n/a |

The 204 row is the only change in what an existing request returns, and only for a worker an admin drained. A `DRAINING` worker could not exist before V3-3 (G3), so no existing deployment sees a difference. [Proposed]

### 5.3 How the coordinator tells an old worker from a new agent

[Proposed] **It does not need to in V3-3.** Every V3-3 behaviour is the same for both: drain is enforced by the coordinator (poll 204, no assignment, no placement), and the agent-side reaction (stop polling) is an optimisation an old worker simply does not make. This follows the house rule of per-feature flags rather than version parsing: `executes_concurrently` (ADR-0020 Section 2.6) and `checks_resources` (ADR-0023 Section 7.5) are booleans that absent means "old behaviour". A later feature that does need to know adds its own optional boolean on `POST /v1/workers/register`.

Version strings are not used for decisions (G1 shows why). Slice V3-3a makes `version` informative for operators only: `make build` stamps `internal/version.Version` from `git describe --tags --always --dirty` (the hook exists: `internal/version/version.go` comment). [Proposed]

Rejected [Proposed]: a protocol version header on every request (every route would need a policy for its absence, which is every v1.4.0 request); a `node_agent: true` register flag with no behaviour attached (a flag nothing reads).

### 5.4 Old workers and `MINICLOUD_AUTH_MODE`

[Decided: ADR-0025 Section 3.3 (no "authentication without TLS" mode, no "TLS without authentication" mode) and Section 12]

| Old worker (v1.4.0) against the V3-3 coordinator | Result | Evidence |
|---|---|---|
| `off` (loopback only, OD-40 A) | works exactly as against v1.4.0: plain HTTP, register, heartbeat, poll, renew, result, decline, node routes | ADR-0025 Section 12 ("with `off`, every response is byte-identical to today except" the SEC-024 ordering change and the OD-40 startup refusal) |
| `on`, coordinator CA not in the system trust store | TLS handshake fails (`x509` unknown authority); `register` returns an error and `Run` exits with "failed to register worker" | [Inferred] from v1.4.0 `internal/worker/client.go` (uses the default HTTP client) |
| `on`, CA installed system-wide | TLS succeeds without a client certificate (`ClientAuth: tls.VerifyClientCertIfGiven`, `internal/pki/pki.go:189`); the middleware answers 401 `UNAUTHENTICATED`; v1.4.0 `register` returns "registration returned HTTP status 401" and the process exits | confirmed by code reading of both trees |

So in `on` an old worker **fails closed and changes nothing**: no worker row, no attempt, no job is touched. [Decided: owner OD-48 B] That is the intended end state: `on` requires agents that speak mTLS, and no bridge is built. In addition, the coordinator logs a clear diagnostic line when a client without a certificate calls a worker route in `on` (Section 9, "Old-worker diagnostic").

"Old worker" therefore has two meanings in the test plan [Proposed]: the **v1.4.0** release (no mTLS: `off` only) and the **V3-2 worker** (`origin/main` before V3-3, which speaks mTLS but has no drain awareness: `off` and `on`).

## 6. Identity

### 6.1 Node, worker, process

[Decided: OD-19 (ADR-0022 Section 5), OD-45 A (ADR-0025 Section 6.1)] The node UUID is per machine; the credential is per node; worker IDs are registered under it.

[Decided: owner OD-20 A] V3-3 keeps **one worker identity per process** and allows **several processes per machine**, each with its own `MINICLOUD_WORKER_ID`, all sharing the node certificate and state directory. This needs no code change for identity; it is already what OD-45 A describes.

### 6.2 OD-20

[Decided: owner OD-20 A, 2026-12-16] OD-20 ("How many worker processes one node runs, and whether one agent process hosts several worker identities", `docs/post-v1/OPEN_DECISIONS.md`) is answered: one worker identity per process, several processes per machine allowed. No multi-identity slice exists (the former V3-3f is removed). The options as asked are in Section 15.

### 6.3 Local worker-ID lock (G4)

[Proposed] When the agent uses a state directory (node reporting on, an `https` URL, or the container task enabled), it takes an exclusive, non-blocking lock on `<state dir>/worker-<worker_id>.lock` at startup, before the container startup reaper, and holds it for the life of the process. A second process with the same worker ID on the same machine refuses to start with an error that names the worker ID and the lock file. The lock is advisory (`flock(2)` behind the platform adapter, `internal/platform`; Linux only, as OD-08), released by the kernel when the process dies, so a crash never leaves a stale lock. The worker ID is already validated (`[A-Za-z0-9_-]`, 1 to 128 bytes, `internal/api/handlers.go` func `ValidIdentifier` on the coordinator side), so it is safe in a file name; the agent applies the same check before building the path.

Not a remote guard: two machines with the same worker ID are already separated in `on` by `WORKER_MISMATCH` (ADR-0025 Section 6.3) and in `off` by "latest registration wins" (ADR-0022 Section 4.3). [Decided: those sections]

### 6.4 Slots, attempts and leases

[Decided: ADR-0019 Section 2.1, ADR-0014] A slot is one concurrently running attempt of one worker; each attempt has its own lease, renewed by that worker. Nothing in V3-3 moves a lease between workers or processes. Under OD-20 A this is unchanged.

### 6.5 Placement interplay

[Decided: ADR-0023 Sections 5 and 7.5; ADR-0022 Section 7] Resources are reserved per node and slots per worker; the final memory check runs in the worker that claimed the attempt. Several processes on one node are already correct for placement: admission sums reservations by `attempts.node_id` and `jobs.assigned_node_id` snapshots, not by process. A `DRAINING` worker is excluded by the existing `status = 'HEALTHY'` filters (`internal/storage/postgres/admission.go` and the assignment pass); its running attempts keep their node reservations until they end. [Proposed for the drain part]

## 7. Lifecycle

### 7.1 Start, register, crash, restart

[Decided: code, Section 2.1] Unchanged in V3-3, plus the worker-ID lock (Section 6.3). A crash (SIGKILL, power loss) leaves running attempts to lease expiry (ADR-0014) and containers to the reapers (ADR-0024 Section 7.6); a restart with the same worker ID re-registers and its startup reaper removes its own leftover containers.

### 7.2 Drain (coordinator side)

[Decided: owner OD-49 A (coordinator-side, admin command, `on` only) and OD-50 B (survives re-registration; only `undrain` clears it). The mechanics below are Proposed.]

- **Command.** `mc admin worker drain <worker_id>` calls `POST /v1/admin/workers/{id}/drain`; `mc admin worker undrain <worker_id>` calls `.../undrain`. Scope `admin` (ADR-0025 Section 7.1). 404 `WORKER_NOT_FOUND` for an unknown worker. Idempotent: draining a `DRAINING` worker is 200 and writes no second audit row.
- **Audit.** `worker.drained` and `worker.undrained` in `audit_events` (actor, worker ID, node ID when known), written in the same transaction as the status change (ADR-0025 Section 9.2 pattern).
- **Effect.** `workers.status = 'DRAINING'`. Because the claim, the assignment pass and admission already require `HEALTHY`, the worker gets no new attempt, its open reservations are revoked by the next pass without counting a lapse (ADR-0017 Section 3.4, the `UNHEALTHY` path), and no demand job is placed on it. Renewal, result, and decline do not check worker status (confirmed by code reading: in `internal/storage/postgres` only `RecordPoll`, `ClaimForPoll` and `claimRestTx` in `assignment.go` and `DispatchJob` and `DispatchNextJob` in `repository.go` return `ErrWorkerUnhealthy`; the in-memory repository mirrors them), so running attempts renew and commit normally. Nothing is cancelled.
- **Storage changes.** The heartbeat keeps `DRAINING` (`SET status = CASE WHEN status = 'DRAINING' THEN 'DRAINING' ELSE 'HEALTHY' END`, and the same in memory). The stale-worker reaper is unchanged (it only moves `HEALTHY` to `UNHEALTHY`, `internal/storage/postgres/repository.go:613`), so a drained worker that dies stays `DRAINING`, which keeps it excluded. Re-registration (OD-50 B): `UpsertWorker` keeps `DRAINING` on conflict (`status = CASE WHEN workers.status = 'DRAINING' THEN 'DRAINING' ELSE EXCLUDED.status END` in `internal/storage/postgres/repository.go` func `UpsertWorker`, and the same in memory), so a restart, an upgrade, a heartbeat 404 re-registration or a capability refresh (Section 8a) never clears a drain; only `undrain` does.
- **Poll.** A `DRAINING` worker's poll answers 204 (Section 5.2).
- **Visible end.** The worker is drained when `GET /v1/workers` shows `status: "DRAINING"` and `available_slots == total_slots` (no running attempt; capacity is derived from attempts, ADR-0019). `mc admin worker drain --wait` (optional flag) polls that view until true or until its `--timeout`.
- **No migration.** The status value is already allowed by the CHECK (G3). The audit table exists (migration `000017`). [Decided: code]

### 7.3 Drain (agent side)

[Proposed] A V3-3 agent reads `draining` from the heartbeat response. While true it stops polling (the slot loop waits on a "not draining" signal instead of calling `pollWork`), logs once "worker drained by the coordinator; running attempts continue", and once its running count reaches 0 logs once "worker drained and idle; safe to stop". When `draining` disappears it resumes polling. A v1.4.0 or V3-2 worker keeps polling and gets 204 (Section 5.2); the outcome is the same.

### 7.4 Stop

[Decided: ADR-0019 Section 2.5] SIGINT/SIGTERM keeps today's meaning: cancel running attempts, bounded wait, exit. V3-3 does not change it, so a service manager's stop behaves as before. Graceful stop is drain first, then stop (Section 7.5).

### 7.5 Upgrade with running jobs

[Decided: owner OD-51 A (drain first, no adoption); the procedure is Proposed]

1. `mc admin worker drain <id> --wait` (each process on the machine).
2. Stop the agent (SIGTERM). Nothing is running, so nothing is cancelled and no container exists.
3. Replace `bin/worker`; start it with the same `MINICLOUD_WORKER_ID`.
4. `mc admin worker undrain <id>`. Required: the drain survives the restart (OD-50 B).

If the owner stops without draining, today's behaviour applies: attempts are cancelled, the container stop path (ADR-0024 Section 7.4) removes their containers, and the jobs retry after lease expiry. If the agent is killed, containers are removed by the new process's startup reaper (same worker ID) or by any sibling's deadline reaper. [Decided: ADR-0024 Sections 7.4 and 7.6] V3-3 does not re-adopt a running container across an agent restart [Decided: owner OD-51 A; Section 15 OD-51 B gives the reasons].

## 8. Telemetry and capabilities

[Decided: ADR-0022 Section 18.2 (interval 10 s default, 1 s to 5 min, coordinator-assigned; stale after 3 intervals; stale means unknown, never unhealthy), ADR-0023 Section 3.3 (stale telemetry fails closed for demand placement, OV-7), ADR-0022 Section 4.1 (hardware change limit)]

[Proposed] V3-3 changes none of it:

- What is reported, how often and the bounds stay as decided. No new telemetry field.
- Drain does not affect node reporting: a drained worker keeps its node registration and telemetry, so a node whose only worker is drained still shows fresh telemetry, and an undrain makes it placeable at once.
- With several processes per machine (OD-20 A) each process keeps reporting (G5). The load is N small requests per interval per machine. Deduplication (one reporter per machine via a lock in the state directory) is designed only with a new owner decision on OD-20 or if V3-5 metrics show the load matters.
- Capability refresh without restart (G6) is in V3-3 [Decided: owner OD-47 B]; Section 8a designs it, including the rule for withdrawing a task an attempt is already running.

## 8a. Capability refresh without restart (G6)

[Decided: owner OD-47 B] The agent adds or withdraws `container` while it runs, without a restart. Everything below is [Proposed] unless it cites code.

### 8a.1 What exists, and the hazard in reusing it

[Decided: code, confirmed by code reading]

- `startContainer` (`internal/worker/container.go:42`) runs the self-check once; on success it registers the task in the registry (`internal/worker/container.go:67`) and starts the deadline reaper; on failure the task is never registered. `supportedTasks` (`internal/worker/container.go:106`) advertises `container` exactly when the registry holds it.
- `SelfCheck` runs the startup reaper as item 8 (`internal/executor/container/selfcheck.go:95`), and `ReapStartup` removes **every** managed container labelled with this worker ID (`internal/executor/container/reaper.go:82` and `:98`). At startup nothing of this process runs yet, so that is correct. **Run again while a container attempt runs, it would remove that attempt's container.** So the refresh must not call `SelfCheck` as it stands.
- ADR-0024 Section 8.1, last paragraph: "The worker does not re-register to withdraw `container` when Docker breaks later; it declines instead (Section 8.2)." OD-47 B changes that sentence (AM-7); declines stay as the per-attempt fallback.

### 8a.2 The refresh check

- **What runs.** Items 1 to 7 of ADR-0024 Section 8.1, **without item 8** (the startup reaper). One exception: while this process has never advertised `container`, no container attempt of this process can exist (the coordinator assigns and the claim returns only advertised tasks: `internal/storage/postgres/assignment.go:780` for the own arm, the worker lock and re-check at `internal/storage/postgres/assignment.go:1085`), so the **first passing check of a process that has never advertised** runs the full `SelfCheck`, item 8 included. That keeps today's guarantee that a start removes leftovers of a crashed predecessor when Docker was down at start. Every later check skips item 8. The slice adds a parameter or a sibling function in `internal/executor/container/selfcheck.go`; the startup call is unchanged.
- **Canary left by a crash during a refresh.** The canary carries the worker ID label and no timeout label, so a sibling's deadline reaper or this worker ID's next startup reaper removes it (ADR-0024 Section 8.1 item 8, unchanged).
- **Same-ID safety.** The worker-ID lock (Section 6.3) guarantees no second process of the same worker ID runs a startup reaper against this process's containers; the refresh adds no reaper call that could, except the never-advertised case above.

### 8a.3 Timer and setting

- `MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL`, a Go duration, **default 5 min, allowed 30 s to 1 h** [Proposed; placeholder]. Read and validated only when `MINICLOUD_WORKER_CONTAINER_ENABLED` is true, like the other container settings (`internal/config/config.go:186`); out of range refuses startup with an error that names the setting. Absent means the default, so a v1.4.0 or V3-2 `.env` needs no change. There is no "off" value: a container worker always refreshes.
- Why these numbers: one pass runs `docker version`, `docker info`, `docker image inspect` and one canary create, start, inspect and remove, a few CLI calls a pass (not measured); every 5 min is negligible next to job traffic, and Docker repaired by the owner is picked up within 5 min. 30 s stops a misconfiguration from turning the canary into constant container churn; 1 h bounds how long a repaired machine stays idle.
- The timer uses the agent clock (`a.clock`, as the deadline reaper at `internal/worker/container.go:74`), so unit tests drive it with the fake clock. The first refresh tick fires one interval after the startup check.
- The refresh goroutine runs only when the container task is built (`ContainerTask` returns non-nil: an `https` URL, a node certificate and the setting, `internal/worker/container.go:26`), whether or not the startup check passed. It stops with the run context, and `Run` waits for it like the deadline reaper (`internal/worker/container.go:86`).

### 8a.4 Reporting a change: re-register, no new route

- **State.** The agent keeps one `advertised` boolean (atomic). `supportedTasks` reads it instead of the registry. The container task is put in the registry once, on the first passing check, and **never removed**; the deadline reaper starts on that same first pass and keeps running.
- **Only on change.** After each check the agent computes the new `advertised` value; if it equals the last value the coordinator **accepted**, nothing is sent. No churn.
- **Hysteresis.** Adding needs one passing check; withdrawing needs **two consecutive failing checks** [Proposed; placeholder], so one transient daemon hiccup does not withdraw the task for a whole interval. A single failure is logged at warn level, as today.
- **Route.** On a change the agent calls the existing `register` (`internal/worker/client.go:473`), which posts `POST /v1/workers/register` with the new `supported_tasks` under `a.mu` and already handles the node-ID 400 path. Re-registration is an upsert that replaces `supported_tasks` (`internal/storage/postgres/repository.go:488`) and changes nothing else this worker did not already send: same `id`, `version`, `total_slots`, `node_id`, `checks_resources`. A heartbeat 404 already uses this path, so no new route, field or status code exists (Section 5.2 is unchanged by this section). An additive route (for example `PATCH .../capabilities`) was rejected: it would duplicate the upsert, need its own scope, binding and validation rules, and an old worker gains nothing from it.
- **Failure to report.** If `register` fails (transport error, non-200), the accepted value stays unchanged and the next tick tries again; nothing else changes. A later heartbeat 404 re-registration sends the current value anyway.
- **What the re-registration also does** [Decided: code]: it sets `last_heartbeat_at` and today resets `status` to `HEALTHY` (`internal/storage/postgres/repository.go:478` to `:490`). With the V3-3b `CASE` (Section 7.2) a `DRAINING` worker stays `DRAINING`. Moving `UNHEALTHY` to `HEALTHY` is what the next heartbeat does anyway.

### 8a.5 Withdrawing `container` while a container attempt runs

[Decided: code, confirmed by code reading] Nothing in the coordinator ties a running attempt to the worker's current task list:

- Renewal, result and decline read neither `supported_tasks` nor the worker status (`internal/storage/postgres/leases.go` func `RenewLease`, `internal/storage/postgres/decline.go` func `DeclineAttempt`, `internal/storage/postgres/repository.go:1208` func `CommitAttempt`; grep finds neither column in them).
- Task support is checked only when an attempt is created: `DispatchJob` (`internal/storage/postgres/repository.go:1051`) and the claim (the pass `internal/storage/postgres/assignment.go:448` and `:624`, the fallback scan `:961` and `:992`, the own arm `:780`, and the worker re-check `:1085` under `FOR UPDATE`).
- The claim locks the worker row `FOR UPDATE` (`internal/storage/postgres/assignment.go:1085`), the same row the upsert writes, so a poll and a withdrawing re-registration are serialized: the poll sees either the old list (and may receive one more container attempt) or the new one.

So [Proposed]: after the withdrawal commits, the coordinator assigns and hands out no new `container` attempt to that worker; running attempts are **not** cancelled and finish, fail or time out as today. On the agent the task stays in the registry (Section 8a.4), so the one attempt a racing poll may still deliver executes, or, if Docker is really broken, declines with `container_unavailable` (ADR-0024 Section 8.2) or fails, exactly as today. Removing the task from the registry was rejected: that racing attempt would fail as an unknown task instead of declining.

**One gap, not a safety problem.** An open reservation (`jobs.assigned_worker_id`) of a `container` job for this worker is not revoked by the pass: `assignRevoke` revokes only for a non-`HEALTHY` worker or an expired reservation (`internal/storage/postgres/assignment.go:188` to `:193`; in memory `internal/storage/inmemory_assignment.go:133`). The own arm no longer claims it (`assignment.go:780`), so the job waits until the reservation expires and the lapse is counted. [Proposed] The revoke predicate gains `OR NOT (j.task_type = ANY(w.supported_tasks))`, revoked without counting a lapse, with `assignment_revoked {reason: "task_withdrawn"}` (both repositories). Not unsafe either way, so no new owner question.

### 8a.6 Interactions

| With | Behaviour |
|---|---|
| Drain (OD-49 A, OD-50 B) | the refresh keeps running while drained; a drained worker that regains `container` re-registers and **stays `DRAINING`** (Section 7.2 `UpsertWorker` `CASE`), so it gets no attempt of any task until `undrain`. Slice V3-3c2 therefore depends on V3-3b. |
| Worker-ID lock (Section 6.3) | the refresh runs inside the process that holds the lock; it adds no startup reaper call except the never-advertised first pass (Section 8a.2), which the lock makes safe against a same-ID sibling |
| `off` | no change: the container task is never built without an `https` URL and a node certificate (`internal/worker/container.go:27`, ADR-0025 Section 7.4), so no refresh runs |
| `on` | as designed above; the re-registration uses the node certificate and passes the existing worker binding (`WORKER_MISMATCH`, ADR-0025 Section 6.3) |
| Stop (SIGTERM) | unchanged: the refresh goroutine stops with the context; a check in flight is cut by the context and its canary removed by the deferred `remove` or later by a reaper |

### 8a.7 Old workers are unaffected

- v1.4.0 and V3-2 workers have no refresh; they send one `supported_tasks` list per start (v1.4.0 has no container task at all). Nothing they send changes.
- The only coordinator change is the revoke predicate (Section 8a.5). It fires only when a worker's registered list no longer contains a reserved job's task. For an old worker that needs a restart with a different task list; today that reservation lapses at expiry and counts a lapse; with the change it is revoked at the next pass without one. Reservations are invisible to workers (the claim already filters by task type, `assignment.go:780`), so **no response an old worker receives changes**. [Inferred from the cited code]
- The mixed-fleet test (Section 11) runs unchanged; old workers keep `container` absent from their lists.

### 8a.8 Logs and audit

- Agent: `info` "container task advertised: self-check passed" on an add; `warn` "container task withdrawn: self-check failed twice" with the error on a withdrawal; `warn` per single failed check (existing line, `selfcheck.go:162` wording kept); `warn` "capability change not reported; retried next tick" when `register` fails. Never the docker output beyond the existing error classes.
- Coordinator: the existing "worker registered" info line with `supported_tasks` (`internal/coordinator/service.go:474`) records each change; with "only on change" that is at most one line per change.
- No audit row: worker registration is not an audited event today (ADR-0025 Section 9.1), and a task list change is not an admin action. The pass writes the `assignment_revoked` job event of Section 8a.5.

## 9. Security

[Decided: ADR-0025, ADR-0012] Everything stays inside ADR-0025: with `on`, every agent request uses mTLS with an approved node credential; telemetry stays bound to the certificate's node (SEC-070); a worker ID stays bound to its node (`WORKER_MISMATCH`).

[Proposed]

- **New routes and scope.** `POST /v1/admin/workers/{id}/drain` and `.../undrain`: scope `admin`, registered with `adminRoute` inside the existing `if s.auth != nil` block (`internal/api/server.go:189`), so they exist only with `on` [Decided: owner OD-49 A]. A node certificate cannot call them (ADR-0025 Section 7.3: nodes call no admin route). Audited (Section 7.2).
- **Old-worker diagnostic** [Decided: owner OD-48 B; wording Proposed]. In `on`, when a request to a worker route (`/v1/workers/...`) is refused with 401 because the client presented no certificate, the coordinator logs one `warn` line "worker request without a node certificate (pre-V3-2 worker?)" with the route pattern and the remote address, never a body or header value. It is a log line, not an audit row, and it follows the existing authentication-failure log rule (ADR-0025 Section 9.1: at most one line per cause per interval, with a count), so a flood cannot fill the log. The response stays 401 `UNAUTHENTICATED`, byte-identical to today. Behaviour is unchanged: the old worker is refused.
- **Capability refresh** (Section 8a). It uses the existing registration route and binding; a node can already send any `supported_tasks` list today, so the refresh opens nothing new. The coordinator still sends a `container` job only to a worker that advertises it, and the agent still refuses to run one without the task built (ADR-0025 Section 7.4).
- **Heartbeat field.** `draining` is returned only to the worker's own authenticated node (heartbeat already checks the worker binding, ADR-0025 Section 6.5); it reveals nothing about other workers.
- **Threats.**

| ID | Threat | Mitigation |
|---|---|---|
| N1 | A stolen admin token drains every worker (denial of service) | `admin` scope only, audit rows, token revocation (ADR-0025 Section 5.2); drain cancels nothing, so undrain restores service with no job lost |
| N2 | A compromised node clears its own drain | no node route changes status; only the admin routes write `DRAINING`, and re-registration keeps `DRAINING` [Decided: owner OD-50 B] |
| N3 | A local process starts a second agent with a victim worker ID to reap its containers (G4) | worker-ID lock (Section 6.3); same OS account required anyway (ADR-0025 OD-45 rationale: one OS trust domain per machine) |
| N4 | An old worker in `on` mode | fails closed (Section 5.4) with the diagnostic log line (OD-48 B); test row in Section 11 |
| N5 | A drained worker that is never undrained | visible in `GET /v1/workers`; not a safety problem |
| N6 | A refresh check that reaps the agent's own running containers | the refresh skips the startup reaper (Section 8a.2); `make test-docker` row in Section 11 with a reaper mutant |
| N7 | Docker flapping makes the agent re-register in a loop | only on change, withdrawal after two failures, interval at least 30 s (Section 8a.3, 8a.4): at most one registration per interval |

- Not covered: anything a same-account local process can do to the agent's key or state files (ADR-0025 accepts one OS trust domain per machine).

## 10. Storage

[Proposed] **No migration.** `DRAINING` is allowed by `chk_workers_status` since migration `000001`; `audit_events` exists since `000017`. The owner chose OD-50 B without a reason text or drain timestamp, so none is stored. A later wish for either is migration `000018` (next free number; `000015` is unused and must not be reused [Decided: `docs/PROJECT_STATE.md`]). Capability refresh needs no migration either: `supported_tasks` is already rewritten by every registration.

Lock impact: the drain route updates one `workers` row and inserts one `audit_events` row in one transaction. Lock order stays jobs, workers, attempts, results, job_events (ADR-0022 C6); the drain takes only the `workers` row lock, the same lock a heartbeat takes, so it waits at most for one heartbeat or claim on that worker. The heartbeat and `UpsertWorker` changes are a `CASE` in the same single-row statement, no new lock. The revoke predicate of Section 8a.5 reads `workers` through the existing join in `assignRevoke` without locking it (`FOR UPDATE OF j`), so it adds no lock either.

## 11. Testing plan

All tests below are planned tests (designed, not executed).

| Level | What | Positive control |
|---|---|---|
| Unit (`internal/worker`) | agent stops polling while the heartbeat says `draining` and resumes when it clears (fake clock, httptest coordinator); logs "safe to stop" exactly once when the running count reaches 0 | mutant: ignore the field; the poll counter must keep rising and the test fails |
| Unit (`internal/worker` or `internal/platform`) | second lock on the same worker ID fails, a different ID succeeds, the lock is released after the holder's file descriptor closes | mutant: skip the lock; the duplicate start succeeds and the test fails |
| Unit (`internal/worker`) | a cancelled context during `startNode` returns a nil error and `Run` returns nil (Section 2.3, closes the FLAKY-6 "not checked" item) | mutant: return `ctx.Err()` from `startNode`; the test fails |
| Storage conformance, both repositories (`make test-db`) | drain sets `DRAINING`; heartbeat keeps it; claim and fallback claim refuse; the pass revokes its reservations without a lapse; admission skips it; renew, commit and decline of its running attempt succeed; undrain restores `HEALTHY`; re-registration keeps `DRAINING` (OD-50 B) | the same test against a `HEALTHY` worker claims work (proves the fixture can claim) |
| API (`internal/api`) | drain routes: 403 without `admin`, 404 unknown worker, 200 idempotent with one audit row; absent with `off` (OD-49 A); poll of a drained worker is 204; heartbeat body has `draining` only while drained and is byte-identical otherwise | byte-compare against the V1 heartbeat body for a non-drained worker |
| API (`internal/api`), old-worker diagnostic | `on`: a request to a worker route without a client certificate gets 401 byte-identical to today and logs the diagnostic line once (sampling); a request with a certificate that fails another check does not log it | mutant: log for every 401; the second case fails |
| Unit (`internal/worker`, fake checker) | capability refresh with a fake check function and the fake clock: fail, pass, pass, fail, pass, fail, fail gives exactly two registrations (add, then withdraw after the second consecutive failure); a failing `register` is retried next tick; a racing container attempt after withdrawal still executes (task kept in the registry); the never-advertised first pass asks for the reaper, later passes do not | mutants: re-register every tick (count fails); withdraw on one failure (count fails); remove the task from the registry on withdraw (the racing attempt fails as unknown task); reaper on every pass (the flag assertion fails) |
| Unit (`internal/config`) | `MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL`: absent is 5 min; 29 s and 61 min refuse startup naming the setting; not read when the container task is disabled | mutant: drop the range check; the 29 s case passes and the test fails |
| Storage conformance (`make test-db`), capability refresh | a worker holding a reserved `container` job re-registers without `container`: the next pass revokes it with `task_withdrawn` and no counted lapse; its claim returns no `container` job; its running `container` attempt renews and commits; a `DRAINING` worker that re-registers with `container` stays `DRAINING` | the same worker re-registering with `container` kept claims the job (the fixture can claim) |
| Container (`make test-docker`), capability refresh | through the T1 wrapper, without touching the `mcworker` daemon: the test sets `DockerPath` to a path in its own temp directory. No file there: the startup check fails at item 2 and `container` is not advertised. The test then symlinks that path to the real `docker` binary: the next refresh passes and `container` is advertised (fake coordinator records the registrations). With a `sleep` container attempt running, the test removes the symlink: two refreshes later `container` is withdrawn, the running container is **not** removed, and the attempt commits. Docker itself is available throughout; only the agent's view changes, which is what the refresh reacts to | (a) the run without the symlink step never advertises `container`; (b) a mutant that runs the startup reaper on every refresh removes the running `sleep` container and the attempt fails, proving the test can see the N6 hazard |
| Container (`make test-docker`) | drain a container worker with a running sleep container: the attempt commits, no container is stopped early; then stop: no container left | the same run without drain, stopped mid-run, shows the container removed and the attempt retried |
| Mixed fleet (planned script modelled on `scripts/test-compat.sh`) | see below | see below |

**Mixed-fleet test (the exit criterion).** [Proposed] A script in the style of `scripts/test-compat.sh` (same tag validation, own test database only through `tests/require-own-db.sh`, throwaway worktree under `~/mc-mut-claude`, cleanup on exit):

1. Build `cmd/worker` at tag `v1.4.0` in a throwaway worktree; record `git rev-parse v1.4.0^{commit}`. Build `cmd/coordinator`, `cmd/worker`, `cmd/mc` from the current tree with version stamping (G1), so the two worker binaries report different `version` values.
2. **`off`:** new coordinator on loopback; start the v1.4.0 worker (`old-1`) and the new agent (`new-1`), each with `MINICLOUD_WORKER_SLOTS=2`. Submit 40 `echo` jobs and assert all `SUCCEEDED`, at least one attempt on each worker (both are served), no job with two `SUCCEEDED` attempts. Kill `old-1` with SIGKILL mid-run; assert its attempts are retried and succeed on `new-1`.
3. **`on`:** new coordinator with TLS; enroll and approve one node; start a V3-2 worker (built from `e881a2b` in the throwaway worktree) as `v32-1` and the new agent as `new-2` under the same node certificate; same job assertions as step 2; drain `new-2` with `mc`, assert it takes no new attempt while its running one commits; undrain. Start the v1.4.0 worker against the `on` coordinator with the CA installed only for it (`SSL_CERT_FILE`): assert it exits non-zero, `GET /v1/workers` has no row for it, and the coordinator logged the diagnostic line "worker request without a node certificate (pre-V3-2 worker?)" (owner OD-48 B).
4. **Positive controls:** (a) `go version -m` on the old binary must show `vcs.revision` equal to the tag's commit, and on the new binary the current commit, proving which code each process runs; (b) a run where the coordinator is built with a deliberate compatibility break (the heartbeat answers 400 to an unknown worker version, in the throwaway worktree only) must make step 2 fail, proving the script can see an incompatibility.
5. Not part of `make test-db`; a new `make test-mixed-fleet` target, heavy (takes `~/.minicloud-heavy.lock`, `AGENTS.md` section 5), skipped with exit 0 when `MINICLOUD_TEST_DATABASE_URL` is unset.

## 12. Slicing

[Proposed] Each slice is one build plus one audit, `make gate` green at every merge, default behaviour unchanged (no drain unless an admin calls it; the lock only adds a refusal for a duplicate ID that would already misbehave; the refresh changes the advertised list only when the self-check result changes).

| Slice | Content | Builder | Auditor |
|---|---|---|---|
| V3-3a | version stamping in `make build` (G1); worker-ID lock (Section 6.3, G4); startup-stop test and the G9 log fix | Claude Code | Gemini |
| V3-3b | coordinator drain: storage (both repositories, heartbeat and `UpsertWorker` `CASE`, OD-50 B), poll 204, admin routes (`on` only, OD-49 A), audit events, `mc admin worker drain/undrain [--wait]`; the OD-48 B diagnostic log line. Touches `internal/api/auth_routes_internal_test.go:62-63`, which counts the registered routes: 32 becomes 34 for the two admin routes (audit F-2) | Claude Code | Gemini |
| V3-3c | agent drain awareness (Section 7.3) | Claude Code | Gemini |
| V3-3c2 | capability refresh (Section 8a): refresh check without the reaper, `MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL`, `advertised` state and hysteresis, re-registration on change, revoke predicate `task_withdrawn` (both repositories), the Section 11 rows including the `make test-docker` positive control | Claude Code | Gemini |
| V3-3d | mixed-fleet script and `make test-mixed-fleet` (Section 11), executed with real output | Claude Code | Gemini |
| V3-3e | docs: AM-1 to AM-7, `docs/configuration.md` drain and upgrade runbook and the recheck setting | Gemini | orchestrator review |

The owner answers of 2026-12-16 unblock every slice. Order: V3-3a and V3-3b can run in parallel; V3-3c and V3-3c2 need V3-3b (the heartbeat field and the `UpsertWorker` `CASE` that keeps a refreshed drained worker drained); V3-3d needs V3-3b and V3-3c for its `on` drain step (its `off` half can start earlier); V3-3e last.

### Build record and orchestrator decisions (V3-3e)

- **Merged slices:**
  - **V3-3a** (PR #164 `adfbc60`): version stamping in `make build`, worker-ID lock (`internal/platform/workerlock_linux.go`), startup-stop test, and G9 log fix.
  - **V3-3b** (PR #163 `c7b5e42`): coordinator drain, storage (`SetWorkerDraining`, heartbeat `draining`, `UpsertWorker` `CASE`), poll `204`, admin routes (`on` only), audit events, `mc admin worker drain/undrain [--wait]`, and OD-48 B old-worker diagnostic log.
  - **V3-3c** (PR #165 `6e2f6c2`): agent drain awareness (`internal/worker/`).
  - **V3-3c2** (PR #166 `24cb3e3`): capability refresh without restart (`MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL`), hysteresis, `task_withdrawn` revoke predicate, and `make test-docker` positive control.
  - **V3-3d** (PR #167 `3698389`): `scripts/test-mixed-fleet.sh` and `make test-mixed-fleet` (executed with real output).
- **Orchestrator decisions during the build:**
  - **Builder swap for V3-3a:** Gemini built V3-3a (`reports/gemini/V3-3a.md`) and Claude Code audited it (`reports/claude/V3-3a-audit.md`) instead of the table's initial assignment.
  - **F-2 and F-3 from V3-3a audit (`reports/gemini/V3-3a.md`):** `Agent.usesStateDir` was scoped to `NodeReportingEnabled || https` (so an `http` worker with `ContainerEnabled=true` does not require a state directory), and non-Linux `acquireWorkerLock` (`internal/platform/workerlock_other.go`) returns `ErrWorkerLockUnsupported` so `Agent.Run` logs a `warn` instead of failing startup.
  - **`task_withdrawn` without lapse:** V3-3c2 (`internal/storage/storagetest/drain.go`, PR #166) revokes reserved jobs on capability withdrawal with reason `task_withdrawn` without incrementing the job's lapse counter.
  - **Placeholder numbers kept as `[Proposed; placeholder]`:** `MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL` default `5m`, bounds `30s`–`1h`, and withdrawal after `2` consecutive failures (V3-3c2, PR #166).
  - **Mixed-fleet script (`scripts/test-mixed-fleet.sh`, PR #167, `reports/claude/V3-3d.md`):** uses `sleep` jobs for the SIGKILL and drain/undrain steps (since `echo` finishes too fast to catch running), checks `COMPLETED` attempt state, verifies both workers remain `HEALTHY` 5 s after the 40-job batch (needed for positive control (b)), and uses short coordinator timings (lease 6 s, worker timeout 3 s, heartbeat 500 ms) rather than defaults.

## 13. Consequences

- The roadmap exit criterion becomes a repeatable script with positive controls. [Proposed]
- An upgrade no longer has to cost a retry of every running job. [Proposed]
- A v1.4.0 worker keeps working in `off`; in `on` it fails closed (Section 5.4) and the coordinator says why in one log line. [Decided: ADR-0025 Section 12; owner OD-48 B]
- A Docker repair no longer needs a worker restart; a Docker failure withdraws `container` after two checks instead of only declining job by job. [Decided: owner OD-47 B; mechanics Proposed]
- The `DRAINING` status, unused since V1, gets one defined meaning. [Proposed]
- No new daemon, binary, dependency or migration. One new optional setting, `MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL` (Section 8a.3). [Proposed]

## 14. Proposed amendments (not applied here)

| ID | Target | Change | Slice |
|---|---|---|---|
| AM-1 | `docs/protocol.md` section 6.4 | replace "deploy together as a synchronized release ... not a supported long-term operating mode" with the V3-3 support statement: a v1.4.0 worker is supported against the V3-3 coordinator in `off`; in `on` it is refused, with a diagnostic log line (owner OD-48 B) | V3-3e |
| AM-2 | `docs/post-v1/OPEN_DECISIONS.md` | OD-07: answered by the roadmap V3-3 row ("extend the worker runtime, no second daemon"), recorded in ADR-0026; OD-20: answered A (owner, 2026-12-16); add OD-47 to OD-51 with the owner's answers (Section 15) | V3-3e |
| AM-3 | ADR-0017 Section 3.4 and Q11 | "Q11: no `DRAINING` path in V1" gains "V3-3 defines it (ADR-0026 Section 7.2)" | V3-3b |
| AM-4 | ADR-0025 Section 9.1 | add `worker.drained`, `worker.undrained` to the audit event list | V3-3b |
| AM-5 | `docs/protocol.md` sections 4.2, 4.3 and 9.2 | heartbeat `draining`, poll 204 for a drained worker, the two admin routes | V3-3b |
| AM-6 | `docs/security/test-plan.md` | rows for N1 to N4, N6 and N7 (Section 9) and the mixed-fleet `on` row | V3-3e |
| AM-7 | ADR-0024 Section 8.1, last paragraph | "The worker does not re-register to withdraw `container` when Docker breaks later; it declines instead" becomes: the agent re-runs items 1 to 7 on a timer and re-registers to add or withdraw `container` (ADR-0026 Section 8a); declines (Section 8.2) remain for attempts that reach a broken daemon before the withdrawal | V3-3c2 |

## 15. Owner questions

The owner answered every question below on 2026-12-16. The options are kept as they were asked; the answer follows each recommendation. The ADR's letters are authoritative; each answer is recorded by its meaning.

### OD-20 (existing): How many worker identities one agent process hosts

- **A. One identity per process; several processes per machine.** Example: a machine runs `w-cpu` (`MINICLOUD_WORKER_SLOTS=4`, in-process tasks) and `w-ctr` (`MINICLOUD_WORKER_SLOTS=2`, container task) as two processes with one node certificate. Consequences: no identity code; each process has its own slots, leases, telemetry stream (G5) and logs; a crash takes out only that identity.
- **B. One process hosts several identities.** Example: one `worker` process configured with two pools, each registering its own worker ID. Consequences: one node reporter, one certificate load, one log stream; a new config shape (a list of pools), a new slice, and one crash takes out every identity.
- **C. One identity per machine.** Example: every machine runs exactly one worker with all its slots. Consequences: the simplest model; one worker cannot mix task kinds with different slot counts; a second process on a machine would be refused.

Recommendation: **A**. It is what OD-45 A already describes and what the code does today; B buys deduplication that no measurement asks for yet.

**Owner answer, 2026-12-16: A.** One worker identity per process; several processes per machine allowed. No multi-identity slice (the former V3-3f is removed).

### OD-47: What the agent manages in V3-3 (scope)

- **A. Minimal.** Version stamping, worker-ID lock, coordinator-side drain with agent awareness, mixed-fleet proof (slices V3-3a to V3-3e). Example: an upgrade is drain, stop, replace, start, undrain. Consequences: smallest change; capability refresh, local health and multi-identity stay later.
- **B. A plus capability refresh.** Example: the agent re-runs the container self-check every few minutes and re-registers to add or withdraw `container`. Consequences: Docker repairs no longer need a restart; needs a rule for withdrawing a task with running attempts.
- **C. B plus a local health endpoint.** Example: `GET http://127.0.0.1:<port>/healthz` on the agent for a service manager. Consequences: a new listener on every machine, with its own bind and security rules; overlaps V3-5 metrics.

Recommendation: **A**. Each extra item is a separate design with its own risks and no measured need.

**Owner answer, 2026-12-16: B.** The minimal scope plus capability refresh without restart. Designed in Section 8a, built in slice V3-3c2; a local health endpoint (C) is not in V3-3.

### OD-48: Must `on` mode refuse old workers?

- **A. Yes: `on` requires agents that speak mTLS.** Example: a v1.4.0 worker against an `on` coordinator exits after 401 (or a TLS error) and touches nothing; the mixed-fleet test proves it. Consequences: matches ADR-0025 Section 12 as written; coexistence in `on` means V3-2-era workers with V3-3 agents.
- **B. A, plus a clear message.** Example: the coordinator logs the auth failure of a client that sent no certificate on a worker route as "worker without node certificate (pre-V3-2 worker?)", sampled as ADR-0025 Section 9.1 requires. Consequences: one log class more; no behaviour change.
- **C. A legacy plain-HTTP worker listener on loopback next to `on`.** Example: `MINICLOUD_LEGACY_WORKER_ADDR=127.0.0.1:8081` serves worker routes without credentials. Consequences: reverses ADR-0025 Section 3.3 ("no authentication without TLS"), reopens SEC-004 on that listener, needs its own owner decision and ADR amendment.

Recommendation: **B**. A is already the behaviour; B makes the failure easy to diagnose. C undoes V3-2.

**Owner answer, 2026-12-16: B.** Old workers are refused in `on`, and the coordinator logs the clear diagnostic line (Section 9, "Old-worker diagnostic"; slice V3-3b).

### OD-49: Drain mechanism and where it is available

- **A. Coordinator-side drain, `on` only.** Example: `mc admin worker drain w-ctr` with an admin token. Consequences: audited, admin-scoped, needs no shell on the machine; not available in `off`, so the `off` mixed-fleet run cannot exercise drain.
- **B. Coordinator-side drain in `on` and `off`.** Example: in `off` the drain route exists on the loopback listener without credentials, audited with `actor_kind = 'local'`. Consequences: drain testable in `off` and with v1.4.0 workers; adds an unauthenticated admin-like route in `off`, which today has no admin routes at all (`internal/api/server.go:189`).
- **C. A plus a local signal.** Example: `kill -USR1 <pid>` makes the agent stop polling and exit when idle. Consequences: works without the coordinator; not audited; a second way to reach the same state.

Recommendation: **A**. `off` is the loopback development mode; keeping admin routes out of it keeps the ADR-0025 boundary simple.

**Owner answer, 2026-12-16: A.** Coordinator-side drain through an admin command, `on` only. The `off` mixed-fleet run does not exercise drain.

### OD-50: Does a drain survive the worker's re-registration?

- **A. No: re-registration clears it.** Example: drain, stop, upgrade, start; the new process registers and is `HEALTHY` again with no undrain. Consequences: the upgrade path is one step shorter; a reboot during maintenance puts the worker back into service unannounced.
- **B. Yes: only `undrain` clears it.** Example: a machine drained for maintenance reboots and its worker registers but stays `DRAINING` until the owner runs `undrain`. Consequences: explicit and safe for maintenance; one more step after an upgrade; `UpsertWorker` must keep `DRAINING` on conflict.
- **C. Drain with an expiry.** Example: `mc admin worker drain w1 --for 2h`; after two hours the coordinator clears it. Consequences: needs a stored deadline (migration `000018`) and a sweeper step.

Recommendation: **B**. An admin action should end with an admin action; it matches revocation, which also persists until undone.

**Owner answer, 2026-12-16: B.** A drain survives re-registration; only `undrain` clears it (Section 7.2, `UpsertWorker` keeps `DRAINING`).

### OD-51: Upgrade with running containers

- **A. Drain first; no adoption.** Example: drain, wait until idle, stop, upgrade (Section 7.5); a stop without drain cancels and retries as today. Consequences: no new state; jobs are never lost, only retried when the owner skips the drain.
- **B. Re-adopt running containers after restart.** Example: the new process finds `mc-<attempt_id>` running and resumes renewing its lease. Consequences: the lease token would have to be stored on disk (today it lives only in memory), which makes a token at rest a new secret to protect; the attempt's output stream is lost because the attached `docker start` died with the old process.
- **C. Wait without a bound for running jobs before stopping (SIGTERM becomes drain).** Example: `systemctl stop` waits until every job ends. Consequences: changes today's stop semantics (ADR-0019 Section 2.5); a stop can take up to the longest job `timeout_seconds`.

Recommendation: **A**. B adds a stored secret and a broken output path; C changes a decided behaviour.

**Owner answer, 2026-12-16: A.** Drain first; running containers are not adopted across a restart (Section 7.5).

Drain timeout is part of OD-49 A and OD-51 A: the coordinator never times out a drain (it cancels nothing), and each running attempt is already bounded by its `timeout_seconds` (`AGENTS.md` invariant 4); `mc admin worker drain --wait --timeout` bounds only how long the operator waits. A coordinator-side drain deadline that cancels attempts was not chosen (OD-50 B, OD-51 A); it would need a new owner decision.

## 16. What this ADR could not decide

- Still open, not asked in this ADR: OD-07's formal closure in `docs/post-v1/OPEN_DECISIONS.md` (AM-2, applied by V3-3e).
- The [Proposed; placeholder] numbers: the refresh interval and its bounds (Section 8a.3) and the withdrawal hysteresis of two failures (Section 8a.4); no measurement exists, V3-3c2 records what it observes.
- Whether node reporting per process (G5) costs anything measurable: no measurement exists; V3-5 metrics can show it.
- OD-25 (first non-Linux target): unchanged and still open; the worker-ID lock is Linux-only behind the platform adapter, like the probe (OD-08).
- Whether `off` survives V3-4 (ADR-0025 Section 17); the `off` half of the mixed-fleet test assumes it does.
