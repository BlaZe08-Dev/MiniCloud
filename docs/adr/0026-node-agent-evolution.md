# ADR 0026: Node Agent Evolution (V3-3)

## Status

**Proposed (2026-12-16; design only, not implemented).** Task V3-3-ADR (branch `agent/claude/V3-3-ADR`, based on `origin/main` at `e881a2b`). Builder: Claude Code. Auditor: Gemini.

Design only. No Go code, no migration, no setting and no test ships with this ADR. It changes no other ADR and no other document: every change to an accepted ADR, `docs/protocol.md`, `docs/post-v1/` or `docs/security/` is listed as AM-n (Section 14) and applied by the slice that implements it. The owner questions are OD-20 (existing, still open) and OD-47 to OD-51 (new); none is decided here (Section 15).

Builds on [ADR 0004](0004-version-boundaries-and-compatibility.md) (additive `/v1`), [ADR 0014](0014-lease-model-and-expiry.md) (leases), [ADR 0017](0017-assignment-round-robin.md) (assignment, worker status), [ADR 0018](0018-ai-assisted-workflow-dispatch.md) (D1, D3), [ADR 0019](0019-worker-concurrency-semantics.md) (slots, shutdown), [ADR 0020](0020-round-robin-real-slots.md) (`executes_concurrently`), [ADR 0022](0022-node-capability-model.md) (node identity, reporting), [ADR 0023](0023-resource-aware-placement.md) (placement, telemetry, decline), [ADR 0024](0024-docker-executor.md) (container task, self-check, reapers) and [ADR 0025](0025-authentication-and-transport-security.md) (mTLS, enrollment, OD-45, scopes, audit).

### Labels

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

Two side effects of a stop during startup, both cosmetic [Inferred]: `startContainer` runs between `startNode` and `register` with the cancelled context, so a container-enabled worker logs "container task not advertised" from the failed self-check (`internal/worker/container.go` func `startContainer`) although nothing is wrong (gap G9); and no test covers the `startNode` path (the FLAKY-6 report says so).

### 2.4 Gaps found

| ID | Gap | Evidence | Where handled |
|---|---|---|---|
| G1 | `version` cannot tell a v1.4.0 worker from a current one: `internal/version/version.go:9` defaults to `v1.4.0` and `make build` sets no `-ldflags`, so every unreleased build reports `v1.4.0` | confirmed by code reading (`Makefile` target `build`) | Section 5.3, slice V3-3a |
| G2 | No graceful drain: the only stop is SIGTERM, which cancels running attempts (ADR-0019 Section 2.5); every upgrade or maintenance stop costs a retry of every running job | confirmed by code reading | Section 7 |
| G3 | `DRAINING` exists in the `chk_workers_status` CHECK (`internal/storage/postgres/migrations/000001_initial_schema.sql:66`) and in `internal/domain/state.go:41`, but no code path sets it (ADR-0017 C9, Q11: "no `DRAINING` path in V1"); the heartbeat sets `status = 'HEALTHY'` unconditionally (`internal/storage/postgres/repository.go:511`) and would undo it | confirmed by code reading | Section 7.2 |
| G4 | No local guard against two processes on one machine using the same worker ID. With the container task, the second process's startup reaper removes every managed container labelled with that worker ID (ADR-0024 Section 7.6 item 1; `internal/executor/container/reaper.go:82`), which includes the first process's running containers | confirmed by code reading; the consequence is [Inferred] | Section 6.3, slice V3-3a |
| G5 | Several processes on one machine each run their own node reporting: N node registrations and N telemetry streams for one node, each with its own `session_id`; the storage accepts a different session as newer (`internal/storage/postgres/nodes.go:212`), so the streams interleave and every one is accepted | confirmed by code reading | Section 8 (accepted in V3-3 under OD-20 A) |
| G6 | Capabilities are fixed at start: `container` is advertised only after the start-time self-check; Docker that becomes usable later needs a restart, Docker that breaks later is handled by declines (ADR-0024 Section 8.1, last paragraph) | [Decided: ADR-0024 Section 8.1] | Section 8, later |
| G7 | An old (v1.4.0) worker cannot work against an `on` coordinator at all (Section 5.4) | confirmed by code reading | Section 5.4, OD-48 |
| G8 | `docs/protocol.md` section 6.4 says coordinator and worker "deploy together as a synchronized release. Running mixed versions across release boundaries is not a supported long-term operating mode", which contradicts the V3-3 exit criterion | [Decided: `docs/protocol.md` section 6.4; roadmap V3-3 row] | AM-1 |
| G9 | A stop during startup logs a misleading container self-check warning (Section 2.3) | [Inferred] | slice V3-3a |
| G10 | `docs/post-v1/OPEN_DECISIONS.md` still lists OD-07 as open, although the roadmap row decides its direction ("extend the worker runtime, no second daemon") | [Decided: both texts] | AM-2 |
| G11 | No local health or status surface: the only view of a worker's state is its logs and `GET /v1/workers` | confirmed by code reading | Section 3.2, later |

