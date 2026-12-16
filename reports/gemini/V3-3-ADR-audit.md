Task: V3-3-ADR-audit
Branch: agent/gemini/V3-3-ADR-audit
Work tip (last commit before this report): 038034b
Date: 2026-12-16

# Review V3-3-ADR
Commit reviewed: `df07c80` (`origin/agent/claude/V3-3-ADR`, work tip `9fccfc1`)
Verdict: **PASS WITH FINDINGS** (2 minor findings; no blocker or major findings)

Audit review recorded in `docs/agents/reviews/V3-3-ADR-audit.md` and `docs/agents/TASKS.md` (work tip `038034b`).

## Summary of checks (all confirmed by code reading unless noted)
- **Sections 1–4 facts & G1–G11:**
  - `internal/version/version.go:9` defaults to `v1.4.0` and `Makefile:7-13` (`build`) passes no `-ldflags` (G1).
  - `internal/storage/postgres/migrations/000001_initial_schema.sql:65-66` (`chk_workers_status`) allows `'DRAINING'` and `internal/domain/state.go:41` defines `WorkerStatusDraining`, set nowhere in production; both `internal/storage/inmemory.go:410` and `internal/storage/postgres/repository.go:511` unconditionally reset `status` to `HEALTHY` on heartbeat (G3).
  - Container startup reaper (`internal/worker/container.go:64` -> `internal/executor/container/selfcheck.go:95` -> `internal/executor/container/reaper.go:82,98`) removes all `io.minicloud.managed=1` containers matching `io.minicloud.worker_id=<WorkerID>`, including a live first process's containers if two processes share `MINICLOUD_WORKER_ID` (G4, consequence inferred).
  - `internal/storage/postgres/nodes.go:212` accepts telemetry from any newer `session_id` or `seq` (G5); `docs/protocol.md:607` vs `docs/roadmap.md:44` (G8); `docs/post-v1/OPEN_DECISIONS.md:33` (G10).
  - FLAKY-6 `startNode` (`internal/worker/node.go:70,101-103`, `registerNode` `:181-202`): returns `nil` error on cancelled context during startup, and `Run` (`internal/worker/client.go:282-285`) returns `nil` from cancelled `register`.
- **Old workers (`v1.4.0` tag, `git show v1.4.0:internal/worker/client.go`):**
  - `sendHeartbeat` (`:480-502`) ignores the response body (only checks `resp.StatusCode`), so `"draining": true` is harmless.
  - `pollWork` (`:525-527`) maps `204 No Content` to `domain.ErrNoQueuedJobs`, which `Run` (`:266-268`) handles silently by sleeping `IdlePollInterval` (200 ms). `on` mode fails closed via TLS error or 401 (`register` `:419-421`).
- **Security:** Drain/undrain routes use `adminRoute` (`ScopeAdmin`, `internal/api/server.go:147,189`), are audited (`worker.drained`/`worker.undrained`), and no node route clears `DRAINING` (N2). No existing route is missing from the scope table (`internal/api/server.go:160-207`, `internal/api/auth_routes_internal_test.go:62`).
- **No migration (Section 10):** Confirmed for both Postgres (`000001_initial_schema.sql:65-66`, `000017` `audit_events`, `000015` unused) and `InMemoryRepository` (no status constraint).
- **Owner questions (`OD-20`, `OD-47`–`OD-51`):** `OD-47`–`OD-51` unused on `origin/main` (last used `OD-46`), `OD-20` existing (`docs/post-v1/OPEN_DECISIONS.md:46`); each has concrete options with examples and none is decided in the ADR.
- **Slicing (Section 12):** Each slice is buildable alone with `make gate` green; V3-3b waits on OD-49/OD-50 (and V3-3d's `on` drain test waits on V3-3b).

## Findings
- **F-1 (minor) — `docs/adr/0026-node-agent-evolution.md:62` (Section 2.3):** States a failed self-check logs `"container task not advertised" ... (internal/worker/container.go func startContainer)`. Actually `internal/executor/container/selfcheck.go:162` (`AdvertisedTasks`) logs `"container self-check failed; not advertising the container task"`.
- **F-2 (minor) — `docs/adr/0026-node-agent-evolution.md:239,288`:** `internal/api/auth_routes_internal_test.go:62-63` asserts `len(s.access) == 32`; V3-3b will need to update this count to 34 when adding the two admin drain routes.

## Gates run on `agent/gemini/V3-3-ADR-audit`
- `make test-docs`: `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.845s`
- `make gate`: `PASS 1024 SKIP 258 FAIL 0`, `DB COVERAGE OK: 799 database skips, each in exactly one target`, `GATE PASSED`.
