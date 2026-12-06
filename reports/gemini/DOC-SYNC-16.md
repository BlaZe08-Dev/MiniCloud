Task: DOC-SYNC-16
Branch: agent/gemini/DOC-SYNC-16
Work tip (last commit before this report): 8b1bad7
Date: 2026-12-06

# DOC-SYNC-16: record V2-3e, BENCH-FIX-1, s6 results, and V2-3f investigation

Docs and kept benchmark result files only. No production or test code was modified.

## Kept results copy and verification

Command run:
```
cp ~/Downloads/s6-sim-20261206-cb13a81.json ~/Downloads/s6-sim-20261206-cb13a81.md ~/Downloads/s6-real-20261206-cb13a81.json ~/Downloads/s6-real-20261206-cb13a81.md docs/benchmarks/ && ls -la docs/benchmarks/s6-* && grep -E '"commit"|"dirty"|commit:|dirty:' docs/benchmarks/s6-sim-20261206-cb13a81.json docs/benchmarks/s6-real-20261206-cb13a81.json docs/benchmarks/s6-sim-20261206-cb13a81.md docs/benchmarks/s6-real-20261206-cb13a81.md | head -n 20
```

Real output:
```
-rw-r--r-- 1 neelesh neelesh   88347 Dec  6 16:02 docs/benchmarks/s6-real-20261206-cb13a81.json
-rw-r--r-- 1 neelesh neelesh    2449 Dec  6 16:02 docs/benchmarks/s6-real-20261206-cb13a81.md
-rw-r--r-- 1 neelesh neelesh 1462916 Dec  6 16:02 docs/benchmarks/s6-sim-20261206-cb13a81.json
-rw-r--r-- 1 neelesh neelesh   14972 Dec  6 16:02 docs/benchmarks/s6-sim-20261206-cb13a81.md
docs/benchmarks/s6-sim-20261206-cb13a81.json:    "commit": "cb13a81831b70d19ed8dffd5c4f88a2e27dd5616",
docs/benchmarks/s6-sim-20261206-cb13a81.json:    "dirty": false,
docs/benchmarks/s6-real-20261206-cb13a81.json:    "commit": "cb13a81831b70d19ed8dffd5c4f88a2e27dd5616",
docs/benchmarks/s6-real-20261206-cb13a81.json:    "dirty": false,
```

## Changes by file

- `docs/benchmarks/s6-sim-20261206-cb13a81.json`, `docs/benchmarks/s6-sim-20261206-cb13a81.md`, `docs/benchmarks/s6-real-20261206-cb13a81.json`, `docs/benchmarks/s6-real-20261206-cb13a81.md`: copied verbatim from `~/Downloads/` (`commit`: `cb13a81831b70d19ed8dffd5c4f88a2e27dd5616`, `dirty`: `false`).
- `docs/adr/0023-resource-aware-placement.md`: added Section 24 (`Amendment 2026-12-06: V2-3e results and the head-of-line stall`) covering the built `s6` design (`f6571a0`, audit `25c78d1` APPROVE, `BENCH-FIX-1` `cb13a81`), the kept `s6` results, the OV-13 verdict (`"smoothing is a candidate"`), OD-22 (no smoothing now; investigate and fix the stall first), the `V2-3f-investigate` (`b88da34`) stall finding and investigation, and `V2-3g` (planned). Added `[Superseded by Section 24]` notes to Section 11 and the `V2-3e` table row.
- `docs/benchmarks/README.md`: updated the `s6` scenario pointer and added the `s6 results` subsection with the two kept result sets, filename-overwrite note (`BENCH-FIX-2` planned), measured summary table, OV-13/OD-22 summary, unmeasured items, and the once-seen `503 NO_WORKERS_AVAILABLE` note (cause unproven).
- `docs/agents/handoffs/V2-2.md`: added the `2026-12-06` kept-by-orchestrator-decision line for `s6-sim-20261206-cb13a81` and `s6-real-20261206-cb13a81`.
- `docs/agents/TASKS.md`: moved `V2-3e` and `V2-3f-investigate` to Done; added `BENCH-FIX-1` to Done; added `BENCH-FIX-2` and `V2-3g` to Active as planned (not started, Claude Code builder / Gemini auditor); added Done task details for `V2-3f-investigate`, `V2-3e`, and `V2-3d2b`.
- `docs/PROJECT_STATE.md`: updated `Current milestone`, `Current implementation task`, and `Current baseline` (`b88da34` with Gemini's `make gate` measurement `834/224/0`, `DB COVERAGE OK: 567`).
- `README.md`: updated the `Living status & roadmap` line.
- `docs/roadmap.md`: updated overview, section 2a intro, and `V2-3` row (left `V2-4` Redis line untouched).
- `CHANGELOG.md`: under `[Unreleased]`, added `V2-3e` and kept `s6` results (`Added`), `BENCH-FIX-1` (`Fixed`), and the head-of-line stall under `Known limitations` until `V2-3g` (planned) merges.

## Quality gate (`make gate`)

Command run after all documentation edits:
```
make gate > /tmp/gate-docsync16-final.log 2>&1; RC=$?; tail -15 /tmp/gate-docsync16-final.log; echo "EXIT=$RC"
```

Real output:
```
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 567 database skips, each in exactly one target
PASS 834 SKIP 224 FAIL 0
-- tail of .gate.log
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.034s
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 567 database skips, each in exactly one target
GATE PASSED (224 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
EXIT=0
```

## Not verified

- `make test-db`, `make test-security`, `make test-compat`, and `make test-outage` were not run (docs-only task; no Go or SQL file was changed).
