# ADR 0029: Workflows, Workspaces and Artifacts (V4-1)

## Status

**Draft (Proposed), 2026-12-24.** Task V4-0-DESIGN, builder Claude Code, auditor Gemini (later). Design only: no code, no migration. Nothing here is decided except lines labelled [Decided]. Builds on [ADR-0018](0018-ai-assisted-workflow-dispatch.md), [ADR-0014](0014-lease-model-and-expiry.md), [ADR-0015](0015-retry-policy-and-failure-classification.md), [ADR-0016](0016-cancellation-semantics.md), [ADR-0025](0025-authentication-and-transport-security.md). Proposes answers to OD-10, OD-11 and OD-12.

Labels: **[Decided: source]**, **[Proposed]** (default for every line without a label), **[placeholder]** (a number chosen, not measured), **[Inferred]** (reasoning, not run).

## 1. Problem and words

Today one job is one independent piece of work. "Fix the bug, then run the tests, then show me the change" is three pieces with an order, and files move between them.

- **Workflow:** one request, with one fixed plan.
- **Step:** one piece of it. A running step is a normal MiniCloud job.
- **Snapshot:** a read-only copy of the project files at the start.
- **Workspace:** the private folder of one attempt.
- **Artifact:** a file a step produced, known by its SHA-256.
- **Patch:** an artifact that holds the changes to the project.

**Rule that keeps this small: no second lease, retry or cancel system.** [Decided: `docs/post-v1/ARCHITECTURE.md` section 11] A step only says which job to create and when.

## 2. Tables (migration `000018` or the next free number)

```sql
CREATE TABLE workflows (
    id                   TEXT PRIMARY KEY,
    owner_client_id      TEXT REFERENCES api_clients(id),
    name                 VARCHAR(128) NOT NULL,
    state                VARCHAR(32)  NOT NULL,   -- Section 3
    plan                 JSONB        NOT NULL,   -- immutable; at most 256 KiB [placeholder]
    plan_sha256          CHAR(64)     NOT NULL,   -- of the exact plan bytes that were shown and approved
    replaces_workflow_id TEXT REFERENCES workflows(id),
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT clock_timestamp(),
    cancel_requested_at  TIMESTAMPTZ,
    finished_at          TIMESTAMPTZ
);
CREATE TABLE workflow_steps (
    workflow_id  TEXT REFERENCES workflows(id),
    step_key     VARCHAR(64),                     -- ^[a-z0-9_]{1,64}$
    needs        TEXT[]      NOT NULL DEFAULT '{}',
    state        VARCHAR(32) NOT NULL,            -- Section 3
    run_no       INTEGER     NOT NULL DEFAULT 0,  -- 0 = never started; +1 for each "mc retry"
    reason       VARCHAR(256),
    PRIMARY KEY (workflow_id, step_key)
);
ALTER TABLE jobs ADD COLUMN workflow_id TEXT REFERENCES workflows(id),
                 ADD COLUMN step_key VARCHAR(64), ADD COLUMN step_run INTEGER;
CREATE UNIQUE INDEX uq_jobs_step_run ON jobs (workflow_id, step_key, step_run) WHERE workflow_id IS NOT NULL;

CREATE TABLE artifact_blobs (                     -- one row per different content
    sha256      CHAR(64) PRIMARY KEY,
    size_bytes  BIGINT      NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE artifacts (                          -- one row per use of a content
    id          TEXT PRIMARY KEY,
    sha256      CHAR(64) NOT NULL REFERENCES artifact_blobs(sha256),
    workflow_id TEXT NOT NULL REFERENCES workflows(id),
    attempt_id  TEXT REFERENCES attempts(id),     -- NULL only for the snapshot the client uploaded
    name        VARCHAR(64) NOT NULL,             -- snapshot, patch, log, report, plan
    expires_at  TIMESTAMPTZ,
    UNIQUE (attempt_id, name)
);
CREATE TABLE approvals (                          -- append-only; ADR-0030 Section 5
    id             BIGSERIAL PRIMARY KEY,
    workflow_id    TEXT NOT NULL REFERENCES workflows(id),
    step_key       VARCHAR(64),                   -- NULL = the plan itself
    subject_sha256 CHAR(64) NOT NULL,             -- the plan or patch that was approved, by content
    decision       VARCHAR(16) NOT NULL,          -- approved, rejected
    decided_by     TEXT NOT NULL,
    decided_at     TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
```

Differences from the list of concepts in [`WORKFLOW_MODEL.md`](../post-v1/WORKFLOW_MODEL.md):

| Concept there | Here | Why |
|---|---|---|
| `workflow_revisions` | none; a changed plan is a new workflow with `replaces_workflow_id` | "A new immutable revision" is kept, and no running attempt can see its plan change |
| `workflow_dependencies` | `workflow_steps.needs` | A plan never changes and has few steps, so a join table buys nothing |
| `workflow_task_jobs` | three columns on `jobs` | The unique index is what prevents a step from being started twice |
| `workspaces` | none | A workspace is a folder on one machine that dies with its attempt. A row would go stale, like the counters that `docs/schema.md` avoids |

