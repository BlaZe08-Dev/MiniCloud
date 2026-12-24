Task: V4-S1-commands
Branch: agent/claude/V4-S1-commands
Work tip (last commit before this report): cb5c5c3
Date: 2026-12-24

# Handoff V4-S1-commands

Branch / last commit: `agent/claude/V4-S1-commands`, from `origin/main` (`86356df`). Auditor: Gemini.

The short `mc` commands of the table "Old to new", the settings file and `GET /v1/jobs` are built. Nothing from "New in V4". `make gate`, `make test-db` and `make test-security` pass. The manual row (a person who never used MiniCloud does five tasks with only `mc help`) is **not run**: it needs a human.

## What changed (by package)
- `internal/storage` (memory and PostgreSQL), `internal/coordinator`: `ListJobs`. Migration `000018` adds two indexes on `jobs`. The owner approved both on 2026-12-24, after the measurement below; the task file said no migration.
- `internal/api`: `GET /v1/jobs` (`joblist.go`).
- `cmd/mc`: `short.go` (commands), `settings.go` (settings file, `mc setup`). In `main.go` and `admin.go` the printers and the error text are split out so both command sets share them.
- `internal/pki`: `APITokenOr` takes the token file of the settings.
- `scripts/revoke-all-credentials.sql`: accepts schema 18 (`000018` adds no credential).
- Docs: `docs/protocol.md` 3.8, `docs/configuration.md`, `docs/schema.md` 17, `README.md`, `CHANGELOG.md`, `docs/agents/TASKS.md`.

## Corrections C1 to C6
- **C1:** a job matches by the start of the part after the last `_`, 4 or more characters, or by the whole ID. The search covers the caller's newest 1000 jobs. Machine IDs are random UUIDs, so they match from the start. Worker IDs (`worker_<host>_<pid>` or a chosen name) have no random part and are not shortened. Several matches: listed, nothing done.
- **C2:** `last` is the first job of `GET /v1/jobs?limit=1` at that moment. Nothing is stored on the computer. Two terminals with different tokens cannot mix; two terminals with the **same** token share one `last`. With `off` there are no clients, so `last` is the newest job of anybody. `mc stop last` prints the job.
- **C3:** an admin gets own jobs only in `list`, `last` and short IDs. `mc list --all` sends `all=true`, which the coordinator allows only with `jobs:read_all` or `admin`.
- **C4:** `mc run container` sends image and command as typed; the coordinator and worker checks of V3-1 and V3-2g are unchanged.
- **C5:** exact name or client ID. Names are unique in the database today; several matches are still listed and nothing is done.
- **C6:** no terminal and no `--yes` is an error; silence, end of input and anything but `y` or `yes` mean no. `machines approve --yes` still needs `--fingerprint`.

## Design decisions and deviations
1. **Deviation: `mc run container` needs `--memory`.** The table's row has none, but the coordinator refuses a container job without a memory limit. A silent default would be a choice nobody made.
2. **`mc stop` does not ask**, because the table does not say so. It prints the job first. A running job may still end before the worker notices (ADR-0016).
3. **The saved token and CA are used only for the saved address**, so another address from the environment never receives the token. The settings file must be mode 0600 and owned by the user.
4. **`mc` alone, `mc help` and a mistyped command print new text** (rule 5 of the design). Exit codes are the same. All 42 recorded older command lines are unchanged byte for byte.
5. **Existing tests changed**, because `GET /v1/jobs` was their example of a route that does not exist: `TestAudit_V35c_PanicAndEarlyReturnCountOnce`, `TestMetrics_CountsRequestsJobsAttemptsAndLimits`, `TestAbuse_MethodsAndPaths` now use `DELETE /v1/jobs`. The route count and the "newer schema" case of the revoke test moved by one. No assertion was removed.

## Query plan with one million jobs
Own test database, private schema (dropped afterwards), 1,000,000 jobs, single runs, warm cache.

