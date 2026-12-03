Moved from the README by README-1 (2026-12-03).

# MiniCloud Quick Start

## At a glance

| Area | Current implementation |
|---|---|
| Control plane | Coordinator HTTP API, worker registration and heartbeats |
| Execution | Independent worker processes with bounded concurrent slots |
| Scheduling | Assignment-based round-robin by default; FIFO pull selectable |
| Reliability | Per-attempt leases, bounded retries, recovery and cancellation |
| Persistence | In-memory or PostgreSQL 16 storage |
| Interfaces | mc CLI and HTTP API |
| Current release | v1.3.0 · pre-production |

## 1. In-Memory Mode (Primary Quick Start)

The in-memory storage driver requires no external database container or configuration. All state (jobs, attempts, workers, nodes) is kept in process memory and is lost when the coordinator stops; use PostgreSQL mode for durable state.

Prerequisites: Go 1.27.4 and `make`. Run every command from the repository root. Terminals 1 and 2 stay in the foreground and log JSON; stop them with Ctrl-C when done.

Startup order: Start the coordinator first, wait until it is ready, then start the worker process, and finally submit jobs or inspect state with `mc`.

Port-busy advice: If port 8080 is busy (`ss -tulpn | grep 8080` or `ss -ltn | grep 8080`), the coordinator logs `address already in use` and exits. The worker and `mc` default to port 8080 and will silently talk to whatever foreign process is listening there. To use a different port (such as 18080), set `MINICLOUD_HTTP_ADDR=127.0.0.1:18080` when starting the coordinator, and set `MINICLOUD_COORDINATOR_URL=http://127.0.0.1:18080` for the worker and in your `mc` shell (`export MINICLOUD_COORDINATOR_URL=http://127.0.0.1:18080`). Note that while `mc submit` supports a `--coordinator-url` flag, other `mc` subcommands (`mc get`, `mc attempts`, `mc workers`) read `MINICLOUD_COORDINATOR_URL` from the environment.

Build all executables:

```bash
make build
```

Terminal 1: Start the coordinator in the foreground:

```bash
MINICLOUD_STORAGE_DRIVER=memory MINICLOUD_HTTP_ADDR=127.0.0.1:8080 ./bin/coordinator
```

Check first that nothing listens on the port (`ss -ltn | grep ':8080'` prints nothing). The coordinator logs `coordinator listening for requests` before it binds; if the next log line is `http server failed`, the port was busy. Wait until the coordinator is ready, or verify with the readiness probe:

```bash
until curl -sf http://127.0.0.1:8080/readyz >/dev/null; do sleep 0.5; done
```

Terminal 2: Start a worker process:

```bash
MINICLOUD_COORDINATOR_URL=http://127.0.0.1:8080 MINICLOUD_WORKER_ID=worker-1 MINICLOUD_WORKER_SLOTS=2 ./bin/worker
```

Wait for the worker to register (it logs `worker successfully registered with coordinator`) before running commands in Terminal 3.

Terminal 3: Interact with the system using `mc`:

Check registered workers:

```bash
./bin/mc workers
```

Output:
```text
Registered Workers (1 total):
WORKER ID   STATUS    AVAILABLE/TOTAL   LAST HEARTBEAT   TASKS
worker-1    HEALTHY   2/2               11:47:13         [echo sleep sha256_loop]
```

Submit an `echo` task:

```bash
./bin/mc submit --task echo --payload '{"message":"hello minicloud"}'
```

Output:
```text
Job Submitted Successfully!
  ID:           job_1_9fb43b921313
  Task:         echo
  State:        QUEUED
  Max Attempts: 3
```

Copy the `ID:` value from the submit output; the job ID is generated per submission and yours will differ from the one shown here. Wait about a second for the worker to pick the job up, then query it (repeat if `State` is still `QUEUED` or `RUNNING`):

```bash
./bin/mc get <job_id>
```

The IDs, attempt IDs and times in the outputs below come from one sample run.

Output:
```text
Job Details:
  ID:           job_1_9fb43b921313
  Task:         echo
  State:        SUCCEEDED
  Attempt ID:   att_1_46ceaa3f05b8
  Created At:   2026-10-28T11:47:14Z
  Updated At:   2026-10-28T11:47:14Z
  Result:
    Exit Code:  0
    Output:     {"echo":{"message":"hello minicloud"}}
```

Inspect attempt execution history:

```bash
./bin/mc attempts <job_id>
```

Output:
```text
Attempts for Job job_1_9fb43b921313 (1 total):
NO   ATTEMPT ID           WORKER     STATE       CLASS   EXIT   STARTED
1    att_1_46ceaa3f05b8   worker-1   COMPLETED           0      11:47:14
```

## 2. PostgreSQL Mode (Durable Persistence)

*(Note: The commands in this subsection describe the PostgreSQL provisioning path and are labeled designed, not executed; checked by code reading only)*

1. Copy `.env.example` to `.env` and set local credentials:

```bash
cp .env.example .env
```

Validate the Docker Compose configuration (the `-q` flag validates syntax without printing resolved passwords to the terminal):

```bash
docker compose --env-file .env -f deployments/docker-compose.yml config -q
```

2. Start the PostgreSQL container:

```bash
make db-up
```

3. Run database migrations:

`.env` is read by `make` and `docker compose`, not by the binaries. Do not `source` it into your interactive shell: `.env` also defines `MINICLOUD_TEST_DATABASE_URL`, and a subsequent `go test ./...` in that shell would run outage tests that stop and restart the shared PostgreSQL container. Build the executables first if not already done (`make build`), then run migrations passing only the required database URL in a subshell:

```bash
( export MINICLOUD_DATABASE_URL="$(grep -E '^MINICLOUD_DATABASE_URL=' .env | cut -d= -f2-)"; ./bin/migrate )
```

4. Start the coordinator with the PostgreSQL storage driver:

```bash
( export MINICLOUD_DATABASE_URL="$(grep -E '^MINICLOUD_DATABASE_URL=' .env | cut -d= -f2-)"; MINICLOUD_STORAGE_DRIVER=postgres ./bin/coordinator )
```

5. Start workers and submit jobs as shown in the in-memory quick start.