## 3. What "Node Agent" means

### 3.1 Definition

[Proposed] The **Node Agent** is the `cmd/worker` program, evolved. It is not a new binary or process. A machine runs one or more agent processes (Section 6, OD-20); each process holds exactly one worker identity in V3-3. "Agent" names the responsibilities below, not a new component.

### 3.2 Responsibilities: today, V3-3, later

`docs/post-v1/NODE_CAPABILITIES.md` section "Node Agent responsibility" lists the intended responsibilities [Decided: that document, design direction]. Their placement:

| Responsibility | Today | V3-3 | Later |
|---|---|---|---|
| Stable node identity, secure enrollment | done (ADR-0022, ADR-0025) | unchanged | |
| Capability discovery and periodic reporting | hardware at registration, telemetry on a timer (ADR-0022) | unchanged; version stamping so `version` is meaningful (G1) | capability refresh without restart (G6): V3-4 or V4-3 |
| Installed CLI adapter discovery, tool readiness | none | none | V4-3 (`node_tools`, ADR-0022 Section 3.5) |
| Receiving authenticated assignments | done (poll, mTLS) | unchanged | |
| Launching and supervising registered executors | in-process tasks and `container` (ADR-0024) | unchanged | AI CLI adapters: V4-2 (D2) |
| Enforcing local concurrency and resource limits | slots (ADR-0019), final memory check (ADR-0023) | unchanged; local worker-ID lock (G4) | per-tool limits: V4 |
| Drain / maintenance mode | none (G2, G3) | **coordinator-side drain** with agent awareness (Section 7) | local signal-driven drain (OD-49 C) |
| Several worker slots or identities per agent process | one identity per process | **depends on OD-20**; recommendation: unchanged | OD-20 B if a need is shown |
| Machine-level telemetry once per machine | once per process (G5) | unchanged under OD-20 A | with OD-20 B or C |
| Self-update | none | **none**: the owner replaces the binary; Section 7.5 is the procedure | not planned |
| Local health endpoint | none (G11) | none | V3-5 (metrics) |
| Collecting artifacts, patches | none | none | V4-1, V4-6 |

The V3-3 scope itself is the owner's (OD-47). The table shows the recommended scope (OD-47 A).

## 4. No second daemon

[Decided: roadmap V3-3 row "no second daemon"; ADR-0018 Context item 6 "Extend the worker-side runtime into a Node Agent"]

[Proposed]

- The agent is `cmd/worker`, built by the existing `make build` target into `bin/worker`. No new `cmd/` directory, no new service unit, no supervisor process.
- Every existing setting keeps its name, default and meaning (`internal/config/config.go` type `WorkerConfig`). A worker `.env` from v1.4.0 starts the V3-3 agent with today's behaviour. New settings, if any slice needs one, are optional and absent means today's behaviour.
- `worker enroll` stays a subcommand of the same binary (`cmd/worker/main.go` func `runEnroll`).
- One process, one worker identity, one `Agent` value (`internal/worker/client.go` func `NewAgent`), unless the owner chooses OD-20 B.

## 5. Protocol compatibility

### 5.1 Rule

[Decided: ADR-0004, `docs/protocol.md` section 5.1, `AGENTS.md` section 1 "Compatibility"] Changes within `/v1` are additive only. A v1.4.0 worker must keep working against the V3-3 coordinator in `off` mode with no change to it.

### 5.2 What V3-3 adds to `/v1`

[Proposed] All additive; no field removed, no status code changed for any request a v1.4.0 worker sends, except the one row marked below.

