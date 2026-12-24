# Review V4-S1-audit

- **Commit reviewed:** `d2783c9` (`agent/claude/V4-S1-commands`), merged with `origin/main` (`3cf2539`) at `a356b27`
- **Branch:** `agent/gemini/V4-S1-audit`
- **Auditor:** Gemini (`gemini`)
- **Verdict:** **APPROVE** (0 blocker, 0 major, 4 minor, 4 info)

No production code was changed. Added audit tests (`internal/api/joblist_audit_test.go`, `cmd/mc/short_audit_test.go`), fixed the O7 test race (`internal/api/connlimit_audit_test.go`), and updated O1/O2 runbooks (`docs/runbooks/coordinator-compromised.md`, `docs/runbooks/coordinator.md`, `docs/runbooks/restore.md`).

## 1. Handoff claims re-run (sequentially)

| Suite / Claim | Command | Real output summary | Match |
|---|---|---|---|
| `make gate` | `make gate` | `PASS 1259 SKIP 281 FAIL 0`, `DB COVERAGE OK: 851 database skips, each in exactly one target`, `GATE PASSED` (exit 0) | Yes |
| `make test-db` | `flock ~/.minicloud-heavy.lock make test-db` | First run failed 3 tests because `minicloud_gemini_test` public schema held 67 relations at schema 17 (used to prove O1/O2 first); after reset: `EXIT=0`, `PASS 435 SKIP 0 FAIL 0` | Yes |
| `make test-security` | `flock ~/.minicloud-heavy.lock make test-security` | `EXIT=0`, `PASS 93 SKIP 0 FAIL 0` | Yes |
| `make test-docker` | `make test-docker` | `EXIT=0`, `PASS 44 SKIP 0 FAIL 0` (incl. `TestDocker_E2E_MemoryCapacity` and `TestDocker_E2E_ContainerJobAuthOn`) | Yes |
| `make test-compat` | `flock ~/.minicloud-heavy.lock make test-compat COMPAT_TAG=v1.5.0` | `EXIT=0`, `schema_version: 18`, old migrate applied 0, `v1.5.0` coordinator on schema 18 ran job to `SUCCEEDED`, `PASS: test-compat v1.5.0` | Yes |
| `make test-mixed-fleet` | `make test-mixed-fleet` | `EXIT=0`, `PASS: test-mixed-fleet (v1.4.0, e881a2b and v1.5.0-29-ga356b27-dirty) in 53 s` | Yes |

## 2. Independent mutation proofs (15 valid runtime-compiled mutants, throwaway worktree `~/mc-mut-gemini`, removed)

| ID | File / mutation | Result before audit tests | Result with audit tests |
|---|---|---|---|
| M1 | `internal/api/joblist.go`: `len(jobs) == query.Limit` → `len(jobs) > 0` | **SURVIVED** | **KILLED** (`TestAudit_V4S1_ListJobs_PaginationAndNonFullCursor`) |
| M2 | `internal/api/joblist.go`: `!isValidIdentifier(id)` → `id == ""` | KILLED (`TestAPI_ListJobs_PageLimit`) | — |
| M3 | `internal/storage/postgres/repository.go`: `listJobsOwnerSQL` `<` → `<=` | KILLED (`TestPostgres_ListJobs`) | — |
| M4 | `internal/storage/postgres/repository.go`: `listJobsOwnerlessSQL` drop `owner_client_id IS NULL` | KILLED (`TestPostgres_ListJobs`) | — |
| M5c | `internal/storage/inmemory.go`: drop `strings.Compare(bID, aID)` tie-break (`0*strings.Compare`) | KILLED (`TestInMemory_ListJobs`) | — |
| M6 | `cmd/mc/short.go`: `resolveJob` `HasPrefix(afterLastUnderscore)` → `Contains(j.ID, prefix)` | KILLED (`TestMC_ShortIDAmbiguousDoesNothing`) | — |
| M7 | `cmd/mc/short.go`: `cmdList` drop `cell(...)` on `page.Next` | KILLED (`TestMC_ControlCharacters`) | — |
| M8 | `cmd/mc/short.go`: `cmdRun` drop `*memory == ""` guard for `container` | KILLED (`TestMC_ContainerKeepsTheChecks`) | — |
| M9 | `cmd/mc/settings.go`: `credentialFiles` leak `saved.CAFile` to other coordinator | KILLED (`TestMC_SettingsStayWithTheirCoordinator`) | — |
| M10 | `cmd/mc/main.go`: `dispatch` drop slicing at `--` before `--help`/`-h` scan | KILLED (`TestMC_ContainerKeepsTheChecks`) | — |
| M11 | `cmd/mc/short.go`: `resolveWorker` drop `len(arg) >= 4` | **SURVIVED** | **KILLED** (`TestAudit_V4S1_ResolveWorker_RejectsShortPrefix`) |
| M12 | `internal/api/joblist.go`: `case "false":` set `AllOwners = true` | KILLED (`TestAPI_ListJobs_OnlyOwn`) | — |
| M13b | `cmd/mc/short.go`: `cmdList` disable `state` query param (`if false && ...`) | KILLED (`TestMC_EveryRowOfTheTable`) | — |
| M14b | `cmd/mc/short.go`: `cmdRun` disable `!utf8.ValidString(a)` (`if false && ...`) | **SURVIVED** | **KILLED** (`TestAudit_V4S1_Run_RejectsInvalidUTF8`) |
| M15 | `cmd/mc/settings.go`: `cmdSetup` skip `s.check()` before save | KILLED (`TestMC_SetupNeverStoresToken`) | — |

