Task: V3-2b-audit
Branch: agent/gemini/V3-2b-audit
Work tip (last commit before this report): c81cb88
Date: 2026-12-15

# Review V3-2b

Commit reviewed: `2196ed2` (work tip `91a0083`, `origin/agent/claude/V3-2b`; merged with `origin/main` which was already an ancestor; `c81cb88` adds `V3-2b-audit` to `docs/agents/TASKS.md`).
Verdict: APPROVE

## Handoff claims re-run (each claim, the command, real output, match yes/no)

1. **`make test-docs`:**
   - Command: `make test-docs`
   - Real output: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.806s` (and `0.764s` after `TASKS.md` edit)
   - Match: yes.
2. **`make gate`:**
   - Command: `make gate`
   - Real output: `PASS 973 SKIP 244 FAIL 0`, `DB COVERAGE OK: 774 database skips, each in exactly one target`, `GATE PASSED (244 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)`
   - Match: yes.
3. **`make test-db` (under `flock ~/.minicloud-heavy.lock`):**
   - Command: `flock ~/.minicloud-heavy.lock make test-db`
   - Real output: `DB: PASS 392 SKIP 0 FAIL 0`, including `TestConformance_Auth (2.86s)`, `TestMigration000013_UpgradeAddsClientsTokensOwner (0.22s)`, `TestAudit_V23h_PlannerUsesIndexWithoutHints (0.26s)`, `TestAudit_V23i_PlannerUsesIndexWithoutHints (0.26s)`, `TestPostgresAuth_CrossOwnerAndRevocation (0.26s)`.
   - Match: yes.
4. **`make test-security` (under `flock ~/.minicloud-heavy.lock`):**
   - Command: `flock ~/.minicloud-heavy.lock make test-security`
   - Real output: `SEC: PASS 84 SKIP 0 FAIL 0` (`ok  	github.com/BlaZe08-Dev/MiniCloud/tests/abuse	47.117s`).
   - Match: yes.
5. **`make demo`:**
   - Command: `make demo`
   - Real output: `119:=== MiniCloud Local Core Demo Completed Successfully! ===`, `>> Demo cleanup completed.`
   - Match: yes.
6. **Planner proof (F-V3-2b-1) in `~/mc-mut-gemini`:**
   - Removed `owner_client_id IS NOT NULL AND ` from `idx_jobs_owner_open` in `internal/storage/postgres/migrations/000013_api_clients_tokens.sql` and ran `flock ~/.minicloud-heavy.lock env MINICLOUD_TEST_DATABASE_URL="$URL" go test -v -count=1 -run 'TestAudit_V23[hi]_PlannerUsesIndexWithoutHints' ./internal/storage/postgres/...`:
     - Mutated -> `FAIL` (`TestAudit_V23h_PlannerUsesIndexWithoutHints/claimScanBackfillSQL_fallback` and `TestAudit_V23i_PlannerUsesIndexWithoutHints/fifo_pull` both failed because the planner used `Bitmap Index Scan on idx_jobs_owner_open` inside a `BitmapAnd` + `Sort`).
     - Restored -> `PASS` (`ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	0.501s`).
   - Match: yes.
7. **Re-run 4 of Claude's 19 mutation proofs in `~/mc-mut-gemini` (removed afterwards):**
   - Token compare (`internal/storage/inmemory_auth.go`: `!bytes.Equal(t.Hash, hash)` bypassed): `go test -count=1 -run '^TestAuth_TokenVectors$' ./internal/api` -> `FAIL` (`unknown: 201`, `disabled client: 201`, `6 queued jobs, want only the 4 positive controls'`); restored -> `PASS`.
   - Expiry (M14, `internal/storage/auth.go`: `CheckTokenExpiry` bypassed): `go test -count=1 -run '^TestAuth_AdminRoutes$' ./internal/api` -> `FAIL` (`expires 8760h0m0.000000001s/8761h/0s/-1h: 201, want 400`); `go test -count=1 -run '^TestAdminBootstrap$' ./cmd/coordinator` -> `FAIL` (`expiry above 1 year: err <nil>`); restored -> `PASS`.
   - Cross-owner 404 (M3, `internal/api/auth.go`: `ownerCheck` bypassed): `go test -count=1 -run '^TestAuth_CrossOwner$' ./internal/api` -> `FAIL` (`B GET`, `B GET /attempts`, `B POST /cancel` returned `200` instead of `404 JOB_NOT_FOUND`); restored -> `PASS`.
   - Scope check (M2, `internal/api/auth.go`: scope check in `authMiddleware` bypassed): `go test -count=1 -run '^TestAuth_ScopeMatrix$' ./internal/api` -> `FAIL` (`submit/workers/nodes/admin` without scope returned `201/200/404` instead of `403 FORBIDDEN`); restored -> `PASS`.
   - Match: yes.

