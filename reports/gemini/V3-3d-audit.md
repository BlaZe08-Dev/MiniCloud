Task: V3-3d-audit
Branch: agent/gemini/V3-3d-audit
Work tip (last commit before this report): 3f2c9c7
Date: 2026-12-16

# V3-3d Audit Summary

- **Verdict:** **APPROVE** (one minor finding, `F-V3-3d-audit-1`; no blocker or major findings).
- **Review file:** `docs/agents/reviews/V3-3d-audit.md` (committed at `3f2c9c7` alongside `docs/agents/TASKS.md`).

## Two `make test-mixed-fleet` runs (against `minicloud_gemini_test`)
- **Run 1:** exit `0` in `49.611s` (`PASS: test-mixed-fleet (v1.4.0, e881a2b and v1.4.0-359-gdd03cab) in 50 s`).
  - `off`: `SUCCEEDED|40` (`new-1|COMPLETED|20 old-1|COMPLETED|20`), duplicates `0`; SIGKILL `old-1`: `2 job(s)` running, `SUCCEEDED|4`, `new-1|COMPLETED|4 old-1|LOST|2` (`LOST|LEASE_EXPIRED` -> `new-1|COMPLETED|-`).
  - `on`: `SUCCEEDED|40` (`new-2|COMPLETED|20 v32-1|COMPLETED|20`), duplicates `0`; drain `new-2`: `2 job(s)` running, `22` attempts before/after, `SUCCEEDED|14` (`new-2|COMPLETED|2 v32-1|COMPLETED|12`); undrain: `SUCCEEDED|8` (`new-2|COMPLETED|2 v32-1|COMPLETED|6`); `old-2` refused (`exit code 1`, HTTP 401, `0` worker rows, OD-48 B coordinator log line `worker request without a node certificate (pre-V3-2 worker?)`).
  - Control (b): `FAIL off: old-1 is not HEALTHY after the worker timeout (its heartbeats are not accepted): ... heartbeat returned status 400`, `exit code 1`, tree unchanged.
- **Run 2:** exit `0` in `47.750s` (`PASS: test-mixed-fleet (v1.4.0, e881a2b and v1.4.0-359-gdd03cab) in 48 s`).
  - Same counts except `on` undrain split `new-2|COMPLETED|4 v32-1|COMPLETED|4`.

## Positive controls, deviations, and safety
- **Control (a):** `git rev-parse "refs/tags/v1.4.0^{commit}" "e881a2b^{commit}" HEAD` matched `go version -m` revisions (`3a8b91b7e5556cae4435845eca239914174f7577`, `e881a2b268c6c3e09489468a9059fe765a7816b7`, `dd03cab1b95f35333d873f3d44ea8abc41532ddb`).
- **Control (b) standalone:** `MIXED_FLEET_BREAK=1 ./scripts/test-mixed-fleet.sh` exited `1` in `12s` at `stays_healthy` with the break confined to the throwaway worktree.
- **`stays_healthy` check:** 40 `echo` jobs finish in ~50 ms before the 3 s worker timeout, so `stays_healthy` (5 s sleep > 3 s timeout + 1 s reaper interval, plus `'heartbeat failed'` log check) is what catches the heartbeat break and is a sound, deterministic signal.
- **Deviations & docs:** `sleep` jobs for kill/drain/undrain, `COMPLETED` attempt state, and short timings are acceptable and match `docs/testing-postgres.md`.
- **Input & DB guards:** invalid tags (`""`, `"-x"`, `"a;b"`, `"a\nb"`, 65-char) exited `2`; unset URL exited `0`; `minicloud_test` with `ALLOW_SHARED_DB=1` exited `2`. The script only creates/migrates/drops its own schema on its own `*_test` database.
- **Cleanup:** process-group `SIGINT` (Ctrl-C) cleaned up all temp dirs, worktrees, processes, and schemas.

## Finding
- **`F-V3-3d-audit-1` (minor):** `SIGTERM` sent to the outer `flock -o` PID (`scripts/test-mixed-fleet.sh:54`) kills `flock` (exit `143`) without forwarding `SIGTERM` to the inner script, leaving `~/mc-mut-claude/mixed-*`, the throwaway worktree, processes, and schema behind if the caller's pipe closes (`SIGPIPE`).

## Gates
- `flock ~/.minicloud-heavy.lock make gate`: `GATE PASSED (259 skipped; a skip is not a pass, AGENTS.md section 5)`, `PASS 1047 SKIP 259 FAIL 0`, `DB COVERAGE OK: 812 database skips, each in exactly one target`, exit `0`.
