# Review V3-3d

Commit reviewed: `dd03cab` (`origin/agent/claude/V3-3d`)
Merged `origin/main`: `24cb3e3` (already ancestor of `dd03cab`)
Verdict: **APPROVE**

One minor finding (`F-V3-3d-audit-1`): `SIGTERM` sent to the outer `flock -o` PID does not forward to the inner script, leaving cleanup unrun if the caller's pipe closes. Process-group `SIGINT` (terminal Ctrl-C) cleans up properly. All functional, positive-control, safety, and gate checks pass.

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| Full run 1 (`make test-mixed-fleet`) | `set -a; . ./.env; set +a; time make test-mixed-fleet` | `PASS: test-mixed-fleet (v1.4.0, e881a2b and v1.4.0-359-gdd03cab) in 50 s`, `real 0m49.611s`, exit 0 | Yes |
| Full run 2 (`make test-mixed-fleet`) | `set -a; . ./.env; set +a; time make test-mixed-fleet` | `PASS: test-mixed-fleet (v1.4.0, e881a2b and v1.4.0-359-gdd03cab) in 48 s`, `real 0m47.750s`, exit 0 | Yes |
| Control (a): `go version -m` revisions | `git rev-parse "refs/tags/v1.4.0^{commit}" "e881a2b^{commit}" HEAD` vs `go version -m` in runs 1 & 2 | `3a8b91b7e5556cae4435845eca239914174f7577`, `e881a2b268c6c3e09489468a9059fe765a7816b7`, `dd03cab1b95f35333d873f3d44ea8abc41532ddb` | Yes |
| Control (b): broken coordinator alone | `MIXED_FLEET_BREAK=1 ./scripts/test-mixed-fleet.sh` | `FAIL off: old-1 is not HEALTHY after the worker timeout (its heartbeats are not accepted): ... heartbeat returned status 400`, exit 1 (12s) | Yes |
| Input checks (`""`, `"-x"`, `"a;b"`, `"a\nb"`, 65-char) | `./scripts/test-mixed-fleet.sh "$bad"` | `test-mixed-fleet: refused tag ...`, exit 2 for all 5 | Yes |
| Unset URL skip | `env -u MINICLOUD_TEST_DATABASE_URL ./scripts/test-mixed-fleet.sh` | `SKIP: test-mixed-fleet: MINICLOUD_TEST_DATABASE_URL is unset`, exit 0 | Yes |
| Shared `minicloud_test` refused even with `ALLOW_SHARED_DB=1` | `MINICLOUD_TEST_DATABASE_URL=.../minicloud_test?... ALLOW_SHARED_DB=1 ./scripts/test-mixed-fleet.sh` | `ERROR: make test-mixed-fleet refused: database is the shared "minicloud_test".`, exit 2 | Yes |
| Process-group `SIGINT` (Ctrl-C) cleanup | `setsid ./scripts/test-mixed-fleet.sh ... &` then `kill -INT -$PGID` at `== off:` | `~/mc-mut-claude` empty, no extra worktrees, no `mixed-*` processes, 0 `mixed*` schemas in `minicloud_gemini_test` | Yes |
| Gates (`make gate`) | `flock ~/.minicloud-heavy.lock make gate` | `GATE PASSED (259 skipped; a skip is not a pass, AGENTS.md section 5)`, `PASS 1047 SKIP 259 FAIL 0`, `DB COVERAGE OK: 812 database skips, each in exactly one target`, exit 0 | Yes |

### Run 1 vs Run 2 key counts (all executed against `minicloud_gemini_test`)
- **`off` 40 `echo` jobs**: Run 1 `SUCCEEDED|40`, `new-1|COMPLETED|20 old-1|COMPLETED|20`, duplicates `0`; Run 2 `SUCCEEDED|40`, `new-1|COMPLETED|20 old-1|COMPLETED|20`, duplicates `0`.
- **`off` SIGKILL `old-1` (4 `sleep` jobs)**: Run 1 `running on old-1 when killed: 2 job(s)`, `SUCCEEDED|4`, `new-1|COMPLETED|4 old-1|LOST|2` (`LOST|LEASE_EXPIRED` -> `new-1|COMPLETED|-`); Run 2 `running on old-1 when killed: 2 job(s)`, `SUCCEEDED|4`, `new-1|COMPLETED|4 old-1|LOST|2`.
- **`on` 40 `echo` jobs**: Run 1 `SUCCEEDED|40`, `new-2|COMPLETED|20 v32-1|COMPLETED|20`, duplicates `0`; Run 2 `SUCCEEDED|40`, `new-2|COMPLETED|20 v32-1|COMPLETED|20`, duplicates `0`.
- **`on` drain + undrain `new-2`**: Run 1 drain `2 job(s)` running, `22` attempts before/after, `SUCCEEDED|14` (`new-2|COMPLETED|2 v32-1|COMPLETED|12`), undrain `SUCCEEDED|8` (`new-2|COMPLETED|2 v32-1|COMPLETED|6`); Run 2 drain `2 job(s)` running, `22` attempts before/after, `SUCCEEDED|14` (`new-2|COMPLETED|2 v32-1|COMPLETED|12`), undrain `SUCCEEDED|8` (`new-2|COMPLETED|4 v32-1|COMPLETED|4`).
- **`on` v1.4.0 `old-2` refusal**: both runs `old-2 exit code 1`, `registration returned HTTP status 401`, `rows for old-2 in GET /v1/workers: 0`, coordinator log `{"level":"WARN","msg":"worker request without a node certificate (pre-V3-2 worker?)","count":1,"route":"POST /v1/workers/register","remote":"127.0.0.1:..."}` (OD-48 B).

