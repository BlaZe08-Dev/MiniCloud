Task: RISK-REGISTER-1
Branch: agent/gemini/risk-register-1
Work tip (last commit before this report): f10f506
Date: 2026-12-24

# Handoff RISK-REGISTER-1

Branch / last commit: `agent/gemini/risk-register-1` / `f10f506` (from `origin/main` `86356df`; base release commit `0165f8a`, `v1.5.0`). Task 260 stopped and nothing was pushed for it.

## What changed (by package / area)

- **Risk register & records:**
  - `docs/security/risk-register.md` (new): 32 rows (`R-01` to `R-24` from the 2026-12-24 outside review PDF, plus `R-25` to `R-32` from Section 2b), summary counts, P0 status, credential/cert expiry table, and verbatim R-11/R-23 measurements.
  - `docs/runs/2026-12-24-restore-drill.md` (new): records the owner's second drill (`86356df`, `minicloud-20261224T051045Z-schema17.dump`, `56250` bytes, row counts compared, `4.117s`).
  - `docs/runbooks/owner-session.md` (new) and `docs/runbooks/README.md`: short checklist for a planned owner session with both laptops (restore Parts B–D, live `worker distrust` + new CA, containers on Mint, load across two machines, Durgapur / Tailscale job), each listing what is at risk, what to back up first, and how to go back. Nothing executed.
  - `docs/agents/TASKS.md`: appended `RISK-REGISTER-1` entry at the end.
- **R-04 (container shared-kernel trust boundary) & R-17 (at-least-once semantics):**
  - `README.md`: added plain shared-kernel statement, at-least-once / idempotency-key statement, and shortened Known limits linking to `docs/security/risk-register.md`.
  - `docs/security/threat-model.md`: added shared-kernel trust boundary to the Docker Isolation row.
  - `docs/runbooks/mcworker-rootless-docker.md`: added shared-kernel trust boundary note.
  - `docs/release/v1.5.0-notes.md`: added dated post-release note (2026-12-24) to the repo copy only (GitHub published notes untouched).
  - `docs/protocol.md`: added At-Least-Once Execution & Idempotency note in Section 2.
- **Tests added (test files only; zero product code changed):**
  - `internal/config/ipv6_test.go` (`TestLoadWorkerConfig_CoordinatorURLList_IPv6`, `TestLoadCoordinatorConfig_HTTPAddr_IPv6`).
  - `cmd/coordinator/ipv6_test.go` (`TestCoordinator_IPv6_ListenAndConnect`): binds `[::1]:port` (single and dual list with `127.0.0.1`) via `listenAll` and performs real HTTP `GET /readyz` and TLS failover `GET /readyz` over `[::1]`.
  - `internal/executor/container/isolation_attempt_docker_test.go` (`TestDocker_AttemptIsolation_KilledAttemptFilesInvisible`, `//go:build docker`): attempt 1 writes markers to `/work`, `/tmp`, and `/dev/shm` and is killed via `docker kill` (`exit 137`); attempt 2 of the same job ID sees all three markers absent and all three directories empty.
  - `internal/api/fuzz_test.go` (`FuzzDecodeJSONBody`, `FuzzDecodeRequirements`).
  - `internal/executor/container/fuzz_test.go` (`FuzzDecodeAndValidate`).
  - `internal/config/fuzz_test.go` (`FuzzParseHTTPAddrs`).
  - `internal/pki/fuzz_test.go` (`FuzzParseCoordinatorURLs`).

## Disposition counts (`docs/security/risk-register.md`)

- **FIXED:** 3 (`R-04`, `R-11`, `R-17`)
- **VALIDATED:** 16 (`R-01`, `R-02`, `R-03`, `R-06`, `R-07`, `R-09`, `R-10`, `R-14`, `R-18`, `R-19`, `R-20`, `R-21`, `R-22`, `R-24`, `R-30`, `R-31`)
- **ACCEPTED:** 1 (`R-13`, OD-60)
- **OPEN:** 12 (`R-05`, `R-08`, `R-12`, `R-15`, `R-16`, `R-23`, `R-25`, `R-26`, `R-27`, `R-28`, `R-29`, `R-32`)
- **BLOCKED:** 0
- **Total:** 32

## Design decisions and deviations

