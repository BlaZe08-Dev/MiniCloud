Task: V4-S1-audit
Branch: agent/gemini/V4-S1-audit
Work tip (last commit before this report): 3becbfe
Date: 2026-12-24

**Verdict: APPROVE** — 0 blocker, 0 major, 4 minor, 4 info.

Branch `agent/gemini/V4-S1-audit` was created from `agent/claude/V4-S1-commands` (`d2783c9`), merged with `origin/main` (`3cf2539`) at `a356b27` (keeping both sides of `docs/agents/TASKS.md`), with no production code changes. Full review: `docs/agents/reviews/V4-S1-audit.md`.

### Suites re-run (sequentially)
- `make gate` (initial): `GATE PASSED` (`PASS 1259 SKIP 281 FAIL 0`, `DB COVERAGE OK: 851`).
- `make test-db`: first run failed 3 tests because `minicloud_gemini_test` public schema still held 67 relations at schema 17 (used first to prove O1/O2); after resetting `minicloud_gemini_test`: `EXIT=0`, `PASS 435 SKIP 0 FAIL 0`.
- `make test-security`: `EXIT=0`, `PASS 93 SKIP 0 FAIL 0`.
- `make test-docker`: `EXIT=0`, `PASS 44 SKIP 0 FAIL 0`.
- `make test-compat COMPAT_TAG=v1.5.0`: `EXIT=0`, `PASS: test-compat v1.5.0`, `schema_version: 18`, `v1.5.0` coordinator on schema 18 ran job to `SUCCEEDED`.
- `make test-mixed-fleet`: `EXIT=0`, `PASS: test-mixed-fleet (v1.4.0, e881a2b and v1.5.0-29-ga356b27-dirty) in 53 s`.
- `make gate` (final, after audit tests, O7 fix, runbook updates, and review): `GATE PASSED` (`PASS 1268 SKIP 281 FAIL 0`, `DB COVERAGE OK: 851`).
- `make test-docs`: `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 1.220s` (`DOCS_EXIT=0`).

### Findings by severity
- **Blocker (0)**
- **Major (0)**
- **Minor (4):**
  - `F-V4S1-1` (`executed`): `mc show` (reusing `printJob`/`printAttempts` in `cmd/mc/main.go:265-295, 352-366`) prints raw control chars (`\x1b[2J`, `\a`, `\u202e`, `\u009b1m`, `\r`) and `\nFAKE\tROW` from a hostile server in `job.ID`, `job.State`, `job.CurrentAttemptID`, `att.ID`, `att.State`, `att.ErrorClass`, and uses `sanitize` (keeps `\n`/`\t`) instead of `cell` on `job.TaskType`, `job.Result.Output`, `job.Result.Error`, `att.WorkerID`.
  - `F-V4S1-2` (`confirmed by code reading`, **O3**): `mc machines pause mint-1` works via `resolveWorker`, but `mc machines remove mint-1` fails because `resolveNode` (`cmd/mc/short.go:702-725`) checks only `n.NodeID`. Proposal: also match whole worker ID or unique `DisplayName`, display the matched machine, then prompt.
  - `F-V4S1-3` (`executed`, **O4**): `mc people add` assigns `storage.DefaultClientScopes` (`jobs:submit,jobs:read,jobs:cancel`), allowing submit/list/cancel of own jobs (403 on `list --all`). `mc people remove root` (sole enabled admin) prints no self/only-admin warning.
  - `F-V4S1-4` (`executed`): 3 of 15 independent runtime-compiled mutants survived existing tests (`M1` non-full page `next_cursor`, `M11` `resolveWorker` prefix < 4 chars, `M14b` `cmdRun` invalid UTF-8). All 3 are now killed by `internal/api/joblist_audit_test.go` and `cmd/mc/short_audit_test.go`.
- **Info (4):**
  - `F-V4S1-5` (`executed`): `pki.ReadKeyFile` (`internal/pki/pki.go:48`) follows symlinks; a symlink to a valid `0600` file owned by the user is accepted, while a dangling symlink silently behaves as a missing settings file (`http://127.0.0.1:8080`).
  - `F-V4S1-6` (`executed`, **O5**): `mc run container` without `--memory` refuses clearly (`EXIT=1`). Accepted by orchestrator; `V4_MC_COMMANDS.md` is not on the branch.
  - `F-V4S1-7` (`confirmed by code reading`, **O6**): 130–151 ms list for a client with 400,000 old jobs accepted as a known limit (`docs/protocol.md` 3.8, `docs/schema.md` 17).
  - `F-V4S1-8` (`executed` + `confirmed by code reading`, **O7**): `net/http` (`server.go:1975-1996`) calls `c.close()` before `ConnState(StateClosed)` → `countRejectedCert` → `c.authFailed`. Reproduced reliably with a 100 ms delay; 200/200 passed under 4× CPU load without delay. Fixed `TestAudit_V35k_ExpiredCert_OnlyOwnCANotCounted` in `internal/api/connlimit_audit_test.go` to poll `/healthz` up to 2 s (passes with the 100 ms delay).

### Attacks, 100k-job plans, live container job, and O1/O2
- Foreign isolation (`TestAudit_V4S1_ListJobs_ForeignIsolation`, `TestAudit_V4S1_ListJobs_NodeCertRejected`), identical `created_at` pagination (`TestAudit_V4S1_ListJobs_PaginationAndNonFullCursor`), short IDs across pages 1/3 and >1000 / hostile repeating `next_cursor` (`TestAudit_V4S1_ShortID_PagesAndHostileCursor`), `--` options (`TestAudit_V4S1_OptionsAfterDashDash`), settings file attacks (`TestAudit_V4S1_Settings_Attacks`).
- **100,000-job dispatch plans (schema 17 vs 18, private schema dropped):** identical plans across `ListQueuedJobs` (`idx_jobs_dispatch_waiting`), `ownArmTx` (`idx_jobs_assigned_worker`), `passBackfillSQL` (`idx_jobs_dispatch_no_req`), `claimScanBackfillSQL` (`idx_jobs_dispatch_no_req`).
- **Live `mc run container` on `mcworker`:** `Started job job_1_a097f51ddb4b (container)` → `mc wait last`: `job job_1_a097f51ddb4b SUCCEEDED` → `mc show last`: `Output: mc-run-container-ok`, zero leftover containers.
- **O1 (proven & documented):** `scripts/revoke-all-credentials.sql` (schema 18) refused on schema 17 (`EXIT=3`); `git show v1.5.0:scripts/revoke-all-credentials.sql` revoked all 4 credential tables cleanly (`still_valid=0`, `EXIT=0`). Documented in `docs/runbooks/coordinator-compromised.md` and `docs/runbooks/coordinator.md`.
- **O2 (proven & documented):** `restore-drill.sh` without `--serve` passed on a schema 17 dump (`EXIT=0`); with `--serve` it failed (`EXIT=1`, `migrate changed the restored schema: Successfully applied 1 migration(s).`). Documented in `docs/runbooks/restore.md` Part A. Parts B and D already run without `--serve` and migrate 17 → 18 in B5/D6.