Existing jobs keep NULL in the three new columns. An older coordinator ignores all of it.

## 3. States

**Workflow:** `AWAITING_APPROVAL -> RUNNING -> SUCCEEDED | FAILED`; from either of the first two, `CANCEL_REQUESTED -> CANCELLED`; a rejected plan becomes `CANCELLED`. `DRAFT`, `READY` and `PARTIALLY_COMPLETED` of the older document are dropped: a draft is a file on the user's disk, and the step table shows what is partly done.

**Step:** `WAITING -> STARTED -> SUCCEEDED | FAILED | CANCELLED`, plus `WAITING -> SKIPPED` (a step it needs did not succeed), `STARTED -> AWAITING_APPROVAL -> SUCCEEDED | FAILED` for a step whose patch needs a yes, and `FAILED | SKIPPED -> WAITING` on `mc retry`. While a step is `STARTED`, its job row holds the truth; the step does not copy `RUNNING`, `RETRYING` and so on.

One failure rule, not a setting: when a step fails, steps that need it are `SKIPPED`, other branches finish, and the workflow is `FAILED`.

Transitions live in `internal/domain` beside the job state machine and are rejected with typed errors.

## 4. How a step becomes a job

A **workflow pass** in the coordinator, shaped like the assignment pass (ADR-0017): it runs on a timer (1 s [placeholder]) and is woken by a submit, an approval, a commit, a decline, a cancel or a sweep. For each open workflow, in one transaction:

1. Lock the workflow row (`FOR UPDATE SKIP LOCKED`), then its step rows in `step_key` order.
2. Read, **without a lock**, the state of each `STARTED` step's job. A terminal job settles its step. A `SUCCEEDED` job whose plan requires an output that has no artifact row makes the step `FAILED`, reason `missing output <name>`.
3. For each `WAITING` step whose `needs` are all `SUCCEEDED`: insert the job as `SubmitJob` does (same validation, same open-job limits, `owner_client_id` of the workflow), with `run_no + 1`, and set the step `STARTED`.
4. Settle the workflow when every step is settled.

**No double start.** The job insert and the step update are one transaction, and `uq_jobs_step_run` refuses a second job for the same run even if two passes run at once.

**A full queue is not a failure.** If the client's open-job limit is reached, the step stays `WAITING` and the next pass tries again.

### 4.1 Lock order

`workflows -> workflow_steps -> jobs -> nodes -> workers -> attempts -> results -> artifact_blobs -> artifacts -> approvals -> job_events -> audit_events`

- The new tables in front are taken only by the workflow pass, workflow cancel, retry and approval.
- **`CommitAttempt`, the sweeper, `CancelJob` and the claim must never lock a workflow or step row.** They hold `jobs` already, so that would be the opposite order and a deadlock. They only wake the pass. This is the main correctness rule of the slice and gets an architecture test.
- The pass takes the per-client submit lock (`ClientOpenJobLockID`) after the workflow rows. `SubmitJob` takes it first and never touches workflows, so there is no cycle [confirmed by code reading of `internal/storage/postgres/repository.go`].

### 4.2 Cancel

`mc stop <workflow>` sets `CANCEL_REQUESTED` and commits. Then the existing `CancelJob` runs once per open job, each in its own transaction. If the coordinator dies in between, the next pass finds `CANCEL_REQUESTED` and repeats: `CancelJob` is idempotent. The workflow is `CANCELLED` when no job of it is open. A running step stops through lease renewal, as today (ADR-0016), so it can take up to one renewal interval.

### 4.3 Retry

- **Inside a step:** the job's own `max_attempts` and backoff (ADR-0015). Each attempt starts from the same inputs in a new workspace, never from what the last attempt left.
- **After failure:** `mc retry <workflow>` puts failed and skipped steps back to `WAITING`. Steps that succeeded keep their outputs and do not run (or cost) again.

## 5. Workspaces (OD-12)

**Proposed: a snapshot, not a Git worktree.** OD-12 recommended worktrees. A worktree shares `.git` with the user's checkout, so a hostile step could plant a hook or change the configuration that the user's next `git` command runs [Inferred]. It would also give the restricted account access to the user's repository, and it works on one machine only.

1. `mc run` packs the files Git tracks, at one commit, into a tar file and uploads it as the artifact `snapshot`. Ignored files (`.env`) are not in it, and neither is history. Uncommitted changes are refused unless the user passes `--dirty`, which includes changed **tracked** files only.
2. For each attempt, the machine creates a new empty folder and unpacks the snapshot, then applies the patches of the steps it needs, in `step_key` order.
3. The worker records this starting state in a Git directory **outside** the workspace. Nothing the tool writes into the workspace can then change the Git configuration or hooks that the worker's own `git` uses.
4. The tool runs (ADR-0030).
5. The worker computes the patch against the recorded state, with external diff and text conversion programs switched off. The folder is deleted.

Unpacking refuses absolute paths, `..`, device files, hard links, links that leave the folder, more than 50,000 files or 500 MiB unpacked [placeholders]. The archive package of the standard library does not make all these checks by itself, so each has a test.

