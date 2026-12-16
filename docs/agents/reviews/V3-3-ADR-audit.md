# Review V3-3-ADR

- **Commit reviewed:** `df07c80` (`origin/agent/claude/V3-3-ADR`, work tip `9fccfc1`)
- **Auditor branch:** `agent/gemini/V3-3-ADR-audit` (with `origin/main` `e881a2b` merged; already up to date)
- **Verdict:** **PASS WITH FINDINGS** (2 minor findings; no blocker or major findings)

## Checklist verification (with `file:line` evidence)

1. **Sections 1–4 facts and G-list gaps (G1–G11):**
   - **G1:** Confirmed by code reading. `internal/version/version.go:9` sets `var Version = "v1.4.0"`, and `Makefile:7-13` (`build` target) runs `go build` with no `-ldflags`.
   - **G2:** Confirmed by code reading (`internal/worker/client.go:372-390` / `drain` cancels running attempts on shutdown; no coordinator drain path exists).
   - **G3:** Confirmed by code reading. `internal/storage/postgres/migrations/000001_initial_schema.sql:65-66` (`chk_workers_status` allows `'DRAINING'`), `internal/domain/state.go:41` (`WorkerStatusDraining`), no production code sets it, and both `internal/storage/inmemory.go:410` (`w.Status = domain.WorkerStatusHealthy`) and `internal/storage/postgres/repository.go:511` (`status = 'HEALTHY'`) unconditionally reset status on heartbeat.
   - **G4:** Confirmed by code reading (consequence inferred). `internal/worker/container.go:64` calls `container.AdvertisedTasks` -> `SelfCheck` (`internal/executor/container/selfcheck.go:95`) -> `ReapStartup` (`internal/executor/container/reaper.go:82,98`), which lists all containers with `io.minicloud.managed=1` and `io.minicloud.worker_id=<WorkerID>` and runs `docker rm -f` on them, including a first live process's containers.
   - **G5:** Confirmed by code reading. `internal/storage/postgres/nodes.go:212` accepts telemetry whenever `t.session_id <> EXCLUDED.session_id OR t.seq < EXCLUDED.seq`, so N processes on one node interleave N streams.
   - **G6–G7, G10–G11:** Confirmed (`docs/protocol.md:607` vs `docs/roadmap.md:44` for G8; `docs/post-v1/OPEN_DECISIONS.md:33` for G10).
   - **G9 / FLAKY-6 `startNode`:** Confirmed by code reading. `internal/worker/node.go:70,101-103` (`startNode`) calls `registerNode` (`:181-202`), where a cancelled context returns `outRetry`; `apply` arms the retry timer and `startNode` returns `n, nil`. `Run` (`internal/worker/client.go:282-285`) then returns `nil` when `register` fails with `ctx.Err() != nil`. See **F-1** below for the exact log line in G9.

2. **Old workers (`v1.4.0` tag):**
   - Confirmed by code reading of `git show v1.4.0:internal/worker/client.go`:
     - `sendHeartbeat` (`:480-502`) reads only `resp.StatusCode` (`defer resp.Body.Close()`), so `"draining": true` in a 200 OK body is ignored.
     - `pollWork` (`:525-527`) maps `204 No Content` to `nil, domain.ErrNoQueuedJobs`, which `Run` (`:266-268`) handles silently by sleeping `IdlePollInterval` (200 ms), avoiding the `503 WORKER_UNHEALTHY` log spam (`:262-265`).
     - In `on` mode, `v1.4.0` uses the default HTTP client (`register` `:419-421` fails with TLS error or `"registration returned HTTP status 401"`), failing closed.

3. **Security:**
   - Drain/undrain routes (`POST /v1/admin/workers/{id}/drain`, `.../undrain`) are specified with `adminRoute` (`ScopeAdmin`, `internal/api/server.go:147,189`), registered only with `s.auth != nil` (unless OD-49 B), and audited (`worker.drained`, `worker.undrained`).
   - No node route writes `DRAINING` (`N2`), and `RecordHeartbeat` keeps `DRAINING` (`CASE`).
   - `internal/api/server.go:160-207` and `internal/api/auth_routes_internal_test.go:62` cover all 32 current routes; no existing route is missing from the scope table. See **F-2** for the route-count test touchpoint in V3-3b.

4. **No migration claim (Section 10):**
   - Confirmed for both repositories: Postgres `chk_workers_status` (`000001_initial_schema.sql:65-66`) already allows `'DRAINING'`, `audit_events` exists since `000017` (`000015` unused per `docs/PROJECT_STATE.md:14`), and `InMemoryRepository` has no status check constraint blocking `domain.WorkerStatusDraining`.

5. **Owner questions (`OD-20`, `OD-47` to `OD-51`):**
   - Confirmed: `OD-47` to `OD-51` are unused on `origin/main` (last used is `OD-46` in ADR-0025); `OD-20` is existing (`docs/post-v1/OPEN_DECISIONS.md:46`). Every question has concrete options with an `Example:` and `Consequences:`; none is decided inside ADR-0026.

6. **Slicing (Section 12):**
   - Confirmed: each slice (V3-3a to V3-3e, plus optional V3-3f) is buildable alone with `make gate` green, and V3-3b correctly waits on OD-49 and OD-50 (with V3-3d's `off` half able to start earlier).

## Findings

- **F-1 (minor) — G9 log message and location in Section 2.3:**
  - *Location:* `docs/adr/0026-node-agent-evolution.md:62`
  - *Evidence (confirmed by code reading):* Section 2.3 states that a stop during startup logs `"container task not advertised" from the failed self-check (internal/worker/container.go func startContainer)`. In `internal/executor/container/selfcheck.go:162` (`AdvertisedTasks`), a failed `SelfCheck` actually logs `"container self-check failed; not advertising the container task"` (`"container task not advertised"` in `internal/worker/container.go:54,61` is only for missing state directory or docker config directory creation failure).
  - *Suggested fix:* Update Section 2.3 line 62 to cite `internal/executor/container/selfcheck.go:162` (`"container self-check failed; not advertising the container task"`).

- **F-2 (minor) — Route-count test touchpoint for V3-3b:**
  - *Location:* `docs/adr/0026-node-agent-evolution.md:239,288`
  - *Evidence (confirmed by code reading):* `internal/api/auth_routes_internal_test.go:62-63` asserts `len(s.access) == 32`. Adding the two admin drain routes in V3-3b will require updating that expected count to 34.
  - *Suggested fix:* Note `internal/api/auth_routes_internal_test.go` in V3-3b's scope/owned files when implementing.

## Gates run on `agent/gemini/V3-3-ADR-audit`

- `make test-docs`: `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.845s`
- `make gate`: `PASS 1024 SKIP 258 FAIL 0`, `DB COVERAGE OK: 799 database skips, each in exactly one target` (`GATE PASSED`).