| Change | Old worker sees | New agent does |
|---|---|---|
| `POST /v1/admin/workers/{id}/drain`, `POST /v1/admin/workers/{id}/undrain` (new routes, `on` only unless OD-49 B) | nothing (it never calls them) | nothing (admin routes are for `mc`) |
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

So in `on` an old worker **fails closed and changes nothing**: no worker row, no attempt, no job is touched. Whether that is the intended end state (`on` requires agents that speak mTLS) or must be bridged is OD-48. A bridge cannot be a plain-HTTP side door without reversing ADR-0025 Section 3.3 (Section 15, OD-48 C).

"Old worker" therefore has two meanings in the test plan [Proposed]: the **v1.4.0** release (no mTLS: `off` only) and the **V3-2 worker** (`origin/main` before V3-3, which speaks mTLS but has no drain awareness: `off` and `on`).

## 6. Identity

### 6.1 Node, worker, process

[Decided: OD-19 (ADR-0022 Section 5), OD-45 A (ADR-0025 Section 6.1)] The node UUID is per machine; the credential is per node; worker IDs are registered under it.

[Proposed, under the recommended OD-20 A] V3-3 keeps **one worker identity per process** and allows **several processes per machine**, each with its own `MINICLOUD_WORKER_ID`, all sharing the node certificate and state directory. This needs no code change for identity; it is already what OD-45 A describes.

### 6.2 OD-20

[Decided: `docs/post-v1/OPEN_DECISIONS.md`] OD-20 ("How many worker processes one node runs, and whether one agent process hosts several worker identities") is still open. It is restated with options in Section 15. This ADR's design works under OD-20 A without change; OD-20 B or C would add a slice (Section 12).

### 6.3 Local worker-ID lock (G4)

[Proposed] When the agent uses a state directory (node reporting on, an `https` URL, or the container task enabled), it takes an exclusive, non-blocking lock on `<state dir>/worker-<worker_id>.lock` at startup, before the container startup reaper, and holds it for the life of the process. A second process with the same worker ID on the same machine refuses to start with an error that names the worker ID and the lock file. The lock is advisory (`flock(2)` behind the platform adapter, `internal/platform`; Linux only, as OD-08), released by the kernel when the process dies, so a crash never leaves a stale lock. The worker ID is already validated (`[A-Za-z0-9_-]`, 1 to 128 bytes, `internal/api/handlers.go` func `ValidIdentifier` on the coordinator side), so it is safe in a file name; the agent applies the same check before building the path.

Not a remote guard: two machines with the same worker ID are already separated in `on` by `WORKER_MISMATCH` (ADR-0025 Section 6.3) and in `off` by "latest registration wins" (ADR-0022 Section 4.3). [Decided: those sections]

### 6.4 Slots, attempts and leases

[Decided: ADR-0019 Section 2.1, ADR-0014] A slot is one concurrently running attempt of one worker; each attempt has its own lease, renewed by that worker. Nothing in V3-3 moves a lease between workers or processes. Under OD-20 A this is unchanged. Under OD-20 B each hosted worker identity keeps its own slot pool, attempts and leases (the `Agent` value per identity), so ADR-0014 is unchanged too [Proposed].

### 6.5 Placement interplay

[Decided: ADR-0023 Sections 5 and 7.5; ADR-0022 Section 7] Resources are reserved per node and slots per worker; the final memory check runs in the worker that claimed the attempt. Several processes on one node are already correct for placement: admission sums reservations by `attempts.node_id` and `jobs.assigned_node_id` snapshots, not by process. A `DRAINING` worker is excluded by the existing `status = 'HEALTHY'` filters (`internal/storage/postgres/admission.go` and the assignment pass); its running attempts keep their node reservations until they end. [Proposed for the drain part]

## 7. Lifecycle

### 7.1 Start, register, crash, restart

[Decided: code, Section 2.1] Unchanged in V3-3, plus the worker-ID lock (Section 6.3). A crash (SIGKILL, power loss) leaves running attempts to lease expiry (ADR-0014) and containers to the reapers (ADR-0024 Section 7.6); a restart with the same worker ID re-registers and its startup reaper removes its own leftover containers.

### 7.2 Drain (coordinator side)

[Proposed; the semantics are OD-49 and OD-50]

