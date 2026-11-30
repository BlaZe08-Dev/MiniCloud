# ADR 0009: PostgreSQL Persistence and Driver Selection

## Status
Accepted by Owner (2026-10-20, with Staged Conditions)

## Context
In Milestones 1 and 2 (Phases 0–2), MiniCloud operated with an in-memory storage repository (`internal/storage/inmemory.go`). While sufficient for validating domain finite state machine (FSM) transitions, worker HTTP protocol polling, and liveness reaper semantics, in-memory state is non-durable: any coordinator process restart loses all registered workers, submitted jobs, execution attempts, and audit logs.

Phase 3 introduces durable state via PostgreSQL. As mandated by `GEMINI.md`, the platform enforces a strict dependency rule:
> Standard library only in Milestone 1–2. PostgreSQL driver (Phase 3) and Redis client (V2) require explicit owner approval and an ADR before introduction. No unapproved dependencies.

To implement the PostgreSQL repository, we must select:
1. The Go database driver and connection pooling mechanism.
2. The pinned PostgreSQL container image version for development and automated testing.

## Driver Options Evaluated

### Option 1: `jackc/pgx/v5` with `pgxpool` (Selected)
- **Architecture:** Pure Go PostgreSQL driver and toolkit providing native wire protocol v3 support, connection pooling (`pgxpool`), and direct binary encoding/decoding.
- **Performance & Features:** Native support for PostgreSQL binary format, parameterized queries with typed arrays, batched queries (`pgx.Batch`), native transaction management (`pgx.Tx`), direct `COPY` protocol for bulk operations, and structured error inspection with SQLSTATE error code extraction (`*pgconn.PgError`).
- **Dependency Footprint:** Minimal and modern pure Go dependencies (`github.com/jackc/pgx/v5`, `github.com/jackc/pgconn`, `github.com/jackc/puddle/v2` for pooling). Zero Cgo dependencies; builds cleanly across all platforms with `-race`.
- **Standard Library Interoperability:** While `pgxpool` provides a superior, concurrency-optimized API, pgx also provides `github.com/jackc/pgx/v5/stdlib` if an explicit `database/sql` driver adapter is ever required.

### Option 2: `database/sql` with `lib/pq`
- **Architecture:** The classic Go PostgreSQL driver adhering to `database/sql.DB`.
- **Status & Maintenance:** `lib/pq` has been in maintenance mode and deprecated by its maintainers since 2020. The official repository recommends modern drivers (primarily `pgx`).
- **Shortcomings:** Inferior connection pooling ergonomics compared to `puddle`/`pgxpool`, lacks full PostgreSQL v3 wire binary protocol benefits, limited context cancellation responsiveness on network timeouts, and no active feature development.

### Option 3: `database/sql` with `jackc/pgx/v5/stdlib`
- **Architecture:** Standard library `database/sql` using pgx v5 under the hood.
- **Trade-off:** Retains standard library interface familiarity, but imposes an unnecessary reflection and wrapper layer on top of pgx, preventing idiomatic use of `pgx.Batch`, pgx-native listen/notify, and direct binary type optimizations.

### Option 4: Full ORMs (`gorm.io/gorm`, `entgo.io/ent`)
- **Architecture:** High-level object-relational mapping frameworks.
- **Evaluation:** Strictly rejected. Full ORMs obscure raw SQL queries, complicate partial unique indexes and conditional state transitions (`UPDATE ... WHERE state = 'QUEUED'`), introduce heavy reflection overhead, and violate MiniCloud's core philosophy of transparent, engineering-serious distributed systems implementation.

## PostgreSQL Image Tag Decision

### Tag Pinning Policy
- Using `postgres:latest` is strictly prohibited. `latest` introduces non-deterministic builds, unpredictable schema behavior, and unexpected engine upgrades during continuous integration or local development.
- A specific major version tag must be pinned: `postgres:16-alpine`.

### Alternatives Evaluated:
1. `postgres:16-alpine` (Selected):
   - Fast pull times and minimal storage footprint (~130 MB vs ~450 MB for Debian-based images).
   - Fully reproducible, contains standard PostgreSQL 16 server utilities (`psql`, `pg_isready`), and runs unprivileged in container runtimes.
2. `postgres:16-bookworm` / Debian:
   - Larger image footprint (~450 MB) with broader system glibc tools; unnecessary for MiniCloud's dedicated database service.
3. `postgres:15-alpine`:
   - Stable previous generation, but PostgreSQL 16 brings improvements in query parallelism, VACUUM performance, and modern SQL/JSON capabilities.

## Owner Decision & Staged Conditions

The repository owner has **APPROVED** `jackc/pgx/v5` + `pgxpool` and `postgres:16-alpine` subject to the following explicit operational conditions:

