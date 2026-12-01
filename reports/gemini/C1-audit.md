Task: C1-audit (audit of C1: remove `lease_token_hash` from public `/v1` attempt responses, OD-28)
Branch: agent/gemini/C1-audit
Work tip (last commit before this report): 9a6e707
Date: 2026-12-01

# Review C1

Commit reviewed: `9a6e707` (C1 work tip `5893908`, base `origin/main` `b97c07c`)
Verdict: APPROVE

## Checks

### 1. Rule scope (**read only**)
Both `AGENTS.md` (line 62) and `docs/adr/0004-version-boundaries-and-compatibility.md` (lines 64–70) restrict the `/v1` removal exception to the exact five conjunctive conditions. No wording widens it.

Quoted from `AGENTS.md`:
> Exception (owner decision for OD-28, 2026-12-01; ADR-0004 amendment): a field that `docs/protocol.md` never documented and that exposes internal security material may be removed from `/v1` responses, only with an owner decision in an ADR, a CHANGELOG "Behaviour change" entry and proof that first-party clients don't read it; `lease_token_hash` is the only recorded case.

Quoted from `docs/adr/0004-version-boundaries-and-compatibility.md`:
> ## Amendment 2026-12-01: narrow exception for undocumented security material (OD-28, C1) [Proposed until merged]
>
> Status: Proposed until the owner merges C1. Section 2, item 1 is left as written and still applies, except for this one case.
>
> - **Exception:** a field that `docs/protocol.md` never documented and that exposes internal security material may be removed from `/v1` responses. It needs (1) an owner decision recorded in an ADR, (2) a CHANGELOG "Behaviour change" entry, and (3) proof that the first-party clients (`mc`, `mcbench`, the worker) do not read it.
> - **Not a general rule:** documented fields, endpoints, field types and every other schema change stay additive-only.
> - **Only recorded case:** `lease_token_hash` in the attempt list response (OD-28, [ADR 0014](0014-lease-model-and-expiry.md) amendment of the same date). A later case needs its own owner decision and its own amendment here.

### 2. ADR before code (**executed**)
`git log --oneline --reverse origin/main..HEAD` shows:
```
91e3efe docs(adr): record OD-28 in ADR-0014 and ADR-0004 amendments, AGENTS.md /v1 exception (C1)
f9425bc feat(api): attempt response type without lease fields (OD-28, C1)
93dd132 test(api): attempt endpoints never return lease material, in-memory and PostgreSQL (OD-28, C1)
bb3d0f3 fix(api): keep a nil attempt list as JSON null, as before (C1)
5893908 docs: protocol 3.3 fields, CHANGELOG behaviour change, SEC-069 and test-plan 2.3 for OD-28 (C1)
9a6e707 docs(report): C1 final report
```
- Commit `91e3efe` precedes code commit `f9425bc`.
- `docs/adr/0014-lease-model-and-expiry.md` (lines 264–272) records that `attempts.lease_token_hash` is storage-only and never appears in an API response.
- Both ADR-0004 and ADR-0014 amendments carry `[Proposed until merged]` in their headings and `Status: Proposed until the owner merges C1.` in their body.

### 3. Coverage (**executed** grep + **read only** handlers)
`grep -rn "domain.Attempt" internal/api cmd` and `grep -rn "writeJSON" internal/api`:
- `internal/api/handlers.go:258-283` (`HandleListAttempts`) is the only public response that serializes attempts, mapping `[]*domain.Attempt` through `newAttemptResponse` (`internal/api/handlers.go:302-308`) to `[]AttemptResponse`.
- `internal/api/handlers.go:241-256` (`HandleGetJob`) writes `domain.Job` (carries `current_attempt_id`, no attempt object).
- `internal/api/handlers.go:457-478` (`HandlePollWork`) returns `{"assignment": assignment}` (`coordinator.WorkAssignment` with `lease_token`) only to the claiming worker (ADR-0014).
- `internal/api/handlers.go:491-545` (`HandleReportResult`) returns `{"status": "COMMITTED", "job_state": job.State}` (no attempt object).
- `internal/api/handlers.go:557-591` (`HandleRenewLease`) returns `{"status": "RENEWED", "lease_expires_at": ..., "cancel_requested": ...}` (no attempt object).
- All other `domain.Attempt` references in `internal/api` and `cmd` are in tests or first-party client decode/display structs (`cmd/mc/main.go:194,205,239`, `cmd/mc/failure.go:13-14`).