- **Command.** `mc admin worker drain <worker_id>` calls `POST /v1/admin/workers/{id}/drain`; `mc admin worker undrain <worker_id>` calls `.../undrain`. Scope `admin` (ADR-0025 Section 7.1). 404 `WORKER_NOT_FOUND` for an unknown worker. Idempotent: draining a `DRAINING` worker is 200 and writes no second audit row.
- **Audit.** `worker.drained` and `worker.undrained` in `audit_events` (actor, worker ID, node ID when known), written in the same transaction as the status change (ADR-0025 Section 9.2 pattern).
- **Effect.** `workers.status = 'DRAINING'`. Because the claim, the assignment pass and admission already require `HEALTHY`, the worker gets no new attempt, its open reservations are revoked by the next pass without counting a lapse (ADR-0017 Section 3.4, the `UNHEALTHY` path), and no demand job is placed on it. Renewal, result, and decline do not check worker status (confirmed by code reading: in `internal/storage/postgres` only `RecordPoll`, `ClaimForPoll` and `claimRestTx` in `assignment.go` and `DispatchJob` and `DispatchNextJob` in `repository.go` return `ErrWorkerUnhealthy`; the in-memory repository mirrors them), so running attempts renew and commit normally. Nothing is cancelled.
- **Storage changes.** The heartbeat keeps `DRAINING` (`SET status = CASE WHEN status = 'DRAINING' THEN 'DRAINING' ELSE 'HEALTHY' END`, and the same in memory). The stale-worker reaper is unchanged (it only moves `HEALTHY` to `UNHEALTHY`, `internal/storage/postgres/repository.go:613`), so a drained worker that dies stays `DRAINING`, which keeps it excluded. Re-registration: OD-50.
- **Poll.** A `DRAINING` worker's poll answers 204 (Section 5.2).
- **Visible end.** The worker is drained when `GET /v1/workers` shows `status: "DRAINING"` and `available_slots == total_slots` (no running attempt; capacity is derived from attempts, ADR-0019). `mc admin worker drain --wait` (optional flag) polls that view until true or until its `--timeout`.
- **No migration.** The status value is already allowed by the CHECK (G3). The audit table exists (migration `000017`). [Decided: code]

### 7.3 Drain (agent side)

[Proposed] A V3-3 agent reads `draining` from the heartbeat response. While true it stops polling (the slot loop waits on a "not draining" signal instead of calling `pollWork`), logs once "worker drained by the coordinator; running attempts continue", and once its running count reaches 0 logs once "worker drained and idle; safe to stop". When `draining` disappears it resumes polling. A v1.4.0 or V3-2 worker keeps polling and gets 204 (Section 5.2); the outcome is the same.

### 7.4 Stop

[Decided: ADR-0019 Section 2.5] SIGINT/SIGTERM keeps today's meaning: cancel running attempts, bounded wait, exit. V3-3 does not change it, so a service manager's stop behaves as before. Graceful stop is drain first, then stop (Section 7.5).

### 7.5 Upgrade with running jobs

[Proposed; the choice is OD-51]

1. `mc admin worker drain <id> --wait` (each process on the machine).
2. Stop the agent (SIGTERM). Nothing is running, so nothing is cancelled and no container exists.
3. Replace `bin/worker`; start it with the same `MINICLOUD_WORKER_ID`.
4. `mc admin worker undrain <id>` (or automatic, OD-50 A).

If the owner stops without draining, today's behaviour applies: attempts are cancelled, the container stop path (ADR-0024 Section 7.4) removes their containers, and the jobs retry after lease expiry. If the agent is killed, containers are removed by the new process's startup reaper (same worker ID) or by any sibling's deadline reaper. [Decided: ADR-0024 Sections 7.4 and 7.6] V3-3 does not re-adopt a running container across an agent restart (OD-51 B explains why).

## 8. Telemetry and capabilities

[Decided: ADR-0022 Section 18.2 (interval 10 s default, 1 s to 5 min, coordinator-assigned; stale after 3 intervals; stale means unknown, never unhealthy), ADR-0023 Section 3.3 (stale telemetry fails closed for demand placement, OV-7), ADR-0022 Section 4.1 (hardware change limit)]

[Proposed] V3-3 changes none of it:

