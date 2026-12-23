Task: V3-RELEASE-DOCS-audit
Branch: agent/gemini/V3-release-docs-audit
Work tip (last commit before this report): b21df56
Date: 2026-12-23

# Review V3-RELEASE-DOCS

Commit reviewed: `6099488` (`agent/claude/V3-release-docs`)
Verdict: **APPROVE** (with R1–R3 fixes applied on `agent/gemini/V3-release-docs-audit`, work tip `b21df56`)

## 1. Fixes Applied (R1–R3)

- **R1 (`docs/release/v1.5.0-notes.md`, Known limits -> Tests):** Updated the open test-plan item to name only `Go fuzzing` (`Go Native Fuzzing` in `docs/security/test-plan.md` Section 1.1) as still designed and not executed for V1 robustness (noting the two Redis Streams rows in Section 2.1 are also designed, not executed because Redis transport V2-4 is deferred). Removed the stale references to the 1 MiB body row and the three Section 1.4 rows, which `V3-GATE-DOCS` already mapped to executed tests.
- **R2 (`docs/runbooks/coordinator.md`, Section 6):** Reordered the upgrade steps to: (1) backup, (2) `make build`, (3) `sudo systemctl stop minicloud-worker-local minicloud-coordinator`, (4) `migrate`, (5) `sudo install ...` and `sudo systemctl start ...`. Added the one-line explanation that `migrate` locks `jobs` and `attempts` while it runs, and that queued jobs wait in PostgreSQL during the stop so nothing is lost.
- **R3 (`docs/schema.md`, Section 16):** Left migration files `000013`, `000016`, and `000017` untouched (preserving existing database checksums) and added a correcting note explaining that `cmd/migrate` runs migrations rather than coordinator startup.

## 2. Audit Findings & Verification

- **Behaviour changes (`v1.4.0` vs `HEAD`, confirmed by code reading / executed):** Checked `internal/config/config.go`, `cmd/coordinator/main.go`, `cmd/worker/main.go`, `cmd/mc/main.go`, and `internal/api/handlers.go` against tag `v1.4.0`. Every row in `docs/release/v1.5.0-notes.md` ("Behaviour changes") matches the code, and no missing behaviour change was found.
- **Constants and numbers (confirmed by code reading):** Checked all limits, lifetimes, and intervals in `internal/pki/`, `internal/executor/container/`, `internal/storage/`, `internal/api/`, `internal/coordinator/metrics.go`, `internal/worker/`, `internal/config/config.go`, `deployments/systemd/*.timer`, and `scripts/backup-mover.sh`. Every number in the notes matches the constants.
- **Live "Upgrade from v1.4.0" and "Turn authentication on" (executed on loopback, `minicloud_gemini_test`):**
  - Built `v1.4.0` and `v1.5.0` binaries (`coordinator`, `worker`, `mc`, `migrate`).
  - Migrated `v1.4.0` (`Successfully applied 11 migration(s).`), ran `job_1_a1eb70086edc` to `SUCCEEDED`.
  - Stopped `v1.4.0`, ran `v1.5.0` `migrate` (`Successfully applied 5 migration(s).`), ran `job_1_537fadee866d` to `SUCCEEDED` in `off` mode.
  - Executed "Turn authentication on" steps 1–6 (`ca init`, `ca issue-server --host 127.0.0.1`, `admin bootstrap`, `MINICLOUD_AUTH_MODE=on`, created client `alice`, verified `alice` gets HTTP 404 `JOB_NOT_FOUND` on `job_1_a1eb70086edc` while admin sees `SUCCEEDED`, enrolled & approved node, ran `job_1_f0058b96f2a6` to `SUCCEEDED`).
- **Known limits:** Read as a user; no claim sounds safer than it is after R1.
- **CHANGELOG & `TASKS.md` (executed):**
  - Checked all 57 commit hashes and 55 PR numbers in `CHANGELOG.md` `[1.5.0]` against `git cat-file -t` and `git log --oneline v1.4.0..HEAD`: 0 bad hashes, 0 missing PRs.
  - Diffed sorted lines of `docs/agents/TASKS.md` between `74e9196` and `6099488`: only Active rows moved to Done and the outdated `Next migration number` row changed; 0 entries lost or altered.
- **`RELEASE_CHECKLIST.md`:** Verified every command and step order; all commands are valid and in a working order.
- **Merge check:** `origin/agent/claude/V3-gate-g1` has no tip newer than `74e9196` yet, and `origin/main` (`c55d04d`) is already an ancestor of `HEAD`.

## 3. Commands Run + Real Output

`make gate` on `b21df56`:
```text
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 839 database skips, each in exactly one target
PASS 1232 SKIP 273 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	2.226s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 839 database skips, each in exactly one target
GATE PASSED (273 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```


## 4. Close (`V3-RELEASE-DOCS-close`, work tip `e893dab`)

- Merged `origin/main` (`541286e`, PR #192, containing `c9ca506` V3-GATE-G1 with fix round 1) into `agent/gemini/V3-release-docs-audit` (`e893dab`).
- Resolved `docs/agents/TASKS.md` merge conflict keeping both sides in their new places; moved `V3-GATE-G1` and `V3-GATE-G1-audit` out of `Active` into `Done` and `Done task details` (PR #192 `541286e`).
- Updated `docs/security/v3-gate.md`: marked `G-33` `met` (PR #190), updated the botnet row in Section 5 and the V3-5k line in Section 7 to reflect PR #190 merged, and marked Section 7 items completed by `V3-RELEASE-DOCS` / `V3-RELEASE-DOCS-audit` while keeping B6 open.
- Updated `docs/PROJECT_STATE.md` ("Current implementation task" and "Current baseline") to describe merged `V3-GATE-G1` (PR #192 `541286e`) and `V3-RELEASE-DOCS`, with B6, laptop upgrade + short check, and owner's tag next.
- Updated `CHANGELOG.md` `"Coordinator compromised"` line with `PR #192 \`541286e\``.
- Verified nothing says the gate has passed, laptops are upgraded, or `v1.5.0` is released.

`make gate` on `e893dab`:
```text
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 847 database skips, each in exactly one target
PASS 1233 SKIP 277 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.977s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 847 database skips, each in exactly one target
GATE PASSED (277 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