### 4. Field set and nil-element safety (**read only**)
`AttemptResponse` (`internal/api/handlers.go:287-300`) vs `domain.Attempt` (`internal/domain/attempt.go:8-24`):
- Present with identical JSON tags and `omitempty` behaviour: `id`, `job_id`, `attempt_no`, `worker_id`, `state`, `started_at`, `finished_at,omitempty`, `lease_expires_at,omitempty`, `error_class,omitempty`, `exit_code`, `output`, `error,omitempty`.
- Removed: `lease_token`, `lease_token_hash`.
- `newAttemptResponse(a *domain.Attempt)` (`internal/api/handlers.go:302-308`) has no `a == nil` guard and would panic if passed nil. However, neither repository's `ListAttemptsByJob` can return a nil element:
  - `internal/storage/inmemory.go:268-282` (`InMemoryRepository.ListAttemptsByJob`): iterates `r.attempts` and appends `&copied` (always non-nil).
  - `internal/storage/postgres/repository.go:307-360` (`Repository.ListAttemptsByJob`): declares `var att domain.Attempt` inside `for rows.Next()` and appends `&att` (always non-nil).

### 5. Behaviour (**executed**)
Started two local in-memory coordinators in throwaway worktrees (`~/mc-mut-gemini-main` at `origin/main` `b97c07c` on `127.0.0.1:18081`, and `~/mc-mut-gemini-c1` at `9a6e707` on `127.0.0.1:18082`), then cleaned up both worktrees:
- Empty attempts:
  - `origin/main`: `{"attempts":null,"job_id":"job_1_3e836176dab7"}`
  - `C1`: `{"attempts":null,"job_id":"job_1_d99e33295df0"}`
  - `attempts` is `null` in both.
- Running attempt:
  - `keys in main only = ['lease_token_hash'], keys in c1 only = []`
- Finished attempt:
  - `keys in main only = ['lease_token_hash'], keys in c1 only = []`

### 6. Tests (**executed**)
- `go test -race -count=5 -run 'NeverReturnLeaseMaterial' ./internal/api -v`:
  5/5 `--- PASS: TestAPI_AttemptEndpoints_NeverReturnLeaseMaterial` (`ok github.com/BlaZe08-Dev/MiniCloud/internal/api 1.051s`).
- `set -a && . ./.env && set +a && go test -count=3 -run 'TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial' ./tests/integration -v` (against `minicloud_gemini_test`):
  3/3 `--- PASS: TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial` (`ok github.com/BlaZe08-Dev/MiniCloud/tests/integration 0.646s`). Ran, not skipped.

### 7. Mutation (**executed** in throwaway worktree `~/mc-mut-gemini`)
Created `~/mc-mut-gemini` at `9a6e707` with `.env` copied in, ran both mutations, then removed the worktree.

**(a) Re-add `LeaseTokenHash` to `AttemptResponse` and `newAttemptResponse`:**
```diff
--- a/internal/api/handlers.go
+++ b/internal/api/handlers.go
@@ -289,6 +289,7 @@ type AttemptResponse struct {
 	JobID          string              `json:"job_id"`
 	AttemptNo      int                 `json:"attempt_no"`
 	WorkerID       string              `json:"worker_id"`
+	LeaseTokenHash string              `json:"lease_token_hash,omitempty"`
 	State          domain.AttemptState `json:"state"`
...
-		ID: a.ID, JobID: a.JobID, AttemptNo: a.AttemptNo, WorkerID: a.WorkerID, State: a.State,
+		ID: a.ID, JobID: a.JobID, AttemptNo: a.AttemptNo, WorkerID: a.WorkerID, LeaseTokenHash: a.LeaseTokenHash, State: a.State,
```
- `TestAPI_AttemptEndpoints_NeverReturnLeaseMaterial`: `FAIL` (`attempt_redaction_test.go:81: running list attempts: response contains "lease_token_hash"`, `attempt_redaction_test.go:105: running: attempt keys [... lease_token_hash ...], want exactly [...]`, and same for finished).
- `TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial`: `FAIL` (`attempt_redaction_pg_test.go:72: running list: contains "lease_token_hash"`, `attempt_redaction_pg_test.go:89: running: keys [... lease_token_hash ...], want exactly [...]`, and same for finished).

