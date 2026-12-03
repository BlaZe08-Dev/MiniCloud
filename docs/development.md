Moved from the README by README-1 (2026-12-03).

# MiniCloud Development

## What Works Today

The following capabilities are implemented and verified in the codebase (`cmd/`, `internal/`):

- **Coordinator Daemon (`cmd/coordinator`):** HTTP control plane managing job submissions, worker registrations, heartbeat tracking, and dispatching attempts. Supports in-memory and PostgreSQL storage backends.
- **Worker Daemon (`cmd/worker`):** Autonomous agent executing allowlisted tasks (`echo`, `sleep`, `sha256_loop`) in a bounded pool of up to `MINICLOUD_WORKER_SLOTS` concurrent attempts (default 4, ADR-0019; before V2-0 it ran one at a time), with periodic heartbeats that report the free slots live. A worker with no free slot does not poll. The worker declares `executes_concurrently` at registration, so under the default `round_robin` policy (since V2-0b, ADR-0020) the coordinator reserves it up to `MINICLOUD_WORKER_SLOTS` jobs (at most 8 outstanding reservations at a time); under `fifo_pull` it runs up to `MINICLOUD_WORKER_SLOTS` jobs at once. Older workers (v1.0.0, V2-0) do not declare it and keep one job at a time under `round_robin`.
- **Command-Line Interface (`cmd/mc`):** CLI tool for job submission, job status inspection, attempt history retrieval, and worker capacity monitoring.
- **Database Migrations (`cmd/migrate`):** Forward-only embedded SQL migrator with PostgreSQL transaction advisory locking (`pg_advisory_xact_lock`) and schema checksum verification.
- **Domain State Machine (`internal/domain`):** Central entity lifecycle validation enforcing valid transitions across job states (`SUBMITTED`, `QUEUED`, `RUNNING`, `CANCEL_REQUESTED`, `RETRYING`, `SUCCEEDED`, `FAILED`, `CANCELLED`, `REJECTED`) and attempt states (`PENDING`, `RUNNING`, `COMPLETED`, `FAILED`, `TIMED_OUT` (reserved, not written in V1), `CANCELLED`, `LOST`); the full transition matrix is specified in [state-machine.md](state-machine.md) (Section 3 and Section 4).
- **Dispatch Policies:** The default dispatch policy is assignment-based round-robin (`round_robin` since Slice P4-17), with single-transaction FIFO pull dispatch (`fifo_pull`) selectable via `MINICLOUD_DISPATCH_POLICY=fifo_pull` using `SELECT ... FOR UPDATE SKIP LOCKED` on eligible jobs with worker slot capacity checks.
- **Health and Readiness Probes:** Liveness check at `/healthz` and database connectivity probe at `/readyz` mapping connection failures to HTTP 503 `SERVICE_UNAVAILABLE`.
- **API Boundary Protections:** Worker ID and route parameter validation (`^[a-zA-Z0-9_-]+$`, max 128 chars), numeric bounds validation on attempts (1..20) and timeouts (1..86400s), and payload size limits (64 KiB).
- **Outage Resilience:** Worker client exponential backoff with jitter (200 ms base, 3 s cap) on HTTP 5xx or poll errors, and automatic worker re-registration upon coordinator restart.

Per-slice implementation status is in [PROJECT_STATE.md](PROJECT_STATE.md); later versions are in [roadmap.md](roadmap.md).

## Architecture

MiniCloud consists of four core executables and an authoritative PostgreSQL database:

- **Coordinator (`cmd/coordinator`):** Serves the HTTP API (`internal/api`), tracks worker registrations and heartbeats, validates transitions through the domain FSM (`internal/domain`), and orchestrates job dispatching.
- **Worker (`cmd/worker`):** Polls the coordinator for work, runs allowlisted tasks in a bounded pool of up to `MINICLOUD_WORKER_SLOTS` concurrent attempts (ADR-0019) with bounded runtime and output (`internal/executor`), sends periodic heartbeats, and reports task results.
- **CLI (`cmd/mc`):** Client interface for submitting jobs and querying coordinator status over HTTP.
- **Migrator (`cmd/migrate`):** Applies forward-only SQL migrations to PostgreSQL before the coordinator starts.
- **PostgreSQL 16 (`deployments/docker-compose.yml`):** Durable source of truth for jobs, attempts, workers, execution results, and audit events.

## Project Layout

