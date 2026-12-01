Task: DOC-HARDEN-1
Branch: agent/gemini/DOC-HARDEN-1
Work tip (last commit before this report): 3ec32a4655ef1749b5191a6befd57d10609534c7
Date: 2026-12-01

# Handoff DOC-HARDEN-1

## Branch / last commit
- Base: `origin/main` at `a1f7f95` (`Merge branch 'agent/gemini/REL-4'`)
- Branch: `agent/gemini/DOC-HARDEN-1`
- Work tip commit: `3ec32a4` (`docs(hardening): record approved hardening integration in planning docs (DOC-HARDEN-1)`)

## What changed (by file and section)
1. `docs/post-v1/ROADMAP.md` (Merged roadmap table):
   - **V2-2 row:** appended follow-up slice V2-2b (C4 measurement-only, C5 conditional), both labelled `[Proposed, measurement approved in principle 2026-12-01, not started]` / `[Conditional, not started]`.
   - **V2 gate row:** appended `Includes C1 (OD-28) and C3 (OD-27) once separately authorized (not started, not authorized).`
   - **V3-1 row:** appended C6 exit-criterion requirements (network default-deny where practical, process-tree termination, per-attempt workspace, env allowlist, secret isolation, output/disk limits, fail closed, cleanup, Docker boundary note).
   - **V3-2 row:** appended C7 and C2 exit-criterion requirements (credential revocation/rotation, per-client request/queue limits with 429/503, cross-owner access tests, attempt output authorization, telemetry bound to authenticated node identity, lease-token verification before state inspection).
   - **V3-5 row:** appended C9 (bounded-cardinality metrics including pool and DB latency, no payloads/secrets) and C8 (backup procedure and restore drill designed to OD-26 RPO/RTO, blocked until OD-26 is answered).
   - **V3 gate row:** appended `Restore drill result recorded (C8, after OD-26).`
   - **V4-0 row:** appended C10 (`job_id`-derived idempotency key in adapter contract; V4-2 kill-after-execute-before-commit adapter test).
   - **Later / HA row:** appended `Coordinator HA and fencing stay deferred unless an explicit HA requirement is introduced (owner, 2026-12-01).`
2. `docs/roadmap.md` (Section 2a table):
   - Applied the identical row edits to V2-2, V2 gate, V3-1, V3-2, V3-5, V3 gate, V4-0, and Later / HA. Status lines were left untouched.
3. `docs/post-v1/OPEN_DECISIONS.md` (By slice, Decision table, Approval rule):
   - Added rows `OD-26` (Not answered), `OD-27` (Answered 2026-12-01), `OD-28` (Answered 2026-12-01), and `OD-29` (Not answered) after `OD-25` with the exact wording from the task spec.
   - Added `V2-2b / C5`, `V2 security gate`, and `V3-5` rows to the `By slice` table.
   - Appended the OD-27/OD-28 ADR amendment requirement under `Approval rule`.
4. `docs/security/findings.md` (Summary table and SEC-069 detail):
   - **SEC-070:** updated Component `(ADR-0022, planned)` -> `(ADR-0022)` and Status to `Open (within SEC-004 until V3-2; executed): node routes shipped in V2-1; the impersonation limit is pinned by TestAbuse_Node_ImpersonationByKnownID (V2-1e); interval manipulation is closed by NODE-HARDEN (coordinator-assigned interval); impersonation and forged values remain open until V3-2.` (severity `Low` unchanged).
   - **SEC-036:** appended `Measurement planned in V2-2b (C4); any change conditional (C5).`
   - **SEC-038, SEC-039:** appended `Policy approved as OD-27 (2026-12-01); implementation not authorized yet.`
   - **SEC-069 (summary row and detail Remediation):** appended `` `lease_token_hash` removal approved as OD-28 (2026-12-01, V2 security gate, not yet authorized); output access stays with V3-2 (C2). ``
5. `docs/security/test-plan.md` (Milestone V2):
   - **2.2 Controlled Load Generation:** added row `Coordinator DB path and mutex measurement (V2-2b)` with C4 quantities, status `Planned (measurement only)`.
   - **2.3 Request Hardening (V2 security gate):** added subsection with six rows (`Trailing JSON values`, `Duplicate object keys`, `Unknown fields tolerated`, `Case-insensitive field matching preserved`, `413 for oversized bodies preserved`, `Attempt response redaction`), all status `Planned, not authorized`.
6. `docs/agents/TASKS.md` ("Not started, not approved" section):
   - Replaced in place `[Proposed] Measure before changing locks: SEC-036 and SEC-037 …` with C4 and C5 wording, preserving the V2-2 results and SEC-037 references.
   - Added C1 and C3 bullets (`Not started, not authorized.`).
   - Appended `(HA/fencing deferred unless an explicit HA requirement is introduced, 2026-12-01)` to `[Proposed] Refuse a second coordinator on the same database`.
