# ADR 0028: Operations, Metrics, Reproducible Release, Backup and Restore (V3-5)

## Status

**Proposed (2026-12-18; design only, not implemented).** Task V3-5-ADR (branch `agent/claude/V3-5-ADR`, based on `origin/main` at `a8a46b1`). Builder: Claude Code.

Design only. No Go code, no migration, no script and no unit file ships with this ADR. Apart from the OD-26 row and the new OD rows in `docs/post-v1/OPEN_DECISIONS.md`, it edits no other document: every other change is listed as AM-n (Section 11) and applied by the slice that implements it. Owner questions are OD-57 to OD-62 (Section 12).

Builds on [ADR 0009](0009-postgres-persistence-and-driver.md) (PostgreSQL 16, pgx v5, image pinning), [ADR 0010](0010-migrations-policy.md) (forward-only migrations), [ADR 0012](0012-security-and-adversarial-testing-workflow.md) (gates, no invented numbers), [ADR 0025](0025-authentication-and-transport-security.md) (`on` mode, tokens, scopes) and [ADR 0027](0027-multi-machine.md) (the two-machine setup).

### Labels

- **[Decided: owner, 2026-12-18]**: an owner answer given for this task.
- **[Decided: source]**: an accepted ADR, the roadmap, `AGENTS.md`, a run record, or merged code at `a8a46b1` (confirmed by code reading unless marked otherwise).
- **[Proposed]**: this ADR's design choice; the implementing slice may refine it and records any change in its report.
- **[Proposed; placeholder]**: a number chosen for the design, not measured.
- **[Executed]**: run for this task on machine 1; output in `reports/claude/V3-5-ADR.md`.
- **[Inferred]**: reasoning from the cited code, tool documentation or general system knowledge, not run.
- **needs owner** / **needs Mint**: the step can only be done by the owner, or with machine 2 (Mint).
- A label on the first line of a section or table covers every statement in it that has no label of its own.

No size, duration or throughput in this ADR is measured. The database size and the dump and restore times are unknown until V3-5a and the drill (Section 4.4).

## 1. Context

- V3-5 is "Prometheus metrics, operational docs, reproducible release from a clean checkout ... Backup procedure and a tested restore drill with a recorded result, designed to the RPO/RTO in OD-26 (C8 ...)", with the exit criterion "clean-checkout setup from the README" [Decided: `docs/post-v1/ROADMAP.md` V3-5 row]. The V3 gate also needs "Restore drill result recorded (C8, after OD-26)" [Decided: same file, V3 gate row].
- **OD-26 RPO: at most 6 hours of data loss** [Decided: owner, 2026-12-18]. The RTO was not stated; this ADR proposes 1 hour (OD-57).
- `AGENTS.md` Hard rule 11: a database URL is exported, never put on a command line. Hard rule 12: no agent reads, dumps or copies the owner's `minicloud` database [Decided: `AGENTS.md` section 3]. So every step in this ADR that touches `minicloud` is **owner-run**; agents build and test the same scripts only against their own `minicloud_<agent>_test` database.

### 1.1 The real setup

[Decided: `docs/runs/2026-12-18-two-machine.md`, `docs/runbooks/remote-worker.md`, `deployments/docker-compose.yml`]

| Item | Fact |
|---|---|
| Machine 1 (Zorin) | Laptop. May be off or asleep at any scheduled time [Decided: owner, 2026-12-18]. |
| PostgreSQL | Container `minicloud-postgres`, image `postgres:16-alpine`, published on `127.0.0.1:5433` only (`deployments/docker-compose.yml:11`), data in the named volume `minicloud_pgdata` (`deployments/docker-compose.yml:13`), `restart: unless-stopped`. The owner database name defaults to `minicloud` (`deployments/docker-compose.yml:9`). The same volume holds the test databases. |
| Coordinator | Started by hand in a terminal with `coordinator.env` (runbook Step 3), `MINICLOUD_AUTH_MODE=on`, bound to `192.168.1.25:8443`. The database URL is read from `~/MiniCloud/.env` into the environment, never typed. |
| TLS files | `~/.config/minicloud-tls/` on Zorin: `ca.crt`, `ca.key`, `server.crt`, `server.key`, `admin.tok` (runbook Steps 3 to 5). These are files, not database rows. |
| Firewall | `ufw` active on Zorin: incoming only `22/tcp` and `8443/tcp` from `192.168.1.14`. An SSH server runs on Zorin. |
| Machine 2 (Mint) | The owner's always-on home file server on the same Wi-Fi, `192.168.1.14`; suspend masked, lid closed; runs `minicloud-worker` under systemd. How files reach Mint today (SSH server on Mint? Samba or NFS share?) is **unknown** (OD-59). |
| Tools on Zorin | `gpg`, `rsync`, systemd 255 [Executed: `which`, `systemctl --user --version`]. Tools on Mint: unknown. |

