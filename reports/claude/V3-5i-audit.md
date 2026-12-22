Task: V3-5i-audit
Branch: agent/claude/V3-5i-audit
Work tip (last commit before this report): 86e1acd
Date: 2026-12-18

# Review V3-5i
Commit reviewed: `origin/agent/gemini/V3-5i` at `9d2c678`, with `origin/main` (`2e8e35b`) merged in.
Verdict: CHANGES REQUIRED (2 major, 4 minor, 2 nit). The full review is in `docs/agents/reviews/V3-5i-audit.md`.

The scope change and the `after_id` API are correct:
- `audit:read` is admitted only on `GET /v1/admin/audit`, and `admin` is admitted everywhere (route walk, executed).
- `after_id` is strictly greater, oldest first, and bad values give 400 (executed).
- Without `after_id` the order is still newest first (executed).
- Paging over 2,901 events with inserts between pages returns each event exactly once (in memory, executed).

Findings:
- **F1 (major, executed):** `after_id` paging loses an audit row that commits after a higher id. Audit rows are
  inserted inside concurrent transactions, for example `container.submitted` and `node.renewed`.
  - Evidence: `TestAuditAfterID_LateCommitNotSkipped` fails with
    `seen map[job_fast:true]; first pull 1 events, cursor 2, next pull 0 events`.
  - Fix probe: `pg_advisory_xact_lock` before the insert in `insertAudit` makes it pass, along with
    `TestConformance_Audit`.
  - Needs an orchestrator decision; the ADR is silent on commit order.
- **F2 (major, executed):** against a coordinator that completes TLS and never answers, the puller was still running
  after 90 s. `mc` has no response timeout. The unit is `Type=oneshot` with no `TimeoutStartSec=`, and
  `man systemd.service` says its start timeout is disabled by default. So the pull stops silently, not as a failed
  unit. Fix: `TimeoutStartSec=2min`.
- **F3 (minor, executed):** `python3 -` without `-I`, so a `json.py` in the current directory runs
  (`PLANTED json.py RAN as json`, exit 42).
- **F4 (minor, code reading):** the runbook's manual reset sources a `root:root 0600` env file as `blazeee`, and does
  not stop the timer. The 90-day default token expiry and how the token reaches Mint are not documented.
- **F5 (minor, inferred):** there is no run lock, and the cursor and anchor are written separately. Two runs at once
  can mix the two sequences. A crash between the two writes gives a false `audit sequence changed`.
- **F6 (minor, code reading):** AM-14 is incomplete. ADR-0025 line 261 still says the audit route requires `admin`,
  and the `docs/protocol.md:741` scope list has no `audit:read`.
- **F7, F8 (nit):** an empty `after_id=` gives newest first. `python3` is needed despite the ADR's "only `mc` and the
  CA file". The builder's tests had no route walk, no mode check, and no true deleted-anchor case.

Handoff claims re-run:
- `make gate`: `GATE PASSED`, `PASS 1075 SKIP 263 FAIL 0` (with the auditor tests).
- `make test-db`: `EXIT=2`, top-level `PASS 387 SKIP 0 FAIL 1`; the only failure is the auditor's F1 test.
- `make test-security`: `EXIT=0`, `PASS 91 SKIP 0 FAIL 0`.
- The builder's mutation proofs 1 and 3 reproduce.
- One handoff claim was not backed by a test: "audit:read cannot create/revoke ... executed". It is true; my route
  walk now proves it.

Mutants: 8 of my own (M1 to M8), each applied alone in `~/mc-mut-claude/repo` and each caught. M7 is a compound
mutant: `umask` and the explicit `0600` mask each other. The worktree was removed afterwards.

Tests added:
- `TestAuditAfterID_LateCommitNotSkipped` (FAIL, the F1 evidence).
- `TestAuditRead_OnlyTheAuditRoute`, `TestAudit_AfterIDValues`, `TestAudit_AfterIDPagingWhileInserting` and
  `TestAuditPull_FileModes` (all PASS).

Only `minicloud_claude_test` was used. No production code was changed. `make test-docs` runs last, before the push.
