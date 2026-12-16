Task: V3-3b-audit
Branch: agent/gemini/V3-3b-audit
Work tip (last commit before this report): bc5d233
Date: 2026-12-16

# Review V3-3b

Commit reviewed: `75a5d0f` (`origin/agent/claude/V3-3b`, merged with `origin/main` — already up to date).
Verdict: **APPROVE**

## Checklist verification (confirmed by code reading and execution)

1. **Drain survives everything (OD-50 B):**
   - Heartbeat keeps `DRAINING`: `internal/storage/inmemory.go:412-415` (`if w.Status != domain.WorkerStatusDraining`) and `internal/storage/postgres/repository.go:513-515` (`CASE WHEN status = 'DRAINING' THEN 'DRAINING' ELSE 'HEALTHY' END RETURNING status = 'DRAINING'`).
   - `UpsertWorker` on conflict keeps `DRAINING`: `internal/storage/inmemory.go:371-373` and `internal/storage/postgres/repository.go:487` (`CASE WHEN workers.status = 'DRAINING' THEN 'DRAINING' ELSE EXCLUDED.status END`).
   - Re-registration via node path: worker registration uses `HandleRegisterWorker` -> `coordinator.RegisterWorker` -> `repo.UpsertWorker`. `internal/api/enroll.go:318-338` and `internal/storage/enroll.go:133-137` only add `HandleDrainWorker`/`HandleUndrainWorker`/`setDraining` and `SetWorkerDraining`; no node enrollment route touches `workers.status`.
   - Stale reaper: `internal/storage/inmemory.go:464` and `internal/storage/postgres/repository.go:645-646` only reap `WHERE status = 'HEALTHY'`, leaving `DRAINING` workers as `DRAINING`.
   - Grepped all status writes in `internal/storage/` (`grep -rnE "status\s*=|\.Status\s*=" internal/storage/`): no other write path sets `workers.status` to `HEALTHY`.

2. **Only undrain clears it:**
   - No node route changes `workers.status`.
   - `POST /v1/admin/workers/{id}/drain` and `.../undrain` are `adminRoute` inside `if s.auth != nil` (`internal/api/server.go:202-203`); `authMiddleware` (`internal/api/auth.go:66`) rejects node certificates with 403 `FORBIDDEN`.

3. **PollWork 204 (`internal/coordinator/service.go:542-552`):**
   - `PollWork` holds `s.mu.Lock()`, calls `pollLocked`, and on `ErrWorkerUnhealthy` calls `s.repo.GetWorker` and returns `domain.ErrNoQueuedJobs` (204) when `w.Status == domain.WorkerStatusDraining`.
   - Race analysis: if an `UNHEALTHY` worker is drained between `pollLocked` and `GetWorker`, `GetWorker` sees `DRAINING` and returns 204 (desired). If a `DRAINING` worker is undrained between `pollLocked` and `GetWorker`, `GetWorker` sees `HEALTHY` and returns `ErrWorkerUnhealthy` (503) for that one poll, and the next poll claims work (harmless).
   - Both `fifo_pull` and `round_robin` go through `pollLocked` and are covered by `TestService_DrainedPollIsNoWork` (`internal/coordinator/drain_test.go`).

4. **Heartbeat body (`internal/api/handlers.go:596-600`):**
   - Returns `{"status":"ACK","draining":true}` only when `draining` is true; otherwise uses the unchanged `writeJSON(w, http.StatusOK, map[string]string{"status": "ACK"})`.

5. **Admin routes (`internal/api/server.go:202-203`, `internal/api/enroll.go:318-338`, `internal/api/auth_routes_internal_test.go:62-63`):**
   - Registered with `adminRoute` inside `if s.auth != nil` (absent in `off`).
   - 404 `WORKER_NOT_FOUND` for unknown worker; idempotent 200 with no second audit row; `worker.drained`/`worker.undrained` written in the same transaction (`internal/storage/postgres/repository.go:529-554`, `internal/storage/inmemory.go:419-438`).
   - Route count updated 32 -> 34.

6. **Old-worker diagnostic (`internal/api/auth.go:52-54`, `internal/api/audit.go:69-78`):**
   - Triggered only on `authFailure` when `leaf == nil && strings.Contains(pattern, " /v1/workers/")`.
   - Sampled via `h.authFails.record(noNodeCertCause)` (10 s interval); logs `count`, `route` (pattern), and `remote` only — no headers, body, or tokens.

7. **CLI (`cmd/mc/admin.go:97-101, 194-203, 257-315`):**
   - `worker drain --wait [--timeout D]` exits `2` (`exitDrainWaitTimeout`) on timeout with the drain left in place, `1` on other errors (including undrained-while-waiting).
   - `worker undrain` uses `adminPost` (`len(args) != 1`), which rejects `--wait`.

8. **Docs:**
   - `docs/protocol.md` (Sections 4.2, 4.3, 6.2, 9.2, 9.3) and `docs/configuration.md` match the implementation.

## Handoff claims re-run

- `flock ~/.minicloud-heavy.lock go test -race -count=50 -run TestDrainRacingClaims -v ./internal/storage/postgres/`: `PASS 50 SKIP 0 FAIL 0` (25.693s). Match: yes.
- `go test -race -count=1 -run TestMC_DrainEndToEnd -v ./cmd/mc/`: `PASS` (3.39s). Match: yes.
- `flock ~/.minicloud-heavy.lock make gate`: `PASS 1032 SKIP 259 FAIL 0`, `DB COVERAGE OK: 807 database skips`. Match: yes.
- `flock ~/.minicloud-heavy.lock make test-db`: `PASS 414 SKIP 0 FAIL 0`. Match: yes.
- Mutant proofs reproduced in throwaway worktree `~/mc-mut-gemini` (removed cleanly afterwards):
  - **M10** (`auth.go:52` `if true {`): `TestDrain_OldWorkerDiagnostic` KILLED (`exit=1`).
  - **M4** (`postgres/repository.go:487` `status = EXCLUDED.status,`): `TestConformance_WorkerDrain/HeartbeatAndReregistrationKeepDraining` KILLED (`exit=1`).
  - **M19** (status re-check under row lock removed from `DispatchNextJob` in `repository.go:1077` and `claimTx` in `assignment.go:1093`): `TestDrainRacingClaims` `-count=10` KILLED 10/10 (`exit=1`).

## Findings

None.

## Gates and tip

- `make gate`: `PASS 1032 SKIP 259 FAIL 0`, `DB COVERAGE OK: 807 database skips`.
- `make test-db`: `PASS 414 SKIP 0 FAIL 0` (`minicloud_gemini_test`).
- Review commit: `bc5d233` on `agent/gemini/V3-3b-audit`.
