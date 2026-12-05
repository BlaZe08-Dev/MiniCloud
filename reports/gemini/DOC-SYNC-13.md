Task: DOC-SYNC-13
Branch: agent/gemini/DOC-SYNC-13
Work tip (last commit before this report): cf7c199
Date: 2026-12-06

# DOC-SYNC-13 Report

## Files changed and amendment conventions

- `docs/adr/0023-resource-aware-placement.md`: appended `## 21. Amendment 2026-12-06: V2-3d1 results` after Section 20, following Section 20's convention (bold lead, `[Decided: ...]`, `Section X's text is unchanged`). Records orchestrator decisions 1 to 5, 7 (known flake), and 8 (measured query cost), plus known gaps from `reports/claude/V2-3d1.md` and `reports/gemini/V2-3d1-audit.md`.
- `docs/adr/0015-retry-policy-and-failure-classification.md`: added a new dated `## Amendment 2026-12-06 (V2-3d1)` section (existing `## Amendment 2026-12-05 (V2-3c)` is for V2-3c, not V2-3d1) containing **AM-5** with `[Decided: shipped in V2-3d1, merge 8472e1e, audited]`.
- `docs/adr/0014-lease-model-and-expiry.md`: added a new dated `## Amendment 2026-12-06 (V2-3d1)` section (existing `## Amendment 2026-12-01` is for C1, not V2-3d1) containing **AM-8** with `[Decided: shipped in V2-3d1, merge 8472e1e, audited]`.
- `docs/state-machine.md`: added a new dated `## Amendment 2026-12-06 (V2-3d1)` section (existing `## Amendment 2026-12-05 (V2-3c)` is for V2-3c, not V2-3d1) containing **AM-12, cap part** (Invariants 2, 4, 5) with `[Decided: shipped in V2-3d1, merge 8472e1e, audited]`.
- `docs/agents/TASKS.md`: moved V2-3d1 from Active to Done (`PR #90, merge commit 8472e1e, audit PR #91, merge commit 522d8f2 (PASS with findings)`), released `internal/domain`, `internal/storage`, and `internal/storage/storagetest` holds (`Released by V2-3d1 (merge commit 8472e1e)`). Added no V2-3d2 entry.
- `docs/PROJECT_STATE.md`: updated Section 0 date (`2026-12-06`), current milestone, current implementation task (`V2-3d2` next, not started), current baseline (`522d8f2`), next migration number (`000010`), and added `- **Known flakes:**`.
- `README.md`: updated Status line to reflect V2-3 slices a, b, c, d1 merged and audited (2026-12-06), V2-3d2 and V2-3e remaining.
- `docs/roadmap.md`: updated overview, Section 2a intro, and V2-3 table row to reflect V2-3d1 merged and audited (2026-12-06), V2-3d2 and V2-3e remaining.

## Sources for every number in `docs/PROJECT_STATE.md`

- `8472e1e`, `PR #90`, `522d8f2`, `PR #91`, `8e307d4`: `~/Downloads/75_DOC-SYNC-13_gemini.md`, `git log`, `reports/gemini/V2-3d1-audit.md`.
- `723/204/0`, `DB COVERAGE OK: 531`, `316/0/0`: `reports/gemini/V2-3d1-audit.md`, `~/Downloads/75_DOC-SYNC-13_gemini.md` (`723/204/0` and `531` also re-executed on `cf7c199` tree).
- `84/0/0`, `v1.3.0`, `v1.2.0` compat pass, schema `9`: `reports/claude/V2-3d1.md`, `reports/gemini/V2-3d1-audit.md`, `~/Downloads/75_DOC-SYNC-13_gemini.md`.
- `3/0/0` (`make test-outage CONFIRM=minicloud-postgres` on `8e307d4`): `~/Downloads/75_DOC-SYNC-13_gemini.md`.
- `18 of 18` builder mutants killed: `reports/claude/V2-3d1.md`, `~/Downloads/75_DOC-SYNC-13_gemini.md`.
- `20` audit mutants, `18` killed, `2` survived: `reports/gemini/V2-3d1-audit.md`, `~/Downloads/75_DOC-SYNC-13_gemini.md`.
- `d4f79b0`, `77dd70f`, `F-V2-3d1-audit-1..3`, `cmd/mc/failure.go:20`, `tests/internal/sectest/invariants.go:40`: `reports/claude/V2-3d1.md`, `reports/gemini/V2-3d1-audit.md`, `~/Downloads/75_DOC-SYNC-13_gemini.md`.
- `000010` next migration number: `docs/PROJECT_STATE.md`, `docs/agents/TASKS.md`, `~/Downloads/75_DOC-SYNC-13_gemini.md`.
- Flake counts (`884c6b0`: `18 of 1000`; `8472e1e`: `9 of 1000`, `1 of 50`; `884c6b0`: `0 of 100`; builder gate: `1`; builder isolated: `0 of 15`): `~/Downloads/75_DOC-SYNC-13_gemini.md` (decision 7), `reports/claude/V2-3d1.md`, `reports/gemini/V2-3d1-audit.md`.

## Commands run + real output

`make test-docs`:
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.653s
test-docs rc=0
```

`make gate`:
```
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 531 database skips, each in exactly one target
PASS 723 SKIP 204 FAIL 0
-- tail of .gate.log
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.033s
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 531 database skips, each in exactly one target
GATE PASSED (204 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
gate rc=0
```

## Diff stat (`git diff --stat 522d8f2`)

```
 README.md                                          |  2 +-
 docs/PROJECT_STATE.md                              |  9 +++++----
 docs/adr/0014-lease-model-and-expiry.md            |  6 ++++++
 ...0015-retry-policy-and-failure-classification.md |  6 ++++++
 docs/adr/0023-resource-aware-placement.md          | 11 +++++++++++
 docs/agents/TASKS.md                               | 22 +++++++++++-----------
 docs/roadmap.md                                    |  6 +++---
 docs/state-machine.md                              |  6 ++++++
 8 files changed, 49 insertions(+), 19 deletions(-)
```

Plus this report `reports/gemini/DOC-SYNC-13.md` committed alone.

## Question

`docs/PROJECT_STATE.md` did not previously have a known-flake list (`TestConcurrency_RenewalPanicTreatsLeaseAsLost` and `TestLocalCore_MultiProcessIntegration` were in `docs/agents/TASKS.md`, and `TestPollTiming_RealClockSleeps` was in `reports/claude/V2-0b.md` and `docs/agents/reviews/V2-0b.md`). I added a `- **Known flakes:**` bullet in `docs/PROJECT_STATE.md` Section 0 listing `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` alongside those three tests. Should it stay in `docs/PROJECT_STATE.md` Section 0 or move elsewhere?
