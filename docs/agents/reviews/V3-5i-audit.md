# V3-5i audit (Claude Code)

Audited: `origin/agent/gemini/V3-5i` at `9d2c678`, with `origin/main` (`2e8e35b`) merged in (merge `cb3dcfe`, no conflicts).
Spec: ADR-0028 Section 20.2, fix-round F-3 (anchor check, `reports/claude/V3-5-ADR.md`), row V3-5i, AM-14.
Date: 2026-12-18. Auditor branch: `agent/claude/V3-5i-audit`. Database: `minicloud_claude_test` only (preflight OK);
`MINICLOUD_TEST_DATABASE_URL` was exported from `.env` and never put on a command line. Mutants ran in the throwaway
worktree `~/mc-mut-claude/repo`, which was removed afterwards.

## Verdict

**CHANGES REQUESTED.** There are 2 major, 4 minor and 2 nit findings.

The scope change is clean. `audit:read` admits only `GET /v1/admin/audit`, `admin` still admits every route, and
`after_id` validation and ordering are right (all executed).

Two problems remain:
- **F1:** `after_id` paging can lose an audit row for good when two audit-writing transactions commit out of id order.
- **F2:** the puller hangs forever against a coordinator that completes TLS and then never answers. Under
  `Type=oneshot` that hang never shows as a failed unit.

## Handoff claims re-run