- What is reported, how often and the bounds stay as decided. No new telemetry field.
- Drain does not affect node reporting: a drained worker keeps its node registration and telemetry, so a node whose only worker is drained still shows fresh telemetry, and an undrain makes it placeable at once.
- With several processes per machine (OD-20 A) each process keeps reporting (G5). The load is N small requests per interval per machine. Deduplication (one reporter per machine via a lock in the state directory) is designed only if the owner chooses OD-20 B or C, or if V3-5 metrics show the load matters.
- Capability refresh without restart (G6) is later (V3-4 or V4-3), because it needs a re-registration rule for withdrawing a task an attempt is already running.

## 9. Security

[Decided: ADR-0025, ADR-0012] Everything stays inside ADR-0025: with `on`, every agent request uses mTLS with an approved node credential; telemetry stays bound to the certificate's node (SEC-070); a worker ID stays bound to its node (`WORKER_MISMATCH`).

[Proposed]

- **New routes and scope.** `POST /v1/admin/workers/{id}/drain` and `.../undrain`: scope `admin`, registered with `adminRoute` inside the existing `if s.auth != nil` block (`internal/api/server.go:189`), so they exist only with `on` (unless OD-49 B). A node certificate cannot call them (ADR-0025 Section 7.3: nodes call no admin route). Audited (Section 7.2).
- **Heartbeat field.** `draining` is returned only to the worker's own authenticated node (heartbeat already checks the worker binding, ADR-0025 Section 6.5); it reveals nothing about other workers.
- **Threats.**

| ID | Threat | Mitigation |
|---|---|---|
| N1 | A stolen admin token drains every worker (denial of service) | `admin` scope only, audit rows, token revocation (ADR-0025 Section 5.2); drain cancels nothing, so undrain restores service with no job lost |
| N2 | A compromised node clears its own drain | no node route changes status; only the admin routes write `DRAINING`, and re-registration behaviour is fixed by OD-50 |
| N3 | A local process starts a second agent with a victim worker ID to reap its containers (G4) | worker-ID lock (Section 6.3); same OS account required anyway (ADR-0025 OD-45 rationale: one OS trust domain per machine) |
| N4 | An old worker in `on` mode | fails closed (Section 5.4); test row in Section 11 |
| N5 | A drained worker that is never undrained | visible in `GET /v1/workers`; not a safety problem |

- Not covered: anything a same-account local process can do to the agent's key or state files (ADR-0025 accepts one OS trust domain per machine).

## 10. Storage

[Proposed] **No migration.** `DRAINING` is allowed by `chk_workers_status` since migration `000001`; `audit_events` exists since `000017`. If the owner chooses OD-50 B together with a reason text or a drain timestamp to show, that is migration `000018` (next free number; `000015` is unused and must not be reused [Decided: `docs/PROJECT_STATE.md`]).

Lock impact: the drain route updates one `workers` row and inserts one `audit_events` row in one transaction. Lock order stays jobs, workers, attempts, results, job_events (ADR-0022 C6); the drain takes only the `workers` row lock, the same lock a heartbeat takes, so it waits at most for one heartbeat or claim on that worker. The heartbeat change is a `CASE` in the same single-row `UPDATE`, no new lock.

## 11. Testing plan

All tests below are planned tests (designed, not executed).

| Level | What | Positive control |
|---|---|---|
| Unit (`internal/worker`) | agent stops polling while the heartbeat says `draining` and resumes when it clears (fake clock, httptest coordinator); logs "safe to stop" exactly once when the running count reaches 0 | mutant: ignore the field; the poll counter must keep rising and the test fails |
| Unit (`internal/worker` or `internal/platform`) | second lock on the same worker ID fails, a different ID succeeds, the lock is released after the holder's file descriptor closes | mutant: skip the lock; the duplicate start succeeds and the test fails |
| Unit (`internal/worker`) | a cancelled context during `startNode` returns a nil error and `Run` returns nil (Section 2.3, closes the FLAKY-6 "not checked" item) | mutant: return `ctx.Err()` from `startNode`; the test fails |
| Storage conformance, both repositories (`make test-db`) | drain sets `DRAINING`; heartbeat keeps it; claim and fallback claim refuse; the pass revokes its reservations without a lapse; admission skips it; renew, commit and decline of its running attempt succeed; undrain restores `HEALTHY`; OD-50 rule for re-registration | the same test against a `HEALTHY` worker claims work (proves the fixture can claim) |
| API (`internal/api`) | drain routes: 403 without `admin`, 404 unknown worker, 200 idempotent with one audit row; absent with `off` (unless OD-49 B); poll of a drained worker is 204; heartbeat body has `draining` only while drained and is byte-identical otherwise | byte-compare against the V1 heartbeat body for a non-drained worker |
| Container (`make test-docker`) | drain a container worker with a running sleep container: the attempt commits, no container is stopped early; then stop: no container left | the same run without drain, stopped mid-run, shows the container removed and the attempt retried |
| Mixed fleet (planned script modelled on `scripts/test-compat.sh`) | see below | see below |