**Limit, stated plainly:** a project that needs downloaded dependencies to build starts without them, because they are ignored files. The first version runs tests only in a container image that contains them.

## 6. Artifact store (OD-11)

- **Where:** a folder on the coordinator's machine, `MINICLOUD_ARTIFACT_DIR`, file name = SHA-256. Metadata in PostgreSQL. No storage interface until a second kind of store exists.
- **Why not in PostgreSQL:** the 6-hourly dump would carry every log and snapshot. **Cost of this choice:** the dump does **not** contain artifacts. After a restore or a switch to the backup coordinator, rows can point to missing files. Such an artifact is shown as `missing`, a step that needs it fails with that reason, and `mc retry` after a new upload is the way out. Jobs, plans, approvals and results are not affected.
- **Upload:** the server reads a request for at most 5 s and accepts 1 MiB (`internal/api/server.go`), so a file goes up in parts of 256 KiB [placeholder]. The coordinator writes to a temporary file, checks size and SHA-256, then renames it. A repeated upload of the same content is a no-op.
- **Who may:** a client with `jobs:submit` uploads a snapshot; a worker uploads only for an attempt it holds, with its certificate and lease token. A worker downloads only artifacts of the workflow whose step it runs. A client downloads only its own (404 otherwise, OD-46).

### 6.1 Why a stale file cannot win

Uploading makes a file available but gives it no meaning. The result report gains an optional list `artifacts: [{name, sha256}]`, and `CommitAttempt` inserts the `artifacts` rows **in the same transaction and after the same lease checks** as the result. A late attempt is refused as today, so its files never get a row and are cleaned up. No new rule is needed.

## 7. Two steps change the same file

1. **Before running:** a step that writes must list what it may change (`writes: ["internal/api/**"]`). Two steps that could run at the same time with overlapping lists are refused by the plan check; the author adds `needs` so that they run one after the other.
2. **After running:** a patch that touches a path outside its list fails the step. The list is checked against the patch, not trusted.
3. **When joining:** the built-in `join` step applies all patches in `step_key` order in a new workspace. Different files can still conflict in meaning, so tests should run after the join.
4. **If a patch does not apply:** the step fails and its report names the file and both steps. MiniCloud never picks a winner. The user removes one step, or retries it on top of the other.

**The user's own folder is changed only by the user.** `mc apply <workflow>` runs on the user's machine, creates a new branch from the snapshot's commit and applies the approved patch there. The coordinator and the workers never see the real checkout.

## 8. Cleanup and disk limits

| What | Limit [all placeholders] | When reached |
|---|---|---|
| One artifact | 100 MiB | the step fails, `output too large` |
| One workflow | 1 GiB, 32 steps | upload refused, step fails; plan refused |
| Artifact folder | 10 GiB, and 10% of the disk must stay free | new workflows refused with 503; running ones continue until their own limit |
| Workspace folder on a worker | 5 GiB per attempt | the step fails |
| Age | snapshot, log and intermediate files 14 days after the workflow finished; the joined patch and report 90 days | deleted |

- **Workspaces** are removed after every attempt, and at worker start every leftover folder is removed (the pattern of the container reaper, ADR-0024 Section 7.6).
- **Files:** a cleanup loop deletes expired `artifacts` rows. Then, for a content no row uses and older than 24 hours, it locks the `artifact_blobs` row, checks again, deletes the file and then the row. A commit takes `FOR KEY SHARE` on the same row through the foreign key, so a file cannot disappear under a commit that succeeds: the commit either comes first, or fails and the worker uploads again. An upload takes the same row lock before it renames its file, and it skips the write only if the row **and** the file exist, so a crash during cleanup leaves nothing worse than a file that is uploaded again.
- Rows of workflows, approvals and events are kept.

## 9. Not in this ADR

Loops and conditions in a plan, priorities, sharing a workflow between people, resuming half an attempt, and a store such as S3.

## 10. Tests (planned)

Each with a mutation proof. Unit and conformance (memory and PostgreSQL):

- `TestWorkflow_StepStartedOnce_ConcurrentPasses` (planned), `TestWorkflow_CommitNeverLocksWorkflowRows` (planned)
- `TestWorkflow_CrashBetweenCancelAndJobs` (planned), `TestWorkflow_RetryKeepsSucceededSteps` (planned)
- `TestArtifact_LateAttemptGetsNoRow` (planned), `TestArtifact_CleanupRacesCommit` (planned)
- `TestSnapshot_UnpackRefusesEscapes` (planned: absolute path, `..`, link, device, too many files, too large)
- `TestJoin_ConflictFailsAndNamesBothSteps` (planned), `TestPlan_ParallelOverlapRefused` (planned)

## 11. Changes to other documents when accepted

`docs/schema.md` (tables, lock order), `docs/protocol.md` (routes, `artifacts` in the result report), `docs/security/field-limits.md`, `docs/runbooks/backup.md` (artifacts are not in the dump), [`WORKFLOW_MODEL.md`](../post-v1/WORKFLOW_MODEL.md). `scripts/revoke-all-credentials.sql` must be reviewed and its schema version raised with every migration.