1. **Go Toolchain Compatibility (Go <= 1.22):**
   - The development and host environment runs `go1.22.2`.
   - The selected pgx version must declare `go <= 1.22` in its `go.mod`.
   - **Verification:** Version `github.com/jackc/pgx/v5 v5.7.1` declares `go 1.21` in its `go.mod` (as does `v5.6.0`). This strictly satisfies the condition (`1.21 <= 1.22`).
   - **Transitive Dependency Verification:** When Slice 3c adds `pgx`, all transitive dependencies (`pgconn`, `puddle`, `pgpassfile`, `pgservicefile`, `x/crypto`, `x/text`, etc.) must also be explicitly inspected and verified against Go <= 1.22 by checking `go.mod` and `go.sum` immediately after running `GOTOOLCHAIN=local go get github.com/jackc/pgx/v5@v5.7.1`.
2. **Toolchain Auto-Download Guardrail (`GOTOOLCHAIN=local`):**
   - Development and CI environments must enforce `GOTOOLCHAIN=local`.
   - This guarantees that Go will never silently auto-download a newer toolchain or bump the `go` directive in `go.mod`.
3. **Staged Introduction & Owner Staging Correction (Slice 3b):**
   - *Owner Staging Correction:* Because the forward-only migration runner executes SQL directly against PostgreSQL to provision and verify schema invariants, the `pgx` dependency was **APPROVED for introduction in Slice 3b** (rather than waiting for Slice 3c repository implementation).
   - *Verification Evidence:*
     - Added via `GOTOOLCHAIN=local go get github.com/jackc/pgx/v5@v5.7.1`.
     - `git diff go.mod` confirms `go 1.22.2` directive remains unchanged with zero `toolchain` directives added.
     - `go list -m all` confirms all direct and transitive dependencies (`github.com/jackc/pgx/v5 v5.7.1`, `github.com/jackc/pgpassfile v1.0.0`, `github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761`, `github.com/jackc/puddle/v2 v2.2.2`, `golang.org/x/crypto v0.27.0`, `golang.org/x/text v0.18.0`) declare `go <= 1.22`.
     - `go mod verify` confirmed: `all modules verified`.
4. **Slice 3c pgxpool Verification Evidence:**
   - Import of `github.com/jackc/pgx/v5/pgxpool` added in `internal/storage/postgres.Repository`.
   - Executed: `GOTOOLCHAIN=local go mod tidy`.
   - `git diff go.mod` added `github.com/jackc/puddle/v2 v2.2.2 // indirect` and `golang.org/x/sync v0.8.0 // indirect`.
   - Go directive stays `go 1.22.2` with zero toolchain directives.
   - `go mod verify` confirmed: `all modules verified`.

## Invariants Enforced
- **Zero Third-Party Domain Leakage:** `internal/domain` and `internal/coordinator` remain completely decoupled from database drivers and SQL types (enforced by `tests/architecture/boundaries_test.go`).
- **Deterministic Toolchain:** Pinned driver major version (`v5.7.1`), pinned Go toolchain guardrail (`GOTOOLCHAIN=local`), and pinned database image (`16-alpine`) prevent drift.
- **Race-Clean Execution:** Pure Go driver runs deterministically under `go test -race -count=1`.

## Consequences
- **Positive:**
  - Robust, production-grade connection pooling with health checking and lifecycle hooks.
  - Precise SQLSTATE error code handling for unique constraint violations (`23505`) and serialization conflicts (`40001`).
  - High-performance binary parameter serialization for UUIDs, timestamps, and byte arrays.
- **Negative:**
  - Introduces MiniCloud's first external Go module dependency tree (`github.com/jackc/pgx/v5`) in Slice 3b for the migration runner and schema invariant testing.

## Amendment 2026-11-30: Go 1.27.4 (GO-127) [Proposed]

Status: Proposed. It takes effect when the owner merges GO-127. The sections above are left as written; where they name `go1.22.2`, `go <= 1.22` or `v5.7.1`, this amendment replaces them from the merge on.

- **Toolchain:** the development host and release builds use `go1.27.4`. `go.mod` says `go 1.27.4` and has no `toolchain` directive; `GOTOOLCHAIN=local` stays (condition 2), and `scripts/check-go-version.sh` keeps its exact match against the `go.mod` line.
- **Why:** Go supports only the two newest minor releases (1.27 and 1.26 on 2026-11-30). Go 1.22 gets no security fixes, and MiniCloud is an HTTP server. On the base commit `govulncheck ./...` with `go1.22.2` reported 52 reachable vulnerabilities; on the GO-127 branch with `go1.27.4` it reported none (`reports/claude/GO-127.md`).
- **Condition 1 superseded:** the `go <= 1.22` limit on pgx and its dependencies no longer applies. Dependencies stay within their current major version (pgx v5) and are updated to their latest patch and minor release with one `go get` per module.
- **Policy:** adopt a new Go patch release that fixes a security issue in a package MiniCloud uses within one task. Stay on a supported minor release: move to a newer minor before the one in use loses support.
