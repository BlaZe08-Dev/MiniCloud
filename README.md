# MiniCloud

<p align="center">
  <strong>Distributed job execution, built around explicit state and failure semantics.</strong><br/>
  <sub>Go · PostgreSQL 16 · Coordinator / Worker · Durable job state</sub>
</p>

<p align="center">
  <img src="assets/readme/minicloud-flow.svg" alt="Animated MiniCloud execution topology: client, coordinator, worker pool and PostgreSQL" width="100%"/>
</p>

<p align="center">
  <a href="https://github.com/BlaZe08-Dev/MiniCloud/releases/tag/v1.5.0"><img src="https://img.shields.io/badge/release-v1.5.0-8DA697?style=flat-square&labelColor=171b1a" alt="Release v1.5.0"/></a>
  <img src="https://img.shields.io/badge/Go-1.27.4-71A8A0?style=flat-square&labelColor=171b1a" alt="Go 1.27.4"/>
  <img src="https://img.shields.io/badge/PostgreSQL-16-2F32FE?style=flat-square&labelColor=171b1a" alt="PostgreSQL 16"/>
  <img src="https://img.shields.io/badge/status-pre--production-EDA231?style=flat-square&labelColor=171b1a" alt="Pre-production"/>
</p>

MiniCloud is a learning-oriented distributed job-execution platform written in Go (standard library plus pgx v5), with PostgreSQL 16 as the durable source of truth. A central coordinator accepts computational jobs, independent worker processes pull and execute allowlisted tasks under a per-attempt lease (design: [ADR-0014](docs/adr/0014-lease-model-and-expiry.md) and [docs/protocol.md](docs/protocol.md)), lifecycle transitions are validated by a central domain state machine, and state changes are recorded in durable storage.

> [!IMPORTANT]
> **Security boundary:** With `MINICLOUD_AUTH_MODE=on` (required for any non-loopback listener), MiniCloud enforces TLS 1.3, bearer-token authentication (`mct_...`) with scopes for clients, mTLS node certificates (`ca.crt`) with enrollment approval for workers, per-address connection/ban limits, and rootless Docker isolation (`mcworker`) for allowlisted `container` jobs. A container is not a virtual machine: it shares the host kernel, so run only work you or your organization trust; MiniCloud is not made for code from hostile strangers. The legacy unauthenticated mode (`MINICLOUD_AUTH_MODE=off`, default for local quickstart) is restricted to literal loopback addresses (`127.0.0.1` / `::1`) only (accepted risk SEC-004).
>
> **At-least-once execution:** A job can run more than once after a crash or lost lease; its effects outside MiniCloud must be safe to repeat, for example by using the job ID as a key.
>
> **Known limits:** Single coordinator (no failover, SEC-028); backups on a second machine are unencrypted (`0600`, OD-60); `container` jobs run only approved digest-pinned images on Linux `mcworker`. Full list and status: [Risk Register](docs/security/risk-register.md). Operations: [Runbooks](docs/runbooks/README.md).

## How a job runs

<p align="center"><img src="assets/readme/minicloud-lifecycle.svg" alt="Four jobs are submitted, queued, placed round-robin across three workers with four slots each, run under a renewed lease, and committed as SUCCEEDED in PostgreSQL." width="100%"/></p>

The coordinator accepts submitted jobs, places them round-robin across eligible worker slots that fit the job's requirements under a renewed lease, and commits results to PostgreSQL.

## Job states

<p align="center"><img src="assets/readme/minicloud-states.svg" alt="Job states SUBMITTED, QUEUED, RUNNING, RETRYING and CANCEL_REQUESTED, and the terminal states SUCCEEDED, FAILED, CANCELLED and REJECTED, with every allowed transition and three animated paths: success, retry and cancel." width="100%"/></p>

Every job and attempt transition is validated centrally by the domain state machine; see [docs/state-machine.md](docs/state-machine.md).

## When things break

<p align="center"><img src="assets/readme/minicloud-recovery.svg" alt="The coordinator is killed right after committing a claim, so the attempt lease expires, the sweeper marks it LOST and retries, and another worker completes the job once with one result." width="100%"/></p>

Expired leases are marked `LOST` by the sweeper and retried with bounded exponential backoff under [ADR-0014](docs/adr/0014-lease-model-and-expiry.md) and [ADR-0015](docs/adr/0015-retry-policy-and-failure-classification.md).

## Quick start

```bash
make build
MINICLOUD_STORAGE_DRIVER=memory ./bin/coordinator &
curl -fsS --retry 20 --retry-connrefused --retry-delay 1 http://127.0.0.1:8080/readyz
MINICLOUD_WORKER_ID=worker-1 ./bin/worker &
./bin/mc run echo hello minicloud
./bin/mc show last
```

`./bin/mc` alone shows the commands people need most, `mc help` all of them. For a coordinator with login, run `mc setup` once. The older commands (`mc submit`, `get`, `attempts`, `workers`, `admin ...`) keep working: `mc help all`.

<p align="center">
  <img src="assets/readme/minicloud-cli.gif" alt="Animated walkthrough of MiniCloud mc commands using output captured from a live make demo run" width="100%"/>
  <br/>
  <sub>Generated from a fresh, successful multi-process <code>make demo</code> run. Job IDs, timestamps, worker states, attempt history and task results are captured from that run's actual CLI output—no fixture or mock job data.</sub>