```text
.
├── cmd/                        # Application entrypoints
│   ├── coordinator/            # Coordinator daemon main package
│   ├── mc/                     # Operator and developer command-line interface
│   ├── mcbench/                # Benchmark generator CLI (V2-2)
│   ├── migrate/                # PostgreSQL database migration runner
│   └── worker/                 # Worker agent main package
├── deployments/                # Docker compose file and database initialization scripts
├── docs/                       # Architecture documentation, ADRs, state machine, and security specs
├── internal/                   # Private internal libraries
│   ├── api/                    # HTTP server, routing, endpoint handlers, and payload models
│   ├── config/                 # Environment variable loading, validation, and defaults
│   ├── coordinator/            # Coordinator core service logic and attempt tracking
│   ├── domain/                 # Core domain models (Job, Attempt, Worker, Node) and central FSM
│   ├── executor/               # Task execution interface and allowlisted in-process tasks
│   ├── logsafe/                # Structured logging and secret redaction helpers
│   ├── platform/               # Platform probes and host capability detection
│   ├── queue/                  # Dispatch queue interface and in-memory queue implementation
│   ├── scheduler/              # Deterministic round-robin scheduler
│   ├── storage/                # Storage interfaces, in-memory repository, and PostgreSQL driver
│   ├── version/                # Build and release version metadata
│   └── worker/                 # Worker client loop, heartbeat manager, and execution runner
├── scripts/                    # Helper scripts for demos and verification
└── tests/                      # Test suites
    ├── abuse/                  # Abuse and input-hardening tests
    ├── architecture/           # Boundary and package dependency guard tests
    ├── docs/                   # Documentation citation and consistency checker
    ├── faultinject/            # Fault-injection tests
    ├── integration/            # Multi-process end-to-end integration tests
    └── review/                 # Review probe tests
```

## Testing

### Make Targets

- `make all`: Runs `fmt`, `vet`, `build`, and `test-race`.
- `make build`: Compiles all binaries into `bin/` (`coordinator`, `worker`, `mc`, `migrate`).
- `make run-coordinator`: Compiles and runs the coordinator binary in the foreground.
- `make run-worker`: Compiles and runs the worker binary in the foreground.
- `make test`: Runs standard unit and integration tests with package execution serialized (`go test -v -p 1 ./...`).
- `make test-race`: Runs the test suite with the Go race detector enabled and package execution serialized (`go test -v -race -p 1 ./...`).
- `make test-docs`: Verifies documentation citations, links, and rules via `tests/docs`.
- `make test-security`: Runs the 84-test security and adversarial test suite (`tests/faultinject` and `tests/abuse`) using `-p 1` against a dedicated per-agent test database; `-p 1` is required because the assignment pass lock is database-wide.
- `make test-db`: Runs every PostgreSQL-backed test that is not in `make test-security` or `make test-outage`: `internal/storage/postgres`, `internal/coordinator`, the `tests/integration` tests listed in `tests/db-integration-tests.list`, and the `postgres` subtests of `tests/review`. The URL is the exported `MINICLOUD_TEST_DATABASE_URL`, else the make variable, else `.env`; the shared `minicloud_test` is refused unless `ALLOW_SHARED_DB=1` (see [testing-postgres.md](testing-postgres.md)).
- `make bench`: Runs the benchmark harness (own database only, not part of any gate; see [benchmarks/README.md](benchmarks/README.md)).
- `make bench-db`: Runs the coordinator database path measurement harness (C4; build tag `benchdb`, own database only as for `make test-db`, not part of any gate; see [benchmarks/README.md](benchmarks/README.md)).
- `make fmt`: Automatically formats Go source code using `gofmt -s -w .`.
- `make vet`: Executes Go static code analysis (`go vet ./...`).
- `make demo`: Runs the automated multi-process local demo script (`scripts/demo.sh`).
- `make clean`: Removes compiled binaries from `bin/`.
- `make db-up`: Starts the PostgreSQL container via Docker Compose and waits for healthy status.
- `make db-down`: Stops and removes the shared PostgreSQL container and network; every dependent test run loses its database (named volumes preserved).
- `make db-psql`: Opens an interactive `psql` console in the database container.
- `make db-reset-test`: Drops and recreates the shared `minicloud_test` database (the name is hardcoded, so it does not touch other databases).

### Test Guardrails and Warnings

- **Test Database Isolation:** All tests requiring PostgreSQL verify that the target database name ends strictly with `_test` (checked in `internal/storage/postgres/testhelper_test.go`). If `MINICLOUD_TEST_DATABASE_URL` is unset, database tests skip cleanly.
- **Container Interruption Warning:** With `MINICLOUD_TEST_DATABASE_URL` set in your environment, `go test ./...` (and therefore `make test` and `make test-race`) runs outage tests (`tests/integration/postgres_wiring_test.go`, `tests/integration/part_d_security_test.go`) that run `docker compose stop postgres` and `start postgres` on the shared `minicloud-postgres` container. Anything else using that database is disconnected meanwhile. Never run `go test ./...` with the database URL set in the shell; use `make test-db`. For database tests use `make test-db`, which takes the URL from the environment or `.env`, refuses the shared `minicloud_test`, and runs a fixed, guarded set (see `make test-db` in the Makefile). To run everything else, unset the variable: `env -u MINICLOUD_TEST_DATABASE_URL go test ./...`. Database tests skip when it is unset; a skipped test is not a passed test.

## Development Workflow

MiniCloud uses an agent-pair engineering workflow governed by [AGENTS.md](../AGENTS.md). All code changes follow strict quality gates: zero `gofmt` violations, clean `go vet`, clean `go build`, clean `make test-docs`, race-detector test execution, and isolated per-worktree test databases.