- No product code, no new design, no Redis, no coordinator HA, no microVM.
- R-15 missing test was NOT written (goes to Claude): `TestDocker_Measure_ConcurrentOverhead` is report-only CLI measurement and `NodeReserve` tests run against the repository layer with synthetic jobs; no test starts more real container jobs than a node's memory allows and asserts the excess waits in `QUEUED`.
- Cleanup note for R-11/R-23: deleting 100k `attempts` after `DELETE FROM results` and `DELETE FROM job_events` initially ran slowly because `results.attempt_id` and `job_events.attempt_id` have no index; terminated the slow delete, ran `VACUUM (FULL) results, job_events;`, then finished deleting and vacuuming in ~15 s. `minicloud_gemini_test` returned cleanly to `jobs|3`, `attempts|3`, `results|3`, `job_events|15`, `audit_events|6`, and `$HOME/mc-rr1-backups` was deleted.

## Tests added (name, file, property guarded, mutation proof)

Note: no production guard was modified, so mutation proofs are not applicable to production changes; each test guards its stated property and was executed directly.

- `TestLoadWorkerConfig_CoordinatorURLList_IPv6` (`internal/config/ipv6_test.go`): IPv6 literals in `MINICLOUD_COORDINATOR_URL` single URL and lists (PASS).
- `TestLoadCoordinatorConfig_HTTPAddr_IPv6` (`internal/config/ipv6_test.go`): IPv6 literals in `MINICLOUD_HTTP_ADDR` across `off`/`on` (PASS).
- `TestCoordinator_IPv6_ListenAndConnect` (`cmd/coordinator/ipv6_test.go`): real `[::1]` HTTP listener (single and dual) and TLS failover connection (PASS).
- `TestDocker_AttemptIsolation_KilledAttemptFilesInvisible` (`internal/executor/container/isolation_attempt_docker_test.go`): killed attempt 1 files in `/work`, `/tmp`, `/dev/shm` invisible to attempt 2 of same job ID (PASS under `mcworker`, `1.19s`).
- `FuzzDecodeJSONBody`, `FuzzDecodeRequirements` (`internal/api/fuzz_test.go`): API JSON decoders never panic; strict submit decoder rejects invalid UTF-8 (PASS, 2m each, 0 crashes).
- `FuzzDecodeAndValidate` (`internal/executor/container/fuzz_test.go`): container payload decoder/validator never panics, enforces allowlist and `ValidatePayload` consistency (PASS, 2m, 0 crashes).
- `FuzzParseHTTPAddrs` (`internal/config/fuzz_test.go`): address list parser never panics, enforces trimmed/unique entries and fixed ports in lists (PASS, 2m, 0 crashes).
- `FuzzParseCoordinatorURLs` (`internal/pki/fuzz_test.go`): coordinator URL list parser never panics, enforces `https://` in lists (PASS, 2m, 0 crashes).

## Commands run + real output

### R-11 large restore drill & R-23 `audit_events` sizing (`minicloud_gemini_test`, executed)

```text
 total_rows | heap_bytes | index_bytes | total_bytes | heap_bytes_per_row | index_bytes_per_row | total_bytes_per_row 
------------+------------+-------------+-------------+--------------------+---------------------+---------------------
     100006 |   22347776 |     4521984 |    26902528 |             223.46 |               45.22 |              269.01
(1 row)

 heap_pretty | index_pretty | total_pretty 
-------------+--------------+--------------
 21 MB       | 4416 kB      | 26 MB
(1 row)

=== DUMP WITH backup-db.sh (R-11) ===
dump written: minicloud-20261224T083426Z-schema17.dump
-rw-------   1 neelesh neelesh 9318143 Dec 24 14:04 minicloud-20261224T083426Z-schema17.dump
restored counts: api_clients|2 api_tokens|2 attempts|100003 audit_events|100006 job_events|400015 jobs_state_CANCELLED|10000 jobs_state_FAILED|10000 jobs_state_SUCCEEDED|80003 jobs|100003 node_credentials|1 nodes|1 results|90003 schema_version|17
PASS restore drill: minicloud-20261224T083426Z-schema17.dump (9318143 bytes) into minicloud_gemini_test, schema 17; copy+checksum 0.046s, start 2.565s, pg_restore 2.998s, checks 0.422s; total 6.032s
=== RESTORE DRILL WITH TAMPERED COUNT (FAIL expected) ===
count < jobs|999999
count > jobs|100003
FAIL restore drill: row counts differ from minicloud-20261224T083426Z-schema17.dump.counts (< file, > restored) (after 5.212s)
TAMPER_RC=1
```

