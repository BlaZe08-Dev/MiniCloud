Task: DOC-SYNC-18
Branch: agent/gemini/DOC-SYNC-18
Work tip (last commit before this report): 883e941
Date: 2026-12-08

# DOC-SYNC-18: record V2-3h-measure, V2-3h, V2-3h-audit, V2-3i, V2-3i-audit, and two owner decisions

Docs only. No production or test code was modified.

## Verified before writing

1. **Merge commits and parents on `origin/main` (PRs #110–#114):**
   - PR #110: `19a01e633585a343b7eee5e58020f4979aa2b65b` (`19a01e6`, parents `05310d7`, `4567e72`) — `V2-3h-measure` (matches 102b).
   - PR #111: `f55139327152ddd203a645f4285e29d24ac56cba` (`f551393`, parents `19a01e6`, `7a375c5`) — `V2-3h`, migration `000010` (matches 102b).
   - PR #112: `86081e6f80a99919415396e5cc8cb6ebbd0a7b67` (`86081e6`, parents `f551393`, `524154b`) — `V2-3h-audit` (matches 102b).
   - PR #113: `3f7cdbd01f441f564730e5277fd52d59ea11737b` (`3f7cdbd`, parents `86081e6`, `68894a6`) — `V2-3i`, migration `000011` (matches 102b).
   - PR #114: `47a48d72e3ff9fde929491340de5bbe5f77f39b7` (`47a48d7`, parents `3f7cdbd`, `d03c871`) — `V2-3i-audit` (checked from `git log`; `reports/gemini/V2-3i-audit.md` exists on `origin/main`).
2. **Migration files:**
   - `internal/storage/postgres/migrations/000010_dispatch_no_req_index.sql` exists and defines `CREATE INDEX idx_jobs_dispatch_no_req ON jobs (created_at ASC, id ASC) WHERE state IN ('QUEUED', 'RETRYING') AND req_memory_mb IS NULL AND req_os IS NULL AND req_arch IS NULL;`.
   - `internal/storage/postgres/migrations/000011_dispatch_waiting_index.sql` exists and defines `CREATE INDEX idx_jobs_dispatch_waiting ON jobs (created_at ASC, id ASC) WHERE state IN ('QUEUED', 'RETRYING');`.

## Changes by file

- `docs/adr/0023-resource-aware-placement.md`: added Section 26 (`Amendment 2026-12-08: Dispatch indexes (V2-3h and V2-3i) and owner decisions`) recording the two owner decisions (2026-12-06 Redis / V2-4; 2026-12-08 `fifo_pull` first read), `V2-3h-measure`, `V2-3h`, `V2-3h-audit`, `V2-3i`, `V2-3i-audit`, and the migration release note; added `[Superseded by Section 26]` notes in Section 25 where `V2-3g` said no index/migration and `F-V2-3g-audit-1` said no index now.
- `docs/post-v1/OPEN_DECISIONS.md`: recorded the 2026-12-06 owner decision on `OD-18` (V2 released without Redis; V2-4 is a separate decision after the release). Both owner decisions are recorded in `docs/adr/0023-resource-aware-placement.md` Section 26.
- `docs/PROJECT_STATE.md`: updated `Current milestone`, `Current implementation task` (including `Next migration number: 000012`), and `Current baseline` (`47a48d7`, `make gate` `855/239/0`, `DB COVERAGE OK: 660`).
- `docs/roadmap.md`: updated overview, section 2a intro, and `V2-3` row with `V2-3h-measure`, `V2-3h`, `V2-3i`, their audits, schema version 11, remaining V2 items (V2 gate, then release), and the 2026-12-06 V2-4 (Redis) owner decision.
- `docs/security/test-plan.md`: marked the Redis Streams / message-broker rows in Section 2.1 (`Duplicate Message Delivery` Redis Streams part, and `Broker Interruption & Reconnection`) as deferred with `V2-4` (owner, 2026-12-06), not part of the V2 release; left the in-memory queue evidence unchanged.
- `docs/agents/TASKS.md`: updated the `Next migration number` touch-point row to `000012`; moved `V2-3h-measure`, `V2-3h`, `V2-3h-audit`, `V2-3i`, and `V2-3i-audit` to `Done` (one row each with PR and merge commit) and moved their detail sections to `Done task details`; added `DOC-SYNC-18` row and entry in `Active`.

## Quality gates

- `make test-docs` (run on edited working tree):
  ```
  go test ./tests/docs
  ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.714s
  ```
- `make gate` on committed work tip `883e941`:
  ```
  EXIT=0
  ok:     go version go1.27.4
  ok:     gofmt -l .
  ok:     go vet ./...
  ok:     go build ./...
  ok:     make test-docs
  ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
  ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
  PASS 855 SKIP 239 FAIL 0
  DB COVERAGE OK: 660 database skips, each in exactly one target
  GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
  ```
- **Disclosed pre-existing flake during first `make gate` run on `883e941`:** `TestWorker_Check_CheckMu_Barrier` (`internal/worker/resource_check_fix2_test.go:163`) failed once (`declines [probe_unknown] executions 1 probe calls 1; want [memory], 1, 2`, `PASS 854 SKIP 239 FAIL 1`). Immediate isolated rerun (`go test -v -race -count=1 -run '^TestWorker_Check_CheckMu_Barrier$' ./internal/worker`) passed in `0.20s`, and the full `make gate` rerun on `883e941` passed (`855/239/0`).

## Not verified

- `make test-db`, `make test-security`, `make test-compat`, and `make test-outage` were not run (docs-only task; no Go or SQL file was changed).