(Initial M5b/M13/M14 failed to compile and were re-run as M5c/M13b/M14b so every kill is a genuine runtime assertion failure.)

## 3. Attacks executed

- **Foreign jobs (`TestAudit_V4S1_ListJobs_ForeignIsolation`, `TestAudit_V4S1_ListJobs_NodeCertRejected`):** `[Executed]` Tested every job state from `domain.AllJobStates()`, foreign/ownerless/hand-crafted/boundary/overflow/control-char cursors, `all=true` with all 7 non-privileged scopes (403 without job IDs) plus `jobs:read_all` and `admin` (200), disabled client (401), and valid mTLS node certificate without bearer token (401 `certificate names no node`). Zero foreign data leaked.
- **Pagination (`TestAudit_V4S1_ListJobs_PaginationAndNonFullCursor`):** `[Executed]` 5 jobs with identical `created_at` (limit=3), new job submitted between page 1 and page 2: page 1 returns 3 rows + non-nil `next_cursor`; page 2 returns remaining 2 rows + `next_cursor: null` without duplicates or the newly submitted job.
- **`mc` edge cases (`TestAudit_V4S1_ShortID_PagesAndHostileCursor`, `TestAudit_V4S1_OptionsAfterDashDash`):** `[Executed]` 1050 finished jobs with matching prefix on page 1 and page 3 (both listed, nothing done); match beyond newest 1000 returns refusal naming 1000; hostile repeating `next_cursor` stops after `shortIDPages` (5) GETs; options after `--` (`-h --help --memory 99GB --timeout 1s`) passed untouched to `echo`; `mc list -- --all` rejected with no request.
- **Settings file (`TestAudit_V4S1_Settings_Attacks`):** `[Executed]` Half-written JSON refused; modes `0640`, `0644`, `0666` refused; mixed `https+http` address list refused by `mc setup`; `MINICLOUD_COORDINATOR_URL` address list does not receive saved CA or token; `MINICLOUD_TOKEN` with saved `http://` address refused with 0 requests sent. Symlink findings recorded as F-V4S1-5.
- **Migration `000018` dispatch plans (100,000 jobs, private schema `v4s1_plan_audit` in `minicloud_gemini_test`, dropped afterwards):** `[Executed]` Identical index plans on schema 17 and schema 18 (99,000 `SUCCEEDED`, 1,000 `QUEUED` with 200 having `req_memory_mb=128`, 10% ownerless, `ANALYZE jobs` before each):
  - `ListQueuedJobs`: `Index Scan using idx_jobs_dispatch_waiting` (17 and 18)
  - `ownArmTx`: `Index Scan using idx_jobs_assigned_worker` (17 and 18)
  - `passBackfillSQL`: `Index Scan using idx_jobs_dispatch_no_req` (17 and 18)
  - `claimScanBackfillSQL`: `Index Scan using idx_jobs_dispatch_no_req` (17 and 18)