| Case | Without `000018` | With `000018` |
|---|---|---|
| client with 20 old jobs / none | 70 / 65 ms (whole table) | 0.05 / 0.02 ms |
| client with most jobs / a small share | 0.19 / 0.58 ms | 0.10 / 0.06 ms |
| `state` that matches nothing, any client | 62 to 76 ms | under 0.05 ms |
| **client with 400,000 jobs, none recent** | not measured | **151 ms (131 ms as a prepared statement)** |
| no owner (`off`), rare `state` | 62 ms | 59 ms (not covered by the indexes) |
| `all=true`, rare `state` | not measured | 52 ms |

The two columns come from two runs with a slightly different spread of jobs and an equivalent statement. In the second run PostgreSQL kept choosing plans per client after 8 calls of each statement; a forced generic plan would take about 220 ms for small clients. The indexes take 57 MB and 71 MB (table 313 MB). Inserting 20,000 rows took 695 ms with both, 612 to 630 ms with none.

## Tests added
| Property | Test |
|---|---|
| old commands byte for byte (output, exit code, requests; recorded with an `mc` built from `86356df`) | `TestMC_OldCommandsUnchanged` |
| new and old command send the same request | `TestMC_EveryRowOfTheTable` |
| C1, C5 several matches; match on a later page | `TestMC_ShortIDAmbiguousDoesNothing`, `TestMC_ShortIDSearchesPages` |
| C2, C3 list, prefix, `last`, `--all`, admin | `TestMC_OnlyOwnJobs`, `TestMC_LastKeepsNoState`, `TestPostgresShortCommands_OnlyOwnJobs` (real `mc`, TLS, PostgreSQL) |
| C4 | `TestMC_ContainerKeepsTheChecks` |
| C6 | `TestMC_AsksOnlyAtATerminal` |
| typing mistakes | `TestMC_TypoRunsNothing` |
| settings file | `TestMC_SetupNeverStoresToken`, `TestMC_SettingsStayWithTheirCoordinator` |
| control characters, false table rows | `TestMC_ControlCharacters` |
| exit codes | `TestMC_WaitExitCode`, `TestMC_Status` |
| `GET /v1/jobs`, `on` and `off` | `TestAPI_ListJobs_OnlyOwn`, `TestAPI_ListJobs_PageLimit`, `TestAPI_ListJobs_AuthOff` |
| both storages; migration; plan | `TestInMemory_ListJobs`, `TestPostgres_ListJobs`, `TestMigration000018_UpgradeFrom17AddsListIndexes`, `TestListJobs_PlannerUsesOwnerIndexes` |

**Mutation proofs (executed, throwaway worktree, removed): 35 mutants, 35 KILLED at the end.** Four survived at first and each led to a stronger test: the page limit in the API (storage has its own), the saved token over `http` (that first mutant sent no token either; a sharper one replaced it), and the owner filter together with `state`, twice in PostgreSQL. The rules covered: own jobs only, `all=true` scope, page limit, `last` and short IDs own only, several matches, questions, settings and token file, container arguments, output cleaning, typing mistakes.

## Commands run
```
make gate                         GATE PASSED   PASS 1251  SKIP 281  FAIL 0   (on cb5c5c3)
flock ... make test-db            exit 0        PASS 435   SKIP 0    FAIL 0   (on f5304c5)
flock ... make test-security      exit 0        PASS 93    SKIP 0    FAIL 0   (on f5304c5)
make test-compat COMPAT_TAG=v1.5.0  PASS: test-compat v1.5.0, schema_version 18  (on cb5c5c3)
```
Counts are top-level tests. The 281 gate skips are mostly tests that need a database; those ran in the other two suites. After `f5304c5` only `internal/storage/storagetest/joblist.go` (a test helper) changed; its two tests were run again on both storages.

The first `make test-db` and `make test-security` were **red** (exit 2, one failure each) and found two things in this work: the list statement was built from parts, which `TestPostgresRepository_Security_ASTCheck_NoDynamicSQLConcatenation` forbids (now six fixed statements), and `TestAbuse_MethodsAndPaths` above.