7. `README.md` (1. In-Memory Mode):
   - Added `All state (jobs, attempts, workers, nodes) is kept in process memory and is lost when the coordinator stops; use PostgreSQL mode for durable state.` after `The in-memory storage driver requires no external database container or configuration.`

## Design decisions and deviations from the design doc
- None. All wording, statuses, and boundaries follow the owner decisions and task specification.
- Optional item **O1** (`OD-23` factual correction in `docs/post-v1/OPEN_DECISIONS.md`) was **skipped** because it requires separate owner approval and was not authorized.
- No conflicts with `AGENTS.md` were found.

## Tests added
- None (docs-only task).

## Commands run + real output

### Preflight and Go version
```text
worktree: /home/neelesh/MiniCloud-gemini
test URL: postgres://***@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable
test DB:  minicloud_gemini_test
preflight OK
go version go1.27.4 linux/amd64
```

### Quality gates (after final doc edit)
```text
gofmt OK
go vet OK
go build OK
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.633s
PASS 599 SKIP 142 FAIL 0
```
(`make test-db` was not run because this task touches documentation only and makes no code, migration, or persistence changes; `142` skipped tests are the DB-gated tests skipped when `MINICLOUD_TEST_DATABASE_URL` is unset, unchanged from `origin/main`.)

### Verification checklist (executed against `origin/main` at `a1f7f95`)
1. `git diff --stat origin/main`:
```text
 README.md                      |  2 +-
 docs/agents/TASKS.md           |  6 ++++--
 docs/post-v1/OPEN_DECISIONS.md |  9 ++++++++-
 docs/post-v1/ROADMAP.md        | 16 ++++++++--------
 docs/roadmap.md                | 16 ++++++++--------
 docs/security/findings.md      | 12 ++++++------
 docs/security/test-plan.md     | 11 +++++++++++
 7 files changed, 46 insertions(+), 26 deletions(-)
```
2. `go test -count=1 ./tests/docs`: `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.633s` (rc 0).
3. `env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...`: `PASS 599 SKIP 142 FAIL 0` (unchanged from base).
4. `git diff origin/main -- docs/post-v1/OPEN_DECISIONS.md | grep '^-' | grep -E 'OD-[0-9]+'`: no output (no removed or renumbered OD rows).
5. `git diff origin/main -- docs/post-v1/ROADMAP.md docs/roadmap.md | grep '^+|'`: only modified existing rows (no new table rows added).
6. `git diff origin/main | grep '^+' | grep -i -E 'implemented|verified|done|merged'`: only the existing-fact `"Merged in PR #67 and PR #68."` on the V2-2 row in `docs/post-v1/ROADMAP.md` and `docs/roadmap.md`.
7. `git diff origin/main | grep '^+' | grep -i -E 'RPO|RTO'`: only `OD-26` "Not answered" / "blocked until OD-26 is answered" text, with no numbers.
8. Every new implementation item is labelled `not started` or `not authorized`:
   - `docs/post-v1/ROADMAP.md` & `docs/roadmap.md`: V2-2b (`[Proposed, measurement approved in principle 2026-12-01, not started]`), C5 (`[Conditional, not started]`), V2 gate C1/C3 (`(not started, not authorized)`).
   - `docs/security/test-plan.md`: 2.2 V2-2b row (`Planned (measurement only)`), 2.3 Request Hardening 6 rows (`Planned, not authorized`).
   - `docs/agents/TASKS.md`: C4 (`Not started.`), C5 (`[Conditional] Not started.`), C1 (`Not started, not authorized.`), C3 (`Not started, not authorized.`).
9. `git grep -n -i -E 'MiniCloud-private|Downloads/' -- ':!reports/'`: no output.
10. Verbatim check in `docs/post-v1/OPEN_DECISIONS.md`:
```text
| OD-27 | Request JSON strictness | Answered 2026-12-01: reject trailing values and duplicate keys, tolerate unknown fields, keep other v1 semantics. Implementation gated on the executed go1.27.4 probe across seven decode paths with before/after compatibility tests. Owner: owner. | V2 security gate (C3) |
| OD-28 | Remove `lease_token_hash` from public `/v1` attempt responses | Answered 2026-12-01: yes, through an API response type, with tests proving neither the hash nor the raw lease token is exposed. Owner: owner. | V2 security gate (C1) |
```

## Known gaps / TODOs
- Optional item O1 (`OD-23` factual correction in `docs/post-v1/OPEN_DECISIONS.md`) remains untouched pending separate owner approval.

## Open questions for the orchestrator
- Whether to approve optional item O1 (updating `OD-23` in `docs/post-v1/OPEN_DECISIONS.md` to reflect the 2026-11-30 ADR-0022 Section 18 decision).

## Security review
- Docs-only change; no code, tests, or runtime behaviour modified (confirmed by `git diff --stat origin/main`).
- Evidence labels: all verification checks above are **executed**.