**Mixed-fleet test (the exit criterion).** [Proposed] A script in the style of `scripts/test-compat.sh` (same tag validation, own test database only through `tests/require-own-db.sh`, throwaway worktree under `~/mc-mut-claude`, cleanup on exit):

1. Build `cmd/worker` at tag `v1.4.0` in a throwaway worktree; record `git rev-parse v1.4.0^{commit}`. Build `cmd/coordinator`, `cmd/worker`, `cmd/mc` from the current tree with version stamping (G1), so the two worker binaries report different `version` values.
2. **`off`:** new coordinator on loopback; start the v1.4.0 worker (`old-1`) and the new agent (`new-1`), each with `MINICLOUD_WORKER_SLOTS=2`. Submit 40 `echo` jobs and assert all `SUCCEEDED`, at least one attempt on each worker (both are served), no job with two `SUCCEEDED` attempts. Kill `old-1` with SIGKILL mid-run; assert its attempts are retried and succeed on `new-1`.
3. **`on`:** new coordinator with TLS; enroll and approve one node; start a V3-2 worker (built from `e881a2b` in the throwaway worktree) as `v32-1` and the new agent as `new-2` under the same node certificate; same job assertions as step 2; drain `new-2` with `mc`, assert it takes no new attempt while its running one commits; undrain. Start the v1.4.0 worker against the `on` coordinator with the CA installed only for it (`SSL_CERT_FILE`): assert it exits non-zero, `GET /v1/workers` has no row for it, and the coordinator logged one `UNAUTHENTICATED` (OD-48 A behaviour; the expected result changes with the owner's answer).
4. **Positive controls:** (a) `go version -m` on the old binary must show `vcs.revision` equal to the tag's commit, and on the new binary the current commit, proving which code each process runs; (b) a run where the coordinator is built with a deliberate compatibility break (the heartbeat answers 400 to an unknown worker version, in the throwaway worktree only) must make step 2 fail, proving the script can see an incompatibility.
5. Not part of `make test-db`; a new `make test-mixed-fleet` target, heavy (takes `~/.minicloud-heavy.lock`, `AGENTS.md` section 5), skipped with exit 0 when `MINICLOUD_TEST_DATABASE_URL` is unset.

## 12. Slicing

[Proposed] Each slice is one build plus one audit, `make gate` green at every merge, default behaviour unchanged (no drain unless an admin calls it; the lock only adds a refusal for a duplicate ID that would already misbehave).

| Slice | Content | Builder | Auditor |
|---|---|---|---|
| V3-3a | version stamping in `make build` (G1); worker-ID lock (Section 6.3, G4); startup-stop test and the G9 log fix | Claude Code | Gemini |
| V3-3b | coordinator drain: storage (both repositories, heartbeat `CASE`, OD-50 rule), poll 204, admin routes, audit events, `mc admin worker drain/undrain [--wait]` | Claude Code | Gemini |
| V3-3c | agent drain awareness (Section 7.3) | Claude Code | Gemini |
| V3-3d | mixed-fleet script and `make test-mixed-fleet` (Section 11), executed with real output | Claude Code | Gemini |
| V3-3e | docs: AM-1 to AM-6, `docs/configuration.md` drain and upgrade runbook | Gemini | orchestrator review |
| V3-3f (only with OD-20 B) | several worker identities per agent process, per-machine node reporter | Claude Code | Gemini |

V3-3b depends on the owner's answers to OD-49 and OD-50; V3-3a and V3-3d (the `off` half) can start before them.

## 13. Consequences

- The roadmap exit criterion becomes a repeatable script with positive controls. [Proposed]
- An upgrade no longer has to cost a retry of every running job. [Proposed]
- A v1.4.0 worker keeps working in `off`; in `on` it fails closed (Section 5.4) unless the owner chooses otherwise (OD-48). [Decided for the facts: ADR-0025 Section 12; the outcome depends on OD-48]
- The `DRAINING` status, unused since V1, gets one defined meaning. [Proposed]
- No new daemon, binary, dependency, migration or setting is required by the recommended options. [Proposed]

## 14. Proposed amendments (not applied here)

| ID | Target | Change | Slice |
|---|---|---|---|
| AM-1 | `docs/protocol.md` section 6.4 | replace "deploy together as a synchronized release ... not a supported long-term operating mode" with the V3-3 support statement: a v1.4.0 worker is supported against the V3-3 coordinator in `off`; in `on` per OD-48 | V3-3e |
| AM-2 | `docs/post-v1/OPEN_DECISIONS.md` | OD-07: answered by the roadmap V3-3 row ("extend the worker runtime, no second daemon"), recorded in ADR-0026; OD-20: the owner's answer; add OD-47 to OD-51 | after acceptance |
| AM-3 | ADR-0017 Section 3.4 and Q11 | "Q11: no `DRAINING` path in V1" gains "V3-3 defines it (ADR-0026 Section 7.2)" | V3-3b |
| AM-4 | ADR-0025 Section 9.1 | add `worker.drained`, `worker.undrained` to the audit event list | V3-3b |
| AM-5 | `docs/protocol.md` sections 4.2, 4.3 and 9.2 | heartbeat `draining`, poll 204 for a drained worker, the two admin routes | V3-3b |
| AM-6 | `docs/security/test-plan.md` | rows for N1 to N4 (Section 9) and the mixed-fleet `on` row | V3-3e |

## 15. Owner questions

None of these is decided here.

### OD-20 (existing): How many worker identities one agent process hosts

- **A. One identity per process; several processes per machine.** Example: a machine runs `w-cpu` (`MINICLOUD_WORKER_SLOTS=4`, in-process tasks) and `w-ctr` (`MINICLOUD_WORKER_SLOTS=2`, container task) as two processes with one node certificate. Consequences: no identity code; each process has its own slots, leases, telemetry stream (G5) and logs; a crash takes out only that identity.
- **B. One process hosts several identities.** Example: one `worker` process configured with two pools, each registering its own worker ID. Consequences: one node reporter, one certificate load, one log stream; a new config shape (a list of pools), a new slice (V3-3f), and one crash takes out every identity.
- **C. One identity per machine.** Example: every machine runs exactly one worker with all its slots. Consequences: the simplest model; one worker cannot mix task kinds with different slot counts; a second process on a machine would be refused.

Recommendation: **A**. It is what OD-45 A already describes and what the code does today; B buys deduplication that no measurement asks for yet.

### OD-47: What the agent manages in V3-3 (scope)

- **A. Minimal.** Version stamping, worker-ID lock, coordinator-side drain with agent awareness, mixed-fleet proof (slices V3-3a to V3-3e). Example: an upgrade is drain, stop, replace, start, undrain. Consequences: smallest change; capability refresh, local health and multi-identity stay later.
- **B. A plus capability refresh.** Example: the agent re-runs the container self-check every few minutes and re-registers to add or withdraw `container`. Consequences: Docker repairs no longer need a restart; needs a rule for withdrawing a task with running attempts.
- **C. B plus a local health endpoint.** Example: `GET http://127.0.0.1:<port>/healthz` on the agent for a service manager. Consequences: a new listener on every machine, with its own bind and security rules; overlaps V3-5 metrics.

Recommendation: **A**. Each extra item is a separate design with its own risks and no measured need.

### OD-48: Must `on` mode refuse old workers?

- **A. Yes: `on` requires agents that speak mTLS.** Example: a v1.4.0 worker against an `on` coordinator exits after 401 (or a TLS error) and touches nothing; the mixed-fleet test proves it. Consequences: matches ADR-0025 Section 12 as written; coexistence in `on` means V3-2-era workers with V3-3 agents.
- **B. A, plus a clear message.** Example: the coordinator logs the auth failure of a client that sent no certificate on a worker route as "worker without node certificate (pre-V3-2 worker?)", sampled as ADR-0025 Section 9.1 requires. Consequences: one log class more; no behaviour change.
- **C. A legacy plain-HTTP worker listener on loopback next to `on`.** Example: `MINICLOUD_LEGACY_WORKER_ADDR=127.0.0.1:8081` serves worker routes without credentials. Consequences: reverses ADR-0025 Section 3.3 ("no authentication without TLS"), reopens SEC-004 on that listener, needs its own owner decision and ADR amendment.

Recommendation: **B**. A is already the behaviour; B makes the failure easy to diagnose. C undoes V3-2.

### OD-49: Drain mechanism and where it is available

- **A. Coordinator-side drain, `on` only.** Example: `mc admin worker drain w-ctr` with an admin token. Consequences: audited, admin-scoped, needs no shell on the machine; not available in `off`, so the `off` mixed-fleet run cannot exercise drain.
- **B. Coordinator-side drain in `on` and `off`.** Example: in `off` the drain route exists on the loopback listener without credentials, audited with `actor_kind = 'local'`. Consequences: drain testable in `off` and with v1.4.0 workers; adds an unauthenticated admin-like route in `off`, which today has no admin routes at all (`internal/api/server.go:189`).
- **C. A plus a local signal.** Example: `kill -USR1 <pid>` makes the agent stop polling and exit when idle. Consequences: works without the coordinator; not audited; a second way to reach the same state.

Recommendation: **A**. `off` is the loopback development mode; keeping admin routes out of it keeps the ADR-0025 boundary simple.

### OD-50: Does a drain survive the worker's re-registration?

- **A. No: re-registration clears it.** Example: drain, stop, upgrade, start; the new process registers and is `HEALTHY` again with no undrain. Consequences: the upgrade path is one step shorter; a reboot during maintenance puts the worker back into service unannounced.
- **B. Yes: only `undrain` clears it.** Example: a machine drained for maintenance reboots and its worker registers but stays `DRAINING` until the owner runs `undrain`. Consequences: explicit and safe for maintenance; one more step after an upgrade; `UpsertWorker` must keep `DRAINING` on conflict.
- **C. Drain with an expiry.** Example: `mc admin worker drain w1 --for 2h`; after two hours the coordinator clears it. Consequences: needs a stored deadline (migration `000018`) and a sweeper step.

Recommendation: **B**. An admin action should end with an admin action; it matches revocation, which also persists until undone.

### OD-51: Upgrade with running containers

- **A. Drain first; no adoption.** Example: drain, wait until idle, stop, upgrade (Section 7.5); a stop without drain cancels and retries as today. Consequences: no new state; jobs are never lost, only retried when the owner skips the drain.
- **B. Re-adopt running containers after restart.** Example: the new process finds `mc-<attempt_id>` running and resumes renewing its lease. Consequences: the lease token would have to be stored on disk (today it lives only in memory), which makes a token at rest a new secret to protect; the attempt's output stream is lost because the attached `docker start` died with the old process.
- **C. Wait without a bound for running jobs before stopping (SIGTERM becomes drain).** Example: `systemctl stop` waits until every job ends. Consequences: changes today's stop semantics (ADR-0019 Section 2.5); a stop can take up to the longest job `timeout_seconds`.

Recommendation: **A**. B adds a stored secret and a broken output path; C changes a decided behaviour.

Drain timeout is part of OD-49 A and OD-51 A: the coordinator never times out a drain (it cancels nothing), and each running attempt is already bounded by its `timeout_seconds` (`AGENTS.md` invariant 4); `mc admin worker drain --wait --timeout` bounds only how long the operator waits. If the owner wants the coordinator to cancel attempts at a drain deadline, that is OD-50 C plus a cancel step and changes this answer.

## 16. What this ADR could not decide

- The owner questions in Section 15.
- Whether node reporting per process (G5) costs anything measurable: no measurement exists; V3-5 metrics can show it.
- OD-25 (first non-Linux target): unchanged and still open; the worker-ID lock is Linux-only behind the platform adapter, like the probe (OD-08).
- Whether `off` survives V3-4 (ADR-0025 Section 17); the `off` half of the mixed-fleet test assumes it does.