`TestAudit_V35k_ExpiredCert_OnlyOwnCANotCounted` failed once in a parallel run ("expired cert of another CA did not trigger ban"). It then passed 8 of 8 alone and in every later full run. This branch does not touch that code. Cause not found; probably the failure is counted a moment after the client sees the connection close.

Not run: `make test-docker`, `make test-stress`, `make test-outage`, `make test-mixed-fleet`.

## Real terminal output
Own coordinator in memory on a free port, own temporary home, `off` mode. Two outputs, `mc stop` and the job before it, come from a later run with the final wording.
```
$ mc setup --address http://127.0.0.1:18471
Saved to <temporary home>/.config/minicloud/config.json
Try it: mc status
[exit 0]

$ mc status
Coordinator  http://127.0.0.1:18471
Ready        yes
Your jobs    none yet
Workers      1 of 1 healthy
[exit 0]

$ mc run echo hello
Started job job_1_c507bc9f487e (echo)
See it: mc show c507bc9f487e
[exit 0]

$ mc list
JOB                  TASK   STATE       CREATED
job_1_c507bc9f487e   echo   SUCCEEDED   2026-12-24 14:36:45
[exit 0]

$ mc show last
Job Details:
  ID:           job_1_c507bc9f487e
  Task:         echo
  State:        SUCCEEDED
  Attempt ID:   att_1_33a65789a93b
  Created At:   2026-12-24T09:06:45Z
  Updated At:   2026-12-24T09:06:46Z
  Result:
    Exit Code:  0
    Output:     "hello"
Attempts for Job job_1_c507bc9f487e (1 total):
NO   ATTEMPT ID           WORKER     STATE       CLASS   EXIT   STARTED
1    att_1_33a65789a93b   worker-1   COMPLETED           0      09:06:46
[exit 0]

$ mc run sha256_loop x --times 1000
Started job job_2_c021c9e0853a (sha256_loop)
See it: mc show c021c9e0853a
[exit 0]

$ mc wait last
job job_2_c021c9e0853a SUCCEEDED
[exit 0]

$ mc show c021
Job Details:
  ID:           job_2_c021c9e0853a
  Task:         sha256_loop
  State:        SUCCEEDED
  Attempt ID:   att_2_1ab0b95cefa6
  Created At:   2026-12-24T09:06:48Z
  Updated At:   2026-12-24T09:06:48Z
  Result:
    Exit Code:  0
    Output:     {"hash":"fffb999b0e713e3a51e22dabfc8917142a5e23dc0db320e881e81911189d56de","iterations":1000}
Attempts for Job job_2_c021c9e0853a (1 total):
NO   ATTEMPT ID           WORKER     STATE       CLASS   EXIT   STARTED
1    att_2_1ab0b95cefa6   worker-1   COMPLETED           0      09:06:48
[exit 0]

$ mc machines
MACHINE   NAME   ACCESS   WORKER     STATUS    FREE   LAST SEEN
-         -      -        worker-1   HEALTHY   4/4    2026-12-24 14:36:48
[exit 0]

$ mc list --state cancelled --json
{"jobs":[],"next_cursor":null}
[exit 0]

$ mc lsit
Error: unknown command "lsit"; did you mean "list"? Nothing was done
[exit 1]

$ mc list --all
Error: HTTP 403: {"error":{"code":"FORBIDDEN","message":"all=true needs the jobs:read_all scope"}}

[exit 1]

$ mc people remove ann
Error: HTTP 404: 404 page not found

[exit 1]

$ mc
MiniCloud (mc). The six commands people need most:

  mc run echo hello     start a job
  mc list               your jobs, newest first
  mc show last          one job with its result
  mc stop last          stop a job
  mc machines           the machines that run jobs
  mc status             is everything well?

All commands: mc help        First time on this computer: mc setup
[exit 1]

$ mc run sleep 10s
Started job job_1_24e204d27139 (sleep)
See it: mc show 24e204d27139
[exit 0]

$ mc stop last
Stopping job job_1_24e204d27139 (sleep, RUNNING)
It is running: the worker stops it at its next check-in, unless it ends first. Now CANCEL_REQUESTED.
[exit 0]
```

