# ADR 0004: Version Boundaries (V1/V2/V3) and Compatibility Policy

## Status
Accepted by project owner (2026-10-20).

## Context
MiniCloud began with a monolithic 9-phase roadmap (Phases 0–8). As the platform progresses, we need explicit milestone grouping and version boundaries to prevent scope creep, maintain backwards compatibility, and establish clear criteria for stability, experimentation, and production hardening.

Furthermore, we need a formal compatibility policy governing API changes, storage migrations, and architectural invariants across releases.

## Decision

### 1. Version Boundaries (V1 / V2 / V3)
We partition project development into three distinct major platform releases built incrementally on the same codebase:

- **MiniCloud V1 — Core Distributed Execution & Reliability (Phases 0–4):**
  - **Phase 0:** Requirements, formal FSM, protocol, and failure model specifications.
  - **Phase 1:** In-memory local core coordinator, worker protocol, CLI, and allowlisted task execution.
  - **Phase 2:** Independent worker processes, heartbeats, worker failure detection loop, and attempt tracking.
  - **Phase 3:** PostgreSQL durable persistence, forward-only migrations, and coordinator restart recovery.
  - **Phase 4:** Leases, bounded retries, stale-attempt rejection, and automated failure-recovery fault testing.
  - *Dispatch Baseline:* Pull-based dispatch with PostgreSQL storage baseline.

- **MiniCloud V2 — Scheduling Research & Transport Evaluation (Phase 6 + Redis Evaluation):**
  - Resource-aware scheduling policies compared empirically against the round-robin baseline.
  - Repeatable workload generator and benchmark suite.
  - Evaluation of Redis Streams as a dispatch transport against the PostgreSQL pull baseline (see [ADR 0006](0006-redis-streams-dispatch-evaluation-in-v2.md)).
  - Fault-injection testing harness under heavy load.

- **MiniCloud V3 — Execution Isolation, Multi-Node, and Hardening (Phase 5 Isolation + Phases 7–8):**
  - Docker container execution isolation with CPU/memory/PID constraints (see [ADR 0005](0005-docker-isolation-in-v3.md)).
  - Multi-machine networking, worker authentication, and mutual TLS.
  - Observability hardening (Prometheus metrics and structured logging audit).
  - Reproducible release verification from a clean checkout.

### 2. Compatibility & Evolution Policy
1. **API Compatibility:**
   - All changes within the `/v1` HTTP API must be strictly backwards-compatible and **additive-only** (adding optional fields or new endpoints).
   - Removing endpoints, modifying field types, or altering existing response schemas is prohibited within `/v1`.
   - Any breaking change requires a new API version prefix (`/v2`), accompanied by an approved ADR and deprecation notice.