## Audit checklist verification

1. **`off` unchanged:** `make gate`, `make test-db`, `make test-security`, and `make demo` all pass. In `cmd/coordinator/main.go` lines 266-270, `api.WithAuth` is only passed when `tlsCfg != nil`; when `MINICLOUD_AUTH_MODE=off`, `s.auth` is `nil`, so `internal/api/server.go` lines 78-80 skip `authMiddleware`, lines 152-159 skip registering the 6 admin routes, `principalFrom(ctx)` is `nil`, `ownerOf(ctx)` returns `nil`, `ownerCheck` returns `nil`, and `checkJobOwner` returns `nil` without calling `GetJob`.
2. **Tokens:**
   - `NewAPIToken` (`internal/storage/auth.go` lines 122-129) reads 32 bytes from `crypto/rand`, prefixes `mct_` + 43 base64url chars, and stores only `HashAPIToken` (SHA-256) in `api_tokens.token_hash`.
   - `HandleCreateToken` (`internal/api/auth.go` lines 225-226) sets `Cache-Control: no-store` and returns the raw token once; `ListTokens` (`postgres/auth.go` line 124, `inmemory_auth.go` lines 19-23) never selects or populates `Hash`, and `APIToken.Hash` has `json:"-"`.
   - Compare: PostgreSQL `AuthenticateToken` (`internal/storage/postgres/auth.go` lines 151-152) performs an indexed lookup `WHERE t.token_hash = $1` (per ADR-0025 Section 5.2, 256-bit random digest lookup needs no constant-time compare). `InMemoryRepository.AuthenticateToken` (`internal/storage/inmemory_auth.go` line 141) uses `bytes.Equal(t.Hash, hash)` (acceptable for the dev/test-only memory store since `on` refuses `memory`).
   - Expiry: `DefaultTokenExpiry = 90 * 24 * time.Hour`, `MaxTokenExpiry = 8760 * time.Hour`; `CheckTokenExpiry` refuses `<= 0` or `> MaxTokenExpiry` across API, CLI, and both repositories.
   - Logging/echoing: `TestAuth_TokenNeverLogged` runs the log scan with a planted token as positive control and passes inside `make gate`.
   - File mode & transport: `pki.APIToken` (`internal/pki/token.go` lines 17-51) checks `MINICLOUD_TOKEN_FILE` before `MINICLOUD_TOKEN` before `$XDG_CONFIG_HOME/minicloud/token` (default file for https only), uses `pki.ReadKeyFile` (regular file, UID match, `perm&0o077 == 0`), and refuses any explicit token when `!https`.
3. **Middleware & route table:**
   - Walked `internal/api/server.go` `registerRoutes` (lines 122-160): all 23 routes (2 health, 5 client, 6 worker, 4 local-only node, 6 auth-on admin) match Claude's route-to-scope table exactly. Unregistered paths/methods return 401 without a valid token (`TestAuth_EveryRouteNeedsACredential`).
   - All bad-token cases (`missing`, `malformed`, `ErrTokenUnknown`, `ErrTokenExpired`, `ErrTokenRevoked`, `ErrTokenClientDisabled`) return the byte-identical 401 `UNAUTHENTICATED` JSON body with `WWW-Authenticate: Bearer` (`internal/api/auth.go` lines 40-45).
   - No token cache: `AuthenticateToken` queries PostgreSQL per request, so revoked tokens and disabled clients fail on the next request.
   - `authMiddleware` sits outside `requestDeadlineMiddleware` (`server.go` lines 77-80) and `authenticate` creates `context.WithTimeout(r.Context(), RequestTimeout)` (`auth.go` lines 74-75); storage failures return 503.
4. **Ownership (OD-46 A):**
   - `GET /v1/jobs/{id}`, `GET /v1/jobs/{id}/attempts`, and `POST /v1/jobs/{id}/cancel` all return the exact same 404 `JOB_NOT_FOUND` body and headers (`Content-Type`, `X-Content-Type-Options`, `Www-Authenticate`, `Retry-After`, identical `Content-Length`, no `ETag`) for cross-owner and `NULL`-owner (`off`-mode) jobs as for a missing job, unless the caller has `jobs:read_all` / `jobs:cancel_all` (or `admin`).
   - No other route (`GET /v1/workers`, `GET /v1/nodes`, `GET /v1/nodes/{node_id}`, `/healthz`, `/readyz`) exposes job IDs or per-job state/counts, and there is no job list or job events endpoint.
   - Timing class (confirmed by code reading): for all three endpoints, both a missing job and a cross-owner job execute the exact same single `h.coord.GetJob(ctx, jobID)` read before returning `ErrJobNotFound` (neither `ListAttempts` nor `CancelJob` is called).
