Task: V3-2-ACCEPT
Branch: agent/claude/V3-2-ADR
Work tip (last commit before this report): 58acbfa
Date: 2026-12-14

# Handoff V3-2-ACCEPT

Branch / last commit: `agent/claude/V3-2-ADR`, work tip `58acbfa` (on top of `79264eb`).

## Summary

Docs only. Changed `docs/adr/0025-authentication-and-transport-security.md` and `docs/agents/TASKS.md` (one Active row and one entry at the end). No other ADR, no test-plan edit, no code.

ADR-0025:
- **Status:** now **Accepted (2026-12-14)**, with a table of the owner answers: OD-37 A, OD-38 C, OD-39 D, OD-40 A, OD-41 B, OD-42 A, OD-43 A, OD-44 C, OD-45 A, OD-46 A. The status says that two answers differ from the recommendation (OD-39, OD-44). It also says their consequences are orchestrator design, labelled [Proposed].
- **Labels:**
  - Every `[Owner question OD-n]` label is now `[Decided: owner OD-n X]`, and the label legend is updated.
  - Inline "if OD-n" and "recommended" wording is gone from Sections 2, 5.2 (expiry is now 90 days by default, at most 1 year; a longer value gets 400), 7.2, AM-7 and AM-10.
  - Section 16 marks each answer "Decided (owner, 2026-12-14)" and keeps every option. The OD-39 and OD-44 recommendations are marked "(not taken)".
- **OD-39 D, pending nodes and approval (Proposed).** Section 6.2 now has items 6 to 9, and the change reaches Sections 2, 3.1, 3.2, 3.6 (new A5b), 4.5, 5.3, 5.4, 6.1, 6.3, 6.4, 6.5, 7.3, 9.1, 10, 11, 12, 13 and 14.
  - **Enrollment:** enrolling with a valid token signs the certificate and stores the credential as `pending`. The enroll body carries a display name, which is validated and used only to show the owner which machine is asking.
  - **While pending:** a pending certificate passes TLS and the credential check. It may call only `GET /v1/enroll/status` (new). Every other node route, and renew, answer 403 `NODE_PENDING_APPROVAL` before any handler runs.
  - **Approval:** `mc admin node list` shows each node's state, name and fingerprints. `mc admin node approve <node_id>` shows the fingerprint and name, asks for confirmation, then sends the fingerprint it showed to `POST /v1/admin/nodes/{node_id}/approve`.
    - A fingerprint that is not pending gets 409 `NODE_NOT_PENDING`, so a credential that appeared after the owner looked is never approved by mistake.
    - The action needs `admin` (403 `FORBIDDEN` otherwise) and writes the audit event `node.approved`.
  - **Rejection:** rejecting a pending node is `mc admin node revoke`, recorded as `node.revoked` with `was_pending`.
  - **Worker:** while pending, the worker logs the fingerprint once at warning level and retries the status call with the existing backoff (placeholder cap 30 s). It never registers or polls. On 401 it stops with an error saying the node must enroll again.
  - **Renewal and re-key:** a renewed certificate stays approved. A re-key with a bound token starts pending again. A pending credential counts as active, so an unbound token cannot add a second one to the node.
  - **Storage:** `node_credentials` gains `state` (`pending` or `approved`), `approved_at` and `approved_by`. The node state that is shown is derived from its credentials.
  - **Tests:** 6 new rows in Section 11:
    1. A pending node cannot register, poll, heartbeat, send telemetry or renew.
    2. Approval enables the node.
    3. Approval with the wrong fingerprint answers 409.
    4. Rejection revokes the node.
    5. Approval by a non-admin answers 403.
    6. The worker's behaviour while pending.
- **OD-44 C, audit retention (Proposed).** Changed Sections 9.2, 10, 11, 13 and 15 (AM-5).
  - **Setting:** `MINICLOUD_AUDIT_RETENTION` is a Go duration. Unset or `0` keeps records forever (the default).
  - **Startup checks:** the coordinator refuses to start on a negative value, a value it cannot parse, or a value below `24h` (placeholder).
  - **Deletion:** `LeaseSweeper.Tick` (`internal/coordinator/sweeper.go`) deletes at most one batch per tick (placeholder 1000 rows) of rows older than the retention. Age is measured by the database clock, the delete runs in its own transaction after the lease work, and a failure is logged and does not stop the lease sweep. The in-memory repository does the same.
  - **Rest of the design:** the index on `audit_events` is now `(at)`. "No code path deletes rows" now reads "only the retention sweep deletes". There are three new test rows.
- **OD-46 A:** Section 7.2 and AM-7 now say 404 `JOB_NOT_FOUND`, the same as for a missing job, as decided. AM-7 also carries the new pending-node rows. It is still an amendment for slice V3-2h, so the test plan is not edited here.

## Design decisions and deviations

- **Where `pending` is stored.** The task asks to record "the node as `pending`". I put the state on `node_credentials`, not on `nodes`, and derive the node's state from its credentials.
  - Approval applies to a key, which is what the fingerprint names.
  - A renewal from an approved key can stay approved, while a re-key from a token starts pending again.
  - One column on `nodes` could not tell these cases apart.
- **The approve command sends the fingerprint.** The task did not ask for this; I added it to close the gap between the owner looking at a credential and approving it (a check-then-act race).
- **No separate `reject` command.** Rejection is `revoke` on a pending node, as the task says ("rejected (revoked)").
- **The status route is new.** The status route is `GET /v1/enroll/status`, which is new. The task left its name open.

## What I could not decide

These numbers are placeholders, not measurements:
- the worker's status-retry cap (30 s)
- the retention minimum (24h)
- the retention delete batch (1000 rows)

## Commands run + real output

`make test-docs`:
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.787s
```

`make gate` (exit 0):
```
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 674 database skips, each in exactly one target
PASS 928 SKIP 241 FAIL 0
GATE PASSED (241 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

`make test-db` and `make test-security` were not run (docs-only change).

## Next

Orchestrator review of the ADR changes, then V3-2a (or V3-2d, which does not depend on authentication).