### 1.2 What exists today

| Area | Exists | Gap |
|---|---|---|
| Backup | Nothing. `make db-down` keeps the volume (`Makefile`, target `db-down`). | No dump, no schedule, no copy off the laptop. |
| Restore | Nothing. | No procedure, no drill, no RTO. |
| Metrics | Logs (`log/slog`) and `GET /healthz`, `GET /readyz` (`internal/api/server.go:161`, `internal/api/server.go:162`). No `/metrics` and no metrics library [Decided: `grep` for `metrics`, `expvar`, `pprof` in non-test Go code found nothing; Executed]. | C9. |
| Pool | `pgxpool` built in `cmd/coordinator/main.go:237`, `MaxConns` from `MINICLOUD_DB_MAX_CONNS` (default 20, `internal/config/config.go:304`). pgx `v5.13.0` exposes `pgxpool.Stat` (acquire count and duration, empty and cancelled acquires, idle, total, max) [Decided: `go.mod`, module source]. | Not exported. |
| Release | `docs/release/RELEASE_CHECKLIST.md` builds with `-trimpath`, `-s -w`, `-X .../internal/version.Version=<tag>`, and makes a deterministic tarball with `SOURCE_DATE_EPOCH`, sorted entries, owner `0`, `gzip -n`; `v1.0.0` to `v1.4.0` were published this way. | No `make` target; no recorded "build twice, compare" check; `make build` (the README path) has no `-trimpath` and takes its version from `git describe --tags --always --dirty` (`Makefile:4`). |
| Runbooks | `docs/runbooks/remote-worker.md`, `docs/runbooks/mcworker-rootless-docker.md`. | No index; coordinator start and stop live only inside the remote-worker runbook (Step 7). |
| Admin recovery | `coordinator admin bootstrap` refuses while an enabled admin client exists (`internal/storage/postgres/auth.go:226`). | If `admin.tok` is lost, a restored database has an admin that nobody can use (G1, Section 4.6). |

## 2. Recovery objectives

| Objective | Value | Label |
|---|---|---|
| RPO | at most 6 hours of committed data | [Decided: owner, 2026-12-18] |
| RTO | 1 hour from "decide to restore" to "the coordinator serves `/readyz` and a job reaches `SUCCEEDED`" on machine 1 with Docker and the repository still working | [Proposed; placeholder] (OD-57) |
| Out of RTO scope | Reinstalling the OS on a new disk, installing Docker and Go, cloning the repository | [Proposed] (OD-57 C covers it) |

Why 6 hours is easy here [Inferred]: the database only changes while Zorin is awake, because PostgreSQL and the coordinator both run on Zorin. A dump every 6 hours of wall-clock time, with a catch-up run when the laptop wakes, therefore never leaves more than 6 hours of writes unprotected. While Zorin sleeps no data is written, so a missed slot loses nothing.

**The off-machine part of the RPO holds only while both machines are on the home Wi-Fi.** If Zorin is away from home, local dumps still run every 6 hours, but they protect against database damage, not against loss of the laptop. The copy to Mint catches up when Zorin is home again (Section 3.5). [Proposed; disclosed limit]

## 3. Backup

### 3.1 Method: logical dump, custom format

[Proposed]

| Option | RPO it can meet | Cost here | Verdict |
|---|---|---|---|
| **`pg_dump -Fc` of the `minicloud` database, every 6 h** | 6 h, the owner's target | One command through `docker exec`; no server configuration change; restorable into any PostgreSQL 16 or newer; one file per run | **Chosen** |
| Physical base backup (`pg_basebackup`) plus WAL archiving | minutes | `archive_mode`, `archive_command` and a WAL directory on the container; the base backup covers the whole cluster (test databases too); restore needs the same major version and a careful recovery setup | Rejected: complexity buys an RPO nobody asked for |
| Copy of the `minicloud_pgdata` volume | depends | Unsafe while the server runs (torn files); needs the container stopped; copies the test databases | Rejected |

`pg_dump` reads one consistent snapshot while the coordinator keeps running; it takes `ACCESS SHARE` locks, so it blocks a migration's DDL for its duration but not normal reads and writes [Inferred: PostgreSQL 16 `pg_dump` documentation]. The dump uses the `pg_dump` inside the container, so the client version always equals the server version (16) [Inferred].

### 3.2 The command: no password anywhere

[Proposed] The backup runs `pg_dump` inside the container over its local socket, the way `AGENTS.md` section 9 already runs `psql`. No URL and no password is used, typed, exported or written, so Hard rule 11 holds by construction:

```bash
umask 077
docker exec minicloud-postgres sh -c 'pg_dump -U "$POSTGRES_USER" -d "$1" -Fc' sh "$DB" > "$TMP"
```

- `$DB` is `minicloud` by default and must match `^minicloud(_[a-z0-9]+_test)?$` before it is used; agent tests pass `minicloud_<agent>_test`. Any other name is refused. [Proposed]
- The dump is written to a temporary name in the target directory and renamed only after the checks in Section 3.6 pass, so a failed run never leaves a file that looks complete. [Proposed]
- The same run writes a `.counts` file: row counts of the main tables and jobs by state, read in the same `docker exec` session right before the dump. The drill compares against it (Section 4.2 step 4). [Proposed]
- File name: `minicloud-<UTC yyyymmddThhmmssZ>-schema<N>.dump` plus `.sha256`, where `N` is the highest `schema_migrations.version` read in the same run (for example `schema17`). [Proposed]

### 3.3 Schedule and catch-up

[Proposed] Every 6 hours at 00:00, 06:00, 12:00 and 18:00 local time, plus once as soon as possible after a missed slot. **Who runs it is OD-58.** The recommended form (OD-58 A) is a systemd **user** timer on Zorin:

```ini
# ~/.config/systemd/user/minicloud-backup.timer (sketch, V3-5a writes the real file)
[Timer]
OnCalendar=*-*-* 00/6:00:00
Persistent=true
RandomizedDelaySec=5min
```

- `Persistent=true` runs a missed slot at the next boot or login; a slot that passes during suspend runs right after resume [Inferred: `systemd.timer(5)`].
- A user timer runs only while the owner's user manager runs (logged in, or `loginctl enable-linger`). On a laptop where the owner logs in, that covers the time the database is written [Inferred].
- **Before every migration** (`./bin/migrate`, a release upgrade) the owner runs the same backup by hand first: migrations are forward-only, so a dump is the only way back (ADR-0010) [Proposed; runbook step].

### 3.4 Where the copies go and how long they stay

[Proposed; placeholder counts]

| Copy | Location | Retention |
|---|---|---|
| Local | `~/minicloud-backups/` on Zorin, directory `0700`, files `0600` | the last 8 dumps (48 h) |
| Off-machine | a directory on Mint (OD-59), owned by one account, `0700` / `0600` | the last 8 dumps plus the newest dump of each of the last 14 days |
| Before a migration | `~/minicloud-backups/pre-migrate/` | kept until the owner deletes it |

Local copies protect against a damaged database or volume (a bad migration, `docker volume rm`, a corrupt page). They do not protect against losing the laptop's disk; the Mint copy does. Disk use is unknown until the first dump (Section 4.4).

### 3.5 Getting the copy to Mint, and when Mint is unreachable

[Proposed; transport is OD-59]

1. The dump and checks complete locally first. The copy step runs after, and its failure never deletes or hides the local dump.
2. The copy step sends **every local dump that Mint does not have yet** (`rsync` of the directory, not of the newest file), so a missed copy is caught up by the next run.
3. After the copy, the `.sha256` is checked **on Mint** (or by reading the file back), and only then is the run marked "off-machine OK".
4. If Mint is unreachable (off, other network, Zorin away from home): the unit exits non-zero, the journal records `offsite copy failed: <class>` (no paths of secrets, no URLs), and the local retention keeps at least every dump not yet copied, up to 7 days, before the oldest is pruned. [Proposed; placeholder]
5. The owner checks with one command (`systemctl --user list-timers` and the last `offsite OK` line in `journalctl --user -u minicloud-backup`); the ops runbook (V3-5d) says so.

### 3.6 What the dump contains, and how it is protected

[Decided: migrations `000001` to `000017`] A dump of `minicloud` contains every table: `jobs` (payloads), `results` (task output), `attempts` (lease token **hashes**), `api_clients` and `api_tokens` (token SHA-256 digests), `enrollment_tokens`, `node_credentials` (certificate fingerprints), `nodes`, `node_telemetry`, `workers`, `audit_events`, `job_events`. The digests cannot be turned back into tokens, but **a restored copy accepts every token that was live when it was dumped** [Inferred]. So:

- **Permissions** [Proposed]: `umask 077`; directories `0700`, files `0600`, on both machines; the Mint directory belongs to one account, not a share open to the household.
- **Encryption of the off-machine copy is OD-60.** Local copies stay unencrypted on the owner's own disk (same protection as the live volume).
- **Not in the dump** [Proposed]: the files in `~/.config/minicloud-tls/`. `ca.key` is the root of trust, so it is not copied off the laptop by default. After a total loss of Zorin the owner makes a new CA and re-enrolls Mint, which the runbook already covers (Mint was re-enrolled after the revoke check of the 2026-12-18 run, `HEALTHY` again at 15:27:00, `docs/runs/2026-12-18-two-machine.md`; that run did not time re-enrollment on its own).