- **Live `mc run container` on `mcworker`:** `[Executed]` Temporary `//go:build docker` test binary (removed afterwards) ran real HTTPS/TLS 1.3 coordinator (auth on) + real `cmd/worker` on `mcworker` rootless Docker; owner ran `./bin/mc` directly:
  - Without `--memory`: `Error: a container needs a memory limit: add --memory 512MB before the --` (`EXIT=1`)
  - With `--memory 64MB -- sh -c 'echo mc-run-container-ok'`: `Started job job_1_a097f51ddb4b (container)` (`EXIT=0`)
  - `./bin/mc wait last`: `job job_1_a097f51ddb4b SUCCEEDED` (`EXIT=0`)
  - `./bin/mc show last`: `Output: mc-run-container-ok` (`EXIT=0`)
  - End check: `end check: no container with label io.minicloud.worker_id=w-e2e-f3d6e9057088748c remains`

## 4. Orchestrator points O1–O7

- **O1 (emergency SQL):** `[Executed]` Against `minicloud_gemini_test` at schema 17:
  - `scripts/revoke-all-credentials.sql` (schema 18) exited `3`: `ERROR:  REFUSED: the database is at schema version 17, this file is for version 18; nothing was changed`.
  - `git show v1.5.0:scripts/revoke-all-credentials.sql` exited `0`, revoked `api_clients` 2/2, `api_tokens` 2/2, `enrollment_tokens` 1/1, `node_credentials` 1/1, `still_valid = 0` on all 4 rows, and second run exited `0` with `revoked_now = 0`.
  - Documented in `docs/runbooks/coordinator-compromised.md` Step 6 and `docs/runbooks/coordinator.md` Section 6.
- **O2 (restore drill):** `[Executed]` On a schema 17 dump of `minicloud_gemini_test`:
  - Without `--serve`: `EXIT=0`, `PASS restore drill: minicloud-20261224T125933Z-schema17.dump (54098 bytes) into minicloud_gemini_test, schema 17; ...`
  - With `--serve`: `EXIT=1`, `FAIL restore drill: migrate changed the restored schema: Successfully applied 1 migration(s). (after 2.380s)`
  - Documented in `docs/runbooks/restore.md` Part A (use matching release checkout/worktree for `--serve` on older dumps). Parts B and D already run `restore-drill.sh` without `--serve` and handle 17 → 18 in B5/D6; `coordinator-compromised.md` Step 6 runs after Part D B5 migrates to 18 (and now also warns for un-upgraded schema 17 DBs).
- **O3 (machine names):** Recorded as finding **F-V4S1-2** (minor).
- **O4 (people):** `[Executed]` (`TestAudit_V4S1_PeopleAdd_DefaultScopes`) `mc people add carol` assigns `storage.DefaultClientScopes` (`jobs:submit,jobs:read,jobs:cancel`). Carol can `mc run` and `mc list` own jobs, and gets `403` on `mc list --all`. `mc people remove root` (sole admin) prints no self/only-admin warning. Recorded as finding **F-V4S1-3** (minor).
- **O5 (`mc run container` without `--memory`):** `[Executed]` Refused cleanly (`EXIT=1`). Accepted by orchestrator; `V4_MC_COMMANDS.md` is not on the branch (confirmed via `find docs`). `docs/configuration.md` already documents it.
- **O6 (slow list):** Accepted by orchestrator (130–151 ms for a client with 400,000 old jobs); already documented as a known limit in `docs/protocol.md` Section 3.8 and `docs/schema.md` Section 17.
- **O7 (`TestAudit_V35k_ExpiredCert_OnlyOwnCANotCounted`):** `[Executed]` + `[Confirmed by code reading]`
  - `/usr/local/go/src/net/http/server.go:1975-1996`: `conn.serve()` calls `HandshakeContext`, then `defer` calls `c.close()` **before** `c.setState(c.rwc, StateClosed, runHooks)` (which runs `countRejectedCert` → `c.authFailed`). `StateClosed` is always called on failed TLS handshakes, so the server never misses counting a failure.
  - Injecting `time.Sleep(100 * time.Millisecond)` before `c.authFailed` in `~/mc-mut-gemini` reproduced the failure immediately: `connlimit_audit_test.go:188: expired server cert of our CA did not trigger ban`.
  - Un-delayed, 200 runs under 4× CPU load with `-race`: `EXIT=0`, `0` failures (15.815s).
  - Fixed the test in `internal/api/connlimit_audit_test.go` to poll `GET /healthz` (which never increments auth failures) for up to 2 s; re-verified passing even with the 100 ms delay injected (`PASS`, 0.29s).

## 5. Findings

