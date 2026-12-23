# Review V3-RELEASE-DOCS

Commit reviewed: `6099488` (`agent/claude/V3-release-docs`)
Verdict: APPROVE (with R1–R3 fixes applied on `agent/gemini/V3-release-docs-audit`)

## Summary of Fixes Applied (R1–R3)

- **R1 (`docs/release/v1.5.0-notes.md`, Known limits -> Tests):** Updated the open test-plan item to name only `Go fuzzing` (`Go Native Fuzzing` in `docs/security/test-plan.md` Section 1.1) as still designed and not executed for V1 robustness (noting the two Redis Streams rows in Section 2.1 are also designed, not executed because Redis transport V2-4 is deferred). Removed the stale references to the 1 MiB body row and the three Section 1.4 rows, which `V3-GATE-DOCS` already mapped to executed tests.
- **R2 (`docs/runbooks/coordinator.md`, Section 6):** Reordered the upgrade steps to: (1) backup, (2) `make build`, (3) `sudo systemctl stop minicloud-worker-local minicloud-coordinator`, (4) `migrate`, (5) `sudo install ...` and `sudo systemctl start ...`. Added the one-line explanation that `migrate` locks `jobs` and `attempts` while it runs, and that queued jobs wait in PostgreSQL during the stop so nothing is lost.
- **R3 (`docs/schema.md`, Section 16):** Left migration files `000013`, `000016`, and `000017` untouched (preserving database checksums) and added a correcting note explaining that `cmd/migrate` runs migrations rather than coordinator startup.

## Audit Checks

1. **Behaviour changes (`v1.4.0` vs `HEAD`, executed / confirmed by code reading):**
   - Verified `internal/config/config.go`, `cmd/coordinator/main.go`, `cmd/worker/main.go`, `cmd/mc/main.go`, and `internal/api/handlers.go` against `v1.4.0`. Every row in "Behaviour changes" matches the code (`MINICLOUD_HTTP_ADDR` loopback/port/list rules, `10000` global open jobs in `off` mode, `LeaseTokenFirst` order, Linux worker-ID `flock`, `mc` 30 s `MINICLOUD_HTTP_TIMEOUT`, `Connection: close` on `/healthz` and `/readyz`, `GET /metrics`, `coordinator listening for requests` / `failed to bind coordinator listener` logs, listener-failure shutdown within 10 s, `round_robin` wake/re-poll, 48 MiB container overhead, per-address limits and `MINICLOUD_MAX_CONNS` close). No missing behaviour change found.
2. **Constants & limits (confirmed by code reading):**
   - Verified all constants in `internal/pki/`, `internal/executor/container/`, `internal/storage/`, `internal/api/`, `internal/coordinator/metrics.go`, `internal/worker/`, `internal/config/config.go`, `deployments/systemd/*.timer`, and `scripts/backup-mover.sh`. All numbers in `docs/release/v1.5.0-notes.md` match.
3. **Live "Upgrade from v1.4.0" and "Turn authentication on" (executed on loopback, `minicloud_gemini_test`):**
   - Built `v1.4.0` and `v1.5.0` binaries (`coordinator`, `worker`, `mc`, `migrate`).
   - Migrated `v1.4.0` (11 migrations), ran a job to `SUCCEEDED` (`job_1_a1eb70086edc`).
   - Stopped `v1.4.0`, ran `v1.5.0` `migrate` (`Successfully applied 5 migration(s).`), ran a job to `SUCCEEDED` in `off` mode (`job_1_537fadee866d`).
   - Executed "Turn authentication on" steps 1–6 (`ca init`, `ca issue-server --host 127.0.0.1`, `admin bootstrap`, `MINICLOUD_AUTH_MODE=on`, created client `alice`, confirmed `alice` gets HTTP 404 `JOB_NOT_FOUND` on `job_1_a1eb70086edc` while admin sees `SUCCEEDED`, enrolled & approved node, ran job `job_1_f0058b96f2a6` to `SUCCEEDED`).
4. **Known limits:** Read as a user; no claim sounds safer than it is after R1.
5. **CHANGELOG & `TASKS.md` (executed):**
   - Checked all 57 commit hashes and 55 PR numbers in `CHANGELOG.md` `[1.5.0]` against `git cat-file -t` and `git log --oneline v1.4.0..HEAD`; 0 bad hashes, 0 missing PRs.
   - Diffed sorted lines of `docs/agents/TASKS.md` between `74e9196` and `6099488`: only Active rows moved to Done and the outdated `Next migration number` row changed; 0 entries lost or altered.
6. **`RELEASE_CHECKLIST.md`:** Verified every command and step order; all commands are valid and in a working order.
7. **Merge check:** `origin/agent/claude/V3-gate-g1` has no tip newer than `74e9196` yet, and `origin/main` (`c55d04d`) is already an ancestor of `HEAD`.