| Claim | Command | Result | Match |
|---|---|---|---|
| `make gate` passes | `make gate` (audit branch, with the auditor tests) | `GATE PASSED`, `PASS 1075 SKIP 263 FAIL 0` | yes (counts include the auditor tests) |
| `make test-db` passes (`PASS 414 SKIP 0 FAIL 0`) | `flock ~/.minicloud-heavy.lock make test-db` | `EXIT=2`, top-level `PASS 387 SKIP 0 FAIL 1`; the only failure is `--- FAIL: TestAuditAfterID_LateCommitNotSkipped` (the auditor's F1 test). The builder's 414 likely counts a different `grep` pattern; this run's unanchored count is `PASS 1147 SKIP 0 FAIL 1` | yes for the builder's tests; counts not comparable |
| `make test-security` passes (`PASS 91 SKIP 0 FAIL 0`) | `flock ~/.minicloud-heavy.lock make test-security` | `EXIT=0`, top-level `PASS 91 SKIP 0 FAIL 0` | yes |
| Mutation 1: `auditRead` → `openRoute` fails `TestAudit_ScopeAndAfterID` | mutant B1 | `audit_test.go:208: without audit:read: 200` → FAIL | yes |
| Mutation 3: `if cursor > 0:` → `if False:` fails the puller tests | mutant B3 | `audit_pull_test.go:176: expected anchor check failure at 1053, got code=0` → FAIL | yes |
| "`audit:read` cannot create/revoke clients/tokens or drain workers. **Executed** (`TestAudit_ScopeAndAfterID`, `TestMC_AdminAudit`)" | read both tests | neither test sends an `audit:read` token to any route other than the audit route | **no**: the claim had no test behind it. It is true: `TestAuditRead_OnlyTheAuditRoute` (added here) passes |
| "`TestAuditPull_AnchorDeletedStopsPuller`: anchor missing" | read the test | the second coordinator still has id 3; only its `at` differs. The test covers "anchor changed", not "anchor deleted" | partly (F8) |

## Findings

### F1 (major): `after_id` paging skips an audit row that commits after a higher id

- **Location:** `internal/storage/postgres/audit.go` (`ListAuditEventsAfter`, `insertAudit`). The cause is in the design
  (ADR-0028 Section 20.2 relies on id order).
- **Evidence:** executed.
- **Cause:** `audit_events.id` is a `BIGSERIAL`, and every audit row is written by `insertAudit` inside the transaction
  of the change it records. Ids are taken at insert time and become visible at commit time, so a lower id can become
  visible after a higher one. Concurrent writers include `container.submitted` on every container submit
  (`internal/storage/audit.go:150`) and `node.renewed` from nodes (`internal/storage/postgres/enroll.go:194`).
- **What goes wrong:** the puller moves its cursor past the higher id. The late row is never pulled, and the anchor
  check does not notice. This also breaks the ADR's "a gap in ids is a reason to look": the late row stays in the
  database, but Mint never gets it.
- **Test:** `TestAuditAfterID_LateCommitNotSkipped` (`internal/storage/postgres/audit_after_commit_order_test.go`, via
  `postgres.InsertAudit` from `audit_export_test.go`):

```
--- FAIL: TestAuditAfterID_LateCommitNotSkipped (0.29s)
    audit_after_commit_order_test.go:82: an event is never returned: seen map[job_fast:true]; first pull 1 events, cursor 2, next pull 0 events
```

- **Suggested fix (needs an orchestrator decision; the ADR is silent):** make audit ids visible in id order.
  - Probe (executed in the mutation worktree): one statement in `insertAudit`, before the `INSERT`:
    `SELECT pg_advisory_xact_lock(<constant>)`. With it, the F1 test and the whole `TestConformance_Audit` suite pass
    (`ok ... internal/storage/postgres 2.414s`).
  - Cost: audit-writing transactions are serialised from their audit insert until commit. `audit_events` is already
    last in the lock order (`internal/storage/postgres/audit.go:13`).
  - Alternative: the puller re-reads an overlap and deduplicates by id. That is weaker: it needs a time bound.
- **Note:** the in-memory repository is not affected (writes are serialised under `r.mu`).

### F2 (major): the puller hangs forever when the coordinator stops answering after TLS, and the unit never fails

- **Location:** `cmd/mc/main.go:43` (`&http.Client{...}`, no `Timeout`), `internal/pki/pki.go:219` (a clone of
  `http.DefaultTransport`: TLS handshake timeout 10 s, no response-header timeout),
  `deployments/systemd/minicloud-audit-pull.service:11` (`Type=oneshot`, no `TimeoutStartSec=`).
- **Evidence:** executed, plus the local `man systemd.service` (systemd 255).
- **Run:** a test TLS server, with a certificate from a throwaway CA, reads the request and never answers. Then
  `timeout 90 scripts/audit-pull.sh`:

```
exit=124 after 90s (124 = still running, killed by timeout 90)
```

- `man systemd.service`, lines 535–536: "Type=oneshot is used, in which case the timeout is disabled by default".
- **Effect:** the service stays `activating`. The timer cannot start a new run, and `systemctl --failed` shows nothing.
  ADR-0028 Section 20.2 step 2 needs the failure to "stay visible until the owner acts". A hacked or wedged Zorin can
  therefore stop the pull silently, not visibly.
- **What works:** connection refused, and a listener that never completes TLS, both exit 1 with the files unchanged
  (see "Attacks that did not find issues").
- **Suggested fix:** add `TimeoutStartSec=2min` to the unit. That is the smallest fix: a timeout kill marks the unit
  failed. Optionally also give `subprocess.run` a `timeout=` in the puller.

### F3 (minor): embedded Python runs without `-I`, so a `json.py` in the current directory runs first

- **Location:** `scripts/audit-pull.sh:55`, `exec python3 - ...`.
- **Evidence:** executed. A `json.py` placed in the working directory, then the puller run from there:

```
PLANTED json.py RAN as json
exit=42
```

- **Effect:** under systemd the working directory is `/`, so the timer runs are safe. The runbook's manual
  `--reset-cursor` (step 4) runs from the owner's shell directory, as the owner. `PYTHONPATH` from the environment
  is also honoured. `python3` comes from `PATH`.
- **Suggested fix:** `exec /usr/bin/python3 -I - ...`.

### F4 (minor): the runbook's reset procedure fails as written; token expiry and transfer are not covered

- **Location:** `docs/runbooks/audit-pull.md:36`, `:77`, `:13`.
- **Evidence:** confirmed by code reading.
- **Unreadable env file:** step 2.3 creates `/etc/minicloud/audit-pull.env` as `0600` inside the root-owned
  `/etc/minicloud`, so it is `root:root 0600`. Step 4 then runs `set -a; source /etc/minicloud/audit-pull.env` as
  `blazeee`, which cannot read it.
  - With `set -a` the failed `source` is only an error. The puller then runs with its defaults: `mc` from `PATH` and
    `http://127.0.0.1:8080`.
  - If the owner retries with `sudo`, the new `cursor`, `anchor.json`, `active_file` and reset file are owned by root
    in `/srv/minicloud/audit`. The service (`User=blazeee`) can no longer write the reset file
    (`0600`, owned by root).
- **Timer keeps running:** step 4 does not stop the timer before the manual reset. A failed oneshot is started again
  by its timer every 5 minutes, so the two runs can overlap (F5).
- **Token expiry:** step 1 creates the token with the default `--expires` of 90 days (`cmd/mc/admin.go:169`). The
  runbook does not say so. After 90 days the puller fails with `401` and needs a new token.
- **Token transfer:** "Store the printed token in a temporary transfer" does not say how the token gets from Zorin
  to Mint.
- **Suggested fix:**
  - Make the env file `root:blazeee 0640`, or run the reset with
    `sudo systemd-run --uid=blazeee -p EnvironmentFile=... --wait`.
  - Add `sudo systemctl stop minicloud-audit-pull.timer` before the reset and `start` after it.
  - Document `--expires` (at most `8760h`), rotation, and a concrete transfer (for example, paste it into the `cat`
    on Mint over SSH).

### F5 (minor): no run lock, and the cursor and anchor are two separate writes

- **Location:** `scripts/audit-pull.sh:159`, `:165`, `:201`, `:202`.
- **Evidence:** inferred from code reading; not executed.
- **Two runs at once:** for example a timer run and a manual `--reset-cursor`. Each reads and writes `cursor` and
  `anchor.json` without a lock. A normal run that read the old cursor can write it back after the reset, which mixes
  the two sequences. Two normal runs append the same batch twice.
- **A crash between the two writes:** `anchor.json` already holds the new last event while `cursor` still holds the
  old id. The next anchor check fetches the old id, compares it with the new anchor, and reports a false
  `audit sequence changed`. That fails safe, but it needs a reset.
- **Suggested fix:**
  - Wrap the work in `flock -n "$AUDIT_DIR/.lock"` (exit non-zero if the lock is held).
  - Derive the cursor from `anchor.json["id"]`, or write one state file atomically.

### F6 (minor): AM-14 is incomplete in two places

- **Location:** `docs/adr/0025-authentication-and-transport-security.md:261`, `docs/protocol.md:741`.
- **Evidence:** confirmed by code reading.
- **ADR-0025 line 261** still says the admin routes, `GET /v1/admin/audit` included, are "all requiring `admin`".
  Line 368 and `docs/protocol.md:749` were updated, so the two lines now disagree.
- **protocol.md line 741** ("Scopes & Ownership") lists the scopes routes check without `audit:read`.
  `container:submit` was already missing from it before V3-5i.
- **Suggested fix:** add "except `GET /v1/admin/audit`, which also accepts `audit:read` (AM-14)" to ADR-0025 line 261,
  and add `audit:read` to the list in `docs/protocol.md:741`.

### F7 (nit): small behaviours worth one line each

- **Evidence:** confirmed by code reading.
- `after_id=` (empty) counts as absent and returns newest first (`internal/api/audit.go`, `if v := q.Get("after_id"); v != ""`).
  `mc` never sends it empty.
- The puller needs `python3`, while ADR-0028 Section 20.2 says Mint needs "only the `mc` binary and the CA file". The
  handoff records this as a deviation; the ADR text should follow.

### F8 (nit): test gaps in the builder's tests (now covered by the tests added here, apart from a deleted anchor)

- **Evidence:** executed.
- **No test that `audit:read` is refused elsewhere:** mutant M1 below (cluster routes also accept `audit:read`) passes
  every builder test:

```
== M1b-builder-tests-only
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/api	0.182s
```

- **No test of the `0600`/`0700` modes.**
- **No "anchor deleted" case:** `TestAuditPull_AnchorDeletedStopsPuller` compares two coordinators whose id 3 differs
  only in `at`.
- **What the added tests cover:** `TestAuditRead_OnlyTheAuditRoute` and `TestAuditPull_FileModes` cover the first two
  gaps. A true deleted-anchor case is not added; the in-memory repository has no delete-by-id.

## Mutants (all in `~/mc-mut-claude/repo`, one at a time, restored after each)

| # | Mutation | Caught by | Result |
|---|---|---|---|
| M1 | `clusterRead` also accepts `ScopeAuditRead` (`internal/api/server.go`) | `TestAuditRead_OnlyTheAuditRoute` | **caught**: `GET /v1/workers: audit:read admitted=true, want false` (and the two node routes) |
| M2 | in-memory `ev.ID <= afterID` → `<` | `TestAudit_AfterIDValues`, `TestAudit_AfterIDPagingWhileInserting` | **caught**: `after_id=1: [1 2 3], want strictly greater ids [2 3]`; `page 1: id 1000 after cursor 1000 (duplicate=true)` |
| M3 | PostgreSQL `WHERE id > $1` → `id >= $1` | `TestConformance_Audit` | **caught**: `--- FAIL: TestConformance_Audit (1.62s)` |
| M4 | `n < 0` check dropped from `after_id` parsing | `TestAudit_AfterIDValues`, `TestAudit_ScopeAndAfterID` | **caught**: `after_id=-1: 200 ...` |
| M5 | puller anchor ignores `at` | `TestAuditPull_PagingRestoreAndReset`, `..._AnchorDeletedStopsPuller` | **caught**: `expected anchor check failure at 1053, got code=0` |
| M6 | `--reset-cursor` does not start a new file | `TestAuditPull_FileModes`, `TestAuditPull_PagingRestoreAndReset` | **caught**: `expected 1 reset file, got []` |
| M7 | `umask 077` → `022` and month file `0o600` → `0o644` (compound: either alone is masked by the other) | `TestAuditPull_FileModes` | **caught**: `audit-2026-12.jsonl: -rw-r--r--, want 0600` |
| M8 | without `after_id`, the handler also calls `ListAuditEventsAfter(0)` | `TestAudit_AfterIDValues`, `TestAudit_ScopeAndAfterID` | **caught**: `no after_id: [1 2 3], want [1 2 3] reversed` |

## Attacks attempted that did NOT find issues

- **Scope side effects:** `Principal.Has` (`internal/storage/auth.go:94`) is "admin or exact match", so adding
  `audit:read` changes no other scope. The route walk passes for every credentialed route (executed). A node
  certificate is not admitted on the audit route (`auditRead` has `node: false`). The route is still not registered
  with auth `off`.
- **`after_id` values (executed, `TestAudit_AfterIDValues`):**
  - `-1`, `abc`, `1.5`, `1e3`, `%201`, `0x10`, `9223372036854775808` and `99999999999999999999999` each give 400.
  - The int64 maximum gives 200 with no events.
  - Ids are strictly greater than `after_id` and oldest first.
  - Omitting `after_id` still gives newest first.
- **Paging with inserts between pages (in memory, executed, `TestAudit_AfterIDPagingWhileInserting`):** 1,500 events,
  then 700 more written after each of the first two pages. 2,901 returned, each exactly once.
- **Anchor check against a restore:** a restore to a lower sequence, followed by more new events than the gap, is
  caught (builder test, re-run; mutants M5 and B3 prove it). After a restore from a dump made after the last pull, the
  anchor is identical, and `pg_dump` also restores the sequence value. Events above the cursor are then still pulled,
  so nothing is skipped (inferred).
  - **Caveat:** the check compares only `id`, `at`, `event` and the actor, as the ADR specifies. A rewrite of
    `target` or `details` alone is not detected (inferred; matches the spec).
- **`--reset-cursor` never overwrites:** the new file is opened `O_CREAT|O_EXCL` with a `-N` suffix on collision. A
  second reset leaves the first reset file unchanged (builder test, re-run).
  - `--reset-cursor n` with `n > 0` refuses when event `n` is not on the coordinator.
  - Non-numeric and negative values exit 2.
- **Token handling:**
  - `mc` reads the token from `MINICLOUD_TOKEN_FILE` (`internal/pki/token.go:17`). The token is never in `argv`, in
    the unit or in the env file (which holds only the path).
  - Error text is redacted with `mct_[A-Za-z0-9_-]+`.
  - `runPuller` fails the test if `mct_` appears in the output (re-run, passes).
- **Unreachable coordinator (executed):**
  - Connection refused: exit 1 after 0 s, files byte-identical (sha256 before and after).
  - A listener that never completes TLS: exit 1 after 10 s (`TLS handshake timeout`).
  - First run with cursor 0: exit 1, empty `0700` directory, no files.
  - No retry loop, no spinning.
- **No Tailscale or owner paths in the code:** the script's only default is the ADR's `/srv/minicloud/audit`.
  Owner names (`blazeee`, `/home/blazeee/minicloud`) appear only in the unit template and the runbook, both marked
  "Owner setup".
- **Non-root:** the unit runs as `User=blazeee` with `UMask=0077`, `NoNewPrivileges=yes`, `ProtectSystem=full` and
  `PrivateTmp=yes`. `/srv` stays writable under `ProtectSystem=full`.

## Tests added (branch `agent/claude/V3-5i-audit`)

| Test | File | Result on this branch |
|---|---|---|
| `TestAuditAfterID_LateCommitNotSkipped` | `internal/storage/postgres/audit_after_commit_order_test.go` (+ `audit_export_test.go`) | **FAIL** (F1 evidence; passes with the advisory-lock probe) |
| `TestAuditRead_OnlyTheAuditRoute` | `internal/api/audit_scope_internal_test.go` | PASS |
| `TestAudit_AfterIDValues`, `TestAudit_AfterIDPagingWhileInserting` | `internal/api/audit_after_id_values_test.go` | PASS |
| `TestAuditPull_FileModes` | `cmd/mc/audit_pull_modes_test.go` | PASS |

F2, F3 and F5 have no committed test. F2 and F3 were shown with throwaway shell runs, recorded above.