5. **Migration 000013:**
   - Forward-only (`000013_api_clients_tokens.sql`).
   - `ALTER TABLE jobs ADD COLUMN owner_client_id TEXT NULL REFERENCES api_clients(id)` takes an `ACCESS EXCLUSIVE` lock on `jobs` (and `SHARE ROW EXCLUSIVE` on the newly created empty `api_clients`); adding a nullable column without a volatile `DEFAULT` does not rewrite `jobs` (PostgreSQL 16 `ALTER TABLE` docs), though adding a `FOREIGN KEY` constraint without `NOT VALID` normally scans the referencing table to validate existing rows, and the immediately following `CREATE INDEX idx_jobs_owner_open` (non-`CONCURRENTLY` inside the migration transaction) takes a `SHARE` lock and scans `jobs` anyway. Migrations run at startup before the listener opens (ADR-0010), so no request waits.
   - Insert cost: when `owner_client_id IS NOT NULL` (`on` mode), `INSERT INTO jobs` does an index lookup on `api_clients(id)` and takes `FOR KEY SHARE` on that client row; when `NULL` (`off` mode), `MATCH SIMPLE` skips the lookup.
   - `idx_jobs_owner_open` predicate fix (`owner_client_id IS NOT NULL`) verified by the planner proof above.
6. **Bootstrap:**
   - `BootstrapAdmin` (`postgres/auth.go` lines 171-199) takes `LOCK TABLE api_clients IN SHARE ROW EXCLUSIVE MODE` and checks `disabled_at IS NULL AND 'admin' = ANY (scopes)` so concurrent bootstraps create at most one admin.
   - Lost-admin recovery (`UPDATE api_clients SET disabled_at = now() WHERE name = '<name>'` then `coordinator admin bootstrap --name <new>`) is documented in `cmd/coordinator/admin.go` lines 21-22 and works because `BootstrapAdmin` only blocks on *enabled* admins.
   - `MINICLOUD_AUTH_MODE=on` with `MINICLOUD_STORAGE_DRIVER=memory` is refused at startup in `cmd/coordinator/main.go` lines 179-184.

## Findings

1. **F-V3-2b-audit-1** (minor, `cmd/coordinator/main.go:179-184`, **confirmed by code reading**):
   - The `MINICLOUD_AUTH_MODE=on` refusal with `MINICLOUD_STORAGE_DRIVER=memory` lives in `cmd/coordinator/main.go` (`os.Exit(1)`) and has no automated test.
   - Suggested fix: enforce or test this refusal in `internal/config` (or add a `cmd/coordinator` subprocess test) in a follow-up slice.
2. **F-V3-2b-audit-2** (minor, `cmd/coordinator/admin.go:35`, **confirmed by code reading**):
   - `coordinator admin bootstrap --name` does not validate `--name` against `isValidIdentifier` (`[A-Za-z0-9_-]{1,128}`), so a non-conforming name can be created in `api_clients` that `mc admin token create --client` / `HandleCreateToken` (`internal/api/auth.go:197`) will later reject.
   - Suggested fix: validate `--name` in `bootstrapAdmin` / `runAdmin` with the same identifier rule.

## Attacks attempted that did NOT find issues

- Unauthenticated/malformed/unknown/expired/revoked/disabled tokens across routes and unregistered paths (401 uniform body, `WWW-Authenticate: Bearer`).
- Missing scopes across all 13 scoped routes (403 `FORBIDDEN`).
- Cross-owner and `NULL`-owner read/attempts/cancel existence oracle (404 byte-identical body and headers, same single `GetJob` DB read).
- Token leakage in logs (positive control catches planted token), token list (`Hash` omitted), CLI errors, and insecure token file modes (`0640`, `0604`) or plain `http://` transport.
- Planner regression from `idx_jobs_owner_open` on dispatch queries (verified fixed with `owner_client_id IS NOT NULL`).

## Tests added (branch + files + current result)

None (all required behaviours are already covered by the existing `V3-2b` tests, verified via `make gate`, `make test-db`, `make test-security`, `make demo`, planner proof, and 4 mutation proofs).
