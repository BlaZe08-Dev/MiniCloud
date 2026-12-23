Task: V3-GATE-DOCS
Branch: agent/gemini/V3-gate-docs
Work tip (last commit before this report): b39854f
Date: 2026-12-23

# V3-GATE-DOCS Report

Docs-only task (no product code changed; branched from `agent/gemini/V3-5k-audit` at `0fa2730`). Reviewer: orchestrator.

## Claims Checked Against Code

| Claim / Change | Where | Checked Against Which Code |
|---|---|---|
| `container_unavailable` decline reason (`ADR-0024 AM-1`) | `docs/protocol.md`, `docs/adr/0023-resource-aware-placement.md` | `internal/domain/placement.go` (`DeclineContainerUnavailable`), `internal/domain/decline.go` (`ValidateDecline`, `DeclineCooldownScope`) |
| Container OOM (137 PERMANENT) and exit 126/127 docker-init vs other non-zero (`ADR-0024 AM-2`) | `docs/adr/0015-retry-policy-and-failure-classification.md` | `internal/executor/container/runner.go` (`OOMKilled`, `tiniExecFailed`) |
| `make test-docker` heavy + `flock` rule (`ADR-0024 AM-3`) | `AGENTS.md` section 5, `docs/security/v3-gate.md` | Already present in `AGENTS.md` section 5 and `Makefile` |
| Container payload & limits matrix (`ADR-0024 AM-4`) | `docs/security/field-limits.md` | `internal/executor/container/container.go` (`MaxImageBytes`, `MinCommandArgs`..`MaxTmpfsMB`, `MinMemoryMB`) |
| `off` mode loopback-only SEC-004 (`ADR-0025 AM-2`) | `AGENTS.md` section 2 | `internal/config/config.go` (`validateAuthMode`) |
| Node routes served regardless of address under `on` (`ADR-0025 AM-3`) | `docs/adr/0022-node-capability-model.md` Section 4.4 | `internal/api/auth.go` (`authMiddleware`), `internal/api/server.go` |
| Migrations `000012`–`000017` (`000015` unused) and lock order (`ADR-0025 AM-6`) | `docs/schema.md` | `internal/storage/postgres/migrations/000012_*.sql` .. `000017_*.sql` |
| V3 trust boundaries, Docker isolation, rate/conn limits (`ADR-0025 AM-9`, `ADR-0028 AM-4`) | `docs/security/threat-model.md` | `internal/api/auth.go`, `internal/api/limits.go`, `internal/executor/container/`, `scripts/backup-db.sh`, `scripts/restore-drill.sh` |
| Network Partition / Split-Brain & Backup/Restore rows (`ADR-0027 AM-1`, `ADR-0028 AM-4`) | `docs/security/test-plan.md` | `tests/faultinject/tls_realproc_test.go` (`TestFault_TLS_*`), `tests/integration/backup_mover_test.go`, `internal/storage/postgres/` |
| F7 machine 1 sleeps (`ADR-0027 AM-2`) | `docs/fault-injection-plan.md` | `docs/runs/2026-12-18-two-machine.md` (T6b), `internal/worker/` (`TestWorker_CertRenew_ClockJump`) |
| RPO 6 h / RTO per OD-57 (`ADR-0028 AM-1`) | `docs/post-v1/ROADMAP.md`, `docs/roadmap.md` | `docs/post-v1/OPEN_DECISIONS.md` (OD-26, OD-57) |
| `0.0.0.0:8443` + per-interface `ufw` + Tailscale/loopback (`ADR-0028 AM-9, AM-10, AM-11`) | `docs/adr/0027-multi-machine.md`, `docs/runbooks/remote-worker.md` | `docs/runbooks/coordinator.md`, `docs/runbooks/two-place-network.md`, `docs/adr/0028-operations-backup-metrics.md` |
| No credential/token cache; direct DB reads (`ADR-0025` Section 5.3) | `docs/adr/0025-authentication-and-transport-security.md` | `internal/api/auth.go` (`authenticate`, `authenticateNode`) |
| Measured rate/open-job/conn defaults (`ADR-0025` Section 8) | `docs/adr/0025-authentication-and-transport-security.md` | `internal/config/config.go`, `internal/api/limits.go` (`DefaultRateLimitRPS=200`, `DefaultRateLimitBurst=400`, `DefaultClientMaxOpenJobs=1000`, `DefaultGlobalMaxOpenJobs=10000`, `DefaultMaxConns=256`) |
| `remote-worker.md` Step 17+ run labels | `docs/runbooks/remote-worker.md` | `docs/runs/2026-12-18-two-machine.md`, `docs/runs/2026-12-23-two-places.md` |
| Missing known limits (no failover coordinator; unencrypted backups on stolen machine) | `docs/runbooks/coordinator.md`, `docs/runbooks/backup.md` | `deployments/systemd/minicloud-coordinator.service`, `scripts/backup-db.sh`, `docs/adr/0028-operations-backup-metrics.md` |
| README security boundary, known limits, status, runbook links (leaving "From a clean checkout" and release badge alone) | `README.md` | `internal/config/config.go`, `docs/runbooks/README.md` |
| Open decisions OD-06, OD-13, OD-25/OD-29, cross-ref for OD-30..46 and OD-52..56 | `docs/post-v1/OPEN_DECISIONS.md` | `docs/adr/0024-docker-executor.md`, `docs/adr/0025-authentication-and-transport-security.md`, `docs/adr/0027-multi-machine.md` |
| V1 test-plan rows (`designed, not executed`) | `docs/security/test-plan.md` | `internal/api/api_test.go` (`TestAPI_RenewLease_RequestValidation`), `internal/api/json_decode_characterization_test.go` (`TestAPI_JSONDecodeCharacterization`), `internal/storage/postgres/lease_token_first_lock_test.go`, `internal/api/connlimit_internal_test.go`, `internal/domain/retry_test.go`, `internal/worker/renewal_test.go` |
| Outdated claims in live architecture/docs | `docs/architecture.md` | `internal/metrics/`, `internal/api/metrics.go` |

