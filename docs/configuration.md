Moved from the README by README-1 (2026-12-03).

# MiniCloud Configuration, CLI, and HTTP Routes

## Configuration

All configuration is loaded from environment variables:

| Environment Variable | Default Value | Used By | Source File | Description |
|---|---|---|---|---|
| `MINICLOUD_HTTP_ADDR` | `127.0.0.1:8080` | Coordinator | `internal/config/config.go` | HTTP server listening address(es), comma-separated `host:port` list (spaces trimmed, empty entries and duplicates refused; an empty port is refused, and so is port `0` in a list; all entries must bind at startup; `MINICLOUD_MAX_CONNS` and the per-address limits are shared across all listeners; `off` mode requires every entry to be a literal loopback IP) |
| `MINICLOUD_STORAGE_DRIVER` | `memory` | Coordinator | `internal/config/config.go` | Storage engine (`memory` or `postgres`) |
| `MINICLOUD_DATABASE_URL` | `""` | Coordinator, Migrator | `internal/config/config.go`, `cmd/migrate/main.go` | PostgreSQL database connection URL |
| `MINICLOUD_HEARTBEAT_INTERVAL` | `2s` | Worker (coordinator validates it against `MINICLOUD_WORKER_TIMEOUT`) | `internal/config/config.go` | Frequency of worker heartbeat transmissions |
| `MINICLOUD_WORKER_TIMEOUT` | `10s` | Coordinator | `internal/config/config.go` | Liveness window before an uncommunicative worker is declared dead (>= 3x heartbeat interval) |
| `MINICLOUD_REAPER_INTERVAL` | `5s` (`workerTimeout / 2`) | Coordinator | `internal/config/config.go` | Interval for coordinator worker liveness sweep |
| `MINICLOUD_DEFAULT_MAX_ATTEMPTS` | `3` | Coordinator | `internal/config/config.go` | Default maximum attempt count for jobs submitted without `max_attempts` (default 3, valid range 1..20) |
| `MINICLOUD_MAX_JOB_RUNTIME` | `60s` | Coordinator | `internal/config/config.go` | Parsed and validated at startup, but not enforced by any component. The worker applies the per-job `timeout_seconds` (1..86400) to task execution and clamps it to `[1, 86400]` seconds via `ClampExecutionTimeout` (SEC-012 fixed in Slice P4-09) |
| `MINICLOUD_LEASE_DURATION` | `30s` | Coordinator | `internal/config/config.go` | Attempt lease duration ([ADR-0014](adr/0014-lease-model-and-expiry.md)) |
| `MINICLOUD_SWEEPER_INTERVAL` | `5s` | Coordinator | `internal/config/config.go` | Interval for coordinator attempt lease sweeper passes |
| `MINICLOUD_STARTUP_GRACE_PERIOD` | `30s` | Coordinator | `internal/config/config.go` | Reaping suppression window after coordinator start (grace values must be at least the lease duration) |
| `MINICLOUD_OUTAGE_GRACE_WINDOW` | `30s` | Coordinator | `internal/config/config.go` | Reaping suppression and cooldown window following a database outage (grace values must be at least the lease duration) |
| `MINICLOUD_DISPATCH_POLICY` | `round_robin` | Coordinator | `internal/config/config.go` | Dispatch policy selection (`round_robin` default since P4-17; `fifo_pull` selectable) |
| `MINICLOUD_ASSIGNMENT_ACCEPT_WINDOW` | `5s` | Coordinator | `internal/config/config.go` | Assignment accept window before reservation lapses (valid range 5s..30s) |
| `MINICLOUD_ASSIGNMENT_INTERVAL` | `1s` | Coordinator | `internal/config/config.go` | Interval for the assignment pass loop (valid range 100ms..10s, must not exceed accept window); with RR-WAKE the loop also runs when a worker slot frees, so the interval now matters mainly as the fallback timer ([ADR-0017](adr/0017-assignment-round-robin.md#amendment-2026-12-08-rr-wake)) |
| `MINICLOUD_ASSIGNMENT_MAX_LAPSES` | `3` | Coordinator | `internal/config/config.go` | Maximum assignment lapses before job falls back to pull dispatch (valid range 1..10) |
| `MINICLOUD_ASSIGNMENT_FALLBACK_AGE` | `30s` | Coordinator | `internal/config/config.go` | Job age threshold for age-ordered fallback claims (valid range: at least `MAX_LAPSES * (ACCEPT_WINDOW + INTERVAL)` up to 10m) |
| `MINICLOUD_ASSIGNMENT_BATCH_LIMIT` | `50` | Coordinator | `internal/config/config.go` | Maximum jobs reserved per assignment pass (valid range 1..500) |
| `MINICLOUD_ASSIGNMENT_MIN_YIELD` | `10ms` | Coordinator | `internal/config/config.go` | Minimum yield sleep when assignment pass makes progress (valid range 1ms..1s, must not exceed assignment interval) |
| `MINICLOUD_LOG_LEVEL` | `info` | Coordinator, Worker | `internal/config/config.go` | Parsed, but not applied; logging is fixed at `info` |
| `MINICLOUD_DB_MAX_CONNS` | `20` | Coordinator | `internal/config/config.go` | Maximum connections in the PostgreSQL pool |
| `MINICLOUD_DB_MIN_CONNS` | `2` | Coordinator | `internal/config/config.go` | Minimum idle connections in the PostgreSQL pool |
| `MINICLOUD_DB_QUERY_TIMEOUT` | `5s` | Coordinator | `internal/config/config.go` | Boot timeout, and `statement_timeout`/`lock_timeout` for pool connections |
| `MINICLOUD_COORDINATOR_URL` | `http://127.0.0.1:8080` | Worker, CLI (`mc`) | `internal/config/config.go`, `cmd/mc/main.go`, `internal/pki/failover.go` | Base URL of the coordinator service, or an ordered comma-separated list of `https` URLs of the same coordinator (see [Several coordinator URLs](#several-coordinator-urls-ra-6)) |
| `MINICLOUD_WORKER_ID` | `""` (auto-generated) | Worker | `internal/config/config.go`, `cmd/worker/main.go` | Identifier for the worker (defaults to `worker_<hostname>_<pid>`); if unset while `MINICLOUD_WORKER_CONTAINER_ENABLED=true`, `cmd/worker` disables the container task with a warning because the fallback ID is not stable across restarts for orphan reaping |
| `MINICLOUD_WORKER_SLOTS` | `4` | Worker | `internal/config/config.go` | Maximum attempts the worker executes concurrently, 1 to 1024 (ADR-0019; before V2-0 the worker ran one at a time). Both policies use up to this many (under `round_robin` since V2-0b, ADR-0020). `1` reproduces the serial V1 behaviour and is the operator rollback for V2-0b |
| `MINICLOUD_NODE_REPORTING_ENABLED` | `false` | Worker | `internal/config/config.go` | Opt-in node reporting (ADR-0022). Unset or empty means `false`; `true` or `false` in any case is accepted; anything else stops the worker at startup (`getStrictBoolEnv`) |
| `MINICLOUD_NODE_STATE_DIR` | `""` (`~/.minicloud`) | Worker | `internal/config/config.go`, `internal/platform/nodeid.go` | Directory holding the node ID (`node_id`). Must be absolute and mode `0700` (worker refuses group or other access and stops); ignored with a warning when reporting is off |
| `MINICLOUD_NODE_MAX_COUNT` | `10000` | Coordinator | `internal/config/config.go`, `internal/coordinator/nodes.go` | Soft ceiling on registered nodes (audit A-04; placeholder, not measured; must be a positive integer). New node IDs at the ceiling receive HTTP 429 `NODE_LIMIT_REACHED` without `Retry-After`; existing nodes still register and report telemetry (`TestAPI_RegisterNode_NodeLimitReached`) |
| `MINICLOUD_NODE_TELEMETRY_INTERVAL` | `10s` | Coordinator (ignored by the worker, one info line) | `internal/config/config.go` | Telemetry interval assigned to every node, 1s..5m (ADR-0022 Section 18) |
| `MINICLOUD_NODE_HARDWARE_MAX_CHANGES` | `3` | Coordinator | `internal/config/config.go` | Changed hardware versions per node per window, 1..9 (ADR-0022 Section 18) |
| `MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW` | `60m` | Coordinator | `internal/config/config.go` | Rolling window for the hardware change limit, 1m..24h; `MINICLOUD_NODE_HARDWARE_MIN_INTERVAL` is removed and refuses startup |
| `MINICLOUD_PLACEMENT_DECLINE_COOLDOWN` | unset (`max(60s, 2 × MINICLOUD_NODE_TELEMETRY_INTERVAL)`) | Coordinator | `internal/config/config.go`, `internal/domain/placement.go` | Node/worker cool-down after a placement decline (`[Decided]`). Explicit value `10s`..`1h` and at least `2 × MINICLOUD_NODE_TELEMETRY_INTERVAL`, else startup stops |
| `MINICLOUD_PLACEMENT_MAX_DECLINES` | `5` | Coordinator | `internal/config/config.go`, `internal/domain/placement.go` | Maximum placement declines per job (`1`..`20`) before failing with `DECLINE_LIMIT_EXCEEDED` (`[Decided]`) |
| `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` | `1h` | Coordinator | `internal/config/config.go`, `internal/domain/placement.go` | How long a job may remain unplaceable (`0` waits forever; otherwise `1m`..`168h`) before failing with `UNPLACEABLE_TIMEOUT` (`[Decided]`) |
| `MINICLOUD_RESOURCE_MEMORY_STRATEGY` | unset | Coordinator | `internal/config/config.go`, `internal/domain/placement.go` | Memory headroom strategy; when set, must be `dynamic` (`[Decided]`) |
| `MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB` | unset | Coordinator | `internal/config/config.go`, `internal/domain/placement.go` | Minimum free memory reserve in MiB; integer `0`..`8589934591` (`MaxMemoryMinFreeReserveMB`, `[Decided]`) |
| `MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT` | unset | Coordinator | `internal/config/config.go`, `internal/domain/placement.go` | Percentage of total node memory to reserve; integer `0`..`99` (`[Decided]`) |
| `MINICLOUD_AUTH_MODE` | `off` | Coordinator | `internal/config/config.go` | Authentication mode (`off` or `on`; any other value refused). `off` refuses non-loopback `MINICLOUD_HTTP_ADDR` (OD-40 A); `on` requires `MINICLOUD_STORAGE_DRIVER=postgres` and all four TLS/CA file settings |
| `MINICLOUD_TLS_CERT_FILE` | `""` | Coordinator | `internal/config/config.go`, `internal/pki/pki.go` | Server TLS certificate PEM path (required with `on`; ignored with `off`; must pair with key and be valid now) |
| `MINICLOUD_TLS_KEY_FILE` | `""` | Coordinator | `internal/config/config.go`, `internal/pki/pki.go` | Server TLS private key PEM path (required with `on`; mode `0600`/`0400`, owner UID) |
| `MINICLOUD_TLS_CLIENT_CA_FILE` | `""` | Coordinator | `internal/config/config.go`, `internal/pki/pki.go` | MiniCloud CA certificate PEM path used to verify node mTLS certificates (required with `on`; single CA cert, valid now) |
| `MINICLOUD_CA_KEY_FILE` | `""` | Coordinator | `internal/config/config.go`, `internal/pki/pki.go` | MiniCloud CA private key PEM path (required with `on` in all setups for enrollment/renewal; PKCS#8 ECDSA P-256, mode `0600`/`0400`, owner UID) |
| `MINICLOUD_AUDIT_RETENTION` | `0` (keep forever) | Coordinator | `internal/config/config.go`, `internal/coordinator/sweeper.go` | Audit event retention duration (Go duration, read in both `off` and `on` modes; `0` or unset keeps forever; `< 24h`, negative, or unparsable refuses startup) |
| `MINICLOUD_RATE_LIMIT_RPS` | `200` | Coordinator | `internal/config/config.go`, `internal/api/limits.go` | Per-client `POST /v1/jobs` token-bucket refill rate (requests/sec) under `on`; positive integer (`<= 0` or non-int refused) |
| `MINICLOUD_RATE_LIMIT_BURST` | `400` | Coordinator | `internal/config/config.go`, `internal/api/limits.go` | Per-client `POST /v1/jobs` token-bucket burst size under `on`; positive integer (`<= 0` or non-int refused) |
| `MINICLOUD_CLIENT_MAX_OPEN_JOBS` | `1000` | Coordinator | `internal/config/config.go`, `internal/storage/postgres/repository.go` | Strict per-client cap on non-terminal jobs under `on`; positive integer (`<= 0` or non-int refused) |
| `MINICLOUD_GLOBAL_MAX_OPEN_JOBS` | `10000` | Coordinator | `internal/config/config.go`, `internal/storage/postgres/repository.go` | Global cap on non-terminal jobs in both `off` and `on` modes (bounded by concurrent submitters); positive integer (`<= 0` or non-int refused) |
| `MINICLOUD_MAX_CONNS` | `256` | Coordinator | `internal/config/config.go`, `internal/api/connlimit.go` | Maximum concurrent TCP connections from all non-exempt addresses together, over all listen addresses; when full, a new one is closed at once. Loopback and `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` are not counted, so it has no effect in `off` mode, which is loopback-only. Positive integer (`<= 0` or non-int refused) |
| `MINICLOUD_MAX_CONNS_PER_ADDRESS` | `64` (placeholder) | Coordinator | `internal/config/config.go`, `internal/api/connlimit.go` | Open connections from one source address at once; one more is closed at accept, before TLS. `0`: off; negative refused |
| `MINICLOUD_AUTH_FAILURES_BEFORE_BAN` | `20` (placeholder) | Coordinator | `internal/config/config.go`, `internal/api/connlimit.go` | Failed authentications from one address within the window that start a ban: refused API or enrollment tokens and refused node certificates (a request with no credential does not count, nor does an expired certificate signed by the MiniCloud CA). `0`: off; negative refused |
| `MINICLOUD_AUTH_FAILURE_WINDOW` | `1m` (placeholder) | Coordinator | `internal/config/config.go`, `internal/api/connlimit.go` | Length of that window (Go duration, at least `1s`) |
| `MINICLOUD_AUTH_BAN_DURATION` | `5m` (placeholder) | Coordinator | `internal/config/config.go`, `internal/api/connlimit.go` | How long new connections from a banned address are closed at accept (Go duration, at least `1s`) |
| `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` | `""` | Coordinator | `internal/config/config.go`, `internal/api/connlimit.go` | IP addresses or CIDR ranges, comma-separated, that are never limited or banned and do not count for `MINICLOUD_MAX_CONNS`; loopback is always exempt. An empty entry, a host name, a zone or a range with host bits set (`10.0.0.5/24`) is refused |
| `MINICLOUD_LIMIT_IPV6_PREFIX` | `64` | Coordinator | `internal/config/config.go`, `internal/api/connlimit.go` | IPv6 sources are counted per prefix of this length (32 to 128) |
| `MINICLOUD_LIMIT_TABLE_MAX` | `100000` (placeholder) | Coordinator | `internal/config/config.go`, `internal/api/connlimit.go` | Most addresses tracked at once; must be larger than `MINICLOUD_MAX_CONNS`, or startup is refused |
| `MINICLOUD_CA_FILE` | `""` | Worker, `mc`, `mcbench` | `internal/config/config.go`, `internal/pki/pki.go` | CA certificate PEM path for verifying an `https://` coordinator (required with `https://`; refused with `http://`) |
| `MINICLOUD_NODE_CERT_FILE` | `""` (`<MINICLOUD_NODE_STATE_DIR>/node.crt`) | Worker, `mcbench` | `internal/config/config.go`, `internal/worker/enroll.go` | Node mTLS client certificate PEM path |
| `MINICLOUD_NODE_KEY_FILE` | `""` (`<MINICLOUD_NODE_STATE_DIR>/node.key`) | Worker, `mcbench` | `internal/config/config.go`, `internal/worker/enroll.go` | Node mTLS private key PEM path (mode `0600`/`0400`, owner UID) |
| `MINICLOUD_TOKEN_FILE` | `""` | `mc`, `mcbench` | `internal/pki/token.go` | Bearer token file path (mode `0600`/`0400`, owner UID; checked before `MINICLOUD_TOKEN`; refused with `http://`) |
| `MINICLOUD_TOKEN` | `""` | `mc`, `mcbench` | `internal/pki/token.go` | Bearer token (`mct_...`; fallback after `MINICLOUD_TOKEN_FILE` and before `$XDG_CONFIG_HOME/minicloud/token` which is `https://`-only; explicit token refused with `http://`) |
| `MINICLOUD_CONTAINER_JOBS_ENABLED` | `false` | Coordinator | `internal/config/config.go`, `internal/coordinator/tasks.go` | Enable `container` task registration (`true`/`false` any case via `getStrictBoolEnv`; `true` requires `MINICLOUD_AUTH_MODE=on`, refused at startup under `off` or invalid boolean) |
| `MINICLOUD_CONTAINER_IMAGES` | `""` | Coordinator | `internal/config/config.go`, `internal/executor/container` | Comma-separated digest allowlist (`<ref>@sha256:<64 lowercase hex>`, no empty entry); read and required when `MINICLOUD_CONTAINER_JOBS_ENABLED=true` |
| `MINICLOUD_WORKER_CONTAINER_ENABLED` | `false` | Worker | `internal/config/config.go`, `internal/worker/container.go` | Enable worker `container` task (`true`/`false` any case via `getStrictBoolEnv`; builds the task only with mTLS — `https://` coordinator URL and node certificate — and passing self-check) |
| `MINICLOUD_WORKER_DOCKER_PATH` | `/usr/bin/docker` | Worker | `internal/config/config.go` | Absolute, clean path to the Docker CLI binary (never looked up in `PATH`; read and validated only when `MINICLOUD_WORKER_CONTAINER_ENABLED=true`) |
| `MINICLOUD_WORKER_DOCKER_HOST` | `""` | Worker | `internal/config/config.go` | Rootless Docker socket URI (`unix://<absolute clean socket path>`); required, read and validated only when `MINICLOUD_WORKER_CONTAINER_ENABLED=true` |
| `MINICLOUD_WORKER_CONTAINER_IMAGES` | `""` | Worker | `internal/config/config.go`, `internal/executor/container` | Comma-separated digest allowlist (`<ref>@sha256:<64 lowercase hex>`, no empty entry); required, read and validated only when `MINICLOUD_WORKER_CONTAINER_ENABLED=true` |
| `MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL` | `5m` | Worker | `internal/config/config.go`, `internal/worker/container.go` | Capability refresh period (ADR-0026 Section 8a.3): the container self-check, without the startup reaper, is rerun this often and `container` is advertised or withdrawn without a restart. Go duration, 30s to 1h (placeholders, not measured); out of range refuses startup. Read and validated only when `MINICLOUD_WORKER_CONTAINER_ENABLED=true` |
| `MINICLOUD_TEST_DATABASE_URL` | `""` | Test Suites | `internal/storage/postgres/testhelper_test.go` | Isolated database URL for PostgreSQL integration tests (DB name must end in `_test`) |

How to choose the per-address limits: [Remote access](runbooks/remote-access.md), Section 7 (ADR-0028 Section 18.4).

The three `MINICLOUD_RESOURCE_MEMORY_*` settings are all-or-none (`[Decided]`): setting some without the others stops coordinator startup with an error naming the first missing key; with none set, `POST /v1/jobs` with `requirements.memory_mb` is rejected with `400 INVALID_REQUEST`. All six placement and resource-memory variables above are read by the coordinator only (the worker receives `memory_reserve_mb` per assignment in `resource_check`). The cool-down and the unplaceable limit are described in [ADR-0023](adr/0023-resource-aware-placement.md) Sections 7.2 and 6.1 (`[Decided]`).

Malformed or unparseable numeric or duration values stop service startup with an error naming the variable; unset or empty values take their defaults. Coordinator validation requires `MINICLOUD_DEFAULT_MAX_ATTEMPTS` to be between 1 and 20, and grace values (`MINICLOUD_STARTUP_GRACE_PERIOD` and `MINICLOUD_OUTAGE_GRACE_WINDOW`) to be at least the lease duration (`MINICLOUD_LEASE_DURATION`).

Database container provisioning in `deployments/docker-compose.yml` also uses:
- `POSTGRES_USER` (default: `postgres`)
- `POSTGRES_PASSWORD` (required in `.env`)
- `POSTGRES_DB` (default: `minicloud`)
- `POSTGRES_PORT` (default: `5433`, mapped to container port `5432`)

### Several coordinator URLs (RA-6)

`MINICLOUD_COORDINATOR_URL` (and `mc submit --coordinator-url`) may list several URLs of the **same** coordinator in order, for example `https://10.0.0.5:8443,https://coord.vpn.example:8443` (ADR-0028 Section 18.2 RA-6). It is used by the worker (enroll, certificate renewal, register, poll, heartbeat, lease renewal, result, decline) and by every `mc` command.

- With more than one entry, each must be `https://host[:port]` (no user, path or query). Spaces around an entry are trimmed; an empty or repeated entry stops the worker at startup and fails the `mc` command. One URL behaves exactly as before, plain `http://` on loopback included.
- Every host is verified under its own name against the one `MINICLOUD_CA_FILE`, so each name must be in the coordinator's server certificate (`coordinator ca issue-server --host` once per name).
- A request goes to the URL that last worked. It moves to the next URL only when the TCP connection or the TLS handshake failed, before any byte of the request was sent; a URL whose certificate fails verification never receives the token, the body or the node certificate. An HTTP answer (401, 503, ...) or a connection lost after the request was sent goes to the caller unchanged, so a submit or a result commit is never sent twice by this feature.
- Each connection attempt has its own limit of 3 s [Decided: orchestrator, 2026-12-23; a constant, not a setting] (`pki.ConnectAttemptLimit`), inside the caller's deadline, so one dead address does not use up the worker's 15 s request timeout or a lease renewal.
- The client does **not** move back to an earlier URL by itself: it stays on the one that worked until that one fails, then tries the others in list order.
- If every URL fails, the error names each URL and why. A proxy set with `HTTPS_PROXY` is used for each URL tried.
- `mcbench` takes one URL only and refuses a list.

## CLI Usage

### Short commands (V4-S1)

`mc` alone shows the six commands people need most, `mc help` all short commands, `mc help all` the older ones too. Every older command keeps its output, exit codes and requests.

| Command | What it does |
|---|---|
| `mc setup` | asks for the coordinator address, CA file and token file and saves them; `--address`, `--ca-file`, `--token-file` answer without questions |
| `mc status` | coordinator ready, token accepted, workers healthy; exit code 1 if something is wrong |
| `mc run echo hello`, `mc run sleep 5s`, `mc run sha256_loop x --times 1000` | start a job; every job takes `--memory 2GB` (1 GB is 1024 MB) and `--timeout 10m` (default 1 minute) |
| `mc run container <image@sha256:...> --memory 512MB -- go test ./...` | start a container job; image, memory and command are all required, `mc` has no default for them |
| `mc list [--state failed] [--limit 20] [--after <cursor>] [--all]` | your own jobs, newest first; `--all` is every job and needs `jobs:read_all` or `admin`, also for an administrator |
| `mc show <job>`, `mc wait <job>`, `mc stop <job>` | `wait` ends with exit code 0 only if the job succeeded; `stop` prints which job it stops; `mc stop last` shows the job and asks first, `mc stop` with a short or whole ID does not ask |
| `mc machines` | workers, and for an administrator the enrolled machines |
| `mc machines add`, `approve`, `pause [--wait]`, `resume`, `remove` | `approve` shows the fingerprint and asks; `remove` shows the machine and asks, and also takes a whole worker ID (`mint-1`) or a unique machine name |
| `mc people add <name>`, `mc people remove <name>` | `add` prints the token once; `remove` asks. For the only administrator it says so, and `--yes` also needs `--last-admin`; the way back is Part C of [restore.md](runbooks/restore.md) |
| `mc history [--since 24h]` | the audit list |

`status`, `list`, `show`, `machines` and `history` take `--json`.

- **`<job>`** is a whole job ID, `last`, or 4 or more characters from the start of the ID's last part (`cc36` for `job_4_cc36fcb7c9f5`; the first characters are the same for every job). `mc` looks a short ID up in your own newest 1000 jobs. `last` is your newest job at that moment. Both come from the coordinator (`GET /v1/jobs`) and nothing is remembered on the computer, so `last` belongs to the token in use: another terminal or program with the same token moves it. With `MINICLOUD_AUTH_MODE=off` it is the newest job of anybody. An administrator's `last` and short IDs also match only their own jobs; use the whole ID for others.
- **`<machine>`** is a machine ID or 4 or more characters from its start. `pause`, `resume` and `remove` also take a whole worker ID, and `remove` a unique machine name. `approve` takes machine IDs only.
- **Several matches** (jobs, machines, or people with that name): `mc` lists them and does nothing.
- **Questions** need a terminal. Without one the command stops with an error unless `--yes` is given; no answer means no. `mc machines approve --yes` also needs `--fingerprint sha256:...`, and `mc people remove --yes` needs `--last-admin` for the only administrator.
- **A mistyped command** gets one suggestion and runs nothing.

### Settings file (V4-S1)

`mc setup` writes `$XDG_CONFIG_HOME/minicloud/config.json` (normally `~/.config/minicloud/config.json`), mode 0600:

```json
{
  "coordinator_url": "https://192.168.1.10:8443",
  "ca_file": "/home/me/minicloud/ca.crt",
  "token_file": "/home/me/minicloud/token"
}
```

- It holds the path of the token file, never the token. `mc` refuses a token file, and a settings file, that other users can read or write.
- Options win over environment variables, and environment variables win over this file. With `MINICLOUD_COORDINATOR_URL` set, a broken settings file is ignored. No settings file is fine; a link to a missing file is an error.
- `ca_file` and `token_file` are used only when `mc` talks to the `coordinator_url` of the same file, so the saved token never goes to another coordinator.
- Only `mc` reads this file; the worker and the coordinator do not.

### Older commands

From `mc help all`:

```text
MiniCloud CLI (mc)

Usage:
  mc submit --task <type> --payload <json> [--timeout <sec>] [--max-attempts <num>]
  mc get <job_id>
  mc attempts <job_id>
  mc workers

Environment Variables:
  MINICLOUD_COORDINATOR_URL   Coordinator HTTP API base URL (default: http://127.0.0.1:8080), or an
                              ordered comma-separated list of https URLs tried in turn
```

Subcommands:
- `mc submit --task <type> --payload <json> [--timeout <sec>] [--max-attempts <num>]`: Submits a job to the coordinator (`--coordinator-url` overrides `MINICLOUD_COORDINATOR_URL`). Allowlisted task types are `echo`, `sleep`, and `sha256_loop`.
- `mc get <job_id>`: Displays job status, current attempt ID, timestamps, and execution output.
- `mc attempts <job_id>`: Lists all attempts recorded for a job, including assigned worker, attempt state, and exit code.
- `mc workers`: Displays active registered workers, health status, capacity slots, and last heartbeat timestamps.
- `mc admin worker drain <worker_id> [--wait [--timeout 10m]]` and `mc admin worker undrain <worker_id>` (`MINICLOUD_AUTH_MODE=on` only, admin token; V3-3b, [ADR-0026](adr/0026-node-agent-evolution.md) Section 7.2): a drained worker gets no new attempt while its running attempts finish; the drain survives worker restarts and re-registration until `undrain`. `--wait` then reads `GET /v1/workers` every second until the worker is `DRAINING` with `available_slots == total_slots` and prints `worker drained and idle: <id>`. Exit codes: `0` done, `2` `--timeout` passed first (the drain stays in place; the worker still runs attempts), `1` any other error (unknown worker, the worker was undrained while waiting, bad arguments). See [Worker Drain and Upgrade Runbook](#worker-drain-and-upgrade-runbook).

## HTTP routes (summary)

The HTTP API is implemented in `internal/api` and fully specified in [protocol.md](protocol.md):

### System Health
- `GET /healthz` - Basic coordinator service liveness check (returns HTTP 200 `{"status":"ok"}`).
- `GET /readyz` - Readiness probe verifying database reachability via `repo.Ping` (returns HTTP 200 or HTTP 503 `SERVICE_UNAVAILABLE`).
- `GET /metrics` - Prometheus text format `0.0.4` (V3-5c, [ADR-0028](adr/0028-operations-backup-metrics.md) Section 5). Open with `MINICLOUD_AUTH_MODE=off`; with `on` it needs a token with `metrics:read` (or `admin`): `mc admin client create prometheus --scopes metrics:read`, then `mc admin token create`. No setting: job and worker counts are cached for 15 s. Series and labels: [protocol.md](protocol.md) Section 3.7.

### Job Lifecycle
- `POST /v1/jobs` - Submit a new job payload. Returns HTTP 201 `CREATED` with job metadata.
- `GET /v1/jobs` - List the caller's own jobs, newest first, in pages ([protocol.md](protocol.md) Section 3.8).
- `GET /v1/jobs/{id}` - Fetch job details and execution result.
- `GET /v1/jobs/{id}/attempts` - List execution attempts for a job.
- `POST /v1/jobs/{id}/cancel` - Request cancellation. A queued job is cancelled immediately. For a running job the coordinator records `CANCEL_REQUESTED`; the worker learns of it through the lease renewal response ([ADR-0016](adr/0016-cancellation-semantics.md), [protocol.md](protocol.md)). Returns HTTP 200.

### Worker Protocol
- `POST /v1/workers/register` - Register a worker, its capacity slots, and supported task types.
- `POST /v1/workers/{id}/heartbeat` - Send periodic liveness ping and report available capacity slots.
- `POST /v1/workers/{id}/poll` - Poll for next available job assignment (claims assigned work under default `round_robin` or pulls work under selectable `fifo_pull`).
- `POST /v1/jobs/{id}/attempts/{attempt_id}/result` - Report completion or failure of an assigned attempt.
- `POST /v1/jobs/{id}/attempts/{attempt_id}/renew` - Renew an active attempt lease and receive cancellation notifications.
- `GET /v1/workers` - Operator endpoint listing registered workers.
- `POST /v1/admin/workers/{id}/drain`, `POST /v1/admin/workers/{id}/undrain` - Drain or undrain a worker (`MINICLOUD_AUTH_MODE=on` only, `admin` scope, audited; [protocol.md](protocol.md) Section 9.2). A drained worker's poll answers 204 and its heartbeat response carries `"draining": true`.

### Node Routes (V2-1, local-only)
- `POST /v1/nodes/register` - Register or update a node and its hardware/capability manifest.
- `POST /v1/nodes/{node_id}/telemetry` - Report periodic node resource telemetry and receive the coordinator-assigned telemetry interval.
- `GET /v1/nodes` - List registered nodes.
- `GET /v1/nodes/{node_id}` - Fetch a single node's manifest and latest telemetry.

## Security

Security documentation and risk tracking are maintained in [security/findings.md](security/findings.md) and [security/threat-model.md](security/threat-model.md). With `MINICLOUD_AUTH_MODE=off` (default), coordinator and worker HTTP endpoints are unauthenticated (accepted risk SEC-004) and non-loopback `MINICLOUD_HTTP_ADDR` values are refused at startup (OD-40 A). With `MINICLOUD_AUTH_MODE=on`, TLS 1.3, bearer tokens, node mTLS with owner approval, scopes, rate/queue/connection limits, and transactional `audit_events` are enforced ([ADR-0025](adr/0025-authentication-and-transport-security.md)). Field sizes, task parameters, and timeouts are bounded as specified in [security/field-limits.md](security/field-limits.md).

### Enabling `MINICLOUD_AUTH_MODE=on` (Runbook)
1. Initialize the MiniCloud CA and server certificate (with `MINICLOUD_TLS_*` and `MINICLOUD_CA_KEY_FILE` set):
   - `coordinator ca init [--force]`
   - `coordinator ca issue-server --host <ip-or-dns> [--host <name> ...] [--force]` (pass every name or IP clients and workers will use, e.g. `--host <lan-ip> --host mc-coord --host 127.0.0.1`)
2. Bootstrap the initial admin client and token (with `MINICLOUD_DATABASE_URL` set):
   - `coordinator admin bootstrap --name <admin-name>` (prints the `mct_` token once; if the only admin token is lost, disable that row in `api_clients` and re-run `admin bootstrap`).
3. Start `coordinator` with `MINICLOUD_AUTH_MODE=on`, `MINICLOUD_STORAGE_DRIVER=postgres`, and the four TLS/CA file variables. For multi-machine use, bind `MINICLOUD_HTTP_ADDR` to the specific LAN IP that workers use rather than `0.0.0.0` ([ADR-0027](adr/0027-multi-machine.md) Section 3.2).
4. Create an enrollment token (`mc admin enroll-token create [--node <uuid>] [--expires 1h]`), run `worker enroll --token-file <path> [--display-name <name>] [--force]` on the worker machine, verify the logged SHA-256 fingerprint, and approve with `mc admin node approve <node_id>`.

For a step-by-step remote worker setup (router reservation, firewall, static binary, `/etc/hosts`, enrollment, and troubleshooting), see [runbooks/remote-worker.md](runbooks/remote-worker.md).

To stop a worker trusting its coordinator (for example when the coordinator machine may be hacked), run `worker distrust [--reason <text>] [--state-dir <dir>] [--ca-file <file>]` on the worker machine. It records every certificate of the CA file in `distrusted-cas`, writes the `DISTRUSTED` marker and deletes the node key and certificate; the worker then exits with status 78 at startup or within about a second while running, and sends nothing more to the coordinator. `worker enroll` refuses a distrusted CA, and a successful enrollment against a new CA removes the marker ([ADR-0028](adr/0028-operations-backup-metrics.md) Section 21). Steps, remote use and undo: [runbooks/worker-distrust.md](runbooks/worker-distrust.md).

### Worker Drain and Upgrade Runbook
With `MINICLOUD_AUTH_MODE=on` ([ADR-0026](adr/0026-node-agent-evolution.md) Section 7.5, owner OD-50 B, OD-51 A):

1. **Drain and wait until idle** (for each worker process on the machine):
   `mc admin worker drain <worker_id> --wait`
   The coordinator marks the worker `DRAINING`, stops assigning or dispatching new attempts to it (poll returns `204`), and lets running attempts finish normally.
2. **Stop the agent** (`SIGTERM` / service stop):
   Once `--wait` exits `0`, nothing is running, so nothing is cancelled and no managed container exists.
3. **Replace and start**:
   Replace `bin/worker` with the new binary and start it with the same `MINICLOUD_WORKER_ID`. The agent re-registers and stays `DRAINING` across the restart (`OD-50 B`).
4. **Undrain**:
   `mc admin worker undrain <worker_id>`
   The coordinator restores the worker to `HEALTHY`, and the agent resumes polling.

**If you skip the drain:** stopping the worker with `SIGTERM` cancels running attempts, the container stop path ([ADR-0024](adr/0024-docker-executor.md) Section 7.4) removes their containers, and the jobs retry after lease expiry. If the worker is killed (`SIGKILL`), any leftover managed containers are removed by the new process's startup reaper (same `MINICLOUD_WORKER_ID`) or by a sibling's deadline reaper ([ADR-0024](adr/0024-docker-executor.md) Section 7.6); V3-3 never re-adopts running containers across a restart (`OD-51 A`).
