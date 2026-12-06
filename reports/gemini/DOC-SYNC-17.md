Task: DOC-SYNC-17
Branch: agent/gemini/DOC-SYNC-17
Work tip (last commit before this report): 1b7ddbd
Date: 2026-12-06

# DOC-SYNC-17: record BENCH-FIX-2, V2-3g, their audits, and after-fix s6 benchmark

Docs and kept benchmark result files only. No production or test code was modified.

## Verified before writing

1. **Merge commits and parents on `origin/main`:**
   - PR #105: `64a11cf` (parents `099fed3`, `1847849`) — matches 95b.
   - PR #106: `921af73` (parents `64a11cf`, `13627f1`) — matches 95b.
   - PR #107: `133fcc4` (parents `921af73`, `6c36d14`) — matches 95b.
   - PR #108: `62ef868` (parents `133fcc4`, `af27236`) — matches 95b.
2. **Kept benchmark files (`~/mcbench-s6-after/s6-20261206-62ef868.*`):**
   - `s6-20261206-62ef868.json`: 1,483,397 bytes, sha256 (first 16 hex) `b4cac3474ff0c6ac`, `"commit": "62ef868145acef683a6459ab501bd83f7b4508c0"`, `"dirty": false`.
   - `s6-20261206-62ef868.md`: 14,949 bytes, sha256 (first 16 hex) `e901c1fe38309d37`.
   - Copied to `docs/benchmarks/s6-sim-20261206-62ef868.json` and `docs/benchmarks/s6-sim-20261206-62ef868.md` (hand-renamed `-sim` to sit next to `s6-sim-20261206-cb13a81.*`).

## Changes by file

- `docs/benchmarks/s6-sim-20261206-62ef868.json`, `docs/benchmarks/s6-sim-20261206-62ef868.md`: copied verbatim from `~/mcbench-s6-after/s6-20261206-62ef868.*`.
- `docs/adr/0023-resource-aware-placement.md`: added Section 25 (`Amendment 2026-12-06: V2-3g stall fix, BENCH-FIX-2, and after-fix s6 benchmark`) and `[Superseded by Section 25]` notes on the V2-3e table row and in Section 24 where `BENCH-FIX-2`, `V2-3g`, and OV-13 `"smoothing is a candidate"` were recorded.
- `docs/benchmarks/README.md`: added `s6-real-` and no-overwrite naming note; added kept `s6` files table (`s6-sim-20261206-cb13a81.*`, `s6-real-20261206-cb13a81.*`, `s6-sim-20261206-62ef868.*`); recorded before/after `s6` numbers, single-run-on-one-machine note, hand-rename note, OV-13 (`"smoothing not needed by these signals"`), OD-22 standing, open script 3 demand wait / 26 FAILED, and unproven notes (`get node: HTTP 404` startup case in `s6 -real` and 16 `503 NO_WORKERS_AVAILABLE` poll errors seen once in script 5 of run 1).
- `docs/agents/handoffs/V2-2.md`: added kept-by-orchestrator-decision line for `s6-sim-20261206-62ef868`.
- `docs/agents/TASKS.md`: moved `BENCH-FIX-2`, `BENCH-FIX-2-audit`, `V2-3g`, and `V2-3g-audit` to Done (one row each with PR and merge commit) and moved their detail sections to Done task details; added `DOC-SYNC-17` to Active.
- `docs/roadmap.md`: updated overview, section 2a intro, and `V2-3` row with `BENCH-FIX-2`, `V2-3g`, their audits, after-fix `s6`, and remaining V2 items.
- `docs/PROJECT_STATE.md`: updated `Current milestone`, `Current implementation task`, and `Current baseline` (`62ef868`, `make gate` `855/229/0`, `DB COVERAGE OK: 650`).

## Quality gates

- `make test-docs` (run on edited working tree):
  ```
  go test ./tests/docs
  ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.753s
  ```
- `make gate` on committed work tip `1b7ddbd`:
  ```
  ok:     go version go1.27.4
  ok:     gofmt -l .
  ok:     go vet ./...
  ok:     go build ./...
  ok:     make test-docs
  ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
  ok:     DB COVERAGE OK: 650 database skips, each in exactly one target
  PASS 855 SKIP 229 FAIL 0
  DB COVERAGE OK: 650 database skips, each in exactly one target
  GATE PASSED (229 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
  EXIT=0
  ```
- **Disclosed pre-existing flake during first `make gate` run (uncommitted tree):** `TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal` (`internal/worker/zz_audit_v23d2b_test.go:784`) failed once (`declines=1 results=2 renews=0`, `PASS 854 SKIP 229 FAIL 1`). Immediate isolated rerun (`go test -v -race -count=1 -run TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal ./internal/worker`) passed in `0.04s`, and the full `make gate` run on `1b7ddbd` passed (`855/229/0`).

## Not verified

- `make test-db`, `make test-security`, `make test-compat`, and `make test-outage` were not run (docs-only task; no Go or SQL file was changed).


## Fix round 1 (2026-12-06)

- Work tip for fix round 1: `0cdd766`.
- **`docs/agents/TASKS.md`:** Removed the stray second header separator (`|---|---|---|`) between `BENCH-FIX-2` and `V2-3f-investigate` in the Done table, and added `TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal` (`internal/worker/zz_audit_v23d2b_test.go`) as a `[Proposed, candidate for FLAKY-5]` item in `## Not started, not approved`.
  ```
  $ grep -n '^|---' docs/agents/TASKS.md
  14:|---|---|---|
  26:|---|---|---|---|---|---|
  43:|---|---|---|
  ```
  (One separator per table: Reserved shared touch points, Active, Done.)
- **`docs/PROJECT_STATE.md` & `docs/roadmap.md`:** Recorded `TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal` (`internal/worker/zz_audit_v23d2b_test.go`) under `Known flakes` in `docs/PROJECT_STATE.md` (failed once in `make gate` on an uncommitted docs-only tree with `declines=1 results=2 renews=0`, `PASS 854 SKIP 229 FAIL 1`; passed on an isolated rerun in `0.04s` and in the next full `make gate`; cause not investigated; candidate for `FLAKY-5` `[Proposed]`), and noted the candidate wherever `FLAKY-5` is named in `docs/PROJECT_STATE.md` and `docs/roadmap.md`.