## What Was Left Untouched (and Why)

- `AGENTS.md` lines outside section 2 SEC-004 (`COMPAT_TAG` / ADR range left to Claude/release task).
- `README.md` "From a clean checkout" section and `v1.4.0` release badge (owned by Claude / release task).
- `docs/security/threat-model.md` "Coordinator machine compromised" row (`ADR-0028 AM-15`, owned by Claude in V3-GATE-G1).
- `docs/PROJECT_STATE.md` (`ADR-0028 AM-8`, owned by release task) and `docs/roadmap.md` V3-1/V3-5/gate rows beyond `AM-1`.
- `docs/security/test-plan.md` Go Native Fuzzing row (no `func Fuzz` exists in the repo; remains `designed, not executed`).
- Historical docs (`docs/phase4-plan.md`, `docs/failure-model.md`, `docs/fault-injection-plan.md` FS-01..FS-09, `docs/post-v1/` V4 design docs, `docs/security/findings.md` SEC-010/SEC-013 note, `docs/security/threat-model.md` Redis Streams deferred row).

## Gates

- `make gate` on `b39854f`: `GATE PASSED (269 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)` (`PASS 1232 SKIP 269 FAIL 0`, `DB COVERAGE OK: 835 database skips, each in exactly one target`).
- `make test-docs` (run last after this report): passed.

## Fix round 1

Merged `origin/main` (containing V3-5k, PR #190) and fixed all 8 items from review on commit `ca8b6d9`:

| # | Item | File Updated | Code / Record Line Compared With |
|---|---|---|---|
| 1 | `limits.pids` default `256` (not `64`); re-checked all other Section 5 container limits | `docs/security/field-limits.md` | `internal/executor/container/container.go:31-93` (`DefaultPIDs = 256` at line 72; `MaxImageBytes`, `MinCommandArgs`..`MaxTmpfsMB`, `MinMemoryMB`, `TmpfsReserveMB`) |
| 2 | F7 rewrite: try 1 slept 18 s (too short), try 2 slept 35 s (20–49 s required); sweeper opened outage grace, no lease expired, attempt 1 (`job_6_59f418892505`) committed after wake-up; `TestWorker_CertRenew_ClockJump` noted as separate automated test | `docs/fault-injection-plan.md` | `docs/runs/2026-12-18-two-machine.md:328-354`; `internal/worker/` (`TestWorker_CertRenew_ClockJump`) |
| 3 | Step 12 `mc-coord`: two lines kept (Wi-Fi first, Tailscale second), nothing edited on travel except case F3; `grep -q` command adds only the first line, point to `two-place-network.md` Section 3 for the second | `docs/runbooks/remote-worker.md` | `docs/runbooks/two-place-network.md` Section 3 & F3; `docs/post-v1/OPEN_DECISIONS.md` (OD-63 A) |
| 4 | Section 7 SEC-028: conflicting background sweeper/reaper loops and process-local lease sweeper startup grace / database outage grace state | `docs/runbooks/coordinator.md` | `docs/security/findings.md:523-532` (SEC-028) |
| 5 | Known limits: backups on a second machine are not encrypted by MiniCloud, protected only by `0600` file permissions (use full-disk encryption yourself) | `README.md` | `scripts/backup-db.sh`, `docs/post-v1/OPEN_DECISIONS.md` (OD-60) |
| 6 | SEC-004 rows (lines 39, 42, 51, 139): fixed for `MINICLOUD_AUTH_MODE=on`, accepted risk for `off` on loopback only ("Coordinator machine compromised" row left untouched) | `docs/security/threat-model.md` | `docs/security/findings.md:16` (SEC-004), `internal/config/config.go` |
| 7 | Lock order updated to include `nodes`: `jobs -> nodes -> workers -> attempts -> results -> job_events -> audit_events` (`nodes` `FOR NO KEY UPDATE` only for jobs with memory demand) | `docs/schema.md` | `internal/storage/postgres/admission.go:23-24`, ADR-0022 Section 7.4 |
| 8 | Round-robin summary: places jobs across eligible worker slots that fit the job's requirements | `README.md` | `internal/storage/postgres/admission.go` (V2-3c) |

`docs/security/v3-gate.md` was checked against all 8 items and had no conflicting statements.

### Gates (Fix round 1)

- `make gate` on `ca8b6d9`: `GATE PASSED (269 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)` (`PASS 1232 SKIP 269 FAIL 0`, `DB COVERAGE OK: 835 database skips, each in exactly one target`).
- `make test-docs` (run last after this report): passed.