Post-cleanup counts on `minicloud_gemini_test`: `jobs|3`, `attempts|3`, `results|3`, `job_events|15`, `audit_events|6`.

### Killed-attempt isolation Docker test (as `mcworker`, executed)

```text
RC=0
test run label io.minicloud.test_run=run-9c6bfff713b9698b, image docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
=== RUN   TestDocker_AttemptIsolation_KilledAttemptFilesInvisible
    isolation_attempt_docker_test.go:80: attempt 1 (mc-run-9c6bfff713b9698b-iso-a1, job job_iso_rr1) confirmed 3 markers present:
        attempt1-run-9c6bfff713b9698b
        attempt1-run-9c6bfff713b9698b
        attempt1-run-9c6bfff713b9698b
2026/12/24 14:05:52 INFO container: AppArmor profile after run container=mc-run-9c6bfff713b9698b-iso-a1 apparmor_profile=""
    isolation_attempt_docker_test.go:92: attempt 1 exited after docker kill with err: exit 137: 
2026/12/24 14:05:52 INFO container: AppArmor profile after run container=mc-run-9c6bfff713b9698b-iso-a2 apparmor_profile=""
    isolation_attempt_docker_test.go:120: attempt 2 (mc-run-9c6bfff713b9698b-iso-a2, job job_iso_rr1) output:
        work_marker=absent
        tmp_marker=absent
        shm_marker=absent
        work_ls=0
        tmp_ls=0
        shm_ls=0
--- PASS: TestDocker_AttemptIsolation_KilledAttemptFilesInvisible (1.19s)
PASS
end check: no container with label io.minicloud.test_run=run-9c6bfff713b9698b remains
```

### Go fuzzing (5 targets × 2m, `-parallel=2`, executed)

```text
=== FUZZ ./internal/api ^FuzzDecodeJSONBody$ ===
fuzz: elapsed: 2m0s, execs: 352379 (0/sec), new interesting: 275 (total: 293)
fuzz: elapsed: 2m1s, execs: 352379 (0/sec), new interesting: 275 (total: 293)
PASS
EXIT=0
=== FUZZ ./internal/api ^FuzzDecodeRequirements$ ===
fuzz: elapsed: 2m0s, execs: 1800366 (18750/sec), new interesting: 428 (total: 442)
fuzz: elapsed: 2m0s, execs: 1800366 (0/sec), new interesting: 428 (total: 442)
PASS
EXIT=0
=== FUZZ ./internal/executor/container ^FuzzDecodeAndValidate$ ===
fuzz: elapsed: 2m0s, execs: 6272931 (40352/sec), new interesting: 668 (total: 683)
fuzz: elapsed: 2m1s, execs: 6272931 (0/sec), new interesting: 668 (total: 683)
PASS
EXIT=0
=== FUZZ ./internal/config ^FuzzParseHTTPAddrs$ ===
fuzz: elapsed: 2m0s, execs: 4665900 (40109/sec), new interesting: 312 (total: 331)
fuzz: elapsed: 2m0s, execs: 4665900 (0/sec), new interesting: 312 (total: 331)
PASS
EXIT=0
=== FUZZ ./internal/pki ^FuzzParseCoordinatorURLs$ ===
fuzz: elapsed: 2m0s, execs: 3316405 (27419/sec), new interesting: 435 (total: 454)
fuzz: elapsed: 2m0s, execs: 3316405 (0/sec), new interesting: 435 (total: 454)
PASS
EXIT=0
=== FUZZ DONE ===
```

### `make gate` (executed)