## Detailed checks

1. **Why 40/40 jobs succeeded with control (b) and soundness of `stays_healthy`**:
   In control (b), the deliberate break rejects `POST /v1/workers/{id}/heartbeat` with HTTP 400 when `k.Version != version.Version`. `old-1` still registers (200 OK, `HEALTHY`), polls, and commits results. All 40 `echo` jobs complete in ~50 ms, well before `MINICLOUD_WORKER_TIMEOUT=3s` expires. `stays_healthy` sleeps `5s` (> `3s` timeout + `1s` `MINICLOUD_REAPER_INTERVAL`, giving >1s margin for the reaper to mark `old-1` `UNHEALTHY`) and also greps `$TMP/$w.log` for `'heartbeat failed'`. This is a sound, deterministic signal rather than lucky timing.
2. **Deviations**:
   Using `sleep` jobs in the SIGKILL, drain, and undrain steps is necessary because `echo` finishes too fast to catch mid-run; the 40-job batches remain `echo`. Checking `COMPLETED` on attempts (`SUCCEEDED` is the job state) matches `internal/domain`. Short timings (6s lease, 3s worker timeout, 500ms heartbeat, 1s sweeper/reaper) are appropriate for a ~1-minute integration script and do not hide protocol/compatibility bugs (default timings are not exercised here).
3. **Safety & database role note**:
   Secrets are written under `umask 077` to `0600` files and passed via `--token-file`, `@header`, or env vars. Ports bind `127.0.0.1` via `free_port()`. Every `db` call uses `MINICLOUD_DATABASE_URL="$SURL"` (validated `*_test`, never `minicloud_test`, scoped with `search_path=$schema`); the only DDL statements are `CREATE SCHEMA`, `migrate`, and `DROP SCHEMA IF EXISTS ... CASCADE`. Nothing touches other databases or `docker exec`.
4. **Documentation**:
   `docs/testing-postgres.md` lines 202-220 accurately describe `scripts/test-mixed-fleet.sh`, its skip/guard rules, heavy lock behavior, and steps.

## Findings

### F-V3-3d-audit-1 (minor) — `SIGTERM` to the outer `flock -o` PID leaves cleanup unrun when the caller's pipe closes
- **Location**: `scripts/test-mixed-fleet.sh:54` (`MIXED_FLEET_LOCKED=1 exec flock -o "$HOME/.minicloud-heavy.lock" "./scripts/$(basename "$0")" "$OLD_TAG" "$V32"`)
- **Evidence label**: executed
- **Evidence**:
  Running `./scripts/test-mixed-fleet.sh > /tmp/mixed-fleet-sigterm.log 2>&1 &` and sending `kill -TERM "$PID"` once `== off:` appeared returned `SIGTERM_EXIT=143` (from `flock`), and left `~/mc-mut-claude/mixed-1553192`, `~/mc-mut-claude/mixed-1553192-wt`, schema `mixed_1553192_off` in `minicloud_gemini_test`, and 3 processes (`coordinator`, `worker-old`, `worker`) alive until the inner script exited on `SIGPIPE` without running `cleanup`. (Cleaned up manually afterwards.)
  By contrast, sending `kill -INT -"$PGID"` to the process group (simulating terminal Ctrl-C) cleaned up all temp dirs, worktrees, processes, and schemas.
- **Suggested fix**:
  Optional follow-up: document that `SIGTERM` must target the process group (or handle `flock` via a subshell/wrapper that forwards `SIGTERM` to its child) if `make test-mixed-fleet` is ever run under a single-PID timeout.

## Tests added
None (audit-only; findings only, no code fixes).