### 3.7 Integrity check

[Proposed] Every run, before the rename of Section 3.2:

1. `pg_dump` exit status 0 and a non-empty file.
2. `pg_restore --list` on the file succeeds (the archive's table of contents is readable), run inside the same container through `docker exec -i` with the file on stdin.
3. `sha256sum` written next to it.

This proves the file is a complete archive, not that it restores. Only the drill (Section 4) proves that, so the drill repeats on a schedule (Section 4.5).

## 4. Restore drill

### 4.1 Rules

[Proposed]

- **Never into the live database or the live container.** The drill restores into a separate, throwaway container that has no volume and no published port.
- The drill on the real `minicloud` dump is **owner-run** (Hard rule 12). Agents rehearse the same script with a dump of their own `minicloud_<agent>_test` database.
- No password on a command line: the throwaway container gets its password from an `--env-file` written `0600` into the drill directory, and the coordinator for step 6 reads its URL from that file into its environment.

### 4.2 Steps

[Proposed; V3-5b writes them as `scripts/restore-drill.sh` and a runbook]

1. **Start the clock.** Pick the dump: the newest on Mint (the disaster case) or local. Copy it to `~/minicloud-drill/<timestamp>/` (`0700`) and check its `.sha256`.
2. **Throwaway server:** `docker run -d --rm --name minicloud-restore-drill --env-file <drill>/pg.env --tmpfs /var/lib/postgresql/data postgres:16-alpine`. Same image tag as ADR-0009, already present, so no pull. `--tmpfs` means no volume to delete afterwards; `--rm` removes the container when stopped. No `-p`: nothing on the host or the LAN can reach it.
3. **Restore:** `docker exec -i minicloud-restore-drill pg_restore -U postgres -d postgres --create --exit-on-error < dump`. `--create` makes the database with the name stored in the dump.
4. **Prove the data** (before anything can change it), all with `docker exec ... psql` inside the drill container:
   - `SELECT max(version), count(*) FROM schema_migrations` equals the `schemaN` in the file name and the number of migration files in the checkout at that version (16 files today, `000015` unused, latest `17`).
   - Row counts of `jobs`, `attempts`, `results`, `job_events`, `api_clients`, `api_tokens`, `nodes`, `node_credentials`, `audit_events` are recorded, and the job counts by state are compared with the same query run on the live database just before the dump **by the owner** (the backup run writes these counts to a `.counts` file next to the dump, so the comparison needs no second access to the live database).
   - `SELECT count(*) FROM jobs j WHERE NOT EXISTS (SELECT 1 FROM job_events e WHERE e.job_id = j.id)` is `0` (every job has its history).
5. **Prove the schema the code expects:** run `./bin/migrate` against the drill database; expected `Database is already up to date. 0 migrations applied.` For that and step 6 the drill publishes nothing either: the binaries run in a second throwaway container, or the drill container is started with `-p 127.0.0.1:5434:5432` [Proposed; placeholder port, free on machine 1: Executed `ss -ltn`]. V3-5b picks one and records why.
6. **Prove it serves:** start `./bin/coordinator` with `MINICLOUD_STORAGE_DRIVER=postgres`, `MINICLOUD_AUTH_MODE=off` and `MINICLOUD_HTTP_ADDR=127.0.0.1:18080` [Proposed; placeholder port] against the drill database; `curl` `/readyz` is 200 and the log shows `schema_version` (`cmd/coordinator/main.go:266`); start one local worker; `mc submit --task echo`; the job reaches `SUCCEEDED`. `off` is refused on any non-loopback address, so the drill coordinator can never be reached by Mint's worker.
   - The restored copy may contain queued jobs. The drill coordinator will assign them to the drill worker. That is harmless (in-process allowlisted tasks only, on a copy) and is why step 4 runs first.
7. **Stop the clock** at `SUCCEEDED`. Record: dump size, restore time, total time, counts, schema version, commit of the checkout.
8. **Clean up:** stop the coordinator and worker, `docker stop minicloud-restore-drill` (removes it, `--rm`, and its tmpfs), `rm -r` the drill directory (it holds a copy of owner data).

### 4.3 A real restore (not the drill)

[Proposed] Same steps 1, 3 and 4, but into **a new database in the live container**: `createdb minicloud_restored_<date>` and `pg_restore -d minicloud_restored_<date>` (without `--create`), both through `docker exec`; then point `MINICLOUD_DATABASE_URL` in `~/MiniCloud/.env` at the new name and restart the coordinator. The damaged database is renamed, not dropped, until the owner decides (Hard rule 10). Workers reconnect by themselves; leases that were live at the dump time expire and are retried (at-least-once, ADR-0014).

### 4.4 Timing against the RTO

[Proposed] The drill measures and records: dump size, time to copy from Mint, `pg_restore` time, time to first `SUCCEEDED`. The result passes if the total is within the RTO (OD-57). No time is estimated here (ADR-0012 section 4): the database size is unknown, and an agent may not measure the owner database.

### 4.5 When the drill runs

[Proposed; placeholder] Once for the V3 gate (C8); then before every release tag that adds a migration, and at least every 3 months. A recorded drill is `docs/runs/<date>-restore-drill.md` in the format of `docs/runs/2026-12-18-two-machine.md`.

### 4.6 Gap G1: lost admin token after a restore

[Decided: code] `BootstrapAdmin` refuses when any enabled client holds `admin` (`internal/storage/postgres/auth.go:226`). If `~/.config/minicloud-tls/admin.tok` is lost together with the database, the restored database has an admin whose token nobody has, and bootstrap refuses. [Proposed] V3-5b documents the break-glass step: on the restored database, by the owner, disable that admin client with one `UPDATE api_clients SET disabled_at = now() WHERE ...` inside `psql`, then `coordinator admin bootstrap`. A code change (for example `admin bootstrap --replace` with local database access) is not proposed here; if wanted, it is a separate task.

## 5. Metrics (C9)

### 5.1 Endpoint and format

[Proposed]

- `GET /metrics` on the coordinator's existing listener, Prometheus text exposition format `0.0.4`.
- **Written with the standard library**, no `prometheus/client_golang`: a new dependency needs owner approval and an ADR (`AGENTS.md` section 1), and the series below need only counters, gauges and fixed-bucket histograms. A small `internal/metrics` package owns the registry; `tests/architecture` gains a rule that domain and storage do not import it (they report through interfaces) (AM-5).
- No new port, so no new firewall rule for the coordinator.
- Worker metrics are out of scope for V3-5 (the worker has no listener, ADR-0027 Section 2.1).

### 5.2 Series

[Proposed] Every label has a closed value set fixed in code. **Never a label:** job ID, attempt ID, worker ID, node ID, client name, token ID, IP address, URL path with IDs, image reference, error message, payload or output.

| Series | Type | Labels (closed set) |
|---|---|---|
| `minicloud_build_info` | gauge `1` | `version`, `go_version` |
| `minicloud_http_requests_total` | counter | `route` (the registered pattern, for example `GET /v1/jobs/{id}`, or `other`), `code` (status code) |
| `minicloud_http_request_duration_seconds` | histogram | `route` |
| `minicloud_auth_failures_total` | counter | `kind` (`token`, `cert`, `enroll`), `reason` (the fixed causes the auth middleware already logs) |
| `minicloud_rate_limited_total` | counter | `limit` (the ADR-0025 Section 8 limits) |
| `minicloud_jobs` | gauge | `state` (the nine job states) |
| `minicloud_workers` | gauge | `status` |
| `minicloud_job_submissions_total` | counter | `task_type` (allowlisted types only) |
| `minicloud_attempts_finished_total` | counter | `outcome` (the attempt end states) |
| `minicloud_leases_expired_total` | counter | none |
| `minicloud_assignment_pass_duration_seconds` | histogram | none |
| `minicloud_db_pool_conns` | gauge | `state` (`acquired`, `idle`, `constructing`, `total`, `max`) from `pgxpool.Stat` |
| `minicloud_db_pool_acquires_total` | counter | `result` (`ok`, `empty`, `canceled`) from `pgxpool.Stat` |
| `minicloud_db_pool_acquire_seconds_total` | counter | none (`AcquireDuration`) |
| `minicloud_db_pool_empty_acquire_wait_seconds_total` | counter | none (`EmptyAcquireWaitTime`) |
| `minicloud_db_query_duration_seconds` | histogram | `op` (the repository method name, a fixed list) |
| `minicloud_db_ping_duration_seconds` | gauge | none (last `/readyz`-style ping, taken by the collector) |
| `go_goroutines`, `go_memstats_heap_alloc_bytes`, `process_start_time_seconds` | gauge | none |

- `minicloud_jobs` and `minicloud_workers` need a database query. They are refreshed at most every 15 s and served from memory in between, so a scrape storm cannot load the database [Proposed; placeholder].
- Histogram buckets are fixed in code (for example 1 ms to 10 s) [Proposed; placeholder].
- A planned test (V3-5c) scrapes after a run with many distinct job, worker and client IDs and asserts the number of series stays under a fixed bound; another submits a payload and output with a sentinel and a token, and asserts neither appears in `/metrics` (planned tests).

### 5.3 Who may scrape

[Proposed]

| Mode | Rule |
|---|---|
| `off` | Open, like every other route; the coordinator is loopback-only in `off` (OD-40 A), so only the local machine can scrape. |
| `on` | Bearer token with a new scope **`metrics:read`** (`admin` implies it, as for every scope). A node certificate gets 403. Unauthenticated gets 401. Not open like `/healthz`: counts of jobs, auth failures and rate limits tell an attacker how the cluster is used. |

- The scraper's token is created with `mc admin client create prometheus --scopes metrics:read` and `mc admin token create`, stored in a `0600` file; Prometheus reads it with `authorization.credentials_file` and trusts `ca.crt` with `tls_config.ca_file` [Inferred: Prometheus scrape configuration]. The scope is code only: `api_clients.scopes` is a `TEXT[]` with no check constraint (`internal/storage/postgres/migrations/000013_api_clients_tokens.sql`), so no migration [Decided: code].
- The token is subject to the normal per-client rate limit (ADR-0025 Section 8); a 15 s to 60 s scrape interval is far below it [Inferred].
- Firewall: see OD-61. No option needs a new `ufw` rule on Zorin for the coordinator.

### 5.4 Whether to run a Prometheus server

OD-61. The endpoint (C9) is built in every option.

## 6. Operations docs

[Proposed]

- A new docs/runbooks/README.md (planned): an index of runbooks, one line each: remote worker, rootless Docker for `mcworker`, coordinator start and stop (new), backup (new), restore and drill (new), metrics scrape (new), release (pointer to `docs/release/RELEASE_CHECKLIST.md`).
- A new docs/runbooks/coordinator.md (planned): start (load `coordinator.env`, run `./bin/coordinator`), check (`/readyz`, `mc workers`), stop (Ctrl-C in its terminal; SIGTERM drains as today), upgrade (backup by hand, `./bin/migrate`, restart, ADR-0026 drain for workers), and what to do when Zorin was asleep (workers reconnect; ADR-0027 T6b passed).
- **Whether the coordinator becomes a systemd service on Zorin is OD-62.** Until then it stays started by hand [Decided: run record].

## 7. Reproducible release from a clean checkout

### 7.1 What "reproducible" means here

[Proposed]

- **Same commit + same Go version (`go1.27.4`, ADR-0009) + same `GOOS`/`GOARCH` ⇒ byte-identical binaries and tarball**, whatever the path of the checkout, the user name, or the time of the build.
- The means already exist in the release checklist [Decided: `docs/release/RELEASE_CHECKLIST.md`]: `-trimpath` (no build path in the binary), `CGO_ENABLED=0` (no host C toolchain), `-X .../internal/version.Version=<tag>` (version from the tag, not from `git describe`), and a deterministic tarball (`SOURCE_DATE_EPOCH` from the commit time, sorted entries, owner `0`, `gzip -n`).
- Go also stamps `vcs.revision`, `vcs.time` and `vcs.modified` into the binary [Inferred: Go build info]. They depend only on the commit, and `vcs.modified=true` marks a dirty tree: a release from a dirty tree is refused.
- Not in scope: reproducing with a different Go version, or across architectures.

### 7.2 How it is checked

[Proposed; V3-5e]

- `make release TAG=vX.Y.Z` runs the checklist's build and tarball steps into `dist/` outside the source tree and refuses a dirty tree or a missing tag.
- `make verify-release TAG=vX.Y.Z`: two `git clone` copies of the tag into two **different** paths, `make release` in each, then `cmp` of every binary and of the two tarball SHA-256 sums. Different paths prove `-trimpath`; a later run on another day proves the time does not leak.
- A recorded run of `verify-release` on the next tag is the evidence (planned).
- `make build` stays the fast development build. It gains `-trimpath` so its binaries also carry no home path [Proposed]; its `git describe` version stays (development builds should show `-dirty`).

### 7.3 Exit criterion: setup from the README

[Proposed] A new README section "From a clean checkout" lists exactly, and V3-5e runs it in a fresh `git clone` into a new directory on machine 1, recording the output:

1. Requirements: Go `1.27.4` (`make go-version` checks it), Docker with Compose, GNU make, `git`.
2. `cp .env.example .env` and set `POSTGRES_PASSWORD` (the file is ignored by git).
3. `make db-up`, `make build`, `./bin/migrate`.
4. `make demo` (or the Quick start with `MINICLOUD_STORAGE_DRIVER=postgres`).
5. `make gate`.

The clean-clone run must not start a second compose project against the owner's container (`AGENTS.md` section 5): V3-5e runs steps 3 to 5 with `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT` changed to a throwaway project and port, or with the owner present; V3-5e records which.

## 8. Slices

| Slice | Content | Needs owner / Mint | Depends on |
|---|---|---|---|
| V3-5a | `scripts/backup-db.sh` (Sections 3.2 to 3.7), `deployments/systemd/minicloud-backup.{service,timer}` (if OD-58 A), runbook part; tests against the agent's own test database: name guard refuses other names, failed dump leaves no final file, `pg_restore --list` check, retention keeps uncopied dumps, unreachable target does not fail the local dump | answers to OD-58, OD-59, OD-60; no Mint to write it | — |
| V3-5b | `scripts/restore-drill.sh` and the restore runbook (Section 4), G1 break-glass step; rehearsal on a dump of the agent's own test database, recorded | answer to OD-57 for the pass mark | V3-5a |
| V3-5c | `/metrics` (Section 5): `internal/metrics`, series, `metrics:read`, pool and query timing, cardinality and leak tests, mutation proofs | none | — |
| V3-5d | Runbook index, coordinator runbook, metrics scrape runbook (per OD-61), coordinator unit (if OD-62 B or C) | answers to OD-61, OD-62 | V3-5c |
| V3-5e | `make release`, `make verify-release`, `make build -trimpath`, README "From a clean checkout", recorded clean-clone run | none | — |
| V3-5f | **Owner run:** install the backup timer, first copy to Mint, the restore drill on the real dump timed against the RTO, recorded in `docs/runs/<date>-restore-drill.md`; ADR build record, AM-n | **yes, owner and Mint** | V3-5a, V3-5b merged |

V3-5a, V3-5c and V3-5e can run in parallel. **Gate (V3-5 exit and the C8 part of the V3 gate):** V3-5f's recorded drill within the RTO, V3-5c merged with its tests, and the V3-5e clean-clone run recorded.

## 9. Security review of this design

[Proposed unless labelled]

| Threat | Design answer |
|---|---|
| Password in `ps`, shell history or a script | Backup and drill use `docker exec` and the container socket; the drill's own password is in a `0600` env file (Sections 3.2, 4.1). |
| Dump read by another local account (for example `mcworker`) | `umask 077`, `0700` directories, `0600` files (Section 3.6). |
| Dump read on Mint by another household account or a share | One owner account, `0700`; encryption is OD-60. |
| Restored copy reachable on the LAN while it accepts live tokens | Drill container has no published port, or only `127.0.0.1`; drill coordinator in `off` is loopback-only (Section 4.2). |
| Drill overwrites the live database | Separate container on tmpfs; a real restore goes into a new database name (Sections 4.1, 4.3). |
| Agent reads owner data | Owner-run steps only; agents test with `minicloud_<agent>_test` (Hard rule 12). |
| `/metrics` leaks IDs, payloads, tokens, or grows without bound | Closed label sets, no ID labels, cached DB counts, planned cardinality and leak tests (Section 5.2). |
| Unauthenticated scrape in `on` | `metrics:read` token required (Section 5.3). |
| Backup copy credentials give Mint or Zorin a full shell on the other | OD-59: the SSH key is limited to one directory with `restrict` and `rrsync` in `authorized_keys` [Inferred: OpenSSH and rsync documentation]. |

Not covered: ransomware or a mistake that deletes both copies at once (no offline or write-once copy); OD-60 C partly answers it.

## 10. Consequences

- Positive: the owner's 6 h RPO is met with one tool already present (`pg_dump` in the pinned image), no server change, and no new Go dependency; the drill gives the V3 gate a recorded result; operators get pool and database latency for the C4/C5 work.
- Negative: two more owner-run routines (timer, drill); the off-machine copy depends on being at home; a lost `ca.key` means re-enrolling every worker; hand-written exposition code instead of the standard Prometheus library.

## 11. Proposed amendments (not applied here)

| ID | Document | Change | Slice |
|---|---|---|---|
| AM-1 | `docs/post-v1/ROADMAP.md` V3-5 row | "blocked until OD-26 is answered" → "RPO 6 h (OD-26), RTO per OD-57" | V3-5f |
| AM-2 | ADR-0025 Section 7.1 | Add scope `metrics:read` | V3-5c |
| AM-3 | `docs/protocol.md`, `docs/configuration.md` | `GET /metrics`, its auth rule and series | V3-5c |
| AM-4 | `docs/security/threat-model.md`, `docs/security/test-plan.md` | Backup copies, restored copies, `/metrics` rows | V3-5a, V3-5c |
| AM-5 | `tests/architecture/boundaries_test.go` | `internal/metrics` import rule | V3-5c |
| AM-6 | `docs/release/RELEASE_CHECKLIST.md` | Use `make release` and `make verify-release` | V3-5e |
| AM-7 | `README.md` | "From a clean checkout" | V3-5e |
| AM-8 | `docs/PROJECT_STATE.md`, `docs/roadmap.md` | V3-5 progress | each slice |

## 12. Owner questions

Each has a recommendation; nothing here is decided until the owner answers.

### OD-57: How fast must a restore be (RTO)?

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | 1 hour, Zorin still works (only the database is lost or damaged) | A bad migration at 14:00; by 15:00 the coordinator runs on the 12:00 dump. |
| B | 4 hours, same scope | Same, but you may finish it after dinner. |
| C | 1 hour for the database case, and a separate, longer target (for example 1 day) when Zorin's disk is lost | The disk dies; the next day you reinstall, clone, `make db-up`, restore from Mint and re-enroll Mint's worker. |

### OD-58: Who runs the 6-hourly backup?

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | A systemd **user** timer on Zorin with `Persistent=true` | `systemctl --user enable --now minicloud-backup.timer`; a 06:00 slot missed while the lid was shut runs right after you open it. |
| B | `anacron`/`cron` on Zorin | A crontab line `0 */6 * * *`; plain cron does not catch up missed runs, so add anacron (needs `sudo`). |
| C | Mint pulls on its own timer | Mint's timer runs `ssh zorin backup-db.sh` every hour and keeps the newest; Zorin's SSH server and the `ufw` rule for port 22 from `192.168.1.14` already exist, but Mint then holds a key that can run a command on Zorin. |

### OD-59: How do copies reach Mint?

Today's way to put files on Mint is unknown; the 2026-12-18 run copied files with `scp` run **on Mint**, which used Zorin's SSH server.

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | Zorin pushes over SSH to an SSH server on Mint, with a key limited to one directory | `rsync -a ~/minicloud-backups/ mint:minicloud-backups/`; Mint's `authorized_keys` line starts with `restrict,command="rrsync ~/minicloud-backups"`. Needs `openssh-server` on Mint if it is not there. |
| B | A Samba or NFS share on Mint, mounted on Zorin | Mint's file server already shares `/srv/backup`; Zorin mounts it and the script copies into `minicloud/`. Anyone who can read the share can read the dumps. |
| C | Mint pulls from Zorin over SSH (no new server on Mint) | Mint runs `rsync zorin:minicloud-backups/ ...` hourly with a key limited to that directory on Zorin; works only while Zorin is awake and home, which is also when new dumps appear. |
| D | No automatic off-machine copy | You copy to a USB disk by hand; the 6 h RPO then holds only against database damage, not disk loss. |

### OD-60: Encrypt the copy on Mint?

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | No encryption; owner-only `0700`/`0600` on Mint | Mint is your own server, at home; anyone with root on Mint could read job payloads and outputs. |
| B | Encrypt with `gpg --symmetric` before copying; passphrase kept **outside** Zorin too | `gpg` is already on Zorin. The passphrase lives in your password manager; if it exists only on Zorin, a lost Zorin makes every copy useless. |
| C | B, plus one extra offline copy now and then | Once a month, copy the newest encrypted dump to a USB disk kept unplugged. |

### OD-61: Run a Prometheus server?

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | Endpoint only; read it with `curl` when needed | `curl --cacert ca.crt -H "Authorization: Bearer $(cat metrics.tok)" https://192.168.1.25:8443/metrics \| grep db_pool`. No new software, no history. |
| B | Prometheus on Zorin | Installed from the distribution package, UI bound to `127.0.0.1:9090`, scrapes every 30 s; history only while Zorin is on; no `ufw` change (the scrape from Zorin to its own address goes over the loopback interface, which `ufw` allows by default [Inferred]). |
| C | Prometheus on Mint | Mint is always on, so gaps when Zorin sleeps show as `up == 0`; uses the existing `8443` rule from `192.168.1.14`; Mint stores a `metrics:read` token. |

### OD-62: Should the coordinator become a systemd service on Zorin?

| Option | Meaning | Example |
|---|---|---|
| **A (recommended for V3-5)** | Stay started by hand | You open a terminal, load `coordinator.env`, run `./bin/coordinator`; the runbook (V3-5d) documents it. |
| B | systemd **user** service | Starts when you log in, restarts on a crash; `journalctl --user -u minicloud-coordinator` shows logs. |
| C | system service under its own account | Starts at boot without a login, like Mint's worker (`deployments/systemd/minicloud-worker.service`); needs `sudo`, a new account, and the TLS files and `.env` moved where that account can read them. |

## 13. What this ADR could not decide

- The database size, dump time and restore time: unknown until the first owner dump and drill (Hard rule 12 forbids an agent from measuring `minicloud`).
- What tools Mint has (SSH server, Samba, NFS, `gpg`, `rsync`) and which account would own the backup directory: owner input for OD-59.
- Whether the owner's user manager on Zorin runs at the backup times without a login (lingering): V3-5a checks it on machine 1 (`loginctl show-user`), read-only.