```text
GATE_RC=0
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 847 database skips, each in exactly one target
PASS 1241 SKIP 277 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	2.154s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 847 database skips, each in exactly one target
GATE PASSED (277 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

`make test-db`: not re-run (no database/persistence production or test code changed).

## Known gaps / TODOs

- All 12 `OPEN` rows are listed in `docs/security/risk-register.md`: `R-05`, `R-08`, `R-12`, `R-15` (test assigned to Claude), `R-16` (V4 slice S2), `R-23` (retention policy choice / disk alert), `R-25`, `R-26`, `R-27`, `R-28`, `R-29`, `R-32`.
- `make test-docs` is re-run last after committing this report.

## Open questions for the orchestrator

- None blocking. Confirm whether `R-15` (concurrent container capacity admission/queueing test) should be scheduled for Claude before V4 work, and whether unindexed `attempt_id` on `results`/`job_events` matters for any future maintenance purge job (observed during R-11 cleanup on `minicloud_gemini_test`).

## Security review

- **Assumptions challenged:**
  - Row-count comparison in `restore-drill.sh` catches mismatches on a 100k-job dump (challenged by tampering `jobs|100003` -> `jobs|999999`; exit `1`, executed).
  - Killed container attempt's `/work`, `/tmp`, and `/dev/shm` do not leak to attempt 2 of the same job (challenged via `TestDocker_AttemptIsolation_KilledAttemptFilesInvisible` with `docker kill`, executed).
  - JSON decoders (`decodeJSONBody`, `decodeRequirements`, `DecodeAndValidate`) and address list parsers (`ParseHTTPAddrs`, `ParseCoordinatorURLs`) handle malformed UTF-8, NUL bytes, trailing data, duplicate keys, and arbitrary fuzz inputs without panicking (challenged across `16,407,981` fuzz executions, 0 crashes, executed).
  - IPv6 literal URLs and listener addresses parse and connect cleanly on `::1` (challenged by `TestLoadWorkerConfig_CoordinatorURLList_IPv6`, `TestLoadCoordinatorConfig_HTTPAddr_IPv6`, `TestCoordinator_IPv6_ListenAndConnect`, executed).
- **Not tested:** live destructive restores (Parts B–D), live `worker distrust` + full re-enrollment on Mint, containers on Mint, sustained two-machine load, Durgapur / Tailscale job, aggregate multi-container capacity queueing (`R-15`), `make test-db` (no DB code changed), multi-KiB payload blobs in the restore drill.
- **Findings (with evidence labels):**
  - **Info (`executed`):** During `FuzzDecodeJSONBody`, the fuzzer paused at `0/sec` between `21s` and `1m3s` (42 s) on an input (likely deep nesting or large numeric/minimization path) before resuming and passing with 0 crashes; worth noting if strict latency/depth bounds are revisited.
  - **Info (`executed`):** Deleting 100,000 `attempts` rows while `results` and `job_events` hold dead tuples ran slowly (`>11m`) before `VACUUM (FULL)` because `results.attempt_id` and `job_events.attempt_id` are unindexed; MiniCloud does not delete attempts in production today, so this is only relevant if a purge tool is added later.

---

## Fix round 1 (2026-12-24)

Work tip (fixes commit before this report update): `fe5b9b6` on `agent/gemini/risk-register-1`. `origin/main` was checked via `git fetch origin` and stayed at `86356df` (already an ancestor; no merge needed).

### Changes applied

1. **P1 — `docs/runbooks/owner-session.md` Section 2 (Mint state dir & rollback):**
   - Fixed Mint's identity backup path from `/home/blazeee/minicloud/` (the program folder) to **both** `/home/blazeee/.minicloud` (default when `MINICLOUD_NODE_STATE_DIR` is unset, `internal/platform/nodeid.go:43`, `docs/runbooks/worker-distrust.md` Section 3) and `/home/blazeee/minicloud/ca.crt`.
   - Added Zorin's `/var/lib/minicloud-worker` (`zorin-1` identity; a new CA ends it) to the backups.
   - Added the private-key handling warning (`node.key`, `ca.key`, `server.key`): `0700` folder, `0600` files, exclude secrets from logs, delete copies after the session.
   - Added a pre-`worker distrust` checklist item verifying that Mint's `/home/blazeee/.minicloud` backup holds `node.key` and `node.crt` (and Zorin's `/var/lib/minicloud-worker` backup holds `node.key` and `node.crt`).
   - Updated "How to go back" to name both directories explicitly: stop `minicloud-worker` / `minicloud-worker-local` first, restore the `node.key`/`node.crt` pair, remove `DISTRUSTED` and `distrusted-cas`, restore old `/etc/minicloud/tls/` (and Mint's old `/home/blazeee/minicloud/ca.crt` if replaced), then `systemctl reset-failed` and `systemctl start`.
2. **`docs/runbooks/owner-session.md` Section 3 (bonus mismatch found during full audit):**
   - `deployments/systemd/minicloud-worker.service` has **no** separate `EnvironmentFile=` (settings are `Environment=` lines inside the unit file). Updated "What to back up first" and "How to go back" to reference `/etc/systemd/system/minicloud-worker.service` plus `sudo systemctl daemon-reload && sudo systemctl restart minicloud-worker`.
3. **`docs/security/test-plan.md:14` (Go Native Fuzzing):**
   - Replaced `designed, not executed` with the executed run of 2026-12-24 (post-`v1.5.0`) naming all five targets and execution counts (`FuzzDecodeJSONBody` `352,379`, `FuzzDecodeRequirements` `1,800,366`, `FuzzDecodeAndValidate` `6,272,931`, `FuzzParseHTTPAddrs` `4,665,900`, `FuzzParseCoordinatorURLs` `3,316,405`; `2m` each, `-parallel=2`, 0 crashes).
   - Stated plainly that they cover decoders and address/URL parsers rather than the full API through HTTP.
   - Corrected the HTTP 400 claim to state only what tests show: the fuzz targets call decoders/parsers directly (no HTTP status assertions); HTTP `400` (`MALFORMED_JSON`) is checked separately by `TestAPI_JSONDecodeCharacterization` (`internal/api/json_decode_characterization_test.go`), where `POST /v1/jobs` rejects malformed JSON and invalid UTF-8 with HTTP `400` while other `/v1` routes (e.g. `POST /v1/workers/register`) accept invalid UTF-8 with HTTP `200` (replacing invalid bytes with U+FFFD).
4. **`docs/security/v3-gate.md` (G-07 and line 133):**
   - Added dated post-`v1.5.0` notes (2026-12-24) that G-07 (`TestDocker_AttemptIsolation_KilledAttemptFilesInvisible`) and Go native fuzzing (line 133, five targets covering decoders and address/URL parsers) now have executed tests. Gate result left unchanged (`met, disclose` / V3 gate passed on `0165f8a`).
5. **`docs/security/risk-register.md` (R-22):**
   - Fixed `TestFailover_Audit_HTTPSChecks` line number from `273` to `272` (`internal/pki/failover_audit_test.go:272`).

### Audit of every path, unit name, and setting in `docs/runbooks/owner-session.md`

| Section | Item in `owner-session.md` | Confirmed in |
|---|---|---|
| 1 | `restore.md` (Parts A–D) | `docs/runbooks/restore.md` |
| 1 | `MINICLOUD_BACKUP_DIR=~/minicloud-backups/pre-migrate ~/MiniCloud/scripts/backup-db.sh dump` | `scripts/backup-db.sh:14,28`, `docs/runbooks/backup.md`, `docs/runbooks/coordinator.md` |
| 1 | `sha256sum -c` | `docs/runbooks/backup.md` |
| 1 | `/etc/minicloud/tls/` | `docs/runbooks/coordinator.md:23,36-37` |
| 1 | `/etc/minicloud/coordinator.service.env` | `deployments/systemd/minicloud-coordinator.service`, `docs/runbooks/coordinator.md` |
| 1 | `~/.config/minicloud-tls/admin.tok` | `docs/runbooks/coordinator.md`, `docs/runbooks/restore.md` |
| 1 | `minicloud` database | `scripts/backup-db.sh`, `docs/runbooks/restore.md` |
| 1 | `/readyz`, `mc workers` | `docs/runbooks/coordinator.md` |
| 1 | `minicloud-coordinator`, `minicloud-worker-local` | `deployments/systemd/minicloud-coordinator.service`, `deployments/systemd/minicloud-worker-local.service` |
| 1 | `scripts/restore-drill.sh --serve` | `docs/runbooks/restore.md` |
| 1 | Mint `archive/` (`/srv/minicloud/archive/`) | `deployments/systemd/minicloud-backup-mover.service`, `docs/runbooks/backup.md` |
| 2 | `minicloud-worker` | `deployments/systemd/minicloud-worker.service` |
| 2 | `zorin-1`, `mint-1` | `deployments/systemd/minicloud-worker-local.service`, `deployments/systemd/minicloud-worker.service` |
| 2 | `/etc/minicloud/tls/` (`ca.crt`, `ca.key`, `server.crt`, `server.key`) | `docs/runbooks/coordinator.md` |
| 2 | `/home/blazeee/.minicloud` (Mint identity dir, default when `MINICLOUD_NODE_STATE_DIR` unset) | `deployments/systemd/minicloud-worker.service` (no `MINICLOUD_NODE_STATE_DIR`), `internal/platform/nodeid.go:43`, `docs/runbooks/worker-distrust.md` Section 3 |
| 2 | `/home/blazeee/minicloud/ca.crt` (Mint CA file; `/home/blazeee/minicloud/` is the program folder) | `deployments/systemd/minicloud-worker.service` |
| 2 | `/var/lib/minicloud-worker` (`zorin-1` state dir) | `deployments/systemd/minicloud-worker-local.service` (`MINICLOUD_NODE_STATE_DIR=/var/lib/minicloud-worker`) |
| 2 | `node.key`, `node.crt`, `DISTRUSTED`, `distrusted-cas` | `internal/worker/distrust.go:32,34,124-125,241`, `internal/worker/enroll.go:50,53` |
| 2 | `exit 78` (`RestartPreventExitStatus=78`) | `deployments/systemd/minicloud-worker.service:25`, `deployments/systemd/minicloud-worker-local.service:28` |
| 2 | `mc.env`, Prometheus, audit puller | `docs/runbooks/coordinator.md`, `docs/runbooks/metrics.md`, `deployments/systemd/minicloud-audit-pull.service` |
| 3 | `mcworker`, `mcworker-rootless-docker.md` Steps 1–7 and Step 11 | `docs/runbooks/mcworker-rootless-docker.md:16-285,400` |
| 3 | `/etc/subuid`, `/etc/subgid` | `docs/runbooks/mcworker-rootless-docker.md:42,47-49` |
| 3 | `/etc/systemd/system/minicloud-worker.service` (no `EnvironmentFile=`) | `docs/runbooks/remote-worker.md:586`, `deployments/systemd/minicloud-worker.service` |
| 3 | `MINICLOUD_WORKER_CONTAINER_ENABLED` | `internal/config/config.go:265`, `internal/worker/container.go:25` |
| 4 | `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` | `internal/config/config.go:473`, `docs/runbooks/coordinator.md` |
| 4 | 5 min ban duration (`DefaultAuthBanDuration = 5 * time.Minute`) | `internal/config/config.go:158` |
| 4 | `per-address limits` log line (`connection closed by the per-address limits`) | `internal/api/connlimit.go:172`, `docs/runbooks/remote-access.md:164` |
| 4 | `mc workers`, `/metrics` | `docs/runbooks/coordinator.md`, `docs/runbooks/metrics.md` |
| 5 | `192.168.1.25` (Zorin Wi-Fi), `100.80.20.31` (Zorin Tailscale), `100.86.149.114` (Mint Tailscale) | `docs/runbooks/two-place-network.md`, `docs/runbooks/remote-worker.md:17`, `docs/runbooks/metrics.md` |
| 5 | `/etc/hosts` (Mint), `/etc/fstab` (Zorin) | `docs/runbooks/two-place-network.md`, `docs/runbooks/backup.md` |
| 5 | `ufw` allows `8443` on `tailscale0` from `100.86.149.114` | `docs/runbooks/two-place-network.md` |
| 5 | `minicloud-backup-copy.service`, `/mnt/mint-lan`, `/mnt/mint-ts` | `deployments/systemd/minicloud-backup-copy.service`, `docs/runbooks/backup.md` |
| 5 | Prometheus `up == 1` | `docs/runbooks/metrics.md` |

### Commands run + real output (`make gate`, executed)

```text
GATE_RC=0
ok:     go version go1.27.4
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 847 database skips, each in exactly one target
PASS 1241 SKIP 277 FAIL 0
DB COVERAGE OK: 847 database skips, each in exactly one target
GATE PASSED (277 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

`make test-docs` is run last after committing this report update.