**(b) Make `HandleListAttempts` write `attempts` directly:**
```diff
--- a/internal/api/handlers.go
+++ b/internal/api/handlers.go
@@ -278,7 +278,7 @@ func (h *Handler) HandleListAttempts(w http.ResponseWriter, r *http.Request) {
 	writeJSON(w, http.StatusOK, map[string]any{
 		"job_id":   jobID,
-		"attempts": views,
+		"attempts": attempts,
 	})
```
- `TestAPI_AttemptEndpoints_NeverReturnLeaseMaterial`: `FAIL` (`attempt_redaction_test.go:81`, `attempt_redaction_test.go:105`).
- `TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial`: `FAIL` (`attempt_redaction_pg_test.go:72`, `attempt_redaction_pg_test.go:89`).

### 8. Clients (**executed** grep)
`grep -rn "lease_token" cmd/mc cmd/mcbench`:
```
cmd/mcbench/mcbench_test.go:260:		_, _ = fmt.Fprintf(w, `{"assignment":{"job_id":%q,"attempt_id":"a","lease_token":"l"}}`, id)
cmd/mcbench/client.go:132:	LeaseToken string `json:"lease_token"`
cmd/mcbench/client.go:171:		map[string]any{"lease_token": as.LeaseToken, "worker_id": workerID, "exit_code": 0, "output": "", "error": ""})
```
Every hit is in `mcbench`'s worker poll/commit flow (`assignment` reply and `result` request); `cmd/mc` has zero matches and none reads attempt responses for lease fields.

### 9. Docs (**read only**)
- `docs/protocol.md` §3.3 (line 144): documents all `AttemptResponse` fields and states that neither `lease_token_hash` nor `lease_token` appears in any attempt response. (Minor note: `lease_expires_at` is listed in the always-present group rather than the `omitempty` group, though `AttemptResponse.LeaseExpiresAt` has `omitempty`; in practice `CreateAttempt` sets it.)
- `CHANGELOG.md` `[Unreleased]` (lines 10–11): includes the `Behaviour change` entry for `GET /v1/jobs/{job_id}/attempts`, referencing C1, OD-28, and ADR-0004 amendment.
- `docs/security/findings.md` (lines 81, 641): SEC-069 records `lease_token_hash` part fixed by C1 with the two executed test names, and `output` part still open with V3-2 (C2).
- `docs/security/test-plan.md` §2.3 (line 109): `Attempt response redaction` row updated to `**Executed** (C1)` naming both tests and `reports/claude/C1.md`.

### 10. Gates (**executed**)
- `make gate` (DB URL unset): `GATE PASSED (143 skipped; a skip is not a pass, AGENTS.md section 5)` — `PASS 600 SKIP 143 FAIL 0`.
- `env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...`: `PASS 600 SKIP 143 FAIL 0` (matches Claude's 600/143/0).
- `make test-db` (on `minicloud_gemini_test`): exit 0 (`ok github.com/BlaZe08-Dev/MiniCloud/tests/integration 1.547s`).
- `make test-security` (on `minicloud_gemini_test`): exit 0 (`ok github.com/BlaZe08-Dev/MiniCloud/tests/abuse 45.321s`).
- `make test-outage`: not run (per instructions).

### 11. Report process (**executed** `git status` + **read only**)
Claude ran its mutation in its own worktree (declared deviation in `reports/claude/C1.md`), reverted with `git checkout`, and left no trace: `git status` is clean and `git diff --stat origin/main..9a6e707` touches only C1's owned files.

## Findings
None blocking or major. Two non-blocking minor notes:
1. `internal/api/handlers.go:302-308`: `newAttemptResponse` does not guard against `a == nil`; safe today because neither `InMemoryRepository.ListAttemptsByJob` nor `postgres.Repository.ListAttemptsByJob` can return a nil element.
2. `docs/protocol.md:144`: lists `lease_expires_at` before "plus ... when set (`omitempty`)", whereas `AttemptResponse.LeaseExpiresAt` has `omitempty` (non-nil in practice when created by `CreateAttempt`).