## Known gaps
- A container job was not run through the new command against real Docker; the request and the refusals are tested.
- Coordinator errors are shown as the HTTP status and JSON, as in the older commands. With `off`, `mc people` and most of `mc machines` answer only `HTTP 404`.
- The short ID search ends at the newest 1000 jobs; `mc` then says to use the whole ID.
- `docs/agents/TASKS.md` conflicts with `origin/main` (`fea111f`), because both add an entry at the end. Keep both.

## Open questions for the orchestrator
1. Should `mc stop` ask first? Rule 7 of the design asks only when something cannot be undone, and a stopped job cannot be resumed.
2. Is 131 to 151 ms per million jobs acceptable for a client whose many jobs are all old? I found no plain index that makes PostgreSQL avoid it.

## Security review
- **Assumptions challenged:** "a character device is a terminal" is false for `/dev/null`; found by the end-to-end test and fixed. Such a run still ended in "no".
- **Attacks tried** `[Executed]`: another client's job by list, state filter, cursor, short ID, whole ID, `last` and `all=true`; an admin reaching another job by accident; SQL text in `state`; path characters in IDs; a token given as a path, in the arguments or over `http`; token and settings files open to others; the saved token towards another address; a password in the URL; control characters, bidirectional marks, tabs and newlines in names, states and output; `y` piped without a terminal.
- **Not tested:** a hostile coordinator beyond hostile text; Windows and macOS; timing differences of `GET /v1/jobs` between clients.
- **Finding S1-1 (info, `[Executed]`):** with `off`, everybody on the machine sees and can stop every job without an owner, as before this task (SEC-004). `mc list` makes that easier.
- **Finding S1-2 (minor, `[Executed]`):** a client with `jobs:read` can repeat a list that takes 50 to 150 ms per million jobs in the cases above. The request limits of `on` apply.


# Fix round 1 (2026-12-24)

Task: V4-S1-fix1. Work tip before this section: `3bcf5a4`. The audit branch (`bf1a374`) is merged; it already contained `origin/main` (`3cf2539`), so the second merge had nothing to do and `docs/agents/TASKS.md` keeps all entries.

| Point | What changed | Commit | Test that fails without it |
|---|---|---|---|
| `mc stop` (owner, answer C) | `mc stop last` shows ID, task and state and asks (`y` or `yes`; without a terminal an error unless `--yes`). A short or whole ID stops at once. The stop goes to the job shown; `last` is not read again. A job that ended meanwhile (409): "ended as SUCCEEDED in the meantime; nothing was stopped", exit 1. | `67bd7ae` | `TestMC_StopLast` |
| F-V4S1-1 | IDs, states, classes, task and worker names in `show`, `get` and `attempts` stay on one line. In the output, the error text and the failure reason, control characters become visible, line breaks and tabs stay. | `756b687`, `3bcf5a4` | `TestMC_ShowCannotBeFaked` |
| F-V4S1-2 | `mc machines remove` also takes a whole worker ID or a unique machine name. Several matches are listed and nothing is done. `approve` takes machine IDs only. | `841611c` | `TestMC_MachinesRemoveByWorkerOrName` |
| F-V4S1-3 | `mc people remove` says plainly when the person is the only enabled administrator, names Part C of `docs/runbooks/restore.md`, and `--yes` then needs `--last-admin`. `mc admin client revoke` is unchanged. | `c6b53eb` | `TestMC_LastAdministrator` |
| F-V4S1-5 | A settings file that links to a missing file is an error; a link to a valid file still works; `mc setup` replaces the link. | `bd3f716` | `TestAudit_V4S1_Settings_Attacks` |

Help, `docs/configuration.md`, `CHANGELOG.md` and the task entry are updated (`c83d01d` and with the code).