2. **Storage Migrations:**
   - Database migrations (starting in Phase 3) must be strictly **forward-only**.
   - Destructive migrations (dropping columns or tables without multi-phase deprecation) are forbidden.
   - Schema migrations must be idempotent and non-blocking.
   - *Amendment 2026-12-08 (clarification, Decided: orchestrator; accepted by the owner's merge of REL-7):* what "idempotent and non-blocking" has meant in practice since `000001`.
     - **Idempotent:** a migration is applied once. The migrator records each applied version in the `schema_migrations` table inside the same transaction (`internal/storage/postgres/migrator.go`), so running `migrate` again applies nothing (`Database is already up to date. 0 migrations applied.`). A migration file is not required to be safe to execute twice by hand.
     - **Non-blocking:** a migration does not rewrite a table or hold a lock for long, but an index build may briefly hold a lock that makes writes to the table wait. The migrator runs all pending migrations in one transaction, so `CREATE INDEX CONCURRENTLY` is not possible and indexes are built with a plain `CREATE INDEX` (a `SHARE` lock: reads continue, writes wait until the transaction commits). Indexes were built this way in `000001`, `000004`, `000005`, `000007`, `000009`, `000010` and `000011` (and `000002` rebuilt `idx_attempts_active_per_job` on `attempts` the same way). From now on, a migration that builds an index on an existing table must say so in its header comment and in the release notes, as `000010` and `000011` do (the earlier files predate this rule and are not edited).
3. **Architectural Invariant Enforcement:**
   - Architectural boundaries are codified as automated Go tests (`tests/architecture/`).
   - Domain logic must remain permanently decoupled from transport, storage, HTTP, and executor packages.

## Consequences
- **Positive:**
  - Provides sharp focus for V1: establishing provably correct state transitions, leases, retries, and persistence before introducing scheduling research or container daemons.
  - Eliminates premature infrastructure: Redis Streams and Docker are deferred to their justified phases.
  - Protects users and operators through guaranteed additive compatibility within `/v1`.
- **Negative:**
  - Deferred Docker container isolation means untrusted user code cannot be run on worker hosts in V1; workers are strictly limited to predefined allowlisted tasks (`echo`, `sleep`, `sha256_loop`).

## Alternatives Considered
- *Strict Phase-by-Phase Delivery without Versions:* Rejected because having 9 flat phases lacked clear milestones for benchmark comparisons and stability guarantees.
- *Introducing Redis and Docker in Phase 5 ahead of Scheduling:* Rejected by project owner; scheduler research on Linux Mint processes provides faster feedback than container orchestration overhead.

## Amendment note (2026-11-15, ADR-0018)
[ADR 0018](0018-ai-assisted-workflow-dispatch.md) amends section 1 (owner decision D1): V2 also takes the node capability inventory and capability-aware scheduling; V3 also takes node identity and authentication, Node Agent evolution of the worker runtime and remote nodes; a new **V4** holds the AI workflow layer and builds on V3; coordinator HA stays later and design-only. The text above is unchanged and section 2 applies to every version. V1 was released as `v1.0.0` on 2026-11-15. Merged sequence: [docs/roadmap.md](../roadmap.md).

## Amendment 2026-12-01: narrow exception for undocumented security material (OD-28, C1)

Status: Accepted (C1 merged in `6dd1cc8`). Section 2, item 1 is left as written and still applies, except for this one case.

- **Exception:** a field that `docs/protocol.md` never documented and that exposes internal security material may be removed from `/v1` responses. It needs (1) an owner decision recorded in an ADR, (2) a CHANGELOG "Behaviour change" entry, and (3) proof that the first-party clients (`mc`, `mcbench`, the worker) do not read it.
- **Not a general rule:** documented fields, endpoints, field types and every other schema change stay additive-only.
- **Only recorded case:** `lease_token_hash` in the attempt list response (OD-28, [ADR 0014](0014-lease-model-and-expiry.md) amendment of the same date). A later case needs its own owner decision and its own amendment here.

## Amendment 2026-12-02: request bodies must be exactly one JSON value with unique names (OD-27, C3)

Status: Accepted (C3 merged in `9d62e3e`). Section 2, item 1 is left as written and still applies, except for this one case. This ADR owns it because section 2 is the `/v1` compatibility rule that the change narrows, and the C1 exception for the same rule already lives here.

- **Owner decision OD-27 (2026-12-01):** every `/v1` request body decode rejects trailing JSON values and duplicate member names, still tolerates unknown fields, and keeps every other v1 decoding semantic (case-insensitive name matching, invalid UTF-8 replaced by U+FFFD, `null` to zero value, nesting limit, type errors). Fixes SEC-038 and SEC-039.
- **Owner answers (2026-12-02, after the C3-PROBE report):** (1) names that differ only in case and fill the same field under v1 matching (`"version"` plus `"VERSION"`) are duplicates and are rejected; (2) a valid body padded past the 1 MiB request limit (`api.MaxRequestSizeBytes`) is rejected with the same `400 MALFORMED_JSON` an oversized body gets.
- **Mechanism:** one helper in `internal/api` decodes every request body with `encoding/json/v2` `UnmarshalRead` and the options `DefaultOptionsV1()` plus `jsontext.AllowDuplicateNames(false)` (candidate B1 in `reports/claude/C3-PROBE.md`). Every failure keeps the fixed `400 MALFORMED_JSON "malformed JSON request body"`.
- **Exception to section 2, item 1:** `/v1` may reject a request body that is not exactly one JSON value with unique member names (trailing data, duplicate names including names equal under the existing case-insensitive matching, or trailing content past the body limit). It needs an owner decision in an ADR and a CHANGELOG "Behaviour change" entry. No other request that is valid today may start failing; C3 proves this with the characterization matrix in `internal/api/json_decode_characterization_test.go`.

## Amendment 2026-12-03: job submissions must be valid UTF-8 (C3b)

Status: Accepted (C3b merged in `3434d1d`). Section 2, item 1 is left as written and still applies, except for this one case.

- **Facts (executed, `reports/gemini/C3-audit.md` check 7 and C3 fix round 1):** `POST /v1/jobs` accepted a body with invalid UTF-8 inside `payload` (for example a `\xff` byte). `payload` is stored byte for byte (in memory and as PostgreSQL `BYTEA`), so `GET /v1/jobs/{job_id}` returned those bytes and its response was not valid UTF-8 and therefore not valid JSON (RFC 8259 section 8.1). This predates C3. `mc` and `mcbench` coped; strict JSON clients failed. Finding SEC-071.
- **Owner decision (2026-12-03):** reject such a submission with `400 MALFORMED_JSON` and the fixed message, like any other invalid JSON.
- **Scope:** only `POST /v1/jobs`, and invalid UTF-8 anywhere in its body (`payload`, `task_type`, member names, ignored unknown fields). The other six decode paths keep the v1 behaviour of replacing invalid UTF-8 in decoded strings with U+FFFD. Worker result output is left alone on purpose, because task output can hold arbitrary bytes and it already becomes U+FFFD. Changing those needs its own owner decision.
- **Mechanism:** the submit handler passes `jsontext.AllowInvalidUTF8(false)` to the shared `decodeJSONBody` helper, after `DefaultOptionsV1()`, so the decoder checks every string, including the raw `payload` value. The other paths call the helper without it.
- **Existing rows:** a job stored before this change with invalid UTF-8 in `payload` is not rewritten, and `GET /v1/jobs/{job_id}` still returns its bytes.
- **Exception to section 2, item 1:** `POST /v1/jobs` may reject a body containing invalid UTF-8, only with an ADR record and a CHANGELOG "Behaviour change" entry. No other request that is valid today may start failing; `TestAPI_JSONDecodeCharacterization` keeps the other six paths' invalid-UTF-8 rows unchanged.