</p>

See [docs/quickstart.md](docs/quickstart.md) for full in-memory and PostgreSQL setup steps, and [docs/runbooks/README.md](docs/runbooks/README.md) for production TLS, remote workers, backups, restore, metrics, and incident runbooks.

## From a clean checkout

Run all steps in one terminal, from the root of the clone.

1. **Requirements:** Go `1.27.4`, Docker with Compose, GNU make, `git`, `curl`. The build must use the installed Go, so set `GOTOOLCHAIN`, then check:
   ```bash
   export GOTOOLCHAIN=local
   make go-version
   ```
2. **Environment:** `cp .env.example .env`, then replace `replace_with_strong_password` in all three places (`POSTGRES_PASSWORD` and both database URLs) with one password of letters and digits. The file is ignored by git.
   > [!WARNING]
   > If a `minicloud-postgres` container already exists on this machine, give this clone its own container, volume, port and Compose project **before** `make db-up`. Written to `.env`, they apply to every `make db-*` target of this clone:
   > ```bash
   > sed -i 's/5433/55433/g' .env
   > printf '%s\n' COMPOSE_PROJECT_NAME=minicloud-clean MINICLOUD_PG_CONTAINER=minicloud-postgres-clean MINICLOUD_PG_VOLUME=minicloud_pgdata_clean >> .env
   > ```
3. **Database and build:**
   ```bash
   make db-up
   make build
   set -a; . ./.env; set +a
   ./bin/migrate
   ```
4. **Run:** `make demo` (in-memory), then verify the PostgreSQL setup with a real job (port `8080` must be free):
   ```bash
   MINICLOUD_STORAGE_DRIVER=postgres ./bin/coordinator &
   COORD_PID=$!
   curl -fsS --retry 20 --retry-connrefused --retry-delay 1 http://127.0.0.1:8080/readyz
   MINICLOUD_WORKER_ID=worker-1 ./bin/worker &
   WORKER_PID=$!
   JOB_ID=$(./bin/mc submit --task echo --payload '{"message":"hello minicloud"}' | awk '/ID:/ {print $2; exit}')
   for _ in $(seq 30); do ./bin/mc get "$JOB_ID" | grep -q SUCCEEDED && break; sleep 1; done
   ./bin/mc get "$JOB_ID"
   kill "$WORKER_PID" "$COORD_PID"
   ```
   The last output of `mc get` must show the state `SUCCEEDED`.
5. **Verify:** `make gate`.

## How changes are verified

<p align="center"><img src="assets/readme/minicloud-verify.svg" alt="The quality gate, PostgreSQL suites, mutation proof, independent audit and owner merge." width="100%"/></p>

Every change passes formatting, vet, build, docs checks, race-detector and per-agent PostgreSQL suites, mutation proof, and independent audit; see [docs/development.md](docs/development.md).

## Status

- **Release:** v1.5.0 released (tag `v1.5.0`, 2026-12-24; commit `0165f8a`): [download](https://github.com/BlaZe08-Dev/MiniCloud/releases/tag/v1.5.0), [CHANGELOG.md](CHANGELOG.md) and [docs/release/v1.5.0-notes.md](docs/release/v1.5.0-notes.md). Previous release: `v1.4.0` (2026-12-08, `3a8b91b`, [notes](docs/release/v1.4.0-notes.md)).
- **Living status & roadmap:** [docs/PROJECT_STATE.md](docs/PROJECT_STATE.md) and [docs/roadmap.md](docs/roadmap.md) (V1, V2 except V2-4 [Redis, deferred], and V3 released in `v1.5.0`; next is V4-0, design only).
- **Operations:** [Runbook Index](docs/runbooks/README.md) · [Coordinator](docs/runbooks/coordinator.md) · [Remote Worker](docs/runbooks/remote-worker.md) · [Remote Access](docs/runbooks/remote-access.md) · [Backup](docs/runbooks/backup.md) · [Restore](docs/runbooks/restore.md) · [Metrics](docs/runbooks/metrics.md) · [Two-Place Network](docs/runbooks/two-place-network.md)

## Documentation

- **Guides:** [Quick Start](docs/quickstart.md) · [Configuration, CLI & HTTP routes](docs/configuration.md) · [Development & Testing](docs/development.md) · [PostgreSQL Testing](docs/testing-postgres.md)
- **Design:** [Architecture](docs/architecture.md) · [State Machine](docs/state-machine.md) · [Protocol](docs/protocol.md) · [Failure Model](docs/failure-model.md) · [Schema](docs/schema.md) · [ADRs](docs/adr/)
- **Planning:** [Project State](docs/PROJECT_STATE.md) · [Roadmap](docs/roadmap.md) · [Post-V1 Direction](docs/post-v1/README.md) · [Phase 4 Plan](docs/phase4-plan.md) · [Fault Injection Plan](docs/fault-injection-plan.md)
- **Security:** [Threat Model](docs/security/threat-model.md) · [Findings](docs/security/findings.md) · [Field Limits](docs/security/field-limits.md) · [Test Plan](docs/security/test-plan.md) · [Security Testing](docs/security/security-testing.md)

## License

Licensed under the [Apache License 2.0](LICENSE). Copyright © 2026 Neelesh Malakar.