## Decisions
- **Further lines are indented only in `mc show`.** Indenting in `mc get` changes the recorded output of a normal two-line result, so there a job's output can still contain a line that looks like a field. The recorded older commands are unchanged byte for byte (`TestMC_OldCommandsUnchanged`).
- **A whole machine ID wins over a name**, because a machine chooses its own name and could copy another machine's ID. An empty argument never matches a machine without a name.
- **A removed machine still counts for "unique name".** A name shared by a removed and a new machine is ambiguous: both are listed with their state, and the ID is needed.
- **"Enabled administrator"** means a client with `admin` that is not disabled, the rule of `BootstrapAdmin`. An administrator whose tokens have all expired still counts, so there is no warning then.
- **Two of the auditor's tests are stricter now:** the notes about the link and the missing warning in `cmd/mc/short_audit_test.go` became assertions.

## Mutation proofs (executed, throwaway worktree, removed): 27 mutants, 27 KILLED at the end
- `mc stop`: "does not ask", "resolves `last` again after the answer", asks for a named job too, end in the meantime not said.
- `machines remove`: worker ID ignored, name ignored, empty name matches, whole ID does not win; `approve` accepts names.
- Only administrator: no warning, `--yes` alone enough, a disabled administrator counts.
- `show`, `get`, `attempts`: each cleaned field raw again, no indent in `show` (text; reason), indent in `get`.
- Settings: a link to nothing is no settings.

One survived at first (an error class without an error text); `3bcf5a4` covers it.

## Commands run (on `3bcf5a4`)
```
make gate                      GATE PASSED   PASS 1272  SKIP 281  FAIL 0
flock ... make test-db         exit 0        PASS 435   SKIP 0    FAIL 0
flock ... make test-security   exit 0        PASS 93    SKIP 0    FAIL 0
```
The gate runs without a database: "DB COVERAGE OK: 851 database skips, each in exactly one target" (that number includes subtests). `make test-docs` ran last, after this section was written. Not run: `make test-docker`, `make test-stress`, `make test-compat`, `make test-mixed-fleet`, `make test-outage`.

## Real terminal output
Own coordinator in memory, own temporary home, `off` mode; the two questions were answered through a pseudo-terminal (`script`).
```
$ mc run sleep 10s
Started job job_1_b7808c0f7d0a (sleep)
See it: mc show b7808c0f7d0a
[exit 0]

$ mc stop last
Error: this command asks first and there is no terminal; add --yes to go on without the question. Nothing was changed
[exit 1]

$ mc stop last      (terminal, answer n)
Stop job job_1_b7808c0f7d0a (sleep, RUNNING)? [y/N] n
Error: not confirmed; nothing was changed
[exit 1]

$ mc stop last      (terminal, answer y)
Stop job job_1_b7808c0f7d0a (sleep, RUNNING)? [y/N] y
Stopping job job_1_b7808c0f7d0a (sleep, RUNNING)
It is running: the worker stops it at its next check-in, unless it ends first. Now CANCEL_REQUESTED.
[exit 0]

$ mc run sleep 10s
Started job job_2_c6de25d5d93c (sleep)
See it: mc show c6de25d5d93c
[exit 0]

$ mc stop c6de25d5d93c
Stopping job job_2_c6de25d5d93c (sleep, QUEUED)
Stopped.
[exit 0]
```

## Security review
- **Attacks tried** `[Executed]`: a newer job started while the question is open; a job that ends while it is open; `y` piped without a terminal; a machine named like another machine's ID or worker; an empty machine argument with `--yes`; output and error text that imitate a field and a table row; control characters in every printed field of `show`, `get` and `attempts`.
- **Finding S1-3 (info, confirmed by code reading, not changed):** the older `mc submit` prints the job ID and state, and `mc workers` the worker status, without cleaning. Only a hostile coordinator could use that. Outside this fix round.
- **Not tested:** a very long line that the terminal wraps to the left edge in `mc show`; two administrators who remove each other at the same moment (the coordinator does not guard the last one).