| ID | Severity | Location | Evidence label | Summary & reproducer / suggested fix |
|---|---|---|---|---|
| F-V4S1-1 | minor | `cmd/mc/main.go:265-295, 352-366` (`printJob`, `printAttempts`) | executed | `mc show` (reusing `printJob`/`printAttempts` from `mc get`/`mc attempts`) prints raw control chars (`\x1b[2J`, `\a`, `\u202e`, `\u009b1m`, `\r`) and `\nFAKE\tROW` from a hostile server in `job.ID`, `job.State`, `job.CurrentAttemptID`, `att.ID`, `att.State`, and `att.ErrorClass`, and uses `sanitize` (keeps `\n`/`\t`) instead of `cell` on `job.TaskType`, `job.Result.Output`, `job.Result.Error`, and `att.WorkerID`. Reproducer ran via an ad-hoc test (removed after capturing output so `make gate` stays green): returned `"id":"x\u001b[2J\u0007\u202e\u009b1m\r\nFAKE\tROW"` (and same in other fields) → `mc show last` printed raw `\x1b[2J\a\u202e\u009b1m\r\nFAKE\tROW`. Fix: apply `cell(...)` to table/header fields in `printJob`/`printAttempts` (and `checkedID` on `job.ID` in `cmdShow`). |
| F-V4S1-2 | minor | `cmd/mc/short.go:702-725` (`resolveNode`) | confirmed by code reading | **O3:** `mc machines pause mint-1` works via `resolveWorker` (matches worker ID), but `mc machines remove mint-1` fails with `no machine matches "mint-1"` because `resolveNode` checks only `n.NodeID` (exact or 4+ char prefix). Fix: also accept a whole worker ID (resolve to its `node_id` via `listWorkers`) or a unique `DisplayName`, print the matched machine, then prompt as today. |
| F-V4S1-3 | minor | `cmd/mc/short.go:815-845` (`peopleRemove`) | executed | **O4:** `mc people remove root` (sole enabled `admin`) prints only `"Take away the access of root (cl_root, may: admin)? Every token of this person stops working at once. [y/N]"` with no warning about removing yourself or the only admin. Fix: warn explicitly if the target is the sole enabled `admin` client (and note Part C break-glass recovery). |
| F-V4S1-4 | minor | `internal/api/joblist_test.go`, `cmd/mc/short_test.go` | executed | Three independent mutants (M1 non-full page `next_cursor`, M11 `resolveWorker` prefix < 4 chars, M14b `cmdRun` invalid UTF-8) survived existing tests. Closed in this audit by `internal/api/joblist_audit_test.go` and `cmd/mc/short_audit_test.go`. |
| F-V4S1-5 | info | `internal/pki/pki.go:48`, `cmd/mc/settings.go:39-56` | executed | `pki.ReadKeyFile` follows symlinks (no `O_NOFOLLOW`/`Lstat`). A symlink to a valid `0600` file owned by the same user is accepted; a dangling symlink returns `fs.ErrNotExist`, silently treated as no settings file (falls back to `http://127.0.0.1:8080`). |
| F-V4S1-6 | info | `cmd/mc/short.go:497-504` | executed | **O5:** `mc run container` without `--memory` refuses clearly (`EXIT=1`). Accepted by orchestrator. |
| F-V4S1-7 | info | `docs/protocol.md` 3.8, `docs/schema.md` 17 | confirmed by code reading | **O6:** 130–151 ms list for a client with 400,000 old jobs accepted as a known limit. |
| F-V4S1-8 | info | `internal/api/connlimit_audit_test.go:183-210` | executed + code reading | **O7:** Test race only (`net/http` invokes `StateClosed` after `c.close()`). Fixed in this audit by polling `/healthz`. |

## 6. Attacks attempted that did NOT find issues

- `GET /v1/jobs` with every state, foreign cursors, hand-crafted cursors, `all=true` with non-privileged scopes, disabled client, node cert without token.
- Identical `created_at` tie-break and concurrent submission between pages 1 and 2.
- Hostile repeating `next_cursor` in `resolveJob` (bounded at 5 requests).
- Options after `--` in `mc run echo` and `mc list -- --all`.
- Settings file: half-written JSON, modes `0640`/`0644`/`0666`, mixed `https+http` list, `MINICLOUD_COORDINATOR_URL` list, `MINICLOUD_TOKEN` with saved `http://`.
- Dispatch query plans on schema 17 vs 18 with 100,000 jobs.
- Real `mc run container` on `mcworker` rootless Docker.
