# Task board

Owner merges. Orchestrator writes specs. One builder per task. A file owned by an
active task may not be edited by any other task.

Builder rule (AGENTS.md section 7): Claude Code builds complex and hard tasks; Gemini
builds the rest. The other agent audits.

Report file rule (AGENTS.md section 8): Every agent, before its final chat message, writes its final report to a new file `reports/<agent>/<TASK-ID>.md` at the repo root, commits it alone (`docs(report): ...`), pushes, then sends the final message.

## Reserved shared touch points

| Resource | Held by | Notes |
|---|---|---|
| Next migration number | none | `000012_decline_container_unavailable.sql` merged with V3-1b (PR #140, merge commit `bc29e22`); later merged: `000013`, `000014`, `000016`, `000017`; `000015` is unused and is not used later; next migration number is `000018` (`000011_dispatch_waiting_index.sql` merged with V2-3i, PR #113 `3f7cdbd`) |
| `go.mod` / `go.sum` | none | Released by GO-127 (merge commit 0510405): `go 1.27.4`, no `toolchain` line |
| `internal/domain` | none | Released by V2-3d2a (merge commit `a9802eb`) |
| `internal/storage` | none | Released by V2-3d2a (merge commit `a9802eb`) |
| `internal/storage/storagetest` | none | Released by V2-3d2a (merge commit `a9802eb`) |
| `internal/api`, `internal/coordinator`, `cmd` | none | Released by V2-3d2a (merge commit `a9802eb`) |
| `docs/security/findings.md` | none | Released; numbers proposed in handoffs are provisional and `docs/security/findings.md` is the authority |

## Active

| ID | Title | Builder | Auditor | Branch | Status |
|---|---|---|---|---|---|

## Done

| ID | Title | Merged in |
|---|---|---|
| V3-1d2-audit | Audit V3-1d2 lifecycle tests, setuid probe, /dev/shm, overhead, and F-V3-1d1-audit-1 | PR #148, merge commit 8b36b64 (APPROVE, no findings); auditor: Gemini |
| V3-1d2 | Lifecycle tests, setuid probe, /dev/shm and overhead measurement (second half of ADR-0024 V3-1d) | PR #147, merge commit a3372a0, audit PR #148, merge commit 8b36b64; builder: Claude Code; auditor: Gemini |
| V3-1d1-audit | Audit V3-1d1 make test-docker, escape probes, limit tests, and F-V3-1c-audit-1 | PR #146, merge commit c4dcfd0 (APPROVE); auditor: Gemini |
| V3-1d1 | make test-docker, escape probes, limit tests (first half of ADR-0024 V3-1d) | PR #145, merge commit b61f63e, audit PR #146, merge commit c4dcfd0; builder: Claude Code; auditor: Gemini |
| V3-1c-audit | Audit V3-1c stop path, orphan reapers, test_run label, and self-check order | PR #144, merge commit c967c95 (APPROVE); auditor: Gemini |
| V3-1c | Container stop path (ADR-0024 7.4) and orphan reapers (7.6), not enabled | PR #143, merge commit 6a02d98, audit PR #144, merge commit c967c95; builder: Claude Code; auditor: Gemini |
| V3-1-MEASURE-audit | Audit V3-1-MEASURE rootless verify fix, real-daemon tests, ADR-0024, and runbook | PR #142, merge commit ea28977 (APPROVE, no findings); auditor: Gemini |
| V3-1-MEASURE | Fix verify for rootless, re-run probes P1 to P12 under mcworker, record facts | PR #141, merge commit c18b023, audit PR #142, merge commit ea28977; builder: Claude Code; auditor: Gemini |
| V3-1b-audit | Audit V3-1b Docker CLI runner, executor/worker changes, self-check, and migration 000012 | merged into V3-1b (`d512ba3`), PR #140, merge commit bc29e22; auditor: Gemini |
| V3-1b | Docker CLI runner, executor and worker changes, self-check, decline reason container_unavailable | PR #140, merge commit bc29e22 (includes V3-1b-audit `d512ba3`); builder: Claude Code; auditor: Gemini |
| DOC-SYNC-20 | Record WORKER-REPOLL, TEST-HYGIENE-2, ADR-0024 acceptance, V3-1r, V3-1a, and Docker apt note (docs only) | PR #139, merge commit 9b5908c; builder: Gemini; auditor: orchestrator review |
|---|---|---|
| TEST-HYGIENE-1-audit | Light audit of TEST-HYGIENE-1 (test only) | PR #128, merge commit 01f06ec (APPROVE WITH FINDINGS); auditor: Claude Code |
| TEST-HYGIENE-1 | No leftover test processes (Pdeathsig), fewer timing-sensitive tests (FLAKY-6) (test only) | PR #127, merge commit d1a837a, audit PR #128, merge commit 01f06ec; builder: Claude Code (claude2); auditor: Claude Code (claude) |
| RR-WAKE-audit | Audit the round_robin wake-on-freed-slot change (RR-WAKE) | PR #126, merge commit a3e88b1 (APPROVE, no findings); auditor: Gemini |
| RR-WAKE | round_robin runs an assignment pass when a worker slot frees | PR #125, merge commit a970e4c, audit PR #126, merge commit a3e88b1; builder: Claude Code; auditor: Gemini |
| AGENTS-1 | AGENTS.md rules for a third agent (claude2) and parallel work (docs only) | PR #124, merge commit 5f9d133; builder: Gemini; auditor: orchestrator review |
| REL-7-audit | Audit the v1.4.0 release preparation before the owner tags | PR #122, merge commit 3a8b91b; released as v1.4.0 (tag on 3a8b91b, 2026-12-08); auditor: Gemini |
| REL-7 | Prepare release v1.4.0 (the owner tags and publishes) | PR #121, merge commit 4f67fbc; audit PR #122, merge commit 3a8b91b; builder: Claude Code; auditor: Gemini (REL-7-audit) |
| DOC-SYNC-18 | Record V2-3h-measure, V2-3h, V2-3h-audit, V2-3i, V2-3i-audit, and two owner decisions (docs only) | PR #115, merge commit 340061b; builder: Gemini; auditor: orchestrator review |
| DOC-SYNC-17 | Record BENCH-FIX-2, V2-3g, their audits, after-fix s6 benchmark, and orchestrator decisions (docs only) | PR #109, merge commit 05310d7; builder: Gemini; auditor: orchestrator review |
| REL-6 | Record the v1.3.0 release (docs only) | merge commit 2c30a90; builder: Gemini; auditor: orchestrator review |
| FLAKY-5-audit | Audit FLAKY-5 (`sampleMemory` fix and four test fixes) | PR #120, merge commit ee44780; auditor: Gemini |
| FLAKY-5 | Fix three worker test flakes (one a production race in `sampleMemory`) and `two_workers_never_share` before v1.4.0 | PR #119, merge commit 0462522; builder: Claude Code; auditor: Gemini (FLAKY-5-audit) |
| GATE-3-followups | Two pre-v1.4.0 investigations (`two_workers_never_share` flake, `round_robin` vs `fifo_pull` throughput) (docs/report only) | PR #118, merge commit 66e834e; builder: Gemini; auditor: orchestrator review |
| GATE-3 | V2 release gate (`v1.4.0`): burst and worker-saturation stress tests (`tests/stress/`, `make test-stress`) | PR #117, merge commit a76cff8; builder: Claude Code; auditor: orchestrator review |
| FLAKY-5-investigate | Investigate three worker test flakes before v1.4.0 (docs/report only) | PR #116, merge commit 6e89147; builder: Gemini; auditor: orchestrator review |
| V2-3i-audit | Audit V2-3i (`idx_jobs_dispatch_waiting`, migration `000011`) | PR #114, merge commit 47a48d7 (APPROVE, no findings); auditor: Gemini |
| V2-3i | Add `idx_jobs_dispatch_waiting` (migration `000011`) so the `fifo_pull` first read does not walk finished jobs | PR #113, merge commit 3f7cdbd, audit PR #114, merge commit 47a48d7 (APPROVE, no findings); builder: Claude Code; auditor: Gemini |
| V2-3h-audit | Audit V2-3h (`idx_jobs_dispatch_no_req`, migration `000010`) | PR #112, merge commit 86081e6 (APPROVE WITH FINDINGS); auditor: Gemini |
| V2-3h | Add `idx_jobs_dispatch_no_req` (migration `000010`) for the V2-3g second reads | PR #111, merge commit f551393, audit PR #112, merge commit 86081e6 (APPROVE WITH FINDINGS); builder: Claude Code; auditor: Gemini |
| V2-3h-measure | Measure V2-3g second-read cost with finished jobs and evaluate `idx_jobs_dispatch_no_req` (measurement only) | PR #110, merge commit 19a01e6; builder: Gemini; auditor: orchestrator review |
| V2-3g-audit | Audit V2-3g backfill read with PostgreSQL/in-memory parity, concurrency, deep-backlog EXPLAIN, and mutation proofs | PR #108, merge commit 62ef868 (APPROVE WITH FINDINGS); auditor: Gemini |
| V2-3g | Fix the head-of-line stall: one backfill read for jobs with no requirements behind a full blocked window | PR #107, merge commit 133fcc4; builder: Claude Code; auditor: Gemini |
| BENCH-FIX-2-audit | Audit BENCH-FIX-2 with real binaries, race tests, and mutation proofs | PR #106, merge commit 921af73 (APPROVE); auditor: Gemini |
| BENCH-FIX-2 | Make `mcbench` safe to run and re-run: no overwritten result, SIGINT/SIGTERM cleanup, symlink-proof `-dry-run` guard (harness only) | PR #105, merge commit 64a11cf; builder: Claude Code; auditor: Gemini |
| V2-3f-investigate | Investigate s6 head-of-line stall, FAILED jobs, ADR-0023 limits, and 503 poll errors (investigation only) | PR #103, merge commit b88da34; builder: Gemini; auditor: orchestrator review |
| BENCH-FIX-1 | `mcbench` records `idle_check: "overridden"` for `-max-load` above 1.0 | PR #102, merge commit cb13a81; builder: Claude Code; auditor: orchestrator review |
| V2-3e | ADR-0023 Section 11: `mcbench s6`, the flip-flop benchmark (harness only; owner ran on cb13a81) | PR #99, merge commit f6571a0, audit PR #101, merge commit 25c78d1 (APPROVE); builder: Claude Code; auditor: Gemini |
| V2-3d2b | ADR-0023 slice d2b: worker side of the wire (`checks_resources`, final memory check, decline delivery and fallback, fix round 1) | PR #96, merge commit 94562bc, audit PR #97, merge commit 258c13a (PASS with minor follow-ups); builder: Claude Code; auditor: Gemini; fix round 2: PR #98, merge commit 0a94405 |
| V2-3d2a | ADR-0023 slice d2a: coordinator side of the wire | PR #93, merge commit a9802eb, audit PR #94, merge commit dc3e033 (PASS with findings); builder: Claude Code; auditor: Gemini |
| V2-3d1 | ADR-0023 slice 4: decline in storage | PR #90, merge commit 8472e1e, audit PR #91, merge commit 522d8f2 (PASS with findings); builder: Claude Code; auditor: Gemini |
| V2-3c | ADR-0023 slice 3: admission and unplaceable jobs | PR #87, merge commit efcfb7b, audit PR #88, merge commit 1d16453 (PASS with findings); builder: Claude Code; auditor: Gemini |
| V2-3b | ADR-0023 slice 2: migration 000009 and snapshots | merge commit 2e5c21e, audit merge commit 07cecde (PASS with findings); builder: Claude Code; auditor: Gemini |
| V2-3a | ADR-0023 slice 1: domain and config | merge commit 76083d2; builder: Claude Code; auditor: Gemini |
| REL-5 | Prepare release v1.3.0 (the owner tags and publishes) | merge commit df991fe, audit merge commit 459ff4f; released as v1.3.0 (tag on 459ff4f, 2026-12-03); builder: Claude Code; auditor: Gemini |
| V2-3-ADR | ADR-0023 resource-aware placement (V2-3 design; accepted, design only) | merge commit d6e7b7d, audit merge commit fc62bac; builder: Claude Code; auditor: Gemini |
| REL-5-PREP | v1.3.0 preparation: draft notes (`NEXT-notes.md`), CHANGELOG GATE-1/GATE-2 entries, checklist findings (docs only) | merge commit 108df8a; builder: Gemini; auditor: orchestrator review |
| C4 part 1 | Coordinator DB path and `Service.mu` measurement harness (`make bench-db`, build tag `benchdb`; measurement only, no result recorded) | merge commit 36e0c84; builder: Claude Code; auditor: orchestrator review |
| DOC-SYNC-9 | Record GATE-2, DOC-SYNC-8 and V2-3-INPUTS, plus one release-notes correction (docs only) | merge commit b08b238; builder: Gemini; auditor: orchestrator review |
| V2-3-INPUTS | V2-3 design inputs brief (docs only) | merge commit 2d3f2fd; builder: Gemini; auditor: orchestrator review |
| GATE-2 | Makefile, scripts, test lists, and `docs/testing-postgres.md` (`scripts/check-db-coverage.sh` runs inside `make gate`, failing when any database test runs in zero or two database targets; `DB_INTEGRATION_TESTS` prefix rule removed) | merge commit 8b03e51; builder: Claude Code; auditor: orchestrator review (no audit) |
| DOC-SYNC-8 | Deferred DOC-AUDIT-2 findings, C3/C3b records, and V2-3 owner answers (docs only) | merge commit accb26b; builder: Gemini; auditor: orchestrator review |
| C3b | Reject invalid UTF-8 in `POST /v1/jobs` bodies (SEC-071 fixed for new jobs; includes owner-approved scope extension rewriting `TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho` under the same name to pin the closed submit route) | merge commit 3434d1d, audit merge commit 0d78974; builder: Claude Code; auditor: Gemini |
| C3 | Request JSON decoding hardening (OD-27; SEC-038, SEC-039 fixed) | merge commit 9d62e3e, audit merge commit c844a4b; builder: Claude Code; auditor: Gemini |
| DOC-SYNC-7 | Fix DOC-AUDIT-2 findings in non-C3 files (docs only) | merge commit f8d96c2; builder: Gemini; auditor: orchestrator review |
| DOC-AUDIT-2 | Read-only docs drift audit after v1.2.0 | merge commit ee69611; builder: Gemini; auditor: orchestrator review |
| C3-PROBE | Characterize request JSON decoding on the seven decode paths (OD-27) | merge commit 98ad488; builder: Claude Code; auditor: orchestrator review |
| GATE-1 | Makefile and DB targets (`test-db` shares `test-security` URL rule/guard and runs every non-outage DB test) | merge commit dcbe292, audit merge commit fa19988; builder: Claude Code; auditor: Gemini |
| DOC-SYNC-6 | Record FLAKY-3 and C1, and small corrections (docs only) | merge commit 9573195; builder: Gemini; auditor: orchestrator review |
| C1 | Remove `lease_token_hash` (and `lease_token`) from `GET /v1/jobs/{id}/attempts` via `AttemptResponse` allowlist (OD-28, SEC-069 hash part fixed) | merge commit 6dd1cc8, audit merge commit f2a3251; builder: Claude Code; auditor: Gemini |
| FLAKY-3 | Fix `TestLocalCore_MultiProcessIntegration` flake under `fifo_pull` (`tests/integration/local_core_test.go`, test-only) | merge commit b97c07c; builder: Claude Code; auditor: orchestrator review (waits until both workers have polled and starts queue with two 1 s sleep jobs; 22/50 failures under CPU load before fix, 0/50 after) |
| DOC-SYNC-5 | Record today's merged work and small corrections (docs only) | merge commit fc92bdb; builder: Gemini; auditor: orchestrator review |
| FLAKY-2 | Fix log-safety digit-sentinel flakes in `internal/coordinator/logsafe_sites_test.go`, `internal/api/logsafe_sites_test.go`, `internal/logsafe/logsafe_test.go`, `internal/api/nodes_test.go`, and `internal/worker/node_test.go` (test-only) | merge commit 7b4eaf9; builder: Claude Code; auditor: orchestrator review (base failures 1/200 coordinator and 2/500 random job ID; log-safety captures drop top-level `time` and all-digit secrets match whole numbers only) |
| FLAKY-1 | Fix setup race in `TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd` (test-only) | merge commit b54e1c3, audit merge commit e496ad7; builder: Claude Code; auditor: Gemini (INV-6 held in every failing run; base failures 11/500 Claude and 9/500 Gemini audit, 0/2000 after fix) |
| DOC-HARDEN-1 | Documentation hardening and fix round 1 (O1 and SEC-070) | merge commit 493d536; builder: Gemini; auditor: orchestrator review (including fix round 1: O1 and SEC-070) |
| REL-4 | Record the v1.2.0 release (docs only) | merge commit a1f7f95; builder: Gemini; auditor: orchestrator review |
| P4-13 | P4-13 docs drift audit (2026-11-01), record imported by DOC-SYNC-5 from tag `archive/gemini/P4-13`; its findings were fixed in `06e84e5` | tag `archive/gemini/P4-13` (findings fixed in `06e84e5`) |
| REL-3 | Prepare release v1.2.0 (version, changelog, notes, rollback proof, stale docs) | merge commit 1f32a25, audit merge commit ab7c921; released as v1.2.0 (tag on ab7c921, 2026-12-01) |
| NODE-HARDEN | Coordinator-assigned telemetry interval, hardware change window, display_name rule (OD-23) | merge commit 35a1439, audit merge commit c3ffd72 |
| GO-127 | Move to Go 1.27.4, update dependencies, make API JSON escaping explicit | merge commit 0510405, audit merge commit 67aaf49 |
| P0-01 | Two-agent workflow files | PR #16, merge commit a9453fc |
| P4-00 | Phase 4 design close-out | PR #17, merge commit f6c7ec8 |
| P4-01 | Phase 4 design follow-up (round-5 minors) | PR #18, merge commit d28a3d1 |
| P4-4a | Phase 4 slice 4a (domain FSM, in-memory parity, SEC-022 fix, memory-mode dispatch rewire) | PR #19, merge commit e7403a9 |
| P4-02 | Phase 4 slice 4a doc updates and follow-up (minors) | PR #19, merge commit e7403a9 |
| P4-4b | Phase 4 slice 4b (migration 000004, PostgreSQL parity) | PR #20, merge commit 7e58d4a |
| P4-4c-a | Phase 4 slice 4c-a (lease renewal route, sweeper wiring, restart grace) | PR #21, merge commit fc451c9 |
| P4-03 | Phase 4 slice 4a audit follow-up (minors, citation repair, task board) | PR #22, merge commit 3e8ab9e |
| P4-4c-b | Phase 4 slice 4c-b (worker lease renewal & delivery) | PR #23, merge commit 3553c25 |
| P0-03 | README refresh | PR #24, merge commit 28560f6 |
| P4-4d | Phase 4 slice 4d (failure classification, bounded retries, cancel wins, failure presentation) | PR #25, merge commit f13d97f |
| P4-T1 | Test safety guards, test-db false-green guard, migrator name guard | PR #26, merge commit 9fbbbcf |
| P4-T2 | Citation checker scoping for frozen review records | PR #27, merge commit 1e20143 |
| P4-05 | Phase 4 docs pass after slices 4a–4c | PR #28, merge commit c85a58f |
| P4-4e | Phase 4 slice 4e (fault-injection suite, adversarial abuse suite, security review) | PR #29, merge commit 69396e5 |
| P4-06a | Phase 4 docs pass (SEC-029/030, report rule, review imports) | PR #30, merge commit 92f9a73 |
| P4-08a | ADR-0017 assignment-based round-robin (design) | PR #33, merge commit 74eb433 |
| P4-09 | Worker execution timeout clamping (SEC-012) | PR #34, merge commit fc84042 |
| P4-08b | ADR-0017 slice 5a: domain, pure policy and in-memory parity (no database) | PR #35, merge commit 2ca971b |
| P4-10 | Worker response body limit and URL path escaping (SEC-060, SEC-061) | PR #36, merge commit cb51adc |
| P4-11 | Register follow-ups and fix stale statuses | PR #37, merge commit f522de7 |
| P4-08c | ADR-0017 slice 5b: migration 000005 and the PostgreSQL assignment repository | PR #38, merge commit 3b12ae5 |
| P4-06b | Phase 4 docs pass (findings SEC-031..058, review records, protocol/failure-model) | PR #31, merge commit e93f484 |
| P4-07 | CLI output sanitization (SEC-048 / F-4e-18) | PR #32, merge commit 79bf22a |
| P4-12 | Friendlier make test-security guard | PR #39, merge commit a112e17 |
| P4-08d | ADR-0017 slice 5c, part 1: coordinator loop, grace, binary wiring | PR #40, merge commit 4b45f0d |
| P4-08e | ADR-0017 slice 5c, part 2: API fields and worker timing | PR #41, merge commit cbf7849 |
| P4-14 | Fix backoff overflow (finding F-5c2-1) | PR #42, merge commit 2b87eb0 |
| P4-15 | Register findings SEC-063..065 | PR #43, merge commit 7ba68ab |
| P4-08f | ADR-0017 slice 5c, part 3: fault, abuse and property suites | PR #44, merge commit 6194127 |
| P4-08g | Fix round for the P4-08f audit | PR #45, merge commit a3b60d0 |
| P4-16 | Fix SEC-062 (older env helpers) | PR #46, merge commit 29b372e |
| P4-17 | Default dispatch policy flips to round_robin | PR #47, merge commit c97b817 |
| P4-20 | LeakScan worker poll retries under the default policy | PR #48, merge commit f4c6f5b |
| P4-21 | Docs part 2 from the P4-18 audit | PR #49, merge commit 9c00672 |
| P4-22 | SEC-066: no raw database error text in coordinator logs | PR #50, merge commit d7a397c |
| P4-19 | Docs part 1: security and ADR records | PR #51, merge commit 2111407 |
| (owner) | PROJECT_STATE update for the V1 gate (branch `docs/project-state-v1`) | PR #52, merge commit 05b47c2 |
| (owner) | PROJECT_STATE citation-checker fix (branch `docs/project-state-fix`) | PR #53, merge commit 4df57d7 |
| P4-23 | Archive unmerged audit records and review index | PR #54, merge commit 166c719 (tagged `v1.0.0`) |
| PV-01 | Post-V1 documentation reconciliation and design freeze | PR #55, merge commit 6c2ef78 |
| O1-check | Investigation: HTML escaping payload expansion (SEC-067) | PR #56, merge commit 7893aab |
| V2-0 | Worker concurrency semantics (ADR-0019) | PR #57, merge commit 450aac7; audit fix round 1 PR #58, merge commit 28f5c61 |
| PV-02 | Record proposed placement, cross-platform and AI-noise designs | PR #59, merge commit 140be14 |
| V1x-02 | Fix SEC-067: stop HTML escaping inflating poll payloads | PR #60, merge commit 73c21cd; audit PR #61, merge commit 26b440a |
| DOC-AUDIT-1 | Documentation accuracy and consistency audit | PR #62, merge commit c0351d6 |
| V2-0b | Round-robin uses every free slot (ADR-0020, migration 000006) | PR #63, merge commit 211569b; audit PR #64, merge commit 3b8d486 |
| ARCH-REVIEW-1 | Architectural review and stress scenarios | PR #65, merge commit e465578 |
| DOC-SYNC-1 | Fix documentation drift found by DOC-AUDIT-1 (DA-1..12) | PR #66, merge commit 6fe5fa9 |
| V2-2 | Workload generator and benchmark harness (`cmd/mcbench`, ADR-0021) | PR #67, merge commit f6ef868; audit PR #68, merge commit bd94138 |
| DOC-SYNC-2 | Documentation sync round 2 | PR #69, merge commit b1a8bf9 |
| V1x-03 | Worker reports its real version (internal/version) | PR #70, merge commit 0ec1f66 |
| REL-1 | Prepare v1.1.0 release (CHANGELOG, release notes, release checklist) | PR #71, merge commit b55a1d8 |
| REL-2 | Record v1.1.0 release and checklist updates | PR #72, merge commit 588fcfd |
| V2-1-ADR | Node and capability model ADR-0022 design | PR #73, merge commit bce148d; audit PR #74, merge commit 17ba5c1; fix3 PR #75, merge commit 291b7e6; audit2 PR #76, merge commit 82c175a |
| V2-1a | Node contract types, platform probe, node ID file, architecture test (ADR-0022 slice V2-1a) | PR #77, merge commit abd6190; audit PR #78, merge commit 0c62e08 |
| V2-1b | Migration 000007 and node storage: PostgreSQL, in-memory, conformance suite (ADR-0022 slice V2-1b) | PR #79, merge commit e0abb28; audit PR #80, merge commit 411ea09 |
| V2-1c | Node API, coordinator, config and docs (ADR-0022 slice V2-1c), plus V2-1b audit follow-ups | PR #81, merge commit 331c241; audit PR #82, merge commit 612e0f3 |
| DEV-HOOKS-1 | Claude Code hooks and `make gate` quality gate (tooling only) | merge commit 448616e (includes flock serialization b13d95f) |
| V2-1d | Worker reports its node (ADR-0022 slice V2-1d) | PR #83, merge commit 872034c; audit PR #84, merge commit 65246d9 |
| DEV-GOPIN-1 | The quality gate refuses the wrong Go version (tooling only) | merge commit bd3dee0 |
| DOC-SYNC-3 | Documentation sync round 3 (after V2-1d) | merge commit 6109c02 |
| V2-1e | Node abuse tests (ADR-0022 slice V2-1e, tests only) | merge commit 43a1f3c; audit merge commit f71b488 |
| DOC-SYNC-4 | Documentation sync round 4 | merge commit e54a83f |
| V2-OD23 | Measure telemetry gaps for OD-23 (benchmark scenario s5) | merge commit 5e59429; audit merge commit 5aa4b5c |
| V2-1 | Node and capability model (D3) and migration 000007 (parent; ADR-0022 Accepted 2026-11-21) | all five slices merged: V2-1a to V2-1e (rows above) |
| MOD-PATH | Rename the Go module path to match the repository (`github.com/BlaZe08-Dev/MiniCloud`) | merge commit c8cb10e; auditor: orchestrator review (owner decision 2026-11-30, no Gemini audit) |
| FLAKY-4 | Fix `TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart` to assert at-least-once guarantees per job (test-only) | merge commit 2411342; builder: Claude Code; report: reports/claude/FLAKY-4.md |
| REL-8 | Post-release updates for v1.4.0 (docs only) | PR #123, merge commit dfde65e; builder: Gemini; auditor: orchestrator review |
| DOC-SYNC-19 | Record RR-WAKE and TEST-HYGIENE-1, back to one Claude (docs only) | PR #129, merge commit 8820640; builder: Gemini; auditor: orchestrator review |
| WORKER-REPOLL | The worker polls again quickly right after a commit | PR #130, merge commit 7d50f83, audit PR #131, merge commit 8c2bc4d; builder: Claude Code (claude); auditor: Gemini |
| WORKER-REPOLL-audit | Audit WORKER-REPOLL quick re-polls | PR #131, merge commit 8c2bc4d (APPROVE); auditor: Gemini |
| TEST-HYGIENE-2 | Close TEST-HYGIENE-1 audit follow-ups F-TH1-audit-1 and F-TH1-audit-3 (test only) | PR #132, merge commit 1a96345, audit PR #133, merge commit bf5c537; builder: Claude Code (claude); auditor: Gemini |
| TEST-HYGIENE-2-audit | Light audit of TEST-HYGIENE-2 (test only) | PR #133, merge commit bf5c537 (APPROVE); auditor: Gemini |
| V3-1-ADR | Design the Docker executor, ADR-0024 (design only) | PR #134, merge commit f35ffe5, audit PR #135, merge commit ddf9688; builder: Claude Code (claude); auditor: Gemini |
| V3-1-ADR-audit | Audit ADR-0024 Docker executor design | PR #135, merge commit ddf9688 (CHANGES REQUIRED, fixed in V3-1-ADR fix round 2); auditor: Gemini |
| V3-1-ACCEPT | Record owner answers OD-30 to OD-36 in ADR-0024 (docs only) | PR #136, merge commit c37ee4c; builder: Claude Code (claude); auditor: orchestrator review |
| V3-1r | mcworker rootless Docker runbook and T1 test wrapper | PR #137, merge commit 2e785ab; builder: Gemini; auditor: Claude Code (claude) (V3-1r-audit) |
| V3-1r-audit | Security audit of the mcworker wrapper, sudoers template and runbook | merged into V3-1r (PR #137, merge commit 2e785ab); auditor: Claude Code (claude) |
| V3-1a | Container payload schema, validation, joined limits, and OD-30 C guard | PR #138, merge commit 9a599ee; builder: Gemini; auditor: Claude Code (claude) (V3-1a-audit) |
| V3-1a-audit | Audit of the container payload schema, validation, joined limits and OD-30 C guard | merged into V3-1a (PR #138, merge commit 9a599ee); auditor: Claude Code (claude) |
| V3-1f | Worker memory reserve for container overhead (final memory check) | PR #150, merge commit 340e664; builder: Claude Code (claude); auditor: Gemini |
| V3-1e | ADR-0024 record of what was built and measured, test-plan rows, gate evidence (docs only) | PR #149, merge commit 9b07890; builder: Gemini; auditor: orchestrator review |
| V3-2-ADR | Authentication, authorization and transport security design, ADR-0025 Proposed (docs only) | PR #151, merge commit 1ef1d84; builder: Claude Code (claude); auditor: Gemini |
| V3-2-ADR-audit | Audit ADR-0025 authentication, authorization and transport security design | PR #151, merge commit 1ef1d84; builder: Claude Code (claude); auditor: Gemini |
| V3-2-ACCEPT | Record owner answers OD-37 to OD-46 in ADR-0025, Status Accepted (docs only) | PR #151, merge commit 1ef1d84; builder: Claude Code (claude); auditor: orchestrator review |
| V3-1f-audit | Audit V3-1f worker memory reserve for container overhead | PR #150, merge commit 340e664; builder: Claude Code (claude); auditor: Gemini |
| V3-2d | Lease-token-first order in CommitAttempt, RenewLease, DeclineAttempt (ADR-0025 Section 6.6, AM-1) | PR #153, merge commit 73c8d70; builder: Claude Code (claude); auditor: Gemini |
| V3-2d-audit | Audit V3-2d lease-token-first order in CommitAttempt, RenewLease, DeclineAttempt | PR #153, merge commit 73c8d70; builder: Claude Code (claude); auditor: Gemini |
| V3-2a | Auth mode switch, TLS 1.3 listener and client config, MiniCloud CA, startup refusals (ADR-0025 V3-2a) | PR #152, merge commit 8a1bb07; builder: Claude Code (claude); auditor: Gemini |
| V3-2a-audit | Audit V3-2a auth mode switch, TLS 1.3, MiniCloud CA, key checks, and OD-40 A | PR #152, merge commit 8a1bb07; builder: Claude Code (claude); auditor: Gemini |
| V3-2b | Clients, tokens, scopes, token middleware, admin routes, job ownership, migration 000013 (ADR-0025 V3-2b) | PR #154, merge commit 3d900a4; builder: Claude Code (claude); auditor: Gemini |
| V3-2b-audit | Audit V3-2b clients, tokens, scopes, middleware, ownership, migration 000013, and bootstrap | PR #154, merge commit 3d900a4; builder: Claude Code (claude); auditor: Gemini |
| V3-2c | Node enrollment, node mTLS identity, approval, revocation, SEC-070 bindings, migration 000014 (ADR-0025 V3-2c) | PR #155, merge commit 35709ca; builder: Claude Code (claude); auditor: Gemini |
| V3-2c-audit | Audit V3-2c node enrollment, mTLS identity, approval, revocation, SEC-070, renewal, and migration 000014 | PR #155, merge commit 35709ca; builder: Claude Code (claude); auditor: Gemini |
| V3-2e | Rate, open-job and connection limits with measured defaults (ADR-0025 Section 8, V3-2e) | PR #156, merge commit f334c32; builder: Gemini; auditor: Claude Code (claude) |
| V3-2e-audit | Audit V3-2e rate, open-job, connection and enrollment node limits and measured defaults | PR #156, merge commit f334c32; builder: Gemini; auditor: Claude Code (claude) |
| V3-2f | Audit events, job_events actor, retention, sampled auth-failure log, migration 000017 (ADR-0025 V3-2f) | PR #157, merge commit 6d61d90; builder: Claude Code (claude); auditor: Gemini |
| V3-2f-audit | Audit V3-2f audit events, atomicity, leak scan, sampled auth-failure log, retention, job_events actor, and migration 000015 | PR #157, merge commit 6d61d90; builder: Claude Code (claude); auditor: Gemini |
| V3-2g | Container jobs behind auth: settings, container:submit scope, decline restriction, guard replacement, Docker end to end and real SIGKILL (ADR-0025 Section 7.4) | PR #159, merge commit 10ac846; builder: Claude Code (claude); auditor: Gemini |
| V3-2h | V3-2 docs, test plan, findings register, ADR-0025/0014 notes (docs only) | PR #158, merge commit 06a5e69; builder: Gemini; auditor: orchestrator review |
| V3-2g-audit | Audit V3-2g container jobs behind auth, scope, decline restriction, guard replacement, and e2e Docker/SIGKILL | PR #159, merge commit 10ac846; builder: Claude Code (claude); auditor: Gemini |
| V3-2-DOCS-ADDENDUM | Record V3-2g in ADR-0025, ADR-0024, test-plan, configuration, CHANGELOG, PROJECT_STATE, roadmap, and retire old OD-30 C guard citation (docs only) | PR #160, merge commit fe78eba; builder: Gemini; auditor: orchestrator review |
| FLAKY-6 | Fix flaky TestAudit_V23g_CoordinatorRepeatsAndDrain and TestWorker_RenewsAtTwoThirds (F-V3-2g-1, F-V3-2g-2) | PR #161, merge commit e881a2b; builder: Claude Code (claude); auditor: Gemini |
| V3-3-ADR | Node Agent evolution design, ADR-0026 Proposed (docs only) | PR #162, merge commit a5d2533; builder: Claude Code (claude); auditor: Gemini |
| V3-3-ADR-audit | Audit ADR-0026 Node Agent evolution design (docs only) | PR #162, merge commit a5d2533; builder: Claude Code (claude); auditor: Gemini |
| V3-3a | Version stamping (G1), worker-ID flock lock (G4), G9 log fix, startup-stop test | PR #164, merge commit adfbc60; builder: Gemini; auditor: Claude Code |
| V3-3a-audit | Audit V3-3a (version stamping, worker-ID lock, G9, startup-stop test); findings only | PR #164, merge commit adfbc60; builder: Claude Code (claude); auditor: orchestrator review |
| V3-3b | Coordinator drain (storage both repositories, poll 204, heartbeat draining, admin drain/undrain routes, audit, mc admin worker drain/undrain), OD-48 B old-worker diagnostic (ADR-0026 V3-3b) | PR #163, merge commit c7b5e42; builder: Claude Code (claude); auditor: Gemini |
| V3-3b-audit | Audit V3-3b coordinator drain and old-worker diagnostic | PR #163, merge commit c7b5e42; builder: Gemini (gemini); auditor: — |
| V3-3c | Agent drain awareness: heartbeat `draining` stops polling, logs once, resumes on undrain (ADR-0026 V3-3c) | PR #165, merge commit 6e2f6c2; builder: Claude Code (claude); auditor: Gemini |
| V3-3c-audit | Audit V3-3c agent drain awareness | PR #165, merge commit 6e2f6c2; builder: Gemini (gemini); auditor: — |
| V3-3c2 | Capability refresh: `container` added or withdrawn without restart, `task_withdrawn` revoke (ADR-0026 Section 8a) | PR #166, merge commit 24cb3e3; builder: Claude Code (claude); auditor: Gemini |
| V3-3c2-audit | Audit V3-3c2 capability refresh and `task_withdrawn` revoke | PR #166, merge commit 24cb3e3; builder: Gemini (gemini); auditor: — |
| V3-3d | Mixed-fleet test: v1.4.0 and V3-2 workers with the new agent, auth off and on (ADR-0026 Section 11, V3-3 exit criterion) | PR #167, merge commit 3698389; builder: Claude Code (claude); auditor: Gemini |
| V3-3d-audit | Audit V3-3d mixed-fleet test | PR #167, merge commit 3698389; builder: Gemini (gemini); auditor: — |
| V3-3e | V3-3 docs: AM-1 to AM-7, drain/upgrade runbook, ADR-0026 build record, state/roadmap/changelog (docs only) | PR #168, merge commit a6c4461; builder: Gemini; auditor: orchestrator review |
| V3-3d-fix1 | `make test-mixed-fleet`: full cleanup on SIGTERM, SIGINT and SIGHUP to the script's PID (F-V3-3d-audit-1) | PR #169, merge commit 690879b; builder: Claude Code (claude); auditor: Gemini |
| V3-4-ADR | Multi-machine networking and network fault tests design, ADR-0027 Proposed (docs only) | PR #170, merge commit 415e83c; builder: Claude Code (claude); auditor: Gemini |
| V3-4-ADR-audit | Audit ADR-0027 multi-machine networking and network fault tests design (docs only) | PR #170, merge commit 415e83c; builder: Claude Code (claude); auditor: Gemini |
| V3-4c | Static worker build target (`build-worker-static`) and remote-worker runbook (`docs/runbooks/remote-worker.md`, AM-4) | PR #172, merge commit ca494c6; builder: Gemini (gemini); auditor: Claude |
| V3-4a | Certificate renewal survives suspend and clock skew (ADR-0027 G1, G2) | PR #171, merge commit 50c24bc; builder: Claude Code (claude); auditor: Gemini |
| V3-4c-audit | Audit V3-4c static worker build and remote-worker runbook (findings only) | PR #172, merge commit ca494c6; builder: Claude Code (claude); auditor: orchestrator |
| V3-4a-audit | Audit V3-4a certificate renewal (ADR-0027 G1, G2) | PR #171, merge commit 50c24bc; builder: Claude Code (claude); auditor: Gemini |
| V3-4c-fix1 | Fix the remote-worker runbook and static worker output name (F-1 to F-9 of V3-4c-audit) | PR #172, merge commit ca494c6; builder: Claude Code (claude); auditor: orchestrator |
| V3-4d | Two-machine test script `scripts/test-two-machine.sh` (ADR-0027 Section 9.2, T0 to T9); the run on machine 2 follows with the owner | PR #173, merge commit 41bfb9f; builder: Claude Code (claude); auditor: Gemini |
| V3-4d-audit | Audit V3-4d two-machine test script `scripts/test-two-machine.sh` (findings only) | PR #173, merge commit 41bfb9f; builder: Claude Code (claude); auditor: Gemini |
| V3-4e2 | ADR-0027 amendments (AM-3, AM-5, AM-6, AM-7, AM-8), Section 3.3 wording, build record, and AGENTS.md DB rules (docs only) | PR #175, merge commit eb0d064; builder: Gemini (gemini); auditor: Claude Code |
| V3-4-close | Record the Part 6 systemd checks on machine 2 and close V3-4 (docs only) | PR #176, merge commit a8a46b1; builder: Gemini (gemini); auditor: Claude Code |
| V3-5i | Off-machine audit pull: `audit:read` scope, `after_id` oldest-first on `GET /v1/admin/audit`, `mc admin audit --after-id --json`, `scripts/audit-pull.sh` with anchor check and `--reset-cursor`, systemd units, `docs/runbooks/audit-pull.md`, AM-14 (ADR-0028 Section 20.2) | PR #180, merge commit 106ce58; builder: Gemini (gemini); auditor: Claude Code |
| V3-5i-audit | Audit V3-5i off-machine audit pull (`audit:read`, `after_id`, puller, units, runbook, AM-14) | PR #180, merge commit 106ce58; builder: Gemini (gemini); auditor: Claude Code |
| V3-5j | `worker distrust`, the worker-side kill switch (ADR-0028 Section 21): marker, `distrusted-cas`, startup check and once-per-second check with exit 78, enroll refuses a distrusted CA, `RestartPreventExitStatus=78`, runbook; Section 21.5 tests with mutation proofs | PR #183, merge commit d198a5a; builder: Claude Code (claude); auditor: Gemini |
| V3-5c | `/metrics` (ADR-0028 Section 5): `internal/metrics`, the Section 5.2 series with closed labels, `metrics:read` scope, pool and query timing, cardinality, leak, scope, no-block and auth off/on tests with mutation proofs, AM-2 to AM-5 | PR #182, merge commit 99ebdaf; builder: Claude Code (claude); auditor: Gemini |
| V3-5j-audit | Audit V3-5j `worker distrust` kill switch (ADR-0028 Section 21) | PR #183, merge commit d198a5a; builder: Gemini (gemini); auditor: Claude Code |
| V3-5b | Restore drill `scripts/restore-drill.sh` and restore runbook (drill, real restore, G1 break-glass), rehearsed on the own test database dump (ADR-0028 Section 4) | PR #185, merge commit 8a49a38; builder: Claude Code (claude); auditor: Gemini |
| V3-5d | Runbook index (`docs/runbooks/README.md`), coordinator runbook + `minicloud-coordinator.service`, `minicloud-worker-local.service`, metrics runbook, two-place network runbook, `F-V3-5c-audit-1` (`minicloud_attempts_finished_total` HELP + `protocol.md`), drop-box disk limit in `backup.md`, `systemd_units_test.go`, `runbooks_test.go` | PR #184, merge commit b73ae20; builder: Gemini (gemini); auditor: Claude Code |
| V3-5h1 | RA-1 several listen addresses (`internal/config`, `internal/api`, `cmd/coordinator`), `docs/runbooks/remote-access.md` (RA-2, RA-4, RA-5), doc fixes (`coordinator.md`, `two-place-network.md`, `configuration.md`, ADR-0028 8/14.3, ADR-0025 AM-13) | PR #186, merge commit 2b70d66; builder: Gemini (gemini); auditor: Claude Code |
| V3-5h1-audit | Audit V3-5h1 several listen addresses (RA-1), shared cap, remote-access runbook | PR #186, merge commit 2b70d66; builder: Claude Code (claude); auditor: Gemini |
| V3-5b-audit | Audit V3-5b restore drill, backup snapshot, restore runbook, and README index | PR #185, merge commit 8a49a38; builder: Claude Code (claude); auditor: Gemini |
| V3-5k | Per-address limits (RA-3, ADR-0028 Section 18.4): connection limit, ban after failed authentications, allowlist, IPv6 prefix, bounded table, two metrics, AM-16, runbook "choosing the limits"; V3-5h1-audit F6 (fixed ports) | PR #190, merge commit c4bb9d5; builder: Claude Code (claude); auditor: Gemini |
| V3-GATE-PLAN | What the V3 gate must prove and what is open: `docs/security/v3-gate.md` (docs only) | PR #189, merge commit 8970e7e; builder: Claude Code (claude); auditor: orchestrator review |
| V3-GATE-DOCS | Apply V3 gate doc amendments, known limits, README, OPEN_DECISIONS, V1 test-plan audit (docs only) | PR #191, merge commit c55d04d; builder: Gemini (gemini); auditor: orchestrator review |
| V3-4-ADR-fix1 | Owner answers OD-52 to OD-56 and audit finding F-1 (docs only) | PR #170, merge commit 415e83c; builder: Claude Code (`claude`); auditor: — |
| V3-4b | One-machine network fault tests over mTLS (ADR-0027 F1–F6) | PR #174, merge commit 4f18290; builder: Gemini (`gemini`); auditor: Claude Code (`claude`) |
| V3-4b-audit | Audit of the one-machine mTLS network fault tests | PR #174, merge commit 4f18290; builder: Gemini (`gemini`); auditor: Claude Code (`claude`) |
| V3-4b-fix1 | Fix round 1 for V3-4b one-machine mTLS network fault tests | PR #174, merge commit 4f18290; builder: Gemini (`gemini`); auditor: Claude Code (`claude`) |
| V3-4e1 | Two-machine run record, run fixes, worker systemd unit | PR #175, merge commit eb0d064; builder: Claude Code (`claude`); auditor: Gemini |
| V3-4e1-audit | Audit V3-4e1 (two-machine run record, run fixes, worker systemd unit) | PR #175, merge commit eb0d064; builder: —; auditor: Gemini (`gemini`) |
| V3-5-ADR | Operations, metrics, reproducible release, backup and restore design, ADR-0028 Accepted (docs only) | PR #177, merge commit 813def1; builder: Claude Code (`claude`); auditor: Gemini |
| V3-5-ADR-audit | Audit ADR-0028 (Revisions 1–4) and V3-5-ADR handoff (docs only) | PR #177, merge commit 813def1; builder: —; auditor: Gemini (`gemini`) |
| V3-5e | Reproducible release from a clean checkout | PR #179, merge commit 6167ff2; builder: Gemini (`gemini`); auditor: Claude Code |
| V3-5e-audit | Audit V3-5e reproducible release | PR #179, merge commit 6167ff2; builder: —; auditor: Claude Code (`claude`) |
| V3-5a | Backup script, backup and copy timers, backup runbook (ADR-0028 slice V3-5a) | PR #178, merge commit 2e8e35b; builder: Claude Code (`claude`); auditor: Gemini |
| V3-5a-audit | Audit V3-5a backup script, systemd templates, and backup runbook | PR #178, merge commit 2e8e35b; builder: —; auditor: Gemini (`gemini`) |
| V3-5a2 | Mint backup mover + V3-5a minor fixes (ADR-0028 Section 20.1, OD-65) | PR #181, merge commit 4ec5f13; builder: Gemini (`gemini`); auditor: Claude Code |
| V3-5e-fix1 | Fix round 1 for V3-5e reproducible release | PR #179, merge commit 6167ff2; builder: Gemini (`gemini`); auditor: Claude Code |
| V3-5a2-audit | Audit V3-5a2 Mint backup mover + V3-5a minor fixes | PR #181, merge commit 4ec5f13; builder: —; auditor: Claude Code (`claude`) |
| V3-5i-fix1 | Fix round 1 for V3-5i off-machine audit pull | PR #180, merge commit 106ce58; builder: Gemini (`gemini`); auditor: Claude Code |
| V3-5a2-fix1 | Fix round 1 for V3-5a2 Mint backup mover | PR #181, merge commit 4ec5f13; builder: Gemini (`gemini`); auditor: Claude Code |
| V3-5a2-fix2 | Fix round 2 for V3-5a2 Mint backup mover | PR #181, merge commit 4ec5f13; builder: Gemini (`gemini`); auditor: Claude Code |
| V3-5c-audit | Audit V3-5c `/metrics` endpoint | PR #182, merge commit 99ebdaf; builder: —; auditor: Gemini (`gemini`) |
| V3-5h2 | Ordered coordinator URLs in the worker and `mc` (ADR-0028 Section 18.2 RA-6, slice V3-5h part 2) | PR #187, merge commit 45d64bf; builder: Claude Code (`claude`); auditor: Gemini |
| V3-5h2-audit | Audit V3-5h2 ordered coordinator URLs in the worker and `mc` (RA-6) | PR #187, merge commit 45d64bf; builder: Claude Code (`claude`); auditor: Gemini (`gemini`) |
| V3-5k-audit | Audit V3-5k per-address limits at accept (RA-3) | PR #190, merge commit c4bb9d5; builder: Claude Code (`claude`); auditor: Gemini (`gemini`) |
| V3-GATE-G1 | Close three gate blockers (B2, B3, B4) | PR #192, merge commit 541286e (includes V3-GATE-G1-audit `45f9bd5`); builder: Claude Code (`claude`); auditor: Gemini (`gemini`) |
| V3-GATE-G1-audit | Independent audit of V3-GATE-G1 | PR #192, merge commit 541286e (merged into V3-GATE-G1 as `45f9bd5`); builder: Claude Code (`claude`); auditor: Gemini (`gemini`) |
| V3-RELEASE-DOCS | Prepare v1.5.0: release notes, CHANGELOG, version, checklist, state documents, finished V3 tasks out of Active (docs and version string only) | PR #193, merge commit 0165f8a; released as v1.5.0 (tag on 0165f8a, 2026-12-24); builder: Claude Code (`claude`); auditor: Gemini (`gemini`) |
| V3-RELEASE-DOCS-audit | Audit v1.5.0 release docs, apply R1-R3 fixes, verify behaviour changes, constants, CHANGELOG, TASKS.md, checklist, and live upgrade/auth-on | PR #193, merge commit 0165f8a; released as v1.5.0 (tag on 0165f8a, 2026-12-24); auditor: Gemini (`gemini`) |
| V3-GATE-RUN | V3 gate run on `0165f8a`: steps 1 to 9 by Claude Code (`docs/runs/2026-12-24-v3-gate-run.md`), steps 10 to 12 by owner | branch `agent/claude/V3-gate-run` (`e4a89f9`) + `agent/gemini/post-release-1.5.0`; done (all 12 steps passed on `0165f8a`) |
| POST-RELEASE-1.5.0 | Record the published `v1.5.0` release, owner steps 10 to 12, gate passed, Checklist Step 6, runbook notes (docs only) | branch `agent/gemini/post-release-1.5.0`; done, ready to merge |

Rows from PR #31 onward were added from `git log --merges`.

## Done task details

Task entries moved here from Active by GO-127 (text unchanged, except the MOD-PATH status line). NODE-HARDEN moved here by REL-3 (text unchanged, except the status line). REL-3 moved here by REL-4 (text unchanged, except the status line). REL-4 moved here by DOC-SYNC-5 (text unchanged, except the status line). DOC-SYNC-5 moved here by DOC-SYNC-6 (text unchanged, except the status line). V2-3-ADR and DOC-SYNC-9 moved here by REL-5 (text unchanged, except the status line). REL-5 moved here by REL-6 (text unchanged, except the status line). V2-3a moved here by V2-3b (text unchanged, except the status line). V2-3b moved here by DOC-SYNC-11 (text unchanged, except the status line). V2-3d1 moved here by DOC-SYNC-13 (text unchanged, except the status line). V2-3d2a moved here by DOC-SYNC-14 (text unchanged, except the status line). BENCH-FIX-2, BENCH-FIX-2-audit, V2-3g, and V2-3g-audit moved here by DOC-SYNC-17 (text unchanged, except the status lines). V2-3h-measure, V2-3h, V2-3h-audit, V2-3i, and V2-3i-audit moved here by DOC-SYNC-18 (text unchanged, except the status lines). FLAKY-5-audit, FLAKY-5, GATE-3-followups, GATE-3 and FLAKY-5-investigate moved here by REL-7 (text unchanged, except the status line). REL-7-audit, REL-7, DOC-SYNC-18, DOC-SYNC-17, and REL-6 moved here by REL-8 (text unchanged, except the status lines). REL-8, DOC-SYNC-19, WORKER-REPOLL, WORKER-REPOLL-audit, TEST-HYGIENE-2, TEST-HYGIENE-2-audit, V3-1-ADR, V3-1-ADR-audit, V3-1-ACCEPT (OD-36 marked answered A), V3-1r, V3-1r-audit, V3-1a, and V3-1a-audit moved here by DOC-SYNC-20 (text unchanged, except the status lines and OD-36 note).

### REL-7-audit — Audit the v1.4.0 release preparation before the owner tags
- Builder: Gemini (auditor of REL-7). Reviewer: orchestrator review. Branch: `agent/gemini/REL-7-audit`, based on `origin/agent/claude/REL-7` at `b4b72b4`. Status: done: PR #122, merge commit 3a8b91b; released as v1.4.0 (tag on 3a8b91b, 2026-12-08).
- Goal: independent audit of REL-7 (`agent/claude/REL-7`) covering scope, `docs/release/v1.4.0-notes.md` against the repo and cited reports, live spot checks (built v1.4.0 vs published v1.3.0), `CHANGELOG.md` `[1.4.0]` vs merges since v1.3.0, `docs/release/RELEASE_CHECKLIST.md` Step 1 chained command, reproducible dry run of Steps 3 and 4, ADR-0004 amendment, status docs, and all required gates (`make gate`, `make test-db`, `make test-security`, `make test-compat COMPAT_TAG=v1.3.0`, `make test-stress`; no `make test-outage`, no tag/push tag).
- Owned files: `docs/agents/TASKS.md` (one row and entry), `reports/gemini/REL-7-audit.md`.

### REL-7 — Prepare release v1.4.0 (the owner tags and publishes)
- Builder: Claude Code. Reviewer: orchestrator review. Branch: `agent/claude/REL-7`, based on `origin/main` at `ee44780` (contains the FLAKY-5-audit merge, PR #120). Status: done: PR #121, merge commit 4f67fbc (audit PR #122, merge commit 3a8b91b).
- Goal (owner decisions 2026-12-06 and 2026-12-08): `internal/version` at `v1.4.0`; `CHANGELOG.md` `[1.4.0] - 2026-12-08` with what was missing since v1.3.0; `docs/release/v1.4.0-notes.md`, every behaviour statement checked live against v1.4.0 and the published v1.3.0; checklist Step 1 adds `make test-stress` and `make test-compat COMPAT_TAG=v1.3.0`; ADR-0004 Section 2.2 clarification; status docs; checklist dry run with `v1.4.0` (local tag deleted, never pushed); rollback to the published v1.3.0 on schema 11. Never tags, publishes, merges or opens a PR.
- Owned files: `internal/version/version.go`, `CHANGELOG.md`, `docs/release/v1.4.0-notes.md`, `docs/release/RELEASE_CHECKLIST.md`, `docs/adr/0004-version-boundaries-and-compatibility.md` (the amendment only), `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `docs/agents/TASKS.md`, `docs/security/test-plan.md` (section 2.2 rows only), `README.md` (only a wrong release or schema statement), `reports/claude/REL-7.md`.

### DOC-SYNC-18 — Record V2-3h-measure, V2-3h, V2-3h-audit, V2-3i, V2-3i-audit, and two owner decisions (docs only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/DOC-SYNC-18`, based on `origin/main` at `47a48d7`. Status: done: PR #115, merge commit 340061b.
- Goal: record PRs #110–#114 (`V2-3h-measure`, `V2-3h`, `V2-3h-audit`, `V2-3i`, `V2-3i-audit`), migrations `000010` and `000011` (schema version 11), and the 2026-12-06 (V2 released without Redis; V2-4 separate after release) and 2026-12-08 (`fifo_pull` first read fixed before V2 release) owner decisions in `docs/adr/0023-resource-aware-placement.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `docs/agents/TASKS.md`, `docs/post-v1/OPEN_DECISIONS.md`, and `docs/security/test-plan.md` (Redis rows of section 2.1).
- Owned files: `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `docs/adr/0023-resource-aware-placement.md`, `docs/agents/TASKS.md`, `docs/post-v1/OPEN_DECISIONS.md`, `docs/security/test-plan.md`, `reports/gemini/DOC-SYNC-18.md`.

### DOC-SYNC-17 — Record BENCH-FIX-2, V2-3g, their audits, after-fix s6 benchmark, and orchestrator decisions (docs only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/DOC-SYNC-17`, based on `origin/main` at `62ef868`. Status: done: PR #109, merge commit 05310d7.
- Goal: copy kept after-fix `s6` result files (`docs/benchmarks/s6-sim-20261206-62ef868.*`), update `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `docs/adr/0023-resource-aware-placement.md`, `docs/agents/TASKS.md`, `docs/benchmarks/README.md`, and `docs/agents/handoffs/V2-2.md` with PRs #105–#108, after-fix `s6` results, and orchestrator decisions.
- Owned files: `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `docs/adr/0023-resource-aware-placement.md`, `docs/agents/TASKS.md`, `docs/benchmarks/README.md`, `docs/agents/handoffs/V2-2.md`, `docs/benchmarks/s6-sim-20261206-62ef868.json`, `docs/benchmarks/s6-sim-20261206-62ef868.md`, `reports/gemini/DOC-SYNC-17.md`.

### REL-6 — Record the v1.3.0 release (docs only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/REL-6`, based on `origin/main` at `b20b93f`. Status: done: merge commit 2c30a90.
- Goal: verify `v1.3.0` tag (`459ff4f`) and published release assets, reproduce the tarball checksum, update `docs/PROJECT_STATE.md`, `README.md`, `docs/roadmap.md`, `docs/agents/TASKS.md`, and two lines in `docs/adr/0023-resource-aware-placement.md`.
- Owned files: `docs/PROJECT_STATE.md` (sections 0 and 1), `README.md` (release lines and badge only), `docs/roadmap.md` (release line), `docs/agents/TASKS.md`, `docs/adr/0023-resource-aware-placement.md` (two lines), `reports/gemini/REL-6.md`.

### FLAKY-5-audit — Audit FLAKY-5 (`sampleMemory` fix and four test fixes)
- Builder: Gemini (auditor of FLAKY-5). Reviewer: orchestrator review. Branch: `agent/gemini/FLAKY-5-audit`, based on `origin/main` at `0462522` (FLAKY-5 merge). Status: done: PR #120, merge commit ee44780.
- Goal: re-run FLAKY-5's claims (`make gate`, `make test-db`, `make test-security`, `-race -count=500` idle and `-cpu 1` for all five tests), run attacks 1–6 (abandoned-probe/goroutine-leak test, `sampleMemory` mutants, fault-injection on the fixed tests, `export_test.go` surface check, remaining timing patterns, `TASKS.md` check), and write `reports/gemini/FLAKY-5-audit.md`.
- Owned files: `internal/worker/zz_audit_flaky5_test.go` (test code only), `docs/agents/TASKS.md` (one row and entry), `reports/gemini/FLAKY-5-audit.md`.

### FLAKY-5 — Fix three worker test flakes and `two_workers_never_share` before v1.4.0
- Builder: Claude Code. Reviewer: orchestrator review. Branch: `agent/claude/FLAKY-5`, based on `origin/main` at `a76cff8` (contains the FLAKY-5-investigate merge `6e89147`); `origin/main` at `66e834e` merged in. Status: done: PR #119, merge commit 0462522.
- Goal (owner decision 2026-12-08): from `reports/gemini/FLAKY-5-investigate.md`, fix the production race in `sampleMemory` (clear `probeBusy` before sending the probe result), `TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal` and `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob`; also `TestBackfill_V23g_RulesStillApply/two_workers_never_share` (`reports/gemini/GATE-3-followups.md`). Proof: `-race -count=500` idle and `-cpu 1`, mutant proof for the production fix, `make gate` twice, `make test-db`, `make test-security`. Report: `reports/claude/FLAKY-5.md`.
- Owned files: `internal/worker/resource_check.go` (`sampleMemory` only), new or changed tests in `internal/worker/`, `tests/integration/worker_lease_e2e_test.go`, `internal/storage/postgres/backfill_test.go`, `docs/agents/TASKS.md` (one row and one entry for `FLAKY-5`), `reports/claude/FLAKY-5.md`.

### GATE-3-followups — Two pre-v1.4.0 investigations (`two_workers_never_share` flake, `round_robin` vs `fifo_pull` throughput) (docs/report only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/GATE-3-followups`, based on `origin/main` at `6e89147`. Status: done: PR #118, merge commit 66e834e.
- Goal: (1) reproduce and diagnose `TestBackfill_V23g_RulesStillApply/two_workers_never_share` (`internal/storage/postgres/backfill_test.go:506`) and propose the smallest fix; (2) benchmark `round_robin` vs `fifo_pull` (`12x1` and `3x4`) with `mcbench -scenario s1` at `v1.3.0` and `origin/main`, explain where `round_robin`'s time goes, and determine whether it is a regression; edit no test or production code.
- Owned files: `docs/agents/TASKS.md`, `reports/gemini/GATE-3-followups.md`.

### GATE-3 — V2 release gate: burst and worker saturation
- Builder: Claude Code. Reviewer: orchestrator review. Branch: `agent/claude/GATE-3`, based on `origin/main` at `340061b` (contains the DOC-SYNC-18 merge, PR #115). Status: done: PR #117, merge commit a76cff8.
- Goal: the two `docs/security/test-plan.md` section 2.2 rows of the `v1.4.0` gate (owner decision 2026-12-08): `TestStress_Burst` and `TestStress_WorkerSaturation` with the real coordinator and worker binaries against PostgreSQL, behind the `stress` build tag, run by `make test-stress`; three recorded runs, mutants, gates. No production code.
- Owned files: `tests/stress/**`, `Makefile` (the `test-stress` target only), `docs/testing-postgres.md` (the `test-stress` target only), `docs/agents/TASKS.md` (one row and one entry for `GATE-3`), `reports/claude/GATE-3.md`.

### FLAKY-5-investigate — Investigate three worker test flakes before v1.4.0 (docs/report only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/FLAKY-5-investigate`, based on `origin/main` at `340061b`. Status: done: PR #116, merge commit 6e89147.
- Goal: reproduce, find the root cause (test bug vs production bug), and propose the smallest fix and proof plan for `TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal`, `TestWorker_Check_CheckMu_Barrier`, and `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` without editing test or production code; add `TestWorker_Check_CheckMu_Barrier` to the known-flake lists.
- Owned files: `docs/PROJECT_STATE.md`, `docs/agents/TASKS.md`, `docs/roadmap.md`, `reports/gemini/FLAKY-5-investigate.md`.

### V2-3i-audit — Audit V2-3i (`idx_jobs_dispatch_waiting`, migration `000011`)
- Builder (V2-3i): Claude Code. Auditor: Gemini. Branch: `agent/gemini/V2-3i-audit`, based on `origin/main` at `3f7cdbd`. Status: done: PR #114, merge commit 47a48d7 (APPROVE, no findings).
- Goal: audit V2-3i (re-run gates, suites, compat, rule table, and >=5 mutants; run scope, hintless planner, other-query non-regression, skewed distributions, populated migration/lock, schema 9->11 upgrade, write cost/bloat, rollback, schema-10 coordinator check, docs, and builder honesty attacks).
- Owned files: `internal/storage/postgres/zz_audit_v23i_test.go`, `docs/agents/TASKS.md` (one row and one entry for `V2-3i-audit`), `reports/gemini/V2-3i-audit.md`.

### V2-3i — Index for the poll's first read (migration `000011`)
- Builder: Claude Code. Reviewer: orchestrator review. Branch: `agent/claude/V2-3i`, based on `origin/main` at `86081e6` (contains the V2-3h-audit merge, PR #112). Status: done: PR #113, merge commit 3f7cdbd, audit PR #114, merge commit 47a48d7 (APPROVE, no findings).
- Goal: make `claimScanReadSQL` (the poll's first read) independent of finished-job history (decision: owner, 2026-12-08; problem: V2-3h-audit attack 4). Measure first; candidate A, `idx_jobs_dispatch_waiting ON jobs (created_at ASC, id ASC) WHERE state IN ('QUEUED','RETRYING')`, met the orchestrator rule (median at 1,000,000 finished no more than twice the median at 0 finished, at every Q), so it ships alone as forward-only migration `000011`. No query or logic change.
- Owned files: `internal/storage/postgres/migrations/000011_dispatch_waiting_index.sql`, `internal/storage/postgres/migration_000011_test.go`, `docs/schema.md` (section 10 last line, new section 11), `docs/agents/TASKS.md` (one row and one entry for `V2-3i`), `reports/claude/V2-3i.md`.
- Out of scope: `passCandidateSQL`, the V2-3g second reads, `idx_jobs_dispatch_no_req` (kept), ADR-0023, `docs/PROJECT_STATE.md`, `docs/roadmap.md`.

### V2-3h-audit — Audit V2-3h (`idx_jobs_dispatch_no_req`, migration `000010`)
- Builder (V2-3h): Claude Code. Auditor: Gemini. Branch: `agent/gemini/V2-3h-audit`, based on `origin/main` at `f551393`. Status: done: PR #112, merge commit 86081e6 (APPROVE WITH FINDINGS).
- Goal: audit V2-3h (re-run gates, compatibility, Shape B reproduction, and >=5 mutants; run migration lock/concurrency, re-run safety, hintless planner sweep, non-regression, full-lifecycle write cost, index bloat, rollback, schema-9 coordinator check, index definition, docs, and Shape C honesty attacks).
- Owned files: `internal/storage/postgres/zz_audit_v23h_test.go`, `docs/agents/TASKS.md` (one row and one entry for `V2-3h-audit`), `reports/gemini/V2-3h-audit.md`.

### V2-3h — Partial index for the V2-3g second reads (migration `000010`)
- Builder: Claude Code. Reviewer: orchestrator review. Branch: `agent/claude/V2-3h`, based on `origin/main` at `19a01e6` (contains the V2-3h-measure merge, PR #110). Status: done: PR #111, merge commit f551393, audit PR #112, merge commit 86081e6 (APPROVE WITH FINDINGS).
- Goal: add one partial index, `idx_jobs_dispatch_no_req ON jobs (created_at ASC, id ASC) WHERE state IN ('QUEUED','RETRYING') AND req_memory_mb IS NULL AND req_os IS NULL AND req_arch IS NULL`, in a new forward-only migration `000010` (decision: orchestrator, from `reports/gemini/V2-3h-measure.md`). No query, setting or first-read change; V2-3g logic unchanged. Migration number: `000010`.
- Owned files: `internal/storage/postgres/migrations/000010_dispatch_no_req_index.sql`, `internal/storage/postgres/migration_000010_test.go`, `docs/schema.md` (section 9 last line, new section 10), `docs/agents/TASKS.md` (one row and one entry for `V2-3h`), `reports/claude/V2-3h.md`.
- Out of scope: the first reads (`passCandidateSQL`, `claimScanReadSQL`), ADR-0023, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, the benchmarks README, `CHANGELOG.md`.

### V2-3h-measure — Measure V2-3g second-read cost with finished jobs and evaluate `idx_jobs_dispatch_no_req` (measurement only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/V2-3h-measure`, based on `origin/main` at `05310d7`. Status: done: PR #110, merge commit 19a01e6.
- Goal: measure `passCandidateSQL`, `claimScanReadSQL`, `passBackfillSQL`, `claimScanBackfillSQL`, empty-handed `DispatchNextJob` (`fifo_pull`) and `AssignQueuedJobs` across Shapes A–D with existing indexes and Shapes B–C plus 100,000-row write cost with proposed `idx_jobs_dispatch_no_req` on `minicloud_gemini_test` only; recommend whether the index is needed.
- Owned files: `docs/agents/TASKS.md` (one row and one entry for `V2-3h-measure`), `reports/gemini/V2-3h-measure.md`.

### V2-3g-audit — Audit V2-3g backfill read (head-of-line stall)
- Auditor: Gemini. Branch: `agent/gemini/V2-3g-audit`, based on `origin/main` at `133fcc4`. Status: done: PR #108, merge commit 62ef868 (APPROVE WITH FINDINGS).
- Goal: verify V2-3g scope, builder claims/gates/mutants, order/starvation, `SKIP LOCKED` trigger edge, node-lock timeout path, `repeatsAfter` drain, lock hold, 5k/50k deep-backlog `EXPLAIN (ANALYZE, BUFFERS)`, in-memory lapse-arm parity, lifecycle/guards, concurrency, and M18.
- Owned files: `internal/storage/postgres/zz_audit_v23g_test.go`, `internal/storage/zz_audit_v23g_test.go`, `docs/agents/TASKS.md`, `reports/gemini/V2-3g-audit.md`.

### V2-3g — Backfill read for jobs with no requirements (head-of-line stall)
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/V2-3g`, based on `origin/main` at `64a11cf`. Status: done: PR #107, merge commit 133fcc4, audit PR #108, merge commit 62ef868 (APPROVE WITH FINDINGS).
- Goal: when the bounded candidate read (round-robin pass per task type, `fifo_pull` claim scan, both fallback arms) returns exactly B rows and nothing in it can be reserved or claimed, run one second read with the same filters and order plus `req_memory_mb IS NULL AND req_os IS NULL AND req_arch IS NULL`, `LIMIT B`, and take the first job that passes the same rules (decision: V2-3f-investigate, ADR-0023 Section 3.5, option A). Demand jobs, including os-only and arch-only jobs, keep the existing limit. No new setting, index or migration.
- Owned files: `internal/storage/postgres/assignment.go` and its tests (`backfill_test.go`, `export_test.go`; the V2-3f probe `zz_investigate_v23f_test.go` is retired), `internal/storage/inmemory_assignment.go` and `internal/storage/inmemory_backfill_test.go` (the in-memory repository has the same window), `docs/agents/TASKS.md`, `reports/claude/V2-3g.md`.

### BENCH-FIX-2-audit — Audit BENCH-FIX-2 with real binaries, race tests, and mutation proofs
- Auditor: Gemini. Branch: `agent/gemini/BENCH-FIX-2-audit`, based on `origin/main` at `64a11cf`. Status: done: PR #106, merge commit 921af73 (APPROVE).
- Goal: verify BENCH-FIX-2 scope, real-binary signal/kill/overwrite/symlink behaviour, race safety, builder honesty/gate/mutants, and add `cmd/mcbench/zz_audit_benchfix2_test.go`.
- Owned files: `cmd/mcbench/zz_audit_benchfix2_test.go`, `docs/agents/TASKS.md`, `reports/gemini/BENCH-FIX-2-audit.md`.

### BENCH-FIX-2 — Make `mcbench` safe to run and re-run (harness only)
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/BENCH-FIX-2`, based on `origin/main` at `b88da34`. Status: done: PR #105, merge commit 64a11cf, audit PR #106, merge commit 921af73 (APPROVE).
- Goal: refuse a run whose result file already exists and name s6 `-real` results `s6-real-...`; on SIGINT/SIGTERM stop the coordinator and workers, remove the temporary directories and write no result; resolve symlinks in `CheckOutDir` (audit F-V2-3e-audit-1, F-V2-3e-audit-2). Nothing under `internal/**`, no change to what s1 to s6 measure.
- Owned files: `cmd/mcbench/main.go`, `cmd/mcbench/s6.go` (`CheckOutDir` only), `cmd/mcbench/benchfix2_test.go`, `docs/agents/TASKS.md`, `reports/claude/BENCH-FIX-2.md`.

### V2-3f-investigate — Investigate s6 head-of-line stall, FAILED jobs, ADR-0023 limits, and 503 poll errors
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/V2-3f-investigate`, based on `origin/main` at `cb13a81`. Status: done: PR #103, merge commit b88da34.
- Goal: answer Q1–Q5 on the `mcbench -scenario s6` head-of-line stall, FAILED jobs in scripts 3 and 5, ADR-0023 Section 3.5/3.6/6.1/A18, normal-user reachability, and 503 `NO_WORKERS_AVAILABLE` poll errors without modifying production code.
- Owned files: internal/storage/postgres/zz_investigate_v23f_test.go (removed by V2-3g; its cases now live in `internal/storage/postgres/backfill_test.go`), `docs/agents/TASKS.md`, `reports/gemini/V2-3f-investigate.md`.

### V2-3e — ADR-0023 Section 11: `mcbench s6`, the flip-flop benchmark
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/V2-3e`, based on `origin/main` at `0a94405`. Status: done: PR #99, merge commit f6571a0, audit PR #101, merge commit 25c78d1 (APPROVE; findings F-V2-3e-audit-1 and -2 Minor deferred to BENCH-FIX-2, -3 and -4 Info accepted).
- Goal: implement `mcbench -scenario s6` (5 simulated memory scripts, unplaceable run, and `-real` run), OV-13 signals, and ADR-0023 Section 11 metrics; owner runs on `cb13a81`.
- Owned files: `Makefile`, `cmd/mcbench/**`, `docs/benchmarks/README.md`, `docs/agents/TASKS.md`, `reports/claude/V2-3e.md`.

### V2-3d2b — ADR-0023 slice d2b: worker side of the wire
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/V2-3d2b`, based on `origin/main` at `a9802eb`. Status: done: PR #96, merge commit 94562bc, audit PR #97, merge commit 258c13a (PASS with minor follow-ups), fix round 2 PR #98, merge commit 0a94405.
- Goal: Part 0 (`DefaultMaxAttempts` lock separation), shared `domain.MemoryFits`/`WorkerMemoryCheck`, worker `checks_resources` registration, final memory check (`finalCheck`), `deliverDecline`, `SetProbeFactory`, and fix round 1/2.
- Owned files: `internal/coordinator/service.go`, `internal/domain/placement.go`, `internal/worker/**`, `tests/integration/**`, `docs/agents/TASKS.md`, `reports/claude/V2-3d2b.md`.

### V2-3d2a — ADR-0023 slice d2a: coordinator side of the wire
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/V2-3d2a`, based on `origin/main` at `b7016e3`. Status: done: PR #93, merge commit a9802eb, audit PR #94, merge commit dc3e033 (PASS with findings).
- Goal: three V2-3d1 audit fixes and the two attempt count sites; `SetMaxDeclines` and `applyPlacementConfig`; submit `requirements`; the job view (`requirements`, `unplaceable`); `checks_resources` on register and list; poll `requirements` and `resource_check`; `POST /v1/jobs/{id}/attempts/{attempt_id}/decline`; tests and mutants.
- Out of scope: worker code (V2-3d2b), `mc` flags, docs and ADR edits (Gemini after the audit), migrations, the flip-flop benchmark.
- Owned files: `internal/api/**`, `internal/coordinator/**`, `cmd/coordinator/**`, `internal/domain/**` (small additions), `internal/storage/**` and `storagetest`, `scripts/test-compat.sh`, `cmd/mc/failure.go`, `tests/internal/sectest/invariants.go`, `tests/integration/**`, `tests/db-integration-tests.list`, `docs/agents/TASKS.md`, `reports/claude/V2-3d2a.md`.

### V2-3d1 — ADR-0023 slice 4: decline in storage
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/V2-3d1`, based on `origin/main` at `884c6b0` (DOC-SYNC-12). Status: done: PR #90, merge commit 8472e1e, audit PR #91, merge commit 522d8f2 (PASS with findings).
- Goal: Part 0 (F-V2-3c-audit-1 tag check in `scripts/test-compat.sh`, F-V2-3c-audit-2 guard of `postgres.Repository.placement`); `domain` decline decisions; `DeclineAttempt` in both repositories with the ADR-0023 Section 7.1 writes; used attempts (`attempt_no` minus declines) at the four budget and backoff sites (AM-5); tests and mutants.
- Out of scope: the HTTP endpoint, `Service` method, worker probe and decline call, `resource_check`, `checks_resources` wiring, docs and ADR edits, the flip-flop benchmark (V2-3d2, V2-3e).
- Owned files: `internal/storage/**`, `internal/domain/**` (small additions), `internal/coordinator/**` (only for a fake that must implement the new method; none needed), `Makefile` and `scripts/test-compat.sh` (Part 0 only), `tests/*.list` (only if needed; not touched), `docs/agents/TASKS.md`, `reports/claude/V2-3d1.md`.

### V2-3b — ADR-0023 slice 2: migration 000009 and snapshots
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/V2-3b`, based on `origin/main` at `76083d2`. Status: done: merge commit 2e5c21e, audit merge commit 07cecde (PASS with findings).
- Goal: ADR-0023 Section 15 slice V2-3b: migration `000009_resource_placement.sql` (Section 9.1); both repositories store and read `jobs.req_*`, `workers.checks_resources`, `attempts.decline_reason` and the unplaceable columns (plain fields); snapshots of `attempts.node_id` and `attempts.demand_memory_mb` at every claim path and `DispatchJob`, `jobs.assigned_node_id` at reservation, cleared wherever `assigned_worker_id` is cleared; the `reserved` and `recent` inputs (`domain.NodeSnapshot`); `make test-compat COMPAT_TAG=<tag>`; `docs/schema.md` for 000009.
- Out of scope: admission, `holdable`, node locks, new events, API and worker changes (V2-3c, V2-3d).
- Owned files: `internal/storage/**`, `internal/domain/**` (small additions), `Makefile` (`test-compat` only), `scripts/` (one new script), `tests/db-integration-tests.list`, `tests/security-tests.list`, `docs/schema.md`, `docs/agents/TASKS.md`, `reports/claude/V2-3b.md`.

### V2-3a — ADR-0023 slice 1: domain and config
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/V2-3a`, based on `origin/main` at `2411342`. Status: done: merge commit 76083d2.
- Goal: ADR-0023 Section 15 slice V2-3a: requirement type and validation; `DECLINED`, decline reasons, failure and unplaceable reasons, `JOB_DECLINED` and `JOB_UNPLACEABLE`; edges `RUNNING -> QUEUED` and `QUEUED -> FAILED`; the used-attempts function; the admission decision function (rules 0 to 6); `holdable` and its reason; parsing of the memory, cool-down, cap and unplaceable-timeout settings; AM-4.
- Out of scope: migrations, storage, repositories, SQL, API, worker, sweeper, pass; user docs for the new settings (V2-3d2).
- Owned files: `internal/domain/**`, `internal/config/**`, `docs/adr/0022-node-capability-model.md` (AM-4 section only), `docs/agents/TASKS.md`, `reports/claude/V2-3a.md`.

### REL-5 — Prepare release v1.3.0
- Builder: Claude Code. Auditor: Gemini (`agent/gemini/REL-5-audit`). Branch: `agent/claude/REL-5`, based on `origin/main` at `fc62bac`. Status: done: merge commit df991fe, audit merge commit 459ff4f; released as v1.3.0 (tag on 459ff4f, 2026-12-03).
- Goal: `internal/version` at `v1.3.0`; `CHANGELOG.md` `[1.3.0] - 2026-12-03`; `docs/release/v1.3.0-notes.md` from `NEXT-notes.md` (deleted), every behaviour change checked with a live `curl`, rollback to v1.2.0 executed; three stale checklist items from REL-5-PREP; ADR-0023 status Accepted; status docs say v1.3.0 is prepared, not yet tagged.
- Owned files: `internal/version/version.go`, `CHANGELOG.md`, `docs/release/v1.3.0-notes.md` (new), the draft notes `NEXT-notes.md` (delete), `docs/release/RELEASE_CHECKLIST.md`, `docs/adr/0023-resource-aware-placement.md` (status lines and the OV table status only), `docs/PROJECT_STATE.md`, `README.md`, `docs/roadmap.md`, `docs/agents/TASKS.md`, `reports/claude/REL-5.md`.

### V2-3-ADR — V2-3 node capabilities and scheduling ADR
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/V2-3-ADR`. Status: done: merge commit d6e7b7d, audit merge commit fc62bac; ADR-0023 accepted 2026-12-03 (design only).

### DOC-SYNC-9 — Record GATE-2, DOC-SYNC-8 and V2-3-INPUTS, plus one release-notes correction (docs only)
- Builder: Gemini. Auditor: orchestrator review. Branch: `agent/gemini/DOC-SYNC-9`. Status: done: merge commit b08b238.
- Goal: record GATE-2 (`8b03e51`), DOC-SYNC-8 (`accb26b`) and V2-3-INPUTS (`2d3f2fd`), record V2-3-ADR as active, and append a dated correction to `docs/release/v1.2.0-notes.md`.

### DOC-SYNC-5 — Record today's merged work and small corrections (docs only)
- Builder: Gemini. Auditor: orchestrator review. Branch: `agent/gemini/DOC-SYNC-5`. Status: done: merge commit fc92bdb.
- Goal: move REL-4 to Done (`a1f7f95`), record DOC-HARDEN-1 (`493d536`), FLAKY-1 (`b54e1c3`, audit `e496ad7`), FLAKY-2 (`7b4eaf9`), and P4-13 historical import (`archive/gemini/P4-13`), update `docs/PROJECT_STATE.md` (sections 0 and 1, line 13), and add the background-command wait rule to `AGENTS.md`.
- Owned files: `docs/agents/TASKS.md`, `docs/PROJECT_STATE.md` (sections 0 and 1, line 13), `AGENTS.md` (one added rule), `docs/agents/handoffs/P4-13.md`, `docs/agents/reviews/docs-drift-v1.md`, `reports/gemini/P4-13.md`, `reports/gemini/DOC-SYNC-5.md`.

### REL-4 — Record the v1.2.0 release (docs only)
- Builder: Gemini. Auditor: orchestrator review. Branch: `agent/gemini/REL-4`. Status: done: merge commit a1f7f95.
- Goal: record the `v1.2.0` tag (`ab7c921`, 2026-12-01), release page, assets, owner and branch gate counts, add the three missing node settings rows to `README.md`, fix raw U+2028/U+2029 escapes in `docs/release/v1.2.0-notes.md`, and move REL-3 to Done.
- Owned files: `docs/PROJECT_STATE.md` (sections 0 and 1), `README.md` (badge, table row, Status section, Settings table), `docs/roadmap.md` (line 6), `docs/release/v1.2.0-notes.md` (line 40), `docs/agents/TASKS.md`, `reports/gemini/REL-4.md`.

### REL-3 — Prepare release v1.2.0
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/REL-3`. Status: done: merge commit 1f32a25, audit merge commit ab7c921; released as v1.2.0 (tag on ab7c921, 2026-12-01).
- Goal: `internal/version` at `v1.2.0`; `CHANGELOG.md` `[1.2.0]`; `docs/release/v1.2.0-notes.md` for v1.1.0 users with a rollback section limited to what was executed (v1.1.0 coordinator and worker on a schema 8 database); stale docs from the GO-127 and NODE-HARDEN audits; release checklist dry run (no tag, no release). The owner tags and publishes after merge.
- Owned files: `internal/version/version.go` (+test), `CHANGELOG.md`, `docs/release/v1.2.0-notes.md` (new), `docs/release/RELEASE_CHECKLIST.md`, `docs/roadmap.md`, `docs/benchmarks/README.md`, `docs/schema.md`, `docs/post-v1/CURRENT_BASELINE.md`, `scripts/check-go-version.sh` (comment), `docs/PROJECT_STATE.md` (sections 0 and 1), `README.md` (Status section), `docs/agents/TASKS.md`, `AGENTS.md` (sections 7 and 8, [Proposed]), `reports/claude/REL-3.md`.

### NODE-HARDEN — Coordinator-assigned telemetry interval, hardware change window, display_name rule
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/NODE-HARDEN`. Status: done (merge commit 35a1439, audit merge commit c3ffd72).
- Goal: carry out the owner's OD-23 decisions (owner decision, 2026-11-30): coordinator-assigned telemetry interval (default 10 s, 1 s..5 min) with `expires_at`/`stale`, at most 3 changed hardware versions per node per rolling 60 minutes, `display_name` refusing Unicode Cc/Cf/Zl/Zp, the V2-1d audit fixes F-AUDIT-1/2, mcbench s5 wiring, and the ADR-0022 amendment (Section 18). Migration 000008.

### GO-127 — Move to Go 1.27.4, update dependencies, make API JSON escaping explicit
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/GO-127`. Status: done (merge commit 0510405, audit merge commit 67aaf49).
- Goal: release v1.2.0 on a supported Go. `go.mod` `go 1.27.4` (no `toolchain` line), dependencies at their latest minor and patch within the same major, and `writeJSON` choosing its JSON escaping explicitly (`encoding/json/v2`, v1 options, HTML and JavaScript escaping off) so the SEC-067 fix no longer depends on the Go version. The two Go-caused test changes (mux redirect 307, header-count 431) get new expected values. ADR-0009 amendment [Proposed].
- Owned files: `go.mod`, `go.sum`, `internal/api/` (`writeJSON` and its tests), `tests/abuse/transport_test.go` (expected values only), `scripts/check-go-version.sh` (comment only), `docs/adr/0009-postgres-persistence-and-driver.md` (amendment section only), `README.md` (badge and prerequisites line), `docs/release/RELEASE_CHECKLIST.md`, `CHANGELOG.md` ([Unreleased]), `docs/security/findings.md` (SEC-067 row, one sentence), `docs/agents/TASKS.md` (these rows), `reports/claude/GO-127.md`.

### MOD-PATH — Rename the Go module path to match the repository
- Builder: Claude Code. Auditor: orchestrator review (owner decision 2026-11-30, no Gemini audit). Branch: `agent/claude/MOD-PATH`. Status: merged in merge commit c8cb10e.
- Goal: `go.mod` module `github.com/BlaZe08-Dev/MiniCloud` (was `.../Minicloud`), every `.go` import prefix, the live-doc lines that state the path, a `tests/docs` guard on the `go.mod` module line. History (`reports/`, handoffs, reviews, ADRs, benchmark results, `docs/security/findings.md`) is left as written.
- Owned files: `go.mod`, every `.go` file (import path only, plus the new `tests/docs` test), `docs/release/RELEASE_CHECKLIST.md`, `docs/post-v1/CURRENT_BASELINE.md`, `CHANGELOG.md` ([Unreleased]), `docs/agents/TASKS.md` (these rows), `reports/claude/MOD-PATH.md`.

### DEV-GOPIN-1 — The quality gate refuses the wrong Go version (tooling only)
- Builder: Claude Code. Auditor: owner review. Branch: `agent/claude/DEV-GOPIN-1`. Status: merged in merge commit bd3dee0.
- Goal: the quality gate refuses the wrong Go version (tooling only).
- Owned files: `scripts/check-go-version.sh` (new), `scripts/gate.sh`, `Makefile` (the go-version target and its prerequisites), `reports/claude/DEV-GOPIN-1.md`.

### DEV-HOOKS-1 — Claude Code hooks and `make gate` quality gate (tooling only)
- Builder: Claude Code. Auditor: owner review. Branch: `agent/claude/setup-hooks`. Status: merged in merge commit 448616e (including flock serialization b13d95f).
- Goal: enforce the AGENTS.md section 3 and 6 rules mechanically for Claude Code sessions: a `make gate` target (gofmt -l, go vet, go build, make test-docs, `go test -race` with the database URL unset, PASS/SKIP/FAIL counts, log in `.gate.log`), a PreToolUse guard for the forbidden git and database commands and for `.env` and `go.sum` edits, a PostToolUse gofmt and vet check on edited Go files, and a Stop hook that runs the gate only when the `.go` state changed since the last pass. No new rules: AGENTS.md stays the single source.
- Owned files: `.claude/` (`settings.json`, `hooks/`), `scripts/gate.sh`, `Makefile` (the `gate` target and its `.PHONY` entry only), `docs/agents/templates/`, `.gitignore` (the `.gate.log`, `.gate.hash` and `.gate.lock` lines only), `docs/agents/TASKS.md` (this entry), `reports/claude/DEV-HOOKS-1*.md`.
- Out of scope: any `.go` file outside a throwaway failure check that is reverted, `go.mod`/`go.sum`, `AGENTS.md`, `CLAUDE.md`, ADRs, migrations, `make test-db` and any database or Docker change.

### REL-2 — Record v1.1.0 release and checklist updates (docs only)
- Builder: Gemini. Auditor: orchestrator review. Branch: `agent/gemini/REL-2`. Status: merged in PR #72 (merge commit 588fcfd).
- Goal: record v1.1.0 release in PROJECT_STATE and README, finalize RELEASE_CHECKLIST build/release steps, move REL-1 and V1x-03 to Done, and fix F-V2-2-02 location path in review record.
- Owned files: `docs/PROJECT_STATE.md`, `README.md`, `docs/release/RELEASE_CHECKLIST.md`, `docs/agents/TASKS.md`, `docs/agents/reviews/V2-2.md`, `reports/gemini/REL-2.md`.

### V2-2 — Workload generator and benchmark harness
- Builder: Claude Code (Sonnet). Auditor: Gemini. Branch: `agent/claude/V2-2`. Status: merged in PR #67 (implementation, merge commit f6ef868) and PR #68 (audit, merge commit bd94138). ADR-0021 Accepted. Orchestrator decisions: `docs/agents/handoffs/V2-2-orchestrator-decisions.md`. Handoff: `docs/agents/handoffs/V2-2.md`. Own database only: `minicloud_claude_test`.
- Goal: a repeatable, honest measurement of job flow, claim cost and per-worker built-in task speed, with a recorded environment; supplies the median-of-N speed inputs for the proposed V2-3 score and real numbers for SEC-036/SEC-037. ADR: [`0021-benchmark-harness.md`](../adr/0021-benchmark-harness.md) (Accepted).
- Acceptance criteria (Stage B, as accepted in ADR-0021):
  - `cmd/mcbench` (stdlib only) drives a coordinator and workers over the real HTTP API on 127.0.0.1; zero changes under `internal/`.
  - Scenarios S1 throughput, S2 claim cost, S3 worker speed, S4 burst with built-in tasks only; warm-up discarded and labelled; every repeat recorded; min, median, p95, max and N reported.
  - Refuses to start on a busy machine (load average flag) and on any database other than the agent's own; never touches `minicloud_test`.
  - Every result carries the full environment record or is invalid; one JSON plus one markdown per run.
  - Unit tests for statistics, report format, idle check and database guard, deterministic, no real-clock sleeps; a short smoke test; benchmarks not in any gate; `make bench` added, `make test-*` unchanged.
  - the benchmarks README (to be added in Stage B), CHANGELOG entry, one real run of each scenario saved under `docs/benchmarks/`; no invented numbers.
- Out of scope: dispatch behaviour changes, SEC-036/037 fixes, migrations, Docker, auth, Redis, non-loopback networks, `tests/docs/citation_allowlist.txt`, `make test-outage`.
- Owned files: `docs/adr/0021-benchmark-harness.md`, `cmd/mcbench/**`, `docs/benchmarks/**`, `Makefile` (the `bench` target only), `docs/agents/TASKS.md` (this entry), `CHANGELOG.md`, `docs/agents/handoffs/V2-2*.md`, `reports/claude/V2-2*.md`, and the test files created under `cmd/mcbench/`.

### PV-01 — Post-V1 documentation reconciliation and design freeze
- Goal: apply sections 3 to 5 of the post-V1 integration spec (orchestrator proposal, 2026-11-15, owner decisions D1 to D3): add `docs/post-v1/` (13 files, corrected), ADR-0018 with the ADR-0004 amendment, the trust model (D2) and the device model (D3); amendment notes in ADR-0004 and ADR-0008; scoped AGENTS.md rule, context map, precedence list and three standing rules; README, PROJECT_STATE top section, roadmap V2/V3/V4 table, CHANGELOG reconciliation, architecture.md post-V1 section; CLAUDE.md and GEMINI.md navigation; this board (next migration 000006, stale rows closed against merged PRs).
- Builder: Claude Code. Auditor: owner review (the AGENTS.md change needs the owner). Branch: `agent/claude/PV-01`. Status: complete, merged in PR #55.
- Owned files: `docs/post-v1/**`, `docs/adr/0018-ai-assisted-workflow-dispatch.md`, `docs/adr/0004-version-boundaries-and-compatibility.md` (amendment note only), `docs/adr/0008-dispatch-transport-queue-interface.md` (note only), `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `README.md`, `docs/PROJECT_STATE.md` (top section and milestone line only), `docs/roadmap.md`, `docs/architecture.md`, `CHANGELOG.md`, `docs/agents/TASKS.md`, `docs/agents/handoffs/PV-01.md`, `reports/claude/PV-01.md`.
- Out of scope: any `.go` file, migrations, `go.mod`/`go.sum`, API routes, tests, `tests/docs/citation_allowlist.txt` (unless `make test-docs` needs it), `docs/security/**`, historical handoffs and reviews, running docker or `make test-outage`. No implementation task is started.

### PV-02 — Record proposed placement, cross-platform and AI-noise designs
- Goal: record the owner's three questions of 2026-11-17 as labelled design text so no future builder mistakes them for implemented or decided features: V2-3 placement algorithm (filter, score, round-robin tie-break), heterogeneous devices support status, and V4 AI noise controls. Open decisions OD-21 to OD-25 added, none answered.
- Builder: Claude Code. Auditor: owner review. Branch: `agent/claude/PV-02`. Status: complete, merged in PR #59.
- Owned files: `docs/post-v1/NODE_CAPABILITIES.md`, `docs/post-v1/ARCHITECTURE.md`, `docs/post-v1/INTELLIGENCE_DISPATCHER.md`, `docs/post-v1/SECURITY.md`, `docs/post-v1/OPEN_DECISIONS.md`, `docs/post-v1/ROADMAP.md`, `docs/post-v1/IMPLEMENTATION_PLAN.md`, `docs/roadmap.md`, `docs/agents/TASKS.md`, `docs/PROJECT_STATE.md` (one line), `docs/agents/handoffs/PV-02.md`, `reports/claude/PV-02.md`.
- Out of scope: any `.go`, `.sql`, `go.mod`, `go.sum`, `tests/` or `tests/docs/citation_allowlist.txt` change; `AGENTS.md`, any ADR, `docs/security/findings.md`; a new ADR (the V2-3 ADR is written later); database tests and `make test-outage`.

### O1-check — Investigation: HTML escaping payload expansion (SEC-067)
- Goal: determine whether HTML escaping in coordinator API response writer inflates valid payloads under 64 KiB over the worker execution limit, causing false-positive permanent failures.
- Builder: Gemini. Auditor: orchestrator review. Branch: `agent/gemini/O1-check`. Status: complete, merged in PR #56.
- Owned files: `docs/agents/reviews/O1-check-evidence/**`, `reports/gemini/O1-check.md`, `docs/security/findings.md`, `docs/agents/TASKS.md`.
- Out of scope: any `.go` file, migrations, `go.mod`/`go.sum`, `tests/docs/citation_allowlist.txt`, worker, executor, storage.

### V1x-02 — Fix SEC-067: stop HTML escaping inflating poll payloads over worker limit
- Goal: Fix SEC-067 by configuring coordinator HTTP response encoder with `SetEscapeHTML(false)` so valid payloads containing HTML characters preserve exact wire byte fidelity; ensure `X-Content-Type-Options: nosniff` header is present.
- Builder: Claude Code. Auditor: Gemini (read-only). Status: merged in PR #60 (branch `agent/claude/V1x-02`); audit APPROVE (review `docs/agents/reviews/V1x-02.md`), archived in PR #61; findings F-V1x02-1 and F-V1x02-2 are minor; SEC-067 is Fixed.
- Owned files: `internal/api/handlers.go`, `internal/api/*_test.go`, `docs/**`.
- Out of scope: worker, executor, storage, migrations.
- Acceptance criteria:
  1. A regression test shows the poll response bytes equal the submitted payload for `<`, `>`, `&`, and U+2028/2029, and fails when the fix is reverted (mutation proof).
  2. A header test verifies `X-Content-Type-Options: nosniff` on API responses.
  3. Worker and executor packages remain completely unchanged.
  4. An old worker still completes jobs successfully.
  5. Baseline test and benchmark counts are not lower.
  6. Auditor Gemini is read-only.

### V2-0 — Worker concurrency semantics (placeholder; full spec to be written by the orchestrator)
- Goal: decide and document slot semantics (real concurrent execution with supervision, or advertise what is actually executed), ADR first, then implementation. The worker today runs one task at a time while registration and heartbeat report `available_slots` equal to `TotalSlots` (confirmed by code reading, `internal/worker/client.go` func `Run` and func `register`; spec section 2). Exit: advertised capacity equals real concurrency; race tests; V1 worker protocol still compatible.
- Builder: Claude Code. Auditor: to be assigned. Branch: `agent/claude/V2-0`. Status: merged in PR #57 (implementation) and PR #58 (audit fix round 1). ADR-0019 Accepted.
- Owned files (Stage B): `internal/worker/*`, `internal/config/config.go` (slots upper bound), docs (`README.md`, `CHANGELOG.md`, `docs/PROJECT_STATE.md`, `docs/post-v1/CURRENT_BASELINE.md`, `docs/roadmap.md`, `docs/adr/0019-worker-concurrency-semantics.md`, `docs/adr/0017-assignment-round-robin.md` (Q5 note only), this board, `docs/agents/handoffs/V2-0.md`, `docs/agents/handoffs/V2-0-evidence/**`, `reports/claude/V2-0*.md`). A test under `tests/` only if it truly assumes a serial worker, with evidence first.
- Out of scope: coordinator, storage, migrations, API routes, `go.mod`/`go.sum`, `tests/docs/citation_allowlist.txt`, running `make test-outage`.

### V2-0b — Round-robin uses every free slot
- Goal: remove `domain.EffectiveWorkerSlots` so the ADR-0017 assignment pass reserves work up to the worker's real slots (`A + R < S`, at most `domain.MaxReservationsPerWorker = 8` live reservations), for workers that declare `executes_concurrently`; amend ADR-0017. Until a worker declares it, parallelism stays one job per worker.
- Builder: Claude Code. Auditor: Opus (independent session). Branch: `agent/claude/V2-0b`. Status: merged in PR #63 (implementation) and PR #64 (audit). ADR-0020 Accepted. Migration 000006 merged. Handoff `docs/agents/handoffs/V2-0b.md`, evidence `docs/agents/handoffs/V2-0b-evidence/`. Before V2-1.
- Acceptance criteria:
  - A worker that registers with `executes_concurrently: true` is reserved jobs while `A + R < total_slots`, with `R <= 8`; a worker that does not send the field keeps one slot (`TestConformance_Assign_ReservationsUpToDeclaredSlots`, `TestConformance_Assign_UndeclaredFourSlotWorkerKeepsOneSlot`, `TestConformance_Assign_ReservationCapPerWorker`).
  - The fallback claim and the PostgreSQL re-check under the worker row lock apply the same sum and cap as the pass snapshot (INV-10r): `TestConformance_Claim_FallbackRespectsReservedSlots`, `TestPostgresRepository_Assign_RecheckUsesSlotRule`, `TestPostgresRepository_Assign_RecheckCountsLiveReservations`.
  - Lapses stay per job; a reservation that outlives a stopped worker lapses once and is counted; the bound `MaxPollBackoff + M x IdlePollInterval = 4.6 s < MinAcceptWindow` is pinned by a test.
  - Migration `000006` is additive and forward-only; `/v1` changes are additive only (optional register field, new field on the worker view); `fifo_pull` and v1.0.0 workers behave as before.
  - Mutants M1 to M9 (M8 as M8a to M8d) each fail a named test and pass after restore; gates (`make test-docs`, `test-db`, `test-security`, the unset suite and `test-race`) pass; SEC-015 updated and SEC-068 registered.
  - Measure the `round_robin` assignment-pass overhead (V2-0 audit O-1: 8 `sleep` jobs of 5 s on one worker took 46.60 s under `round_robin` against 40.41 s under serial `fifo_pull`, about 6 s slower); results in the handoff.
- Owned files (the files the branch actually touched, excluding evidence logs): `internal/domain/assignment.go`, `internal/domain/worker.go`, `internal/storage/inmemory_assignment.go`, `internal/storage/postgres/assignment.go`, `internal/storage/postgres/repository.go`, `internal/storage/postgres/migrations/000006_worker_executes_concurrently.sql`, `internal/worker/client.go`; tests `internal/domain/assignment_test.go`, `internal/storage/inmemory_assignment_test.go`, `internal/storage/postgres/assignment_test.go`, `internal/storage/postgres/migration_000005_test.go`, `internal/storage/postgres/migration_000006_test.go`, `internal/storage/storagetest/assignment_slots.go`, `internal/coordinator/assignment_test.go`, `internal/api/register_concurrent_test.go`, `internal/worker/real_slots_test.go`, `tests/abuse/real_slots_test.go`, `tests/faultinject/real_slots_test.go`, `tests/security-tests.list`; docs `CHANGELOG.md`, `README.md`, `docs/PROJECT_STATE.md`, `docs/adr/0017-assignment-round-robin.md`, `docs/adr/0020-round-robin-real-slots.md`, `docs/agents/TASKS.md`, `docs/agents/handoffs/V2-0b.md`, `docs/agents/handoffs/V2-0b-orchestrator-decisions.md`, `docs/agents/handoffs/V2-0b-evidence/`, `docs/fault-injection-plan.md`, `docs/protocol.md`, `docs/roadmap.md`, `docs/schema.md`, `docs/security/findings.md`, `docs/post-v1/` (ARCHITECTURE, IMPLEMENTATION_PLAN, ROADMAP, WORKFLOW_MODEL), `reports/claude/V2-0b.md`, `reports/claude/V2-0b-adr.md`.

### V2-1 — Node and capability model (D3)
- Goal: device model D3 per `docs/post-v1/NODE_CAPABILITIES.md`: additive forward-only migration 000007 (000006 is taken by V2-0b) with `nodes` (identity only), `node_hardware`, `node_telemetry` and nullable `workers.node_id`; `node_tools` is designed in the V2-1 ADR but created in V4-3. Designed in [ADR-0022](../adr/0022-node-capability-model.md) (OD-08, OD-09 and OD-19 answered).
- Builder: Claude Code. Auditor: Gemini (V2-1a, V2-1c, V2-1d), Claude Code (V2-1b). Status: [ADR-0022](../adr/0022-node-capability-model.md) is Accepted (2026-11-21, owner decision; `docs/agents/handoffs/V2-1-owner-acceptance.md`). All five implementation slices (V2-1a to V2-1e) are merged.
- Slices (ADR-0022 Section 15): V2-1a (merged, PR #77 / audit PR #78), V2-1b (merged, PR #79 / audit PR #80), V2-1c (merged, PR #81 / audit PR #82), V2-1d (merged, PR #83 / audit PR #84), V2-1e (abuse tests, merged, merge commit 43a1f3c, audit merge commit f71b488).

### P4-21 — Docs part 2 from the P4-18 audit
- Goal: Fix docs drift identified in P4-18 audit: README (configuration table, env error handling, dispatch statement, make targets, SEC-012 timeout clamping), phase4-plan.md (C21 assignment pass vs lease sweeper), schema.md (migrations 000004 & 000005 merged), field-limits.md (chk_attempts_last_error_size and 000004/000005 constraints), roadmap.md & state-machine.md (default policy wording), architecture.md (Scheduler row and Slice 3d default policy), ADR-0003 & ADR-0011 (amendment line for default policy), and .env.example (commented-out coordinator variables).
- Builder: Gemini. Auditor: to be assigned. Branch: `agent/gemini/P4-21`. Status: complete, merged in PR #49.
- Owned files: `README.md`, `docs/phase4-plan.md`, `docs/schema.md`, `docs/security/field-limits.md`, `docs/roadmap.md`, `docs/state-machine.md`, `docs/architecture.md`, `docs/adr/0003-pull-based-worker-protocol.md`, `docs/adr/0011-postgres-dispatch-and-recovery.md`, `.env.example`, `docs/agents/TASKS.md`, `reports/gemini/P4-21.md`.
- Out of scope: Go code files, database schema or migrations, allowlist modifications, `docs/PROJECT_STATE.md`, `docs/adr/0017-assignment-round-robin.md`, `docs/security/findings.md`, `docs/security/test-plan.md`, `docs/fault-injection-plan.md`.

### P4-15 — Register findings SEC-063..065 and correct P4-14 result delivery estimate
- Goal: Register SEC-063 (submit flood / unauthenticated API), SEC-064 (backoff shift overflow F-5c2-1), and SEC-065 (mixed clocks ADR-0017 note 14) in `docs/security/findings.md`; correct retry count estimate arithmetic for result delivery in `docs/agents/handoffs/P4-14.md`.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-15`. Status: complete, merged in PR #43.
- Owned files: `docs/security/findings.md`, `docs/agents/handoffs/P4-14.md`, `docs/agents/TASKS.md`, `reports/gemini/P4-15.md`.
- Out of scope: Go code files, `docs/PROJECT_STATE.md`, `docs/adr/0017-assignment-round-robin.md`, database schema or migrations.

### P4-14 — Fix backoff overflow (finding F-5c2-1)
- Goal: Fix integer shift overflow in `ComputeBackoffWithJitter` (`internal/worker/client.go`) for failure counts >= 64; ensure positive, bounded backoff for all failure counts (0..MaxInt) with unchanged growth; add table and property tests in `internal/worker/client_test.go`.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-14`. Status: merged in PR #42 (corrected by PV-01).
- Owned files: `internal/worker/client.go`, `internal/worker/client_test.go`, `docs/agents/handoffs/P4-14.md`, `docs/agents/handoffs/P4-14-evidence/**`, `reports/gemini/P4-14.md`, `docs/agents/TASKS.md`.
- Out of scope: coordinator API changes, database schema or migrations, allowlist modifications, PROJECT_STATE.md.

### P4-12 — Friendlier make test-security guard (refuse shared database early)
- Goal: Add an early refusal guard (`tests/require-own-db.sh`) to `make test-security` when `MINICLOUD_TEST_DATABASE_URL` is unset or points to the shared database `minicloud_test`, printing a clear 5-line message explaining the own-database requirement and how to override with `ALLOW_SHARED_DB=1`.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-12`. Status: merged in PR #39 (corrected by PV-01).
- Owned files: `Makefile`, `tests/require-own-db.sh`, `docs/testing-postgres.md`, `docs/PROJECT_STATE.md`, `docs/agents/TASKS.md`, `docs/agents/handoffs/P4-12.md`, `reports/gemini/P4-12.md`.
- Out of scope: Go code modifications, schema migrations, allowlist edits, running docker or real security tests.

### P4-11 — Register follow-ups and fix stale statuses (P4-08a..P4-10, SEC-012, SEC-062)
- Goal: Register follow-ups and fix stale statuses; update `TASKS.md` and `PROJECT_STATE.md` with merged PRs #33-#36 (P4-08a, P4-09, P4-08b, P4-10); update `threat-model.md` for SEC-012 fix in Slice P4-09 (`ClampExecutionTimeout`); register SEC-062 in `findings.md` and `PROJECT_STATE.md` for older environment helpers silent fallback; import P4-08b 5a review records from `origin/agent/claude/P4-08b-review`; add orchestrator-verified gate entry for main `cb51adc` in `PROJECT_STATE.md`.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-11`. Status: merged in PR #37 (corrected by PV-01).
- Owned files: `docs/agents/TASKS.md`, `docs/PROJECT_STATE.md`, `docs/security/threat-model.md`, `docs/security/findings.md`, `docs/agents/reviews/P4-08b.md`, `reports/claude/P4-08b-review.md`, `docs/agents/reviews/P4-08b-evidence/**`, `docs/agents/handoffs/P4-11*`, `reports/gemini/P4-11.md`.
- Out of scope: production Go code, database schema or migrations, allowlist modifications.

### P4-10 — Worker response body limit and URL path escaping (SEC-060, SEC-061)
- Goal: Fix SEC-060 by bounding poll response reads in `internal/worker/client.go` func `pollWork` with `io.LimitReader` and named constant `MaxPollResponseBytes` (set above `executor.MaxPayloadSizeBytes` with headroom for envelope); fix SEC-061 by escaping `JobID` and `AttemptID` with `url.PathEscape` in func `renewOnce` and func `reportResult`; write unit tests `TestPollWork_OversizedResponseRejected`, `TestPollWork_MaxLegalAssignmentAccepted`, and `TestWorker_URLPathEscaping_RenewAndReport` in `internal/worker/hardening_test.go`; execute mutations M1-M4 with evidence; update `findings.md`, `PROJECT_STATE.md`, `TASKS.md`, and `protocol.md`.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-10`. Status: merged in PR #36.
- Owned files: `internal/worker/client.go`, `internal/worker/hardening_test.go`, `docs/security/findings.md`, `docs/PROJECT_STATE.md`, `docs/agents/TASKS.md`, `docs/protocol.md`, `docs/agents/handoffs/P4-10*`, `reports/gemini/P4-10.md`.
- Out of scope: coordinator API changes, database schema or migrations, allowlist modifications.

### P4-09 — Worker execution timeout clamping (SEC-012)
- Goal: Clamp coordinator-supplied `TimeoutSeconds` in `internal/worker/client.go` to `[1, 86400]` seconds (`MaxExecutionTimeoutSeconds = coordinator.MaxTimeoutSeconds`) with 64-bit integer multiplication overflow protection and warning logging; implement pure function `ClampExecutionTimeout`; write table-driven unit tests and end-to-end test `TestWorker_ExcessiveTimeoutClamped`; update SEC-012 to Confirmed, Fixed and register findings SEC-059..061.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-09`. Status: merged in PR #34.
- Owned files: `internal/worker/**`, `docs/security/findings.md`, `docs/PROJECT_STATE.md`, `docs/agents/TASKS.md`, `docs/protocol.md`, `docs/failure-model.md`, `docs/agents/handoffs/P4-09*`, `reports/gemini/P4-09.md`.
- Out of scope: coordinator API changes, database schema or migrations, allowlist modifications.

### P4-08d — ADR-0017 slice 5c, part 1 (coordinator loop, grace, binary wiring)
- Goal: the coordinator assignment loop of ADR-0017 Section 2.1 (timer, submit trigger, repeat rule and yield, INV-20, INV-21), decisions on the database clock only; the rate-limited stale heartbeat ERROR log (A2, Section 4.5); tests for the PostgreSQL refresh threshold and the poll-write throttle deferred by implementation note 9; grace wiring from the lease sweeper to the pass (INV-9, Section 4.4); binary wiring (P4-08c review F-R3): `cmd/coordinator` applies `SetAssignmentSettings` then `SetDispatchPolicy`, fails startup on either error, logs the effective policy and settings, and starts the loop only under round_robin (default stays `fifo_pull`); one validator for the A1 rules, with a cross-test between config and service.
- Builder: Claude Code. Auditor: Claude Code (an independent session). Branch: `agent/claude/P4-08d`. Status: merged in PR #40 (corrected by PV-01).
- Owned files: `internal/coordinator/assignment*.go`, `internal/coordinator/service.go`, `internal/coordinator/sweeper.go`, `internal/coordinator/export_assignment_test.go`, `cmd/coordinator/main.go`, `cmd/coordinator/main_test.go`, `internal/storage/assignment.go`, `internal/storage/inmemory_assignment.go`, `internal/storage/inmemory_assignment_test.go`, `internal/storage/storagetest/assignment.go`, `internal/storage/postgres/assignment.go`, `internal/storage/postgres/assignment_test.go`, `internal/storage/postgres/assignment_coordinator_test.go`, `docs/adr/0017-assignment-round-robin.md` (implementation notes 16 onward only), `docs/agents/handoffs/P4-08d*`, `docs/agents/handoffs/P4-08d-evidence/`, `reports/claude/P4-08d.md`, `docs/agents/TASKS.md`.
- Out of scope (part 2, P4-08e): API fields, worker timing constants (INV-17), the fault and abuse suites of Section 6.4, the 1,000-iteration property test, measurements, docs sync; any change to `fifo_pull` behaviour; the Q1 default flip.

### P4-08e — ADR-0017 slice 5c, part 2 (placeholder; builder, auditor, owned files and full spec to be written by the orchestrator)
- Goal: the rest of ADR-0017 Section 7 slice 5c: job view fields and the poll `policy` and `fallback_reason` fields, the worker constant extraction and `TestPollTiming_AcceptWindowExceedsBackoff` (planned test, INV-17), the fault and API abuse suites of Section 6.4 (including `TestAPI_Poll_Flood_ThrottlesFreshnessWrites` (planned test)), `TestProperty_AssignmentSubState_ModelConformance` at 1,000 iterations, measurements, and the docs sync.

### P4-08f — ADR-0017 slice 5c, part 3 (fault, abuse and property suites, measurements)
- Goal: every test ADR-0017 Section 6.4 plans for slice 5c, under `tests/faultinject` and `tests/abuse` so `make test-security` runs them; the 1,000-iteration sub-state property test; the Section 6 measurements (the P4-08d flood numbers are reused); the worker test tidy-ups from the P4-08d and P4-08e audits. No production code change.
- Builder: Claude Code. Auditor: to be assigned. Branch: `agent/claude/P4-08f`. Status: merged in PR #44 (corrected by PV-01).
- Owned files: `tests/faultinject/assignment_test.go`, `tests/abuse/assignment_test.go`, `tests/internal/sectest/rr.go`, `tests/internal/sectest/rig.go`, `tests/security-tests.list`, `internal/coordinator/assignment_test.go`, `internal/worker/export_test.go`, `internal/worker/client_test.go`, `internal/worker/poll_timing_test.go`, `docs/adr/0017-assignment-round-robin.md` (implementation notes 31 to 36 only), `docs/agents/handoffs/P4-08f.md`, `docs/agents/handoffs/P4-08f-evidence/**`, `reports/claude/P4-08f.md`, `docs/agents/TASKS.md`.

### P4-16 — fix SEC-062 (older env helpers fall back silently)
- Goal: `getIntEnv` and `getDurationEnv` (and two new positive variants) return an error naming the variable and the bad value for a set value that does not parse, overflows, or is non-positive where positive is required; unset or empty keeps the default. Defaults and variable names unchanged.
- Builder: Claude Code. Auditor: to be assigned. Branch: `agent/claude/P4-16`. Status: merged in PR #46 (corrected by PV-01).
- Owned files: `internal/config/config.go`, `internal/config/env_helpers_test.go`, `tests/integration/startup_env_test.go`, `docs/agents/handoffs/P4-16.md`, `docs/agents/handoffs/P4-16-evidence/**`, `reports/claude/P4-16.md`, `docs/agents/TASKS.md`.
- Out of scope: `docs/security/**`, `PROJECT_STATE.md`, README, ADRs (SEC-062 is flipped in the docs sync), the `lookup*EnvStrict` helpers.

### P4-08g — fix round for the P4-08f audit
- Goal: kill the P4-08f audit's surviving mutants (Q10, Q11, Q18) and the weak tests (property test INV-3 coverage, deep-backlog yield proof, FS-21 bound, `passUntilReserved`, flood lower bound, outage-recovery test); `-p 1` on the Makefile targets that run several database packages; ADR-0017 corrections (notes 31 to 36, Sections 6.2 and 6.4). No production code change.
- Builder: Claude Code. Auditor: to be assigned. Branch: `agent/claude/P4-08g`. Status: merged in PR #45 (corrected by PV-01).
- Owned files: `internal/storage/storagetest/assignment.go`, `internal/storage/inmemory_assignment_test.go`, `internal/storage/postgres/assignment_test.go`, `internal/coordinator/assignment_test.go`, `tests/faultinject/assignment_test.go`, `tests/abuse/assignment_test.go`, `tests/internal/sectest/rr.go`, `Makefile` (`-p 1` on `test` and `test-race`), `docs/adr/0017-assignment-round-robin.md` (notes 31 to 36 and Sections 6.2 and 6.4 only), `docs/agents/handoffs/P4-08g.md`, `docs/agents/handoffs/P4-08g-evidence/**`, `reports/claude/P4-08g.md`, `docs/agents/TASKS.md`.

### P4-17 — default dispatch policy flips to round_robin
- Goal: `MINICLOUD_DISPATCH_POLICY` unset or empty selects `round_robin`; `fifo_pull` stays selectable explicitly; an invalid value is still a startup error (ADR-0017 Q1). Tests, scripts and docs that assumed `fifo_pull` as the default state their policy or change their expectation.
- Builder: Claude Code. Auditor: to be assigned. Branch: `agent/claude/P4-17`. Status: complete, merged in PR #47.
- Owned files: `internal/config/config.go`, `internal/config/assignment_config_test.go`, `cmd/coordinator/main_test.go`, `tests/internal/sectest/proc.go`, `scripts/demo.sh`, `docs/adr/0017-assignment-round-robin.md` (note 37 and the three default wordings only), `docs/agents/handoffs/P4-17.md`, `docs/agents/handoffs/P4-17-evidence/`, `reports/claude/P4-17.md`.
- Out of scope: README, `docs/PROJECT_STATE.md`, `docs/security/` and every other doc that says `fifo_pull` is the default (listed in the handoff for the docs sync).

### P4-20 — LeakScan worker poll retries under the default policy
- Goal: `TestSecurity_PartD_LeakScan` stays on the default policy and its worker poll retries a bounded number of times until the assignment arrives. No production code changes.
- Builder: Claude Code. Auditor: to be assigned. Branch: `agent/claude/P4-20`. Status: complete, merged in PR #48.
- Owned files: `tests/integration/part_d_security_test.go`, `tests/integration/leakscan_poll_test.go`, `docs/agents/handoffs/P4-20.md`, `docs/agents/handoffs/P4-20-evidence/`, `reports/claude/P4-20.md`.
- Out of scope: production code, `make test-outage` (the owner runs it), README, `docs/PROJECT_STATE.md`, `docs/security/`, the ADR.

### P4-22 — SEC-066: no raw database error text in coordinator logs
- Goal: every coordinator log site that can print a storage, pool or network error logs only a fixed error class (`internal/logsafe`), never error text. Error values, HTTP statuses, grace counting and retry classification unchanged. Built on `agent/claude/P4-20` (owner decision; P4-20 not yet merged).
- Builder: Claude Code. Auditor: to be assigned. Branch: `agent/claude/P4-22`. Status: complete, merged in PR #50.
- Owned files: `internal/logsafe/**`, `internal/coordinator/assignment_loop.go`, `internal/coordinator/assignment.go`, `internal/coordinator/sweeper.go` (log lines only), `internal/coordinator/logsafe_sites_test.go`, `internal/api/handlers.go` (log lines and the removed regex sanitizer only), `internal/api/logsafe_sites_test.go`, `cmd/coordinator/main.go` (startup log lines only), `tests/faultinject/logleak_test.go`, `tests/security-tests.list`, `docs/agents/handoffs/P4-22.md`, `docs/agents/handoffs/P4-22-evidence/`, `reports/claude/P4-22.md`, `docs/agents/TASKS.md` (this row).
- Out of scope: `docs/security/` (SEC-066 is registered by P4-19), README, `docs/PROJECT_STATE.md`, the ADR, `make test-outage` (the owner runs it), `cmd/migrate` and worker log lines (open questions in the handoff).

### P4-08c — ADR-0017 slice 5b (migration 000005 and the PostgreSQL assignment repository)
- Goal: ADR-0017 Section 7 slice 5b: migration `000005_assignment_round_robin.sql`, the PostgreSQL implementation of `storage.AssignmentRepository` (advisory try-lock, revoke, per-type reserve with the worker row lock and re-check, claim with own arm then fallback arms, cancel and dispatch clearing, pass heartbeat on the database clock), the 5a assignment cases moved into the shared `storagetest` runner, and the PostgreSQL-only invariant tests (INV-1, INV-2b, INV-5, INV-10b, INV-13, INV-14, INV-19, INV-22, INV-24).
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/P4-08c`. Status: merged in PR #38 at 3b12ae5.
- Owned files: `internal/storage/postgres/migrations/000005_assignment_round_robin.sql`, `internal/storage/postgres/assignment*.go`, `internal/storage/postgres/migration_000004_test.go`, `internal/storage/postgres/migration_000005_test.go`, `internal/storage/postgres/repository.go`, `assignment_5a_skips_test.go` (PostgreSQL storage package; deleted in slice 5b by commit b67db2a) (deleted), `internal/storage/storagetest/assignment.go`, `internal/storage/assignment_staleness.go`, `internal/storage/inmemory.go`, `internal/storage/inmemory_assignment_test.go`, `internal/coordinator/assignment.go`, `docs/adr/0017-assignment-round-robin.md` (status note only), `docs/agents/handoffs/P4-08c*`, `docs/agents/handoffs/P4-08c-evidence/`, `reports/claude/P4-08c.md`, `docs/agents/TASKS.md`.
- Out of scope (slice 5c): the coordinator assignment loop, grace (INV-9), API field docs, worker changes, any change to `fifo_pull` behaviour.

### P4-08b — ADR-0017 slice 5a (domain, pure policy and in-memory parity)
- Goal: ADR-0017 Section 7 slice 5a only: assignment domain fields and events, the pure round-robin rule with per-type cursors, the in-memory assignment pass, round-robin claim (own reservation, then lapse and age arms), the poll-time refresh in memory, policy selection with `fifo_pull` as the default, and config validation including A1. No migration, no PostgreSQL code.
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/P4-08b`. Status: merged in PR #35.
- Owned files: `internal/domain/assignment.go`, `internal/domain/job.go`, `internal/domain/worker.go`, `internal/domain/events.go`, `internal/scheduler/round_robin_rule*.go`, `internal/storage/assignment.go`, `internal/storage/inmemory*.go`, `assignment_5a_skips_test.go` (PostgreSQL storage package; deleted in slice 5b by commit b67db2a), `internal/config/config.go`, `internal/config/assignment_config_test.go`, `internal/coordinator/service.go`, `internal/coordinator/assignment*.go`, `internal/coordinator/export_assignment_test.go`, `docs/adr/0017-assignment-round-robin.md` (A1, A2), `docs/agents/handoffs/P4-08b*`, `docs/agents/handoffs/P4-08b-evidence/`, `reports/claude/P4-08b.md`, `docs/PROJECT_STATE.md`, `docs/agents/TASKS.md`.

### P4-08a — ADR-0017 assignment-based round-robin (design)
- Goal: Design assignment-based round-robin dispatch (Candidate A) in ADR-0017.
- Builder: Claude Code. Auditor: Orchestrator review. Branch: `agent/claude/P4-08a`. Status: merged in PR #33.
- Owned files: `docs/adr/0017-assignment-round-robin.md`, `reports/claude/P4-08a*.md`.

### P4-07 — CLI output sanitization (SEC-048 / F-4e-18)
- Goal: Sanitize worker- and task-supplied strings in `cmd/mc` before terminal printing; neutralize escape sequences, control characters, and lone carriage returns; un-skip `TestAbuse_MCOutput_HostileErrorText`; update SEC-048 to Confirmed, Fixed and SEC-031 to Documented.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-07`. Status: merged in PR #32 (corrected by PV-01).
- Owned files: `cmd/mc/**`, `tests/abuse/resources_test.go`, `docs/security/findings.md`, `docs/PROJECT_STATE.md`, `docs/agents/TASKS.md`, `docs/agents/handoffs/P4-07*`, `reports/gemini/P4-07.md`.
- Out of scope: coordinator API changes, database schema or migrations, allowlist modifications.

### P4-06b — Phase 4 docs pass (findings SEC-031..058, review records, protocol/failure-model)
- Goal: Register findings SEC-031 through SEC-058 from P4-4e; update `docs/protocol.md` and `docs/failure-model.md` with timeouts, `ClampText` semantics, worker fallback, and work-poll costs; import Gemini P4-4e review records and evidence with corrections; update `docs/agents/TASKS.md` and `docs/PROJECT_STATE.md`.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-06b`. Status: merged in PR #31.
- Owned files: `docs/security/findings.md`, `docs/protocol.md`, `docs/failure-model.md`, `docs/PROJECT_STATE.md`, `docs/agents/TASKS.md`, `docs/agents/reviews/P4-4e*`, `docs/agents/handoffs/P4-06b*`.
- Out of scope: production code, database migrations, allowlist changes.

### P4-06a — Phase 4 docs pass (SEC-029/030, report rule, review imports)
- Goal: Permanent report file rule in `AGENTS.md` and `docs/agents/TASKS.md`; register findings SEC-029 and SEC-030; import review records and evidence for P4-4d.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-06a`. Status: merged in PR #30.
- Owned files: `AGENTS.md`, `docs/agents/TASKS.md`, `docs/security/findings.md`, `docs/PROJECT_STATE.md`, `docs/agents/reviews/P4-4d*`, `docs/agents/handoffs/P4-06a*`.

### P4-4e — Phase 4 slice 4e (fault-injection suite, adversarial abuse suite, security review)
- Goal: Automated fault injection suite covering blueprint scenarios (FS-01 to FS-10); adversarial abuse suite covering 18 attack vectors; text clamping (`ClampText`); worker fallback failure report on HTTP 400 validation rejection; request and background timeouts (8s); benchmark work-poll database costs.
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/P4-4e`. Status: merged in PR #29.
- Owned files: `tests/faultinject/**`, `tests/abuse/**`, `internal/executor/**`, `internal/worker/**`, `internal/api/**`, `internal/coordinator/**`, `docs/agents/handoffs/P4-4e*`.

### P0-01 — Two-agent workflow files
- Goal: commit the agent rules so both agents read the same file.
- Builder: Claude Code. Auditor: Orchestrator review. Branch: `agent/claude/P0-01`. Status: merged in PR #16.
- Owned files: `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `docs/agents/**`,
  `tests/docs/citations_test.go` (only to add `AGENTS.md` and `docs/agents/` to its
  scan scope, if needed), `Makefile` (only if a per-worktree database target is needed).
- Acceptance:
  - Every rule from the old 88-line `GEMINI.md` that still applies is present in
    `AGENTS.md` (handoff lists each old section and where it went, or why dropped).
  - Section 9 of `AGENTS.md` holds verified commands to create and use per-worktree
    test databases, with real output from running `make test-db` (or the documented
    equivalent) against `minicloud_test_claude`.
  - `make test-docs` passes and covers `AGENTS.md`.
  - All gates pass with counts equal to `main` (no test changed).
- Out of scope: any Go code outside `tests/docs`, any design doc, `PROJECT_STATE.md`,
  `CHANGELOG.md` (the owner adds the changelog line at merge).

### P0-03 — README refresh
- Goal: refresh repository `README.md` with current project state, architecture, and roadmap alignment.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P0-03`. Status: merged in PR #24.
- Owned files: `README.md`, `docs/agents/handoffs/P0-03*` (when created).
- Out of scope: any Go code, database migrations, design docs.
- Spec written by the P4-03 builder from the branch diff; orchestrator to confirm.

### P4-4b — Phase 4 slice 4b (migration 000004, PostgreSQL parity)
- Goal: Schema migration 000004; RenewLease and SweepExpiredLeases in the in-memory and PostgreSQL repositories (in-lock grace check driven by a grace-state input, sweeper with row lock); pure job-retry backoff function in internal/domain; CommitAttempt 409 order; TestInMemoryRepository_LeaseRenewalAndExpiry (planned test).
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/P4-4b`. Status: merged in PR #20.
- Owned files: `internal/storage/**` (in-memory and PostgreSQL repositories, the Repository interface, storagetest), `internal/domain/**`, `tests/**`, `docs/agents/handoffs/P4-4b*` (when created).
- Out of scope: sweeper loop, outage grace and cooldown state, startup grace, worker renewal loop, delivery retry budget (slice 4c); cooperative cancel and failure classification (slice 4d).

### P4-4c-a — Phase 4 slice 4c-a (coordinator lease sweeper wiring, renew route, restart grace)
- Goal: Coordinator lease renewal route, sweeper loop wiring, grace configuration and metrics, and restart grace integration.
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/P4-4c-a`. Status: merged in PR #21.
- Owned files: `internal/coordinator/**`, `internal/api/**`, `internal/config/**`, `internal/storage/**`, `tests/integration/postgres_restart_grace_test.go`, `docs/agents/handoffs/P4-4c-a*` (when created).

### P4-4c-b — Phase 4 slice 4c-b (worker lease renewal & delivery)
- Goal: Periodic lease renewal loop in worker client, context cancellation on renew, task abort on expired/revoked lease, result delivery budget and backoff retry.
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/P4-4c-b`. Status: merged in PR #23.
- Owned files: `internal/worker/**`, `tests/**`, `docs/agents/handoffs/P4-4c-b*` (when created).

### P4-03 — Phase 4 slice 4a audit follow-up (minors, citation repair, task board)
- Goal: close the minors left after PR #19 (P4-02 round-2 audit findings R8-01..R8-05), the two open items from the first P4-02 audit (stale backoff allowlist entry note, repair 78 pre-existing test line citations across live docs (77 listed, 78 removed; see the P4-03 handoff)), import P4-02 audit records untouched, and update task board.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-03`. Status: merged in PR #22.
- Owned files: `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `docs/agents/handoffs/P4-00.md`, `docs/agents/handoffs/P4-02.md`, `docs/agents/handoffs/P4-03.md`, `docs/agents/reviews/P4-02*`, `CHANGELOG.md`, `docs/security/findings.md`, `docs/security/test-plan.md`, `docs/security/threat-model.md`, `docs/agents/TASKS.md`.
- Out of scope: any Go code, SQL, database migrations, `tests/` or `internal/` code, allowlist changes.

### P4-05 — Phase 4 docs pass after slices 4a–4c
- Goal: import review records for P4-4b, P4-4c-a, P4-4c-b, P4-03, and P0-03 round 2 and round 3 records (imported after citation checker scoping in P4-T2, PR #27, merge commit 1e20143); register findings SEC-025 through SEC-028; record design-doc clarifications for slices 4a-4c (ADR-0014, ADR-0015, state-machine.md, protocol.md, phase4-plan.md); update PROJECT_STATE.md, TASKS.md, and CHANGELOG.md true on main; record follow-ups.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-05`. Status: merged in PR #28 (corrected by PV-01).
- Owned files: `docs/**` (design docs ONLY for listed clarifications), `CHANGELOG.md`, `docs/agents/TASKS.md`, `docs/PROJECT_STATE.md`, `docs/security/findings.md`, `docs/agents/handoffs/P4-05*`, `docs/agents/reviews/**`.
- Out of scope: all Go code, `Makefile`, migrations, `README.md`.

### P4-01 — Phase 4 design follow-up (round-5 minors)
- Goal: fix the two minor findings of the round-5 audit of P4-00, bring the round-5 review onto main, and register the next two tasks on the task board.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-01`. Status: merged in PR #18.
- Owned files: `docs/agents/handoffs/P4-00.md`, `docs/agents/handoffs/P4-01.md`, `docs/phase4-plan.md`, `docs/protocol.md`, `docs/adr/0014-lease-model-and-expiry.md`, `docs/PROJECT_STATE.md`, `docs/agents/TASKS.md`, `docs/agents/reviews/P4-00-round5.md` and `docs/agents/reviews/P4-00-round5-evidence.txt`.

### P4-4a — Phase 4 slice 4a (domain FSM, in-memory parity, SEC-022 fix, memory-mode dispatch rewire)
- Goal: Phase 4 slice 4a (domain FSM, in-memory parity, SEC-022 fix, memory-mode dispatch rewire).
- Builder: Claude Code. Auditor: Gemini. Branch: `agent/claude/P4-4a`. Status: merged in PR #19.
- Owned files: internal/domain/**, internal/storage/** (in-memory and postgres repositories, storagetest), internal/coordinator/**, internal/api/** only if the plan requires it, tests/** (including tests/review/sec022_probe_test.go and tests/docs/citation_allowlist.txt entry removal), docs/security/findings.md (SEC-022 status line only), docs/agents/handoffs/P4-4a.md.
- Out of scope: any migration, docs/phase4-plan.md and all other design docs, CHANGELOG.md and PROJECT_STATE.md, docs/agents/TASKS.md.

### P4-02 — Phase 4 slice 4a doc updates and follow-up (minors)
- Goal: repair line citations and drift, update Phase 4 plan with 4a/4b/4c scope split, register SEC-024, resolve P4-01 audit minors, update task board and changelog.
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/P4-02`. Status: merged in PR #19.
- Owned files: `docs/phase4-plan.md`, `docs/protocol.md`, `docs/state-machine.md`, `docs/adr/**`, `docs/security/**`, `docs/agents/**`, `CHANGELOG.md`, `docs/PROJECT_STATE.md`, `tests/docs/citation_allowlist.txt`, `docs/roadmap.md`.
- Out of scope: any code under `internal/`, `cmd/`, `tests/` (except `tests/docs/citation_allowlist.txt`), any database migrations.

### AGENTS-1 — AGENTS.md rules for a third agent (`claude2`) and parallel work (docs only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/AGENTS-1`, based on `origin/main` at `3a8b91b`. Status: done: PR #124, merge commit 5f9d133.
- Goal: add `claude2` (`~/MiniCloud-claude2`, `minicloud_claude2_test`, `agent/claude2/<id>`, `reports/claude2/`), the heavy-run `flock ~/.minicloud-heavy.lock` rule, and the parallel `docs/agents/TASKS.md` append/conflict rule to `AGENTS.md` (sections 5, 7, 9); check `CLAUDE.md` (no change needed); add `AGENTS-1` row/entry and replace the stale `FLAKY-4` queued line in `docs/agents/TASKS.md`.
- Owned files: `AGENTS.md`, `docs/agents/TASKS.md`, `reports/gemini/AGENTS-1.md`.

### RR-WAKE — round_robin runs an assignment pass when a worker slot frees
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/RR-WAKE`, based on `origin/main` at `5f9d133` (contains the AGENTS-1 merge). Status: done: PR #125, merge commit a970e4c.
- Goal: owner decision 2026-12-08 (fix the once-per-interval hand-out v1.4.0 documented): send the submit's non-blocking `assignKick` whenever a slot frees (committed result, accepted decline, cancel that ends a queued job, swept lease); keep every pass rule; no new setting; `fifo_pull` unchanged; amend ADR-0017; tests, mutants, before/after `make test-stress` and `mcbench s1`.
- Owned files: `internal/coordinator/*.go`, `docs/adr/0017-assignment-round-robin.md` (dated amendment), `docs/agents/TASKS.md` (one row and entry), `reports/claude/RR-WAKE.md`.

### RR-WAKE-audit — Audit the round_robin wake-on-freed-slot change (RR-WAKE)
- Auditor: Gemini. Branch: `agent/gemini/RR-WAKE-audit`, based on `origin/main` at `a970e4c` (contains RR-WAKE merge). Status: done: PR #126, merge commit a3e88b1.
- Goal: re-run RR-WAKE gates, 3x `make test-stress`, `mcbench s1`, >=6 mutants, and attacks B.1–B.8 (scope, kick sites/locks, running-cancel->sweep, pass storm/CPU/DB cost, fifo_pull, 200ms idle-poll gap, fairness, docs).
- Owned files: `internal/coordinator/zz_audit_rrwake_test.go`, `docs/agents/TASKS.md` (one row and entry), `reports/gemini/RR-WAKE-audit.md`.

### TEST-HYGIENE-1 — No leftover test processes, fewer timing-sensitive tests (test only)
- Builder: Claude Code (`claude2`). Auditor: orchestrator choice. Branch: `agent/claude2/TEST-HYGIENE-1`, based on `origin/main` at `5f9d133`. Status: done: PR #127, merge commit d1a837a.
- Goal: (1) processes started by `tests/internal/sectest` `StartProc` die with the test process (`Pdeathsig`, GATE-3 open question 1), with a SIGKILL proof; (2) FLAKY-6: replace the sleeps and unsynchronised fake-clock steps listed in `reports/gemini/FLAKY-5-investigate.md` section 4 (Attack3, 4, 6, 7 in `internal/worker/zz_audit_v23d2b_test.go`; `TestWorkerLeaseE2E_WorkerWhoseRenewalsStopIsDeclaredLostAndAborts`) and fix `F-FLAKY-5-audit-1`, keeping what each test proves.
- Owned files: `tests/internal/sectest/**`, `internal/worker/zz_audit_v23d2b_test.go`, `internal/worker/resource_check_fix2_test.go` (only if needed), `tests/integration/worker_lease_e2e_test.go`, `docs/agents/TASKS.md` (this row and entry), `reports/claude2/TEST-HYGIENE-1.md`.
- Out of scope: production code; `internal/coordinator/*.go` (owned in parallel by `claude`).

### TEST-HYGIENE-1-audit — Light audit of TEST-HYGIENE-1 (test only)
- Auditor: Claude Code (`claude`), named by the orchestrator (AGENTS.md section 7: test-only change). Branch: `agent/claude/TEST-HYGIENE-1-audit`, based on `origin/agent/claude2/TEST-HYGIENE-1` at `e269d8a`. Status: done: PR #128, merge commit 01f06ec.
- Goal: scope, Pdeathsig design and a by-hand SIGKILL proof, old vs new for each rewritten test with one injected fault each, the late-renewal count, the stack-match caveat, `-race -count=50` per changed test, `make gate`. No 500-run batches.
- Owned files (no test file added): `docs/agents/TASKS.md` (this row and entry), `reports/claude/TEST-HYGIENE-1-audit.md`.

### REL-8 — Post-release updates for v1.4.0 (docs only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/REL-8`, based on `origin/main` at `88b5f25`. Status: done: PR #123, merge commit dfde65e.
- Goal: record `v1.4.0` release facts (tag on `3a8b91b`, 2026-12-08, PR #122; owner gate counts and archive SHA-256) in `docs/PROJECT_STATE.md`, `README.md`, `docs/roadmap.md`, `docs/agents/TASKS.md` (move merged tasks to Done, add REL-8), `docs/security/test-plan.md` (section 2.2 "Plain Go Load Generator" Executed), and `docs/release/RELEASE_CHECKLIST.md` (optional `-R` download verification note).
- Owned files: `docs/PROJECT_STATE.md`, `README.md`, `docs/roadmap.md`, `docs/agents/TASKS.md`, `docs/security/test-plan.md`, `docs/release/RELEASE_CHECKLIST.md`, `reports/gemini/REL-8.md`.

### DOC-SYNC-19 — Record RR-WAKE and TEST-HYGIENE-1, back to one Claude (docs only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/DOC-SYNC-19`, based on `origin/main` at `01f06ec`. Status: done: PR #129, merge commit 8820640.
- Goal: record AGENTS-1, RR-WAKE, RR-WAKE-audit, TEST-HYGIENE-1, TEST-HYGIENE-1-audit, and owner decision returning to one Claude Code builder plus Gemini (`claude2` worktree and database removed) across `AGENTS.md`, `docs/configuration.md`, `CHANGELOG.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, and `docs/agents/TASKS.md`.
- Owned files: `AGENTS.md`, `docs/configuration.md`, `CHANGELOG.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `docs/agents/TASKS.md`, `reports/gemini/DOC-SYNC-19.md`.

### WORKER-REPOLL — The worker polls again quickly right after a commit
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/WORKER-REPOLL`, based on `origin/main` at `01f06ec`. Status: done: PR #130, merge commit 7d50f83 (audit PR #131, merge commit 8c2bc4d).
- Goal: orchestrator option B (owner preference 2026-12-08, evidence `reports/gemini/RR-WAKE-audit.md` attack 6): after a committed result, the empty polls that follow sleep 10, 20 and 40 ms before the normal 200 ms idle interval; idle workers that did not just commit, failed polls (backoff) and `WORKER_UNHEALTHY` unchanged. No new setting, no coordinator or protocol change.
- Owned files: `internal/worker/client.go` (the work loop), tests in `internal/worker/`, `docs/agents/TASKS.md` (this row and entry), `reports/claude/WORKER-REPOLL.md`.

### WORKER-REPOLL-audit — Audit WORKER-REPOLL quick re-polls
- Auditor: Gemini. Branch: `agent/gemini/WORKER-REPOLL-audit`, based on `origin/main` at `7d50f83`. Status: done: PR #131, merge commit 8c2bc4d (APPROVE).
- Goal: re-run WORKER-REPOLL gates, 2 stress runs, `mcbench s1` (`round_robin` and `fifo_pull`, 12x1 and 3x4, `-dry-run`), verify >=4/7 mutants, and run attacks 1–8 (scope, re-poll safety and multi-slot burst bound, 30s idle load, saturation drain poll rate, 5/10/20 and 20/40/80 ms tuning, multi-slot in-flight 200ms sleep, shutdown + real-binary SIGTERM, `fifo_pull` slots=2 spread).
- Owned files: `internal/worker/zz_audit_repoll_test.go` (test code only), `docs/agents/TASKS.md` (this row and entry), `reports/gemini/WORKER-REPOLL-audit.md`.

### TEST-HYGIENE-2 — Close TEST-HYGIENE-1 audit follow-ups (test only)
- Builder: Claude Code (`claude`). Auditor: orchestrator choice. Branch: `agent/claude/TEST-HYGIENE-2`, based on `origin/main` at `7d50f83`. Status: done: PR #132, merge commit 1a96345 (audit PR #133, merge commit bf5c537).
- Goal: F-TH1-audit-1 (`reports/claude/TEST-HYGIENE-1-audit.md`): a positive control for the goroutine scan in `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob`, and a source check in `tests/review/` that keeps worker timers on the agent clock; F-TH1-audit-3: integration tests that start `coordinator` or `worker` binaries start them with `Pdeathsig` through `tests/internal/sectest`.
- Owned files: `tests/integration/*.go` (process start code and the lease test), `tests/review/worker_clock_source_test.go`, `tests/internal/sectest/proc.go`, `docs/agents/TASKS.md` (this row and entry), `reports/claude/TEST-HYGIENE-2.md`.
- Out of scope: production code; non-test files in `internal/worker/` (audited in parallel).

### TEST-HYGIENE-2-audit — Light audit of TEST-HYGIENE-2 (test only)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/TEST-HYGIENE-2-audit`, based on `origin/agent/claude/TEST-HYGIENE-2` (`6ef6d69`). Status: done: PR #133, merge commit bf5c537 (APPROVE).
- Goal: light audit of `TEST-HYGIENE-2` (scope, `sectest.StartCmd` and all 21 call sites, by-hand `kill -9` child cleanup proof, mutation proofs and alias check for `worker_clock_source_test.go` and lease-test positive control, `-race -count=50` on changed non-outage tests, `make gate`, `make test-db`; `make test-outage` not run).
- Owned files: `docs/agents/TASKS.md` (this row and entry), `reports/gemini/TEST-HYGIENE-2-audit.md`.

### V3-1-ADR — Design the Docker executor, ADR-0024 (design only)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-1-ADR`, based on `origin/main`. Status: done: PR #134, merge commit f35ffe5 (audit PR #135, merge commit ddf9688).
- Goal: write `docs/adr/0024-docker-executor.md` (Status Proposed) for roadmap V3-1: scope and trust, the `container` task type, image policy, Docker access, isolation settings, lifecycle, fail closed, resource interplay, testing plan, slices V3-1a to V3-1e, and owner questions OD-30 to OD-34. No code, no migration, no setting; the Docker installation is not changed.
- Owned files: `docs/adr/0024-docker-executor.md` (new), `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-1-ADR.md`.
- Fix round 1 (2026-12-08): F-V3-1-ADR-audit-1 to -7 fixed in the ADR, one commit each; Docker facts measured with real `busybox:1.37` containers (owner approval 2026-12-08, probes P1 to P11, new ADR Section 1.3); new owner question OD-35 (which exits 126 and 127 are PERMANENT). Report: `reports/claude/V3-1-ADR.md` section "Fix round 1".
- Fix round 2 (2026-12-09): F-V3-1-ADR-audit-8 (`--entrypoint ""`, probe P12) and F-V3-1-ADR-audit-9 (stop path reaps hung CLI processes) fixed; Section 7.6 moved before 7.7. Report: `reports/claude/V3-1-ADR.md` section "Fix round 2".

### V3-1-ADR-audit — Audit ADR-0024 Docker executor design
- Auditor: Gemini. Branch: `agent/gemini/V3-1-ADR-audit`, based on `origin/agent/claude/V3-1-ADR` (`7146fd5`). Status: done: PR #135, merge commit ddf9688.
- Goal: audit `docs/adr/0024-docker-executor.md` and `reports/claude/V3-1-ADR.md` (design review only, no ADR edits, read-only Docker commands only): verify E1–E10 facts against `origin/main`, machine facts against host, orchestrator review points (reaper race, smallest memory / `tmpfs_mb` default, Docker behaviour claims), and design gaps.
- Owned files: `reports/gemini/V3-1-ADR-audit.md` (new), `docs/agents/TASKS.md` (this row and entry).

### V3-1-ACCEPT — Record owner answers OD-30 to OD-35 in ADR-0024 (docs only)
- Builder: Claude Code (`claude`). Reviewer: orchestrator review. Branch: `agent/claude/V3-1-ACCEPT`, based on `origin/main` at `ddf9688`. Status: done: PR #136, merge commit c37ee4c.
- Goal: ADR-0024 Status Accepted (2026-12-09) with the owner's answers (OD-30 C, OD-31 A, OD-32 B now, OD-33 A, OD-34 A, OD-35 A); OD-30 C consequences (coordinator never registers `container` before V3-2; V3-1 tests at worker level under the `docker` tag; coordinator end-to-end run moves to V3-2); new slice V3-1r (owner runbook for the `mcworker` rootless daemon) and Section 10.3 design facts; self-check requires `rootless`; new owner question OD-36 (answered: A, NOPASSWD `sudoers` rule for the T1 wrapper). Design and docs only.
- Owned files: `docs/adr/0024-docker-executor.md`, `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-1-ACCEPT.md`.

### V3-1r — mcworker rootless Docker runbook and T1 test wrapper
- Builder: Gemini. Auditor: Claude Code (`claude`). Branch: `agent/gemini/V3-1r`, based on `origin/main` at `c37ee4c`. Status: done: PR #137, merge commit 2e785ab.
- Goal: write the owner runbook (`docs/runbooks/mcworker-rootless-docker.md`) for setting up rootless Docker under `mcworker` (ADR-0024 Section 10.3, OD-32 B, OD-36 A), the T1 wrapper script (`scripts/mcworker/mc-test-as-mcworker`), the `sudoers` template (`scripts/mcworker/minicloud-mcworker.sudoers`), and unit/hardening tests (`tests/review/mcworker_wrapper_test.go`). Gemini writes; the owner runs the `sudo` steps.
- Owned files: `docs/runbooks/mcworker-rootless-docker.md`, `scripts/mcworker/mc-test-as-mcworker`, `scripts/mcworker/minicloud-mcworker.sudoers`, `tests/review/mcworker_wrapper_test.go`, `docs/agents/TASKS.md` (this row and entry), `reports/gemini/V3-1r.md`.

### V3-1r-audit — Security audit of the mcworker wrapper, sudoers template and runbook
- Builder: Gemini. Auditor: Claude Code (`claude`). Branch: `agent/claude/V3-1r-audit`, based on `origin/agent/gemini/V3-1r` at `1aabbc8`. Status: done: merged into V3-1r (PR #137, merge commit 2e785ab).
- Goal: review `scripts/mcworker/mc-test-as-mcworker`, `scripts/mcworker/minicloud-mcworker.sudoers`, `docs/runbooks/mcworker-rootless-docker.md` and `tests/review/mcworker_wrapper_test.go` against ADR-0024 Sections 6.1, 6.4, 8.1, 10.3, 12 and 14: caller-controlled input, signals and cleanup, validation-test controls, sudoers semantics, runbook correctness and undo. Static review plus bash/Go probes as the auditor's own account; no `sudo`, no account creation, no Docker commands.
- Owned files: `reports/claude/V3-1r-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-1a — Container payload schema, validation, joined limits, and OD-30 C guard
- Builder: Gemini. Auditor: Claude Code (`claude`). Branch: `agent/gemini/V3-1a`, based on `origin/main` at `2e785ab`. Status: done: PR #138, merge commit 9a599ee.
- Goal: implement `internal/executor/container` (payload schema, `Config` allowlist, strict decoding and `Validate`, `ResolveLimits` joined check with `requirements.memory_mb`), unit tests for every rule, and OD-30 C guard tests (`tests/review/container_disabled_guard_test.go`). No Docker calls, no execution, nothing registered in production.
- Owned files: `internal/executor/container/*.go`, `tests/review/container_disabled_guard_test.go`, `docs/agents/TASKS.md` (this row and entry), `reports/gemini/V3-1a.md`.

### V3-1a-audit — Audit of the container payload schema, validation, joined limits and OD-30 C guard
- Builder: Gemini. Auditor: Claude Code (`claude`). Branch: `agent/claude/V3-1a-audit`, based on `origin/agent/gemini/V3-1a` at `f9ae347`. Status: done: merged into V3-1a (PR #138, merge commit 9a599ee).
- Goal: check every ADR-0024 Section 4.2 rule on both sides of each boundary, attack the strict decoder (nulls, duplicate and case-variant keys, number forms, invalid UTF-8, trailing data, 64 KiB cap), absent-vs-zero limits, the `Execute` stub, the OD-30 C guard (configuration coverage, positive control, import check), error mapping, and re-run plus extend the mutation proofs. Probes in a throwaway worktree only; no Docker, no `sudo`.
- Owned files: `reports/claude/V3-1a-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### Moved from Active by V3-RELEASE-DOCS (2026-12-23)
- Text unchanged; the Status lines below are as written while the task ran. The merge of each task is in the Done table.

### DOC-SYNC-20 — Record WORKER-REPOLL, TEST-HYGIENE-2, ADR-0024 acceptance, V3-1r, V3-1a, and Docker apt note (docs only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/DOC-SYNC-20`, based on `origin/main` at `9a599ee`. Status: in progress.
- Goal: record WORKER-REPOLL (PR #130 `7d50f83`, audit PR #131 `8c2bc4d`), TEST-HYGIENE-2 (PR #132 `1a96345`, audit PR #133 `bf5c537`), ADR-0024 Docker executor accepted (PRs #134 `f35ffe5`, #135 `ddf9688`, #136 `c37ee4c`; OD-30 to OD-36 answered), V3-1r (PR #137 `2e785ab`), and V3-1a (PR #138 `9a599ee`) in `CHANGELOG.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `AGENTS.md` (section 5 Docker apt `docker-ce` 29.10.1), and `docs/agents/TASKS.md` (mark OD-36 answered A in V3-1-ACCEPT, move finished tasks to Done, add DOC-SYNC-20).
- Owned files: `CHANGELOG.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `AGENTS.md`, `docs/agents/TASKS.md`, `reports/gemini/DOC-SYNC-20.md`.

### V3-1b — Docker CLI runner, executor and worker changes, self-check, decline reason container_unavailable
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-1b`, based on `origin/main` at `9a599ee`. Status: in progress.
- Goal: ADR-0024 Sections 6.1, 6.3, 6.4, 7.2, 7.3, 7.5 (runner, flag builder, verify after create, output caps, exit mapping), 7.7 (executor `ExitError`, `DeclineError`, `WithMemoryMB`; `ExecuteAndReport`), 8.1 and 4.4 (self-check and advertisement functions, called by tests only), 8.2 / AM-1 (decline reason `container_unavailable`). Tests use a fake `docker` program only: no real daemon before V3-1r; the Section 1.3 probe repeat moves to a later task. Owner decisions in this task: migration 000012 (decline_reason column and CHECK) and `executor.WithAttempt` (attempt identity for the container name and labels).
- Owned files: `internal/executor/container/`, `internal/executor/` (exit.go, executor.go, classify.go, tests), `internal/worker/client.go` (`ExecuteAndReport` only) and `internal/worker/task_decline_test.go`, `internal/domain` decline reason and tests, `internal/api/handlers.go` (decline reason message), `internal/storage/postgres/migrations/000012_decline_container_unavailable.sql` and its test, `internal/storage/storagetest/decline.go` plus the two decline wrappers, `tests/integration/decline_container_unavailable_pg_test.go`, `tests/db-integration-tests.list`, `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-1b.md`.

### V3-1b-audit — Audit V3-1b Docker CLI runner, executor/worker changes, self-check, and migration 000012
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-1b-audit`, based on `origin/agent/claude/V3-1b` at `3c72f98`. Status: in progress.
- Goal: audit `V3-1b` against ADR-0024 and ADR-0023: verify `docker create` flags and flag-smuggling resistance, verify-after-create checks (mutating every check), exit mapping order, executor/worker `DeclineError`/`ExitError`/context values, migration 000012 and lock impact, decline endpoint scope for `container_unavailable`, early-end container/process cleanup, OD-30 C guards and `cmd/` isolation, and Claude's report questions. No production edits; mutation proofs and attack tests in a throwaway worktree.
- Owned files: `reports/gemini/V3-1b-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-1-MEASURE — Fix verify for rootless, re-run probes P1 to P12 under mcworker, record facts
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-1-MEASURE`, based on `origin/main` at `bc29e22`. Status: in progress.
- Goal: `verifyMismatches` accepts an absent `HostConfig.Mounts` (Docker omits it when empty; every other path stays missing = mismatch), the fake omits it too; first `docker`-tag test of the real runner (`internal/executor/container/docker_test.go`, not in `make gate`) through the T1 wrapper; ADR-0024 Section 1.3 probes P1 to P12 repeated under `mcworker`; ADR-0024 Sections 1.3, 6.1, 6.3, 8.1, 10.3 and new 13.1 (deviations) record the owner's 2026-12-14 runbook run and the probe results; runbook Steps 1, 4, 6 and 7 fixed. Real Docker only through `mc-test-as-mcworker`.
- Owned files: `internal/executor/container/`, `docs/adr/0024-docker-executor.md`, `docs/runbooks/mcworker-rootless-docker.md`, `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-1-MEASURE.md`.

### V3-1-MEASURE-audit — Audit V3-1-MEASURE rootless verify fix, real-daemon tests, ADR-0024, and runbook
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-1-MEASURE-audit`, based on `origin/agent/claude/V3-1-MEASURE` at `24e1029`. Status: in progress.
- Goal: audit `V3-1-MEASURE`: verify `verifyMismatches` relaxes only `HostConfig.Mounts` (mutation-prove both directions), re-run Claude's `docker`-tag tests and old-rule failure through the T1 wrapper, attack the real `mcworker` daemon with 5+ weakened flags (including bind mount via `--mount` and `-v`) in a throwaway worktree, spot-check P3/P7/P11, verify ADR-0024 Sections 1.3/6.3/10.3/13.1 and runbook Steps 1/4/6/7 against `136b`, review `deb6c6f`, and answer Claude's open questions.
- Owned files: `reports/gemini/V3-1-MEASURE-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-1c — Container stop path (ADR-0024 7.4) and orphan reapers (7.6), not enabled
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-1c`, based on `origin/main` at `ea28977`. Status: in progress.
- Goal: replace V3-1b's interim early-end `rm -f` with the full ADR-0024 Section 7.4 stop path (cancel attached start, `docker stop --time <grace>` under `grace + 5 s`, conditional `docker kill`, `docker rm -f`, one 20 s budget); add the Section 7.6 startup and deadline reapers as functions; a code-only test label `io.minicloud.test_run` that `Execute` and both reapers respect (orchestrator decision, Proposed). `cmd/worker` calls none of it (OD-30 C guards unchanged). Fake-docker tests for every step and filter, `docker`-tag tests through the T1 wrapper, mutation proofs.
- Owned files: `internal/executor/container/`, `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-1c.md`.

### V3-1c-audit — Audit V3-1c stop path, orphan reapers, test_run label, and self-check order
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-1c-audit`, based on `origin/agent/claude/V3-1c` at `34393f5`. Status: in progress.
- Goal: audit `V3-1c`: verify ADR-0024 Section 7.4 stop path (step order, conditional kill, 20 s budget from ctx end, `grace + 5 s` stop, `WaitDelay`, no outliving child/goroutine, mutation-prove each step), re-run Claude's `docker`-tag tests via T1 wrapper plus throwaway child-forking `trap "" TERM` and `pgrep` check, verify Section 7.6 reapers (deadlines, missing/invalid timeout label, inspect label re-check, 64-hex ID parsing, `io.minicloud.test_run` isolation on real daemon, startup reaper worker ID scope), verify code-only test run label validation, verify `9519a10` self-check order, verify OD-30 C guards and `cmd/` isolation, and review Claude's open questions.
- Owned files: `reports/gemini/V3-1c-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-1d1 — make test-docker, escape probes, limit tests (first half of ADR-0024 V3-1d)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-1d1`, based on `origin/main` at `c967c95`. Status: in progress.
- Goal: `make test-docker` (ADR-0024 Section 11.1: docker-tag test binary run as `mcworker` through the T1 wrapper under the heavy lock, preflight FAILs for a missing wrapper, daemon or image, a random per-run `io.minicloud.test_run` label with an end check, two-run isolation proven); every Section 11.2 escape probe with its positive control and every Section 11.3 limit test, through the real `Execute`; F-V3-1c-audit-1 (elapsed bound in `TestExecute_CancelRunsStopPath`, mutation-proven). No production code, `cmd/`, ADR or `AGENTS.md` change.
- Owned files: `Makefile` (`test-docker` target only), `internal/executor/container/` (tests and test helpers), `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-1d1.md`.

### V3-1d1-audit — Audit V3-1d1 make test-docker, escape probes, limit tests, and F-V3-1c-audit-1
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-1d1-audit`, based on `origin/agent/claude/V3-1d1` at `241bbfb`. Status: in progress.
- Goal: audit `V3-1d1`: re-run `make test-docker` and the two failure demos (`DOCKER_TEST_WRAPPER=/nonexistent`, `DOCKER_TEST_IMAGE=<bogus>`), verify wrapper/daemon isolation and `sudo -n`, verify per-run label and `TestDocker_OtherRunUntouched`, audit Section 11.2 escape probes and Section 11.3 limit tests, verify F-V3-1c-audit-1 with `WithoutCancel` mutation, and review `/dev/shm` and Claude's 7 ADR differences for V3-1e.
- Owned files: `reports/gemini/V3-1d1-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-1d2 — Lifecycle tests, setuid probe, /dev/shm and overhead measurement (second half of ADR-0024 V3-1d)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-1d2`, based on `origin/main` at `c4dcfd0`. Status: in progress.
- Goal: every ADR-0024 Section 11.4 lifecycle case at worker level with the test-only coordinator path of Section 11.1 (an `httptest` fake coordinator under the `docker` tag); the Section 11.2 setuid row on the pinned `debian:stable-slim` digest (owner decision 2026-12-14, option A), with no skip left; `/dev/shm` against the memory limit and the Section 4.3 per-attempt overhead, measured and reported only; F-V3-1d1-audit-1 (the disk checks measure only the `containers` part of the mcworker Docker data directory), mutation-proven. No production code, `cmd/` or ADR change.
- Owned files: `internal/executor/container/` (docker-tag tests), `internal/worker/` (docker-tag tests), `Makefile` (`DOCKER_TEST_PACKAGES` only), `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-1d2.md`.

### V3-1d2-audit — Audit V3-1d2 lifecycle tests, setuid probe, /dev/shm, overhead, and F-V3-1d1-audit-1
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-1d2-audit`, based on `origin/agent/claude/V3-1d2` at `e95e861`. Status: in progress.
- Goal: audit `V3-1d2`: run `make test-docker`, verify the test-only coordinator path and OD-30 C guards, audit every Section 11.4 lifecycle case and re-run at least three mutation proofs, confirm blocked renewal behaviour against ADR-0014 and worker code, verify the setuid probe and `no-new-privileges` mutation, reproduce the 16 MiB stand-in proof for `F-V3-1d1-audit-1`, review `/dev/shm` and overhead measurements (including shared-page fairness), and review Claude's 8 ADR differences for V3-1e.
- Owned files: `reports/gemini/V3-1d2-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-1f — Worker memory reserve for container overhead (final memory check)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-1f`, based on `origin/main` at `8b36b64` (contains V3-1d2 `e95e861`). Status: in progress.
- Goal: measure the marginal host memory of 1, 2 and 4 concurrent containers (docker CLI and containerd shim, `smaps_rollup` PSS and anonymous, host `MemAvailable`); the worker's ADR-0023 final memory check adds a named `ContainerOverheadMB` to a `container` job's `memory_mb`, so a worker without that headroom declines `memory`. Coordinator, API, reservations and other task types unchanged; code only, no setting (OD-30 C).
- Owned files: `internal/worker/` (final check and tests), `internal/executor/container/` (constant and docker-tag test), `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-1f.md`.

### V3-1e — ADR-0024 record of what was built and measured, test-plan rows, gate evidence (docs only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/V3-1e`, based on `origin/main` at `8b36b64`. Status: in progress.
- Goal: update `docs/adr/0024-docker-executor.md` with every agreed difference from `V3-1c`, `V3-1d1`, and `V3-1d2` (including Section 7.4/7.6/8.1/11.1–11.5/4.3/13.1 and `/dev/shm` decision), update `docs/security/test-plan.md` section 3.1, `AGENTS.md` section 5 (AM-3), `CHANGELOG.md` [Unreleased], `docs/PROJECT_STATE.md`, `docs/roadmap.md`, and `docs/agents/TASKS.md`.
- Owned files: `docs/adr/0024-docker-executor.md`, `docs/security/test-plan.md`, `AGENTS.md`, `CHANGELOG.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `docs/agents/TASKS.md`, `reports/gemini/V3-1e.md`.

### V3-2-ADR — Authentication, authorization and transport security design, ADR-0025 Proposed (docs only)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-2-ADR`, based on `origin/main` at `9b07890`. Status: in progress.
- Goal: write `docs/adr/0025-authentication-and-transport-security.md` (Status Proposed): scope and threat model, TLS and mTLS, CA, API tokens, node enrollment and identity binding, lease-token-first checks (SEC-024, SEC-025, SEC-027), scopes and job ownership (SEC-069 part 2), container jobs after V3-2 (ADR-0024 OD-30 C), limits (SEC-047, SEC-063), audit events, storage, rollout, testing plan, slices V3-2a to V3-2h, owner questions OD-37 to OD-46. Design only: no code, migration, key or certificate, no change to any other ADR (amendments listed as AM-n).
- Owned files: `docs/adr/0025-authentication-and-transport-security.md`, `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-2-ADR.md`.

### V3-2-ADR-audit — Audit ADR-0025 authentication, authorization and transport security design
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-2-ADR-audit`, based on `origin/agent/claude/V3-2-ADR` at `bc766be`. Status: in progress.
- Goal: design review of `docs/adr/0025-authentication-and-transport-security.md` and `reports/claude/V3-2-ADR.md`: verify `[Decided: ...]` citations, revocation timing, Section 6.6 behaviour changes and SEC-022 safety, enrollment and CSR checks, CA/key file rules and TLS 1.3 client support, mode transitions, scope/route mapping, limits/audit/migrations, testing/slicing/V3 gate coverage, OD-37..OD-46, and AM-7 test-plan conflicts.
- Owned files: `reports/gemini/V3-2-ADR-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-2-ACCEPT — Record owner answers OD-37 to OD-46 in ADR-0025, Status Accepted (docs only)
- Builder: Claude Code (`claude`). Reviewer: orchestrator review. Branch: `agent/claude/V3-2-ADR`, at `79264eb`. Status: in progress.
- Goal: ADR-0025 Status Accepted (2026-12-14) with the owner answers (OD-37 A, OD-38 C, OD-39 D, OD-40 A, OD-41 B, OD-42 A, OD-43 A, OD-44 C, OD-45 A, OD-46 A); labels become `[Decided: owner OD-n]`; design the OD-39 D pending-node and approval consequences and the OD-44 C retention setting (`MINICLOUD_AUDIT_RETENTION`) as Proposed; confirm OD-46 A in AM-7 and Section 7.2. No other ADR, no test-plan edit.
- Owned files: `docs/adr/0025-authentication-and-transport-security.md`, `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-2-ACCEPT.md`.

### V3-1f-audit — Audit V3-1f worker memory reserve for container overhead
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-1f-audit`, based on `origin/agent/claude/V3-1f` (`4c9bdbd`) with `origin/main` (`9b07890`) merged. Status: in progress.
- Goal: audit `V3-1f`: verify production diff scope, interface-based overhead lookup, OD-30 C guard, saturation and non-positive overhead handling; run `TestDocker_Measure_ConcurrentOverhead` via `make test-docker` and compare PSS/anonymous numbers and 48 MiB justification; verify decline path and re-run 2+ mutation proofs; evaluate surviving mutant M5 (`o > 0` vs `o != 0`) and orchestrator decisions.
- Owned files: `reports/gemini/V3-1f-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-2d — Lease-token-first order in CommitAttempt, RenewLease, DeclineAttempt (ADR-0025 Section 6.6, AM-1)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-2d`, based on `origin/main` at `1ef1d84`. Status: in progress.
- Goal: ADR-0025 Section 6.6 in both repositories (SEC-024, SEC-025, SEC-027): an unlocked read of the job and the named attempt of that job, then the attempt, token (constant time) and worker checks before the job row lock; every answer of the changed-answers table changes as written, a valid request keeps today's answer in every state; the named tests changed with a Section 6.6 comment; conformance rows, cross-job, valid-request table, SEC-022 sweep and PostgreSQL lock check; CHANGELOG "Behaviour change" (AM-1 part).
- Owned files: `internal/storage/` (both repositories and storagetest conformance), `CHANGELOG.md` ("Behaviour change" entry), `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-2d.md`.

### V3-2d-audit — Audit V3-2d lease-token-first order in CommitAttempt, RenewLease, DeclineAttempt
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-2d-audit`, based on `origin/agent/claude/V3-2d` (`29f6527`) with `origin/main` (`1ef1d84`) merged (already up to date). Status: in progress.
- Goal: audit `V3-2d`: verify pre-lock evaluation order, TOCTOU safety, constant-time token comparison, ADR-0025 Section 6.6 changed-answers table and valid-request parity on `origin/main`, the two extra changed subtests and `git grep` for stale assertions, `TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock` (`-count=20`), SEC-022 slot release by sweeper, `CHANGELOG.md` entry, ADR-0014 amendment text, and re-run both mutation proofs (M1, M2).
- Owned files: `reports/gemini/V3-2d-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-2a — Auth mode switch, TLS 1.3 listener and client config, MiniCloud CA, startup refusals (ADR-0025 V3-2a)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-2a`, based on `origin/main` at `1ef1d84`. Status: in progress.
- Goal: ADR-0025 Section 13 row V3-2a: `MINICLOUD_AUTH_MODE` (`off` default, `on`); OD-40 A refusal of a non-loopback address with `off`; TLS 1.3 listener with `on` (`MINICLOUD_TLS_CERT_FILE`, `MINICLOUD_TLS_KEY_FILE`, `MINICLOUD_TLS_CLIENT_CA_FILE`, `MINICLOUD_CA_KEY_FILE`); key-file mode and owner checks; `coordinator ca init` and `ca issue-server` (OD-38 C); client TLS config and redirect refusal for worker, `mc`, `mcbench` (`MINICLOUD_CA_FILE`); throwaway certificate test helper. No credentials (V3-2b/c). Also removes a stray merge marker from this file.
- Owned files: `internal/config`, `cmd/coordinator`, `cmd/worker`, `cmd/mc`, `cmd/mcbench` (client TLS config only), `internal/pki` (new), `docs/agents/TASKS.md` (marker fix, this row and entry), `reports/claude/V3-2a.md`.

### V3-2a-audit — Audit V3-2a auth mode switch, TLS 1.3, MiniCloud CA, key checks, and OD-40 A
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-2a-audit`, based on `origin/agent/claude/V3-2a` at `7706b88`. Status: in progress.
- Goal: audit `V3-2a` against ADR-0025 Sections 3.3, 4.1 to 4.5, 11, 12, 13: verify `off` unchanged on loopback and OD-40 A non-loopback refusals across address forms, `on` loopback-only with WARN and TLS 1.3, TLS 1.3 minimum and client verification/redirect refusal across worker/mc/mcbench, P-256 key files/0600/owner UID/`ca init --force` guard/no secrets in logs, worker transport shortcut, Q1 (`MINICLOUD_CA_KEY_FILE` required with `on`), and re-run 4 mutation proofs.
- Owned files: `reports/gemini/V3-2a-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-2b — Clients, tokens, scopes, token middleware, admin routes, job ownership, migration 000013 (ADR-0025 V3-2b)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-2b`, based on `origin/main` at `73c8d70`. Status: in progress.
- Goal: ADR-0025 Section 13 row V3-2b: migration `000013` (`api_clients`, `api_tokens`, `jobs.owner_client_id`, open-job partial index); scopes (Section 7.1, OD-41 B `container:submit` only by explicit grant); bearer-token middleware (Section 5.3: one fixed 401, own deadline, 403 for a missing scope, every route mapped); `coordinator admin bootstrap`; admin client and token routes and `mc admin client|token`; token expiry 90 days default, 1 year maximum (OD-42 A); `mc` and `mcbench` send the token from `MINICLOUD_TOKEN_FILE` or `MINICLOUD_TOKEN`; job ownership with 404 for cross-owner reads and cancels (Section 7.2, OD-46 A, SEC-069 part 2). Worker and node routes stay without credentials until V3-2c, so `on` keeps the loopback rule.
- Owned files: `internal/storage/` (both repositories, migration `000013`, conformance), `internal/api`, `internal/coordinator` (ownership only), `cmd/coordinator`, `cmd/mc`, `cmd/mcbench`, `tests/db-integration-tests.list`, `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-2b.md`.

### V3-2b-audit — Audit V3-2b clients, tokens, scopes, middleware, ownership, migration 000013, and bootstrap
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-2b-audit`, based on `origin/agent/claude/V3-2b` at `2196ed2`. Status: in progress.
- Goal: audit `V3-2b` against ADR-0004, ADR-0025 (clients, tokens, scopes, Section 7.2, Section 10, Section 11 V3-2b rows), and `reports/claude/V3-2b.md`: verify `off` unchanged, token generation/hashing/expiry/redaction/file-mode/https-only/source-order, route-to-scope table and middleware 401/403/503, cross-owner 404 body/headers/timing-class, migration `000013` locks/FK/planner proof, bootstrap/recovery/`on`-with-memory refusal, and re-run 4 mutation proofs.
- Owned files: `reports/gemini/V3-2b-audit.md`, `docs/agents/TASKS.md` (this row and entry).

### V3-2c — Node enrollment, node mTLS identity, approval, revocation, SEC-070 bindings, migration 000014 (ADR-0025 V3-2c)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-2c`, based on `origin/main` at `3d900a4`. Status: in progress.
- Goal: ADR-0025 Section 13 row V3-2c: migration `000014` (`enrollment_tokens`, `node_credentials`); single-use hashed enrollment tokens with expiry, `POST /v1/enroll`, `POST /v1/enroll/renew`; pending state, `GET /v1/enroll/status`, `POST /v1/admin/nodes/{node_id}/approve` with the shown fingerprint; `mc admin enroll-token` and `mc admin node list|approve|revoke`; worker status loop while pending (OD-39 D); per-request node credential check; `worker enroll` and the worker mTLS client (moved from the `http.DefaultTransport` swap into the agent); Section 6.5 bindings (SEC-070); with `on` every route checks a credential, so the V3-2a loopback-only rule is removed. Also F-V3-2b-audit-1 (`on` with the memory driver refused in config, tested) and F-V3-2b-audit-2 (`coordinator admin bootstrap --name` validated like the API). Not in scope: limits (V3-2e), audit table (V3-2f), container wiring (V3-2g), ADR edits (V3-2h).
- Owned files: `internal/pki`, `internal/storage/` (both repositories, migration `000014`, conformance), `internal/api`, `internal/worker`, `internal/config`, `cmd/coordinator`, `cmd/worker`, `cmd/mc`, `tests/integration/enroll_e2e_pg_test.go`, `tests/db-integration-tests.list`, `docs/agents/TASKS.md` (this row and entry), `reports/claude/V3-2c.md`.

### V3-2c-audit — Audit V3-2c node enrollment, mTLS identity, approval, revocation, SEC-070, renewal, and migration 000014
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-2c-audit`, based on `origin/agent/claude/V3-2c` (`5a5f6bd`). Status: in progress.
- Goal: verify enrollment tokens (single-use PG race, SHA-256 at rest, 24h cap, expiry, never logged), CSR checks and coordinator-only subject/SANs, pending/approval/rejection gate (OD-39 D), SEC-070 cross-node bindings and immediate revocation, 2/3-lifetime renewal and crash-between-writes failure mode, `on` on any address / `off` loopback / memory refusal / bootstrap name validation, worker TLS transport isolation, migration `000014`, E2E test with real binaries, and re-run 5 mutation proofs.
- Owned files: `reports/gemini/V3-2c-audit.md`, `docs/agents/TASKS.md` (END only, plus the merge).

### V3-2e — Rate, open-job and connection limits with measured defaults (ADR-0025 Section 8, V3-2e)
- Builder: Gemini. Auditor: Claude Code (`claude`). Branch: `agent/gemini/V3-2e`, based on `origin/main` (`35709ca`). Status: in progress.
- Goal: ADR-0025 Section 8 (per-client submit rate limit 429 `RATE_LIMITED` with `Retry-After`, per-client open-job limit 429 `QUEUE_LIMIT` and global open-job limit 503 `QUEUE_FULL` with `Retry-After`, `LimitListener` connection limit, `writeError` `Retry-After` extension, enrollment node cap against `MINICLOUD_NODE_MAX_COUNT`, validated settings with measured defaults from `mcbench` `s2` `on` vs `off` against PostgreSQL).
- Owned files: `internal/api`, `internal/config`, `internal/coordinator`, `internal/storage`, `cmd/coordinator`, `cmd/mcbench`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-2e.md`.

### V3-2e-audit — Audit V3-2e rate, open-job, connection and enrollment node limits and measured defaults
- Builder: Gemini. Auditor: Claude Code (`claude`). Branch: `agent/claude/V3-2e-audit`, based on `origin/agent/gemini/V3-2e` (`c2cc0aa`) with `origin/main` merged (already up to date). Status: in progress.
- Goal: verify open-job limit atomicity (ADR-0025 Section 8.1, concurrent test on PostgreSQL and in memory), token bucket, `Retry-After`, per-client isolation, map growth, route scope, connection limit order and handshake timeout, enrollment node cap and its PostgreSQL race, defaults against measurements with one `mcbench s2` pair re-run, and re-run 3 mutation proofs.
- Owned files: `reports/claude/V3-2e-audit.md`, `docs/agents/TASKS.md` (END only, plus the merge).

### V3-2f — Audit events, job_events actor, retention, sampled auth-failure log, migration 000017 (ADR-0025 V3-2f)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-2f`, based on `origin/main` at `35709ca`. Status: in progress.
- Goal: ADR-0025 Section 13 row V3-2f: migration `000017` (renumbered from `000015` in merge and fix round 1) (`audit_events`, index on `at`); every Section 9.1 event written in the same transaction as its change (replacing the V3-2c log hook), `container.submitted` hook for V3-2g; `job_events` submit and cancel carry `details.actor_client_id`; authentication failures in the log only, one line per cause per 10 s with a count (OD-43 A); `MINICLOUD_AUDIT_RETENTION` (unset or 0 keeps forever; below 24h, negative or unparsable refused) and the bounded retention step in the lease sweeper (OD-44 C); `GET /v1/admin/audit` and `mc admin audit`; log and audit leak scan across the V3-2 flow. Not in scope: limits (V3-2e), container wiring (V3-2g), ADR and design-document edits (V3-2h).
- Owned files: `internal/storage` (both repositories, migration `000017`, conformance), `internal/api`, `internal/coordinator`, `internal/config` (retention setting only), `cmd/mc`, `tests/db-integration-tests.list`, `docs/agents/TASKS.md` (END: this row and entry), `reports/claude/V3-2f.md`.

### V3-2f-audit — Audit V3-2f audit events, atomicity, leak scan, sampled auth-failure log, retention, job_events actor, and migration 000015
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-2f-audit`, based on `origin/agent/claude/V3-2f` (`48fe53d`). Status: in progress.
- Goal: verify audit event coverage and transactional atomicity (both repositories + fault injection), leak-scan coverage (15 planted secrets), sampled auth-failure logging (OD-43 A, F-V3-2f-2), retention (OD-44 C, 100k-row cost), `job_events` actor, `GET /v1/admin/audit` and `mc admin audit`, migration `000015`, F-V3-2f-1 acceptance, and re-run 4 mutation proofs.
- Owned files: `reports/gemini/V3-2f-audit.md`, `docs/agents/TASKS.md` (END only).

### V3-2g — Container jobs behind auth (ADR-0025 Section 7.4)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-2g`, based on `origin/main` at `6d61d90`. Status: in progress.
- Goal: ADR-0025 Section 7.4 and Section 13 row V3-2g: the coordinator registers `container` only with `MINICLOUD_AUTH_MODE=on` and `MINICLOUD_CONTAINER_JOBS_ENABLED=true` (refused with `off`); submit needs `container:submit` (OD-41 B), checked after authentication and before validation, with the `container.submitted` audit row; the worker builds the task only with mTLS and `MINICLOUD_WORKER_CONTAINER_ENABLED=true`, its Docker settings validated at startup, the self-check deciding advertisement; `ValidateDecline` takes the task type (`container_unavailable` on a non-container attempt is 409 `DECLINE_NOT_ALLOWED`); the OD-30 C import guard replaced; Docker end-to-end and real `cmd/worker` SIGKILL tests under `make test-docker` (ADR-0024 Section 13.1 item 15). Not in scope: ADR and design-document edits (V3-2h).
- Owned files: `internal/config`, `cmd/coordinator`, `cmd/worker`, `internal/api` (scope check, decline), `internal/domain` (decline validation), `internal/coordinator` (registry wiring), `internal/worker` (task build), `internal/executor/container` (settings plumbing only), `tests/review/container_disabled_guard_test.go`, docker-tag tests, `Makefile` (`DOCKER_TEST_PACKAGES` only), `docs/agents/TASKS.md` (END: this row and entry), `reports/claude/V3-2g.md`.

### V3-2h — V3-2 docs, test plan, findings register, ADR-0025/0014 notes (docs only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/V3-2h`, based on `origin/main` at `6d61d90`. Status: in progress.
- Goal: update ADR-0025 ("Built and measured" section), ADR-0014 (AM-1 amendment), `docs/security/test-plan.md` section 3.2 (AM-7 wording + executed V3-2 rows), `docs/security/findings.md` (SEC-004, SEC-024, SEC-025, SEC-027, SEC-047, SEC-063, SEC-068, SEC-069, SEC-070), `docs/protocol.md`, `docs/configuration.md`, `CHANGELOG.md` [Unreleased] (including OD-40 A AM-10), `docs/PROJECT_STATE.md`, `docs/roadmap.md`, and `docs/agents/TASKS.md` (END row and entry only).
- Owned files: `docs/adr/0025-authentication-and-transport-security.md`, `docs/adr/0014-lease-model-and-expiry.md`, `docs/security/test-plan.md`, `docs/security/findings.md`, `docs/protocol.md`, `docs/configuration.md`, `CHANGELOG.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `docs/agents/TASKS.md` (END row and entry only), `reports/gemini/V3-2h.md`.

### V3-2g-audit — Audit V3-2g container jobs behind auth (ADR-0025 Section 7.4)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-2g-audit`, based on `origin/agent/claude/V3-2g` (`53f4035`) with `origin/main` (`06a5e69`) merged. Status: in progress.
- Goal: verify coordinator gate, `container:submit` scope before validation, worker mTLS gate and Docker settings, `ValidateDecline` task-type check, guard replacement, `make test-docker` end-to-end and real `cmd/worker` SIGKILL, settings names, and re-run 4 mutation proofs.
- Owned files: `reports/gemini/V3-2g-audit.md`, `docs/agents/TASKS.md` (END only, plus the merge).

### V3-2-DOCS-ADDENDUM — Record V3-2g and retire old OD-30 C guard citation (docs only)
- Builder: Gemini. Reviewer: orchestrator review. Branch: `agent/gemini/V3-2-DOCS-ADDENDUM`, based on `origin/main` at `10ac846`. Status: in progress.
- Goal: update ADR-0025 (replace the old OD-30 C import guard citation with `TestGuard_OD30C_WorkerBuildsContainerTaskOnlyWithMTLSAndSetting`, add V3-2g to Section 18), ADR-0024 (Section 11.1 in-memory e2e note, close Section 13.1 items 6 and 15), `tests/docs/citation_allowlist.txt` (remove the retired guard entry), `docs/security/test-plan.md`, `docs/configuration.md`, `CHANGELOG.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, and `docs/agents/TASKS.md` (END row and entry only).
- Owned files: `docs/adr/0025-authentication-and-transport-security.md`, `docs/adr/0024-docker-executor.md`, `tests/docs/citation_allowlist.txt`, `docs/security/test-plan.md`, `docs/configuration.md`, `CHANGELOG.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `docs/agents/TASKS.md` (END row and entry only), `reports/gemini/V3-2-DOCS-ADDENDUM.md`.

### FLAKY-6 — Fix flaky TestAudit_V23g_CoordinatorRepeatsAndDrain and TestWorker_RenewsAtTwoThirds (F-V3-2g-1, F-V3-2g-2)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/FLAKY-6`, based on `origin/main` at `06a5e69`. Status: in progress.
- Goal: reproduce each failure, find the root cause with evidence, fix it in the test or the code under test (no retries, longer sleeps or larger timeouts), then show 50+ consecutive passes in the failing conditions.
- Owned files: `internal/storage/postgres/zz_audit_v23g_test.go`, `internal/worker/enroll_test.go`, `internal/worker/enroll.go` and the storage code test 1 exercises (only if the root cause is there), `docs/agents/TASKS.md` (END only), `reports/claude/FLAKY-6.md`. Fix round 1 (orchestrator decision): `internal/worker/client.go` (F-FLAKY-6-1, cancelled registration) and `internal/worker/container_wiring_test.go`.

### V3-3-ADR — Node Agent evolution design, ADR-0026 Proposed (docs only)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-3-ADR`, based on `origin/main` at `e881a2b`. Status: done (PR #162 `a5d2533`).
- Goal: design V3-3 (extend the worker runtime, no second daemon, V1 worker protocol compatible; exit: old and new workers coexist): baseline and gaps, agent responsibilities, protocol compatibility, mixed-fleet test plan, identity, lifecycle and drain, telemetry, security, storage, testing, slicing; owner questions OD-20 and OD-47 onward; answer the FLAKY-6 open question on `startNode`. No code, no migration, no other ADR edited.
- Owned files: `docs/adr/0026-node-agent-evolution.md`, `docs/agents/TASKS.md` (END only), `reports/claude/V3-3-ADR.md`.
- Fix round 1 (V3-3-ADR-fix1): owner answers of 2026-12-16 recorded (OD-20 A, OD-47 B, OD-48 B, OD-49 A, OD-50 B, OD-51 A), ADR-0026 Accepted; capability refresh designed (Section 8a, slice V3-3c2); V3-3f removed; audit F-1 and F-2 fixed. Merged `origin/agent/gemini/V3-3-ADR-audit` (`046aeea`) and `origin/main` (up to date). Same owned files.

### V3-3-ADR-audit — Audit ADR-0026 Node Agent evolution design (docs only)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-3-ADR-audit`, based on `origin/agent/claude/V3-3-ADR` (`df07c80`) with `origin/main` (`e881a2b`) merged (already up to date). Status: done (PR #162 `a5d2533`).
- Goal: docs-only audit of ADR-0026 (`docs/adr/0026-node-agent-evolution.md`): verify Sections 1–4 facts and G1–G11 against code (heartbeat reset, startup container reaper, `version.go`, `DRAINING` CHECK, `docs/protocol.md:607`, FLAKY-6 `startNode`), `v1.4.0` worker compatibility (`git show v1.4.0:internal/worker/...`), security/scope/audit (N2), no-migration claim for both repositories, owner questions OD-20 and OD-47..OD-51, slicing, and `make test-docs` / `make gate`.
- Owned files: `docs/agents/reviews/V3-3-ADR-audit.md`, `docs/agents/TASKS.md` (END only), `reports/gemini/V3-3-ADR-audit.md`.

### V3-3a — Version stamping (G1), worker-ID flock lock (G4), G9 log fix, startup-stop test
- Builder: Gemini. Auditor: Claude Code. Branch: `agent/gemini/V3-3a`, based on `origin/main` at `a5d2533`. Status: done (PR #164 `adfbc60`).
- Goal: implement ADR-0026 Sections 2.3, 5.3, 6.3, 11 (rows 2 and 3), 12 (row V3-3a): stamp `internal/version.Version` in `make build`, acquire exclusive non-blocking `flock` on `<state dir>/worker-<worker_id>.lock` before the container startup reaper when a state directory is in use, skip container self-check quietly on cancelled startup (G9), and add startup-stop, lock, and G9 tests with mutation proofs.
- Owned files: `Makefile`, `internal/version`, `internal/platform`, `internal/worker`, `cmd/worker` (only if needed), their tests, `docs/agents/TASKS.md` (END), `reports/gemini/V3-3a.md`. No migration.

### V3-3a-audit — Audit V3-3a (findings only)
- Auditor: Claude Code. Branch: `agent/claude/V3-3a-audit`, from `origin/agent/gemini/V3-3a` at `fe0ae97`, `origin/main` merged (already up to date). Status: done (PR #164 `adfbc60`).
- Goal: re-check lock placement, `usesStateDir` vs `nodeStateDir`, `acquireWorkerLock`, the G9 early return, Makefile stamping, the new tests (100x `-race`, mutants), and the gates. No code fixes.
- Owned files: `docs/agents/reviews/V3-3a-audit.md`, `docs/agents/TASKS.md` (END only), `reports/claude/V3-3a-audit.md`.

### V3-3b — Coordinator drain and old-worker diagnostic (ADR-0026 V3-3b)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-3b`, based on `origin/main` at `a5d2533`. Status: done (PR #163 `c7b5e42`).
- Goal: ADR-0026 Sections 5.2, 7.2, 9, 11, 12 (row V3-3b), owner answers OD-48 B, OD-49 A, OD-50 B: drain and undrain in both repositories (heartbeat and `UpsertWorker` keep `DRAINING`), drained poll 204, heartbeat `draining: true` only while drained, admin routes `POST /v1/admin/workers/{id}/drain|undrain` (auth on only, audited, idempotent), `mc admin worker drain|undrain [--wait [--timeout]]`, the sampled old-worker diagnostic line; no migration. Runs in parallel with V3-3a (Gemini).
- Owned files: `internal/storage/**`, `internal/api/**`, `internal/domain` (only if needed), `cmd/mc/**`, `docs/protocol.md`, `docs/configuration.md`, tests, `docs/agents/TASKS.md` (END only), `reports/claude/V3-3b.md`. Also touched: `internal/coordinator/service.go` (poll 204 mapping, `HeartbeatDraining`) and `internal/coordinator/drain_test.go`, see the report.

### V3-3b-audit — Audit V3-3b coordinator drain and old-worker diagnostic
- Builder: Gemini (`gemini`). Branch: `agent/gemini/V3-3b-audit`, from `origin/agent/claude/V3-3b` (`75a5d0f`), merged with `origin/main`. Status: done (PR #163 `c7b5e42`).
- Goal: audit Claude's V3-3b against ADR-0026 Sections 5.2, 7.2, 9, 11, 12 (OD-48 B, OD-49 A, OD-50 B); re-run `TestDrainRacingClaims` 50×, reproduce ≥ 3 mutants (including M19), run `make gate` and `make test-db`.
- Owned files: `docs/agents/reviews/V3-3b-audit.md`, `docs/agents/TASKS.md` (END only), `reports/gemini/V3-3b-audit.md`.

### V3-3c — Agent drain awareness (ADR-0026 V3-3c)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-3c`, based on `origin/main` at `c7b5e42`. Status: done (PR #165 `6e2f6c2`).
- Goal: ADR-0026 Sections 7.3, 7.4, 7.5, 11, 12 (row V3-3c): the worker reads the heartbeat's optional `draining` field; while drained the slot loop waits instead of polling, logs "worker drained by the coordinator; running attempts continue" once and "worker drained and idle; safe to stop" once nothing runs; undrain resumes polling. Running attempts and SIGINT/SIGTERM unchanged. The `docs/configuration.md` upgrade runbook stays with V3-3e (ADR Section 12).
- Owned files: `internal/worker/**` (not the `Run` lock block), tests, `docs/agents/TASKS.md` (END only), `reports/claude/V3-3c.md`.

### V3-3c-audit — Audit V3-3c agent drain awareness
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-3c-audit`, from `origin/agent/claude/V3-3c` (`21281ea`), merged `origin/main` (`fdb6e70`). Status: done (PR #165 `6e2f6c2`).
- Goal: audit V3-3c against ADR-0026 Sections 7.3, 7.4, 11, 12: `sendHeartbeat` decoding, `waitUndrained` deadlock/SIGTERM safety, log lines, running attempts untouched, restart-while-drained window, `TestDocker_Lifecycle_AgentDrain`, 2+ mutants, count explanation (`1195` vs `414`, `65` vs `41`), and full gates. Findings only, no code fixes.
- Owned files: `docs/agents/reviews/V3-3c-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-3c-audit.md`.

### V3-3c2 — Capability refresh without restart (ADR-0026 V3-3c2)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-3c2`, stacked on `origin/agent/claude/V3-3c` at `21281ea` (merge main after V3-3a and V3-3c merge). Status: done (PR #166 `24cb3e3`).
- Goal: ADR-0026 Section 8a, Section 11 capability-refresh rows, Section 12 row V3-3c2 (owner OD-47 B): refresh check without the startup reaper (except the never-advertised first pass), `MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL` (5 min, 30 s to 1 h, placeholders), `advertised` state with hysteresis (add after one pass, withdraw after two failures, placeholder), re-registration only on change, revoke predicate `task_withdrawn` without a lapse in both repositories. No migration, no audit row; ADR amendments (AM-7) and the rest of `docs/configuration.md` stay with V3-3e.
- Owned files: `internal/executor/container/**`, `internal/worker/**` (not the `Run` lock block), `internal/config/**`, `internal/storage/**` (revoke predicate and conformance cases), tests, `docs/configuration.md` (one setting row), `docs/agents/TASKS.md` (END only), `reports/claude/V3-3c2.md`.
- Fix round 1 (V3-3c2-fix1): F-V3-3c2-audit-1 fixed (conformance case: a non-HEALTHY worker without the reserved task is revoked `worker_unhealthy`, no lapse, both repositories; order-swap mutant fails in both). Test only, no production change. Merged `origin/agent/gemini/V3-3c2-audit` (`e3323a2`, includes `origin/main` `adfbc60`). The audit doc citation `715-790` was corrected to `715-789` so that `TestCitations` passes. Same owned files.

### V3-3c2-audit — Audit V3-3c2 capability refresh and `task_withdrawn` revoke
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-3c2-audit`, from `origin/agent/claude/V3-3c2` (`424afec`), merged `origin/main` (`302ac86`). Status: done (PR #166 `24cb3e3`).
- Goal: audit V3-3c2 (`git diff origin/agent/claude/V3-3c...origin/agent/claude/V3-3c2`) against ADR-0026 Section 8a and Section 11 capability rows: reaper safety, registry/reaper lifecycle, hysteresis and `accepted` tracking, goroutine lifecycle, config validation, revoke predicate in both repositories, Docker test deviation, renamed log line, `AdvertisedTasks` note, 3+ mutants, and full gates. Findings only, no code fixes.
- Owned files: `docs/agents/reviews/V3-3c2-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-3c2-audit.md`.

### V3-3d — Mixed-fleet test, the V3-3 exit criterion (ADR-0026 V3-3d)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-3d`, based on `origin/main` at `24cb3e3`. Status: done (PR #167 `3698389`).
- Goal: ADR-0026 Section 11 "Mixed-fleet test" (steps 1 to 5), Section 5.4, Section 12 row V3-3d, owner OD-48 B: `scripts/test-mixed-fleet.sh` and `make test-mixed-fleet` with real binaries. Auth off: `v1.4.0` worker with the new agent, SIGKILL and retry. Auth on: V3-2 worker (`e881a2b`) with the new agent, drain and undrain, `v1.4.0` worker refused with the diagnostic line. Positive controls: `go version -m` revisions, and a coordinator with a deliberate heartbeat break that must fail the run. No Go production code change; ADR amendments stay with V3-3e.
- Owned files: `scripts/test-mixed-fleet.sh`, `Makefile` (new target only), `docs/testing-postgres.md` (one section), `docs/agents/TASKS.md` (END only), `reports/claude/V3-3d.md`.

### V3-3d-audit — Audit V3-3d mixed-fleet test
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-3d-audit`, from `origin/agent/claude/V3-3d` (`dd03cab`). Status: done (PR #167 `3698389`).
- Goal: audit V3-3d (`scripts/test-mixed-fleet.sh`, `Makefile`, `docs/testing-postgres.md`) against ADR-0026 Section 11 "Mixed-fleet test" and Section 5.4: two full `make test-mixed-fleet` runs, control (a) and control (b), soundness of `stays_healthy`, deviations, safety/cleanup/input checks, database-role note, and `make gate`. Findings only, no code fixes.
- Owned files: `docs/agents/reviews/V3-3d-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-3d-audit.md`.

### V3-3e — V3-3 docs (ADR-0026 Section 12 row V3-3e, Section 14 AM-1 to AM-7)
- Builder: Gemini (`gemini`). Reviewer: orchestrator review. Branch: `agent/gemini/V3-3e`, based on `origin/main` at `3698389`. Status: in progress.
- Goal: apply remaining amendments AM-1 to AM-7, add the drain and upgrade runbook to `docs/configuration.md`, add `make test-mixed-fleet` to `AGENTS.md`, record V3-3a–V3-3d PRs and build decisions in ADR-0026, update `docs/agents/TASKS.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, and `CHANGELOG.md`.
- Owned files: `docs/protocol.md`, `docs/post-v1/OPEN_DECISIONS.md`, `docs/adr/0017-assignment-round-robin.md`, `docs/adr/0024-docker-executor.md`, `docs/adr/0025-authentication-and-transport-security.md`, `docs/adr/0026-node-agent-evolution.md`, `docs/security/test-plan.md`, `docs/configuration.md`, `AGENTS.md`, `docs/agents/TASKS.md`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `CHANGELOG.md`, `reports/gemini/V3-3e.md`.

### V3-3d-fix1 — SIGTERM cleanup in `make test-mixed-fleet`
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-3d-fix1`, based on `origin/main` at `3698389`. Status: in progress.
- Goal: fix F-V3-3d-audit-1 (`docs/agents/reviews/V3-3d-audit.md`): SIGTERM, SIGINT or SIGHUP to the PID that `make test-mixed-fleet` started runs the full cleanup, and the coordinator and worker processes still do not inherit the heavy lock. No other behaviour change.
- Owned files: `scripts/test-mixed-fleet.sh`, `docs/testing-postgres.md` (if the text changes), `docs/agents/TASKS.md` (END), `reports/claude/V3-3d-fix1.md`.

### V3-4-ADR — Multi-machine networking and network fault tests design, ADR-0027 Proposed (docs only)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-4-ADR`, based on `origin/main` at `690879b`. Status: in progress.
- Goal: design V3-4 (exit: partitions and reconnects tested): baseline and gaps, topology, security, clocks, network faults, fault injection, machine 2 operations, testing plan, slicing; owner questions OD-52 to OD-56. Steps that need the second laptop are marked "needs machine 2". No code, no migration, no other document edited.
- Owned files: `docs/adr/0027-multi-machine.md`, `docs/agents/TASKS.md` (END only), `reports/claude/V3-4-ADR.md`.

### V3-4-ADR-audit — Audit ADR-0027 multi-machine networking and network fault tests design (docs only)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-4-ADR-audit`, from `origin/agent/claude/V3-4-ADR` (`15d5fd5`), merged `origin/main` (`690879b`). Status: done.
- Goal: docs-only audit of ADR-0027 (`docs/adr/0027-multi-machine.md`): verify baseline and G-list (G1/G2 cert renewal, G8/G9 static vs cgo build, G5 2 s TLS handshake, OD-40 A `off` refusal), security/SANs, faults T0–T9 and one-machine `FaultProxy` (G4), OD-52 to OD-56 and "machine 2 never ready" question, slicing, and `make gate` / `make test-docs`. Findings only, no ADR edits.
- Owned files: `docs/agents/reviews/V3-4-ADR-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-4-ADR-audit.md`.

### V3-4-ADR-fix1 — Owner answers OD-52 to OD-56 and audit finding F-1 (docs only)
- Builder: Claude Code (`claude`). Branch: `agent/claude/V3-4-ADR`, merged `origin/agent/gemini/V3-4-ADR-audit` (`30f8067`). Status: done; ADR-0027 Accepted (2026-12-17). Owned files: `docs/adr/0027-multi-machine.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-4-ADR.md` (section "Fix round 1").

### V3-4c — Static worker build + remote-worker runbook
- Builder: Gemini (`gemini`). Auditor: Claude. Branch: `agent/gemini/V3-4c`, based on `origin/main` at `415e83c`. Status: done.
- Goal: add `build-worker-static` (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64`) to `Makefile`, write `docs/runbooks/remote-worker.md` (ADR-0027 Sections 3, 4.3, 5.3 item 2, 8; OD-52 A+B, OD-53 A, OD-56 C), and apply AM-4 in `docs/configuration.md`.
- Owned files: `Makefile` (`build-worker-static`), `docs/runbooks/remote-worker.md`, `docs/configuration.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-4c.md`.

### V3-4a — Certificate renewal survives suspend and clock skew (ADR-0027 G1, G2)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-4a`, based on `origin/main` at `415e83c`. Status: in progress.
- Goal: the renewal loop checks the due time against the wall clock at least every hour and waits at least one hour after a successful renewal (ADR-0027 Section 5.3); an expired certificate is logged with what the owner must do. No protocol, setting or migration change.
- Owned files: `internal/worker/**` (renewal code and its tests), `docs/agents/TASKS.md` (END only), `reports/claude/V3-4a.md`.

### V3-4c-audit — Audit of the static worker build and remote-worker runbook
- Auditor: Claude Code (`claude`). Branch: `agent/claude/V3-4c-audit`, based on `origin/agent/gemini/V3-4c` at `6880373`. Status: done; CHANGES REQUIRED (2 major, both in runbook Step 6; 7 minor).
- Owned files: `docs/agents/reviews/V3-4c-audit.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-4c-audit.md`.

### V3-4a-audit — Audit V3-4a certificate renewal (ADR-0027 G1, G2)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-4a-audit`, from `origin/agent/claude/V3-4a` (`ae1d7eb`). Status: done (Verdict: APPROVE).
- Owned files: `docs/agents/reviews/V3-4a-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-4a-audit.md`.

### V3-4b — One-machine network fault tests over mTLS (ADR-0027 F1–F6)
- Builder: Gemini (`gemini`). Auditor: Claude Code (`claude`). Branch: `agent/gemini/V3-4b`, from `origin/main` (`50c24bc`). Status: in progress (ready for audit).
- Goal: implement the seven mTLS network fault tests (ADR-0027 Section 6 F1–F6, Section 9.1) with real coordinator and worker binaries, `MINICLOUD_AUTH_MODE=on`, node certificates, `sectest.FaultProxy`, `minicloud_gemini_test`, 3 s lease, proxy traffic checks, positive controls / mutants, 20× run, and `tests/security-tests.list` updates. No production Go code change.
- Owned files: `tests/faultinject/tls_realproc_test.go`, `tests/internal/sectest/proxy.go`, `tests/security-tests.list`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-4b.md`.

### V3-4c-fix1 — Remote-worker runbook fixes
- Builder: Claude Code (`claude`). Reviewer: orchestrator. Branch: `agent/claude/V3-4c-fix1`, based on `origin/agent/claude/V3-4c-audit` at `b19da47`. Status: done; F-1 to F-9 fixed, static worker is now `bin/worker-static`.
- Owned files: `docs/runbooks/remote-worker.md`, `Makefile` (F-9 only), `docs/agents/TASKS.md` (END), `reports/claude/V3-4c-fix1.md`.

### V3-4b-audit — Audit of the one-machine mTLS network fault tests
- Builder: Gemini (`gemini`). Auditor: Claude Code (`claude`). Branch: `agent/claude/V3-4b-audit`, from `origin/agent/gemini/V3-4b` (`d32c2a7`), merged `origin/main` (`ca494c6`). Status: done; CHANGES REQUIRED (2 major, 7 minor; tests only, no production bug).
- Owned files: `docs/agents/reviews/V3-4b-audit.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-4b-audit.md`.

### V3-4d — Two-machine test script
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-4d`, based on `origin/main` at `ca494c6`. Status: in progress: script written, **not yet run against machine 2**; V3-4 stays open until that run passes.
- Goal: ADR-0027 Section 9.2 steps T0 to T9 as a guided script on machine 1 (faults by hand, OD-54 A; in-process tasks, OD-53 A), with `--dry-run`, a positive control for every check (`--self-test`) and a log under `~/minicloud-runs/`. The output of the real run is added in a follow-up commit. No Go, protocol or migration change.
- Owned files: `scripts/test-two-machine.sh`, `docs/runbooks/remote-worker.md` (section "Run the Two-Machine Test" only), `docs/agents/TASKS.md` (END), `reports/claude/V3-4d.md`.

### V3-4d-audit — Audit V3-4d two-machine test script `scripts/test-two-machine.sh` (findings only)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/gemini/V3-4d-audit`, from `origin/agent/claude/V3-4d` (`d79787e`), merged `origin/main` (`ca494c6`). Status: done (Verdict: APPROVE, 2 minor findings).
- Goal: audit `scripts/test-two-machine.sh` before the owner runs it on real laptops: safety, owner instructions, `--dry-run` / `--self-test` / `bash -n`, 5 meaningfulness checks, timing consistency, signal cleanup, and `make gate`.
- Owned files: `docs/agents/reviews/V3-4d-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-4d-audit.md`.

### V3-4b-fix1 — Fix round 1 for V3-4b one-machine mTLS network fault tests
- Builder: Gemini (`gemini`). Auditor: Claude Code (`claude`). Branch: `agent/gemini/V3-4b`, merged `origin/agent/claude/V3-4b-audit` (`d67bb45`) and `origin/main` (`41bfb9f`). Status: done; F-1 to F-9 fixed, 20x `-race` pass, 6 mutant proofs pass, `make test-security` and `make gate` pass.
- Owned files: `tests/faultinject/tls_realproc_test.go`, `tests/faultinject/realproc_test.go`, `docs/fault-injection-plan.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-4b-fix1.md`.

### V3-4e2 — ADR-0027 amendments and V3-4 records (docs only)
- Builder: Gemini (`gemini`). Auditor: Claude Code (`claude`). Branch: `agent/gemini/V3-4e2`, from `origin/main` (`4f18290`). Status: done.
- Goal: apply ADR-0027 Section 13 amendments (AM-3 in ADR-0025 Section 4.5, AM-5 in `docs/security/findings.md` SEC-065, AM-6 in ADR-0024 Section 5, AM-7 in `docs/security/threat-model.md`, AM-8 in `docs/roadmap.md` and `docs/PROJECT_STATE.md`), update ADR-0027 Section 3.3 wording and add Section 16 build record (V3-4a to V3-4d PRs and the 2026-12-18 two-machine run with Owner decision 2026-12-18 (A)), and add DB URL/database rules to `AGENTS.md`.
- Owned files: `docs/adr/0027-multi-machine.md`, `docs/adr/0025-authentication-and-transport-security.md`, `docs/adr/0024-docker-executor.md`, `docs/security/findings.md`, `docs/security/threat-model.md`, `docs/roadmap.md`, `docs/PROJECT_STATE.md`, `AGENTS.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-4e2.md`.

### V3-4e1 — Two-machine run record, run fixes, worker systemd unit
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-4e1`, based on `origin/main` at `4f18290`. Runs in parallel with V3-4e2 (Gemini). Status: done, awaiting audit; run of 2026-12-18 recorded (accepted by the owner, T6a a hardware limit of machine 2), F-V3-4a-1 fixed, cancelled requests logged at INFO, script fixes (F-V3-4d-audit-1, F-V3-4d-audit-2, T4 keep-off, T7 `nmcli`), unit file and runbook Part 6. The unit test on machine 2 is not run.
- Owned files: `docs/runs/2026-12-18-two-machine.md`, `scripts/test-two-machine.sh`, `deployments/systemd/minicloud-worker.service`, `docs/runbooks/remote-worker.md`, `internal/worker/enroll.go`, `internal/worker/client.go`, `internal/worker/enroll_test.go`, `internal/api/handlers.go`, `internal/api/cancel_log_internal_test.go`, `docs/agents/TASKS.md` (END), `reports/claude/V3-4e1.md`.

### V3-4e1-audit — Audit V3-4e1 (two-machine run record, run fixes, worker systemd unit)
- Auditor: Gemini (`gemini`). Branch: `agent/gemini/V3-4e1-audit`, from `origin/agent/claude/V3-4e1` (`a59adee`), merged `origin/main` (`4f18290`). Status: done, verdict APPROVE; 2 mutants on `renewPending` caught, `context.Canceled` test verified, unit/runbook/script/run-record checked, `make gate` and `make test-security` pass.
- Owned files: `docs/agents/reviews/V3-4e1-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-4e1-audit.md`.

### V3-4-close — Record the Part 6 systemd checks on machine 2 and close V3-4 (docs only)
- Builder: Gemini (`gemini`). Auditor: Claude Code. Branch: `agent/gemini/V3-4-close`, from `origin/main` (`eb0d064`). Status: done.
- Goal: record the 2026-12-18 owner-run, orchestrator-recorded Part 6 systemd service checks (`main` `eb0d064`) in `docs/runs/2026-12-18-two-machine.md`, update `docs/runbooks/remote-worker.md` (Steps 10–16 and Part 6), update ADR-0027 Section 16 (V3-4e PR #175 `eb0d064`, unit restart policy, Part 6 results, remove "in progress"), and mark V3-4 complete (next V3-5) in `docs/roadmap.md` and `docs/PROJECT_STATE.md`.
- Owned files: `docs/runs/2026-12-18-two-machine.md`, `docs/runbooks/remote-worker.md`, `docs/adr/0027-multi-machine.md`, `docs/roadmap.md`, `docs/PROJECT_STATE.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-4-close.md`.

### V3-5-ADR — Operations, metrics, reproducible release, backup and restore design, ADR-0028 Accepted (docs only)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-5-ADR`, from `origin/main` (`a8a46b1`). Status: Revision 2 done (owner answers OD-57 to OD-63, two places, remote developer access, Zorin alone); Revision 3 done (hacked-coordinator plan, Section 20); Revision 4 done (`worker distrust`, Section 21; OD-64 to OD-66 answered: per-address limits V3-5k, retention settings, recovery time per deployment); audit done (APPROVE WITH FINDINGS); fix round 1 done (F-1 to F-10, V3-5-ADR-fix1); ADR-0028 Accepted by the owner (answer A, 2026-12-18). Done.
- Goal: ADR-0028 (backup to the OD-26 RPO of 6 hours, restore drill for C8, `/metrics` for C9, ops docs, reproducible release and README clean-checkout setup, slices V3-5a to V3-5f, owner questions); record the OD-26 RPO answer and the new questions in `docs/post-v1/OPEN_DECISIONS.md`. Design only: no Go code, migration or script.
- Owned files: `docs/adr/0028-operations-backup-metrics.md`, `docs/post-v1/OPEN_DECISIONS.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-5-ADR.md`.

### V3-5-ADR-audit — Audit ADR-0028 (Revisions 1–4) and V3-5-ADR handoff (docs only)
- Auditor: Gemini (`gemini`). Branch: `agent/gemini/V3-5-ADR-audit`, from `origin/agent/claude/V3-5-ADR` (`f62d5ba`). Status: done, verdict APPROVE WITH FINDINGS (4 major, 5 minor; 17 code/stdlib citations verified; `make test-docs` pass).
- Owned files: `docs/agents/reviews/V3-5-ADR-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5-ADR-audit.md`.

### V3-5e — Reproducible release from a clean checkout
- Builder: Gemini (`gemini`). Auditor: Claude Code. Branch: `agent/gemini/V3-5e`, from `origin/main` (`813def1`). Status: done.
- Goal: implement ADR-0028 slice V3-5e (`make build` with `-trimpath`, `make release`, `make verify-release`, README "From a clean checkout", AM-6 in `docs/release/RELEASE_CHECKLIST.md`) and record a clean-clone run with two `make release` runs and identical checksums.
- Owned files: `Makefile`, `README.md`, `docs/release/RELEASE_CHECKLIST.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5e.md`.

### V3-5e-audit — Audit V3-5e reproducible release
- Auditor: Claude Code (`claude`). Branch: `agent/claude/V3-5e-audit`, from `origin/agent/gemini/V3-5e` (`aad0ad9`), `origin/main` merged (up to date). Status: done, verdict CHANGES REQUESTED (2 major, 3 minor, 1 nit; F2 has an owner question).
- Owned files: `docs/agents/reviews/V3-5e-audit.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-5e-audit.md`.

### V3-5a — Backup script, backup and copy timers, backup runbook (ADR-0028 slice V3-5a)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-5a`, from `origin/main` (`813def1`, ADR-0028 merged). Status: built, awaiting audit.
- Goal: ADR-0028 Sections 3.2 to 3.7 and the Zorin side of 20.1: `scripts/backup-db.sh` (`dump`, `copy`), the four unit templates, the runbook part (CIFS `fstab` lines, credentials file, marker file as owner setup); the ten tests of the slice row with mutation proofs. Not the Mint mover (later slice).
- Owned files: `scripts/backup-db.sh`, `deployments/systemd/minicloud-backup.service`, `deployments/systemd/minicloud-backup.timer`, `deployments/systemd/minicloud-backup-copy.service`, `deployments/systemd/minicloud-backup-copy.timer`, `docs/runbooks/backup.md`, `tests/integration/backup_script_test.go`, `tests/db-integration-tests.list` (one line), `docs/agents/TASKS.md` (END), `reports/claude/V3-5a.md`.

### V3-5a-audit — Audit V3-5a backup script, systemd templates, and backup runbook
- Auditor: Gemini (`gemini`). Branch: `agent/gemini/V3-5a-audit`, from `origin/agent/claude/V3-5a` (`7999dd3`) + `origin/main` (`813def1`). Status: done, verdict APPROVE (0 blocker, 0 major, 2 minor notes; 10 fake-docker + 1 real-DB tests pass, 5 new mutants caught).
- Owned files: `docs/agents/reviews/V3-5a-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5a-audit.md`.

### V3-5a2 — Mint backup mover + V3-5a minor fixes (ADR-0028 Section 20.1, OD-65)
- Builder: Gemini (`gemini`). Auditor: Claude Code. Branch: `agent/gemini/V3-5a2`, from `origin/main` (`2e8e35b`). Status: built, awaiting audit.
- Goal: `scripts/backup-mover.sh`, `deployments/systemd/minicloud-backup-mover.{service,timer}`, runbook Part 8 in `docs/runbooks/backup.md`, V3-5a minor fixes (`F-V3-5a-1` mode assertions on `.sha256`/`.counts`, `F-V3-5a-2` no duplicate lines in `held.list`), and 7 mover tests with mutation proofs.
- Owned files: `scripts/backup-mover.sh`, `deployments/systemd/minicloud-backup-mover.service`, `deployments/systemd/minicloud-backup-mover.timer`, `scripts/backup-db.sh`, `tests/integration/backup_script_test.go`, `tests/integration/backup_mover_test.go`, `docs/runbooks/backup.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5a2.md`.

### V3-5i-audit — Audit V3-5i off-machine audit pull
- Auditor: Claude Code (`claude`). Branch: `agent/claude/V3-5i-audit`, from `origin/agent/gemini/V3-5i` (`9d2c678`) + `origin/main` (`2e8e35b`). Status: done, verdict CHANGES REQUESTED (2 major, 4 minor, 2 nit; 8 auditor mutants caught; added tests: 4 pass, 1 fails as F1 evidence).
- Owned files: `docs/agents/reviews/V3-5i-audit.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-5i-audit.md`, `internal/storage/postgres/audit_after_commit_order_test.go`, `internal/storage/postgres/audit_export_test.go`, `internal/api/audit_scope_internal_test.go`, `internal/api/audit_after_id_values_test.go`, `cmd/mc/audit_pull_modes_test.go`.

### V3-5e-fix1 — Fix round 1 for V3-5e reproducible release
- Builder: Gemini (`gemini`). Auditor: Claude Code. Branch: `agent/gemini/V3-5e`, merged `origin/agent/claude/V3-5e-audit` (`21d0d33`) and `origin/main` (`2e8e35b`). Status: done, awaiting re-audit.
- Goal: fix F1–F5 from `docs/agents/reviews/V3-5e-audit.md` (`verify-release` compares current tree and `DIST_DIR` against fresh clones and `release` refuses `v2+`/non-reproducible tags, `deployments/docker-compose.yml` parameterizes container/volume/port, README loads `.env` + warns/shows isolated setup + checks postgres job, ADR-0028 Section 7.2/7.3 updated, `verify-release` traps `INT TERM HUP`, `build-worker-static` adds `-trimpath`).
- Owned files: `Makefile`, `deployments/docker-compose.yml`, `README.md`, `docs/adr/0028-operations-backup-metrics.md`, `docs/release/RELEASE_CHECKLIST.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5e.md`.

### V3-5a2-audit — Audit V3-5a2 Mint backup mover + V3-5a minor fixes
- Auditor: Claude Code (`claude`). Branch: `agent/claude/V3-5a2-audit`, from `origin/agent/gemini/V3-5a2` (`5000922`) + `origin/main` (`6167ff2`). Status: done, verdict CHANGES REQUESTED (2 major, 4 minor, 1 nit; 10 auditor mutants, 1 survived everything; added tests: 4 pass, 4 fail as F1 to F4 evidence).
- Owned files: `docs/agents/reviews/V3-5a2-audit.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-5a2-audit.md`, `tests/integration/backup_mover_audit_test.go`.

### V3-5i-fix1 — Fix round 1 for V3-5i off-machine audit pull
- Builder: Gemini (`gemini`). Auditor: Claude Code. Branch: `agent/gemini/V3-5i`, merged `origin/agent/claude/V3-5i-audit` (`66ed2a9`) and `origin/main` (`6167ff2`). Status: done, awaiting re-audit.
- Goal: fix F1–F7 from `docs/agents/reviews/V3-5i-audit.md` (`pg_advisory_xact_lock` in `insertAudit` + ADR-0028 Section 20.2 AM note, `TimeoutStartSec=2min` + `MINICLOUD_HTTP_TIMEOUT` in `mc`, `/usr/bin/python3 -I`, `flock` run lock + atomic `state.json`, runbook env/timer/expiry/transfer, AM-14 in ADR-0025 & `docs/protocol.md`, tests and mutation proofs).
- Owned files: `internal/storage/postgres/audit.go`, `cmd/mc/main.go`, `cmd/mc/audit_pull_test.go`, `cmd/mc/audit_pull_modes_test.go`, `deployments/systemd/minicloud-audit-pull.service`, `scripts/audit-pull.sh`, `docs/runbooks/audit-pull.md`, `docs/adr/0028-operations-backup-metrics.md`, `docs/adr/0025-authentication-and-transport-security.md`, `docs/protocol.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5i.md`.

### V3-5c — `/metrics` endpoint
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-5c`, from `origin/main` at `106ce58`. Status: done, awaiting audit.
- Goal: ADR-0028 slice V3-5c and Section 5: `GET /metrics` (text format 0.0.4, standard library only), every Section 5.2 series with closed label sets (including the Section 18.4 names, F-6), `metrics:read` (admin implies it) reaching only `/metrics`, pgxpool and per-method query timing, job and worker counts cached 15 s; tests for cardinality under many IDs, leaks, scope, no-block under load and auth `off`/`on`, each with a mutation proof; AM-2 to AM-5. The Prometheus server is V3-5d.
- Owned files: `internal/metrics/*`, `internal/api/metrics.go`, `internal/api/metrics_test.go`, `internal/api/metrics_scope_internal_test.go`, `internal/api/server.go`, `internal/api/handlers.go`, `internal/api/auth.go`, `internal/api/audit.go`, `internal/api/enroll.go`, `internal/api/enroll_test.go` (variadic options on `newMTLSEnv`), `internal/coordinator/metrics.go`, `internal/coordinator/metrics_test.go`, `internal/coordinator/service.go`, `internal/coordinator/placement.go`, `internal/coordinator/sweeper.go`, `internal/coordinator/assignment_loop.go`, `internal/storage/auth.go`, `internal/storage/repository.go`, `internal/storage/inmemory.go`, `internal/storage/postgres/*.go` (one `observe` line per exported method; `WithQueryObserver`; `CountJobsByState`), `internal/storage/postgres/metrics_test.go`, `cmd/coordinator/main.go`, `cmd/coordinator/metrics.go`, `cmd/coordinator/metrics_test.go`, `tests/architecture/boundaries_test.go`, `docs/adr/0025-authentication-and-transport-security.md`, `docs/protocol.md`, `docs/configuration.md`, `docs/security/threat-model.md`, `docs/security/test-plan.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-5c.md`.

### V3-5a2-fix1 — Fix round 1 for V3-5a2 Mint backup mover
- Builder: Gemini (`gemini`). Auditor: Claude Code. Branch: `agent/gemini/V3-5a2`, merged `origin/agent/claude/V3-5a2-audit` (`8f611d3`) and `origin/main` (`6167ff2`). Status: done, awaiting re-audit.
- Goal: fix F1–F7 from `docs/agents/reviews/V3-5a2-audit.md` (arrival-order flood guard without head-of-line blocking + quarantine oversized single dumps, arrival-record retention via `archive/.index` + refuse >1d future names, `.sha256`-first move + bidirectional crash repair, refuse symlinks/non-regular files, quarantine on post-move checksum mismatch, `--quarantine-max-bytes`/`--quarantine-max-days` with alerts and never deleting younger items, lone `.sha256` waits `--orphan-hours`), catch surviving `mv -n -> mv -f` mutant, update ADR-0028 Section 20.1 & `docs/runbooks/backup.md` Part 8.
- Owned files: `scripts/backup-mover.sh`, `tests/integration/backup_mover_test.go`, `tests/integration/backup_mover_audit_test.go`, `docs/adr/0028-operations-backup-metrics.md`, `docs/runbooks/backup.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5a2.md`.

### V3-5a2-fix2 — Fix round 2 for V3-5a2 Mint backup mover
- Builder: Gemini (`gemini`). Auditor: Claude Code. Branch: `agent/gemini/V3-5a2`, from `19f1d16`. Status: done, awaiting re-audit.
- Goal: fix G1 (no single file may abort the run under `set -euo pipefail`: guard `dump_name_epoch`, `sha_of`, `stat`, `validate_sha_file`, `mv -n`, vanished files; handle `.sha256`-only in `archive/` by checksum without relying on `mv -n` exit code) and G2 (set quarantined file mtime to now, never through a symlink, so quarantine age counts from quarantine time).
- Owned files: `scripts/backup-mover.sh`, `tests/integration/backup_mover_test.go`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5a2.md`.

### V3-5b — Restore drill and restore runbook (ADR-0028 Section 4, slice V3-5b)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-5b`, from `origin/main` (`4ec5f13`). Status: built, awaiting audit.
- Goal: `scripts/restore-drill.sh` (checksum, throwaway `minicloud-restore-drill` container with tmpfs data and an `--env-file` password, `pg_restore`, counts against `.counts`, schema version against the name and the checkout, optional `--serve` with migrate, coordinator, worker and one job, one timed PASS/FAIL line, cleanup on every exit and Ctrl-C, refuses the live container and names without the drill prefix); restore runbook with the drill, the real restore as a separate procedure, and the G1 break-glass step; tests with mutation proofs; rehearsal on a dump of `minicloud_claude_test`.
- Owned files: `scripts/restore-drill.sh`, `scripts/backup-counts.sql`, `scripts/backup-db.sh` (counts query moved to the shared file), `tests/integration/restore_drill_test.go`, `tests/db-integration-tests.list`, `docs/runbooks/restore.md`, `docs/runbooks/backup.md` (one link), `docs/agents/TASKS.md` (END), `reports/claude/V3-5b.md`.
- Fix round 1 (V3-5b-fix1, before the audit): B1 `restore-drill.sh --no-counts` for a dump from the archive host (only the count comparison skipped, said in the PASS line; runbook A1, B1, B3 fixed). B2 `backup-db.sh` reads the counts and runs `pg_dump --snapshot` in one repeatable-read transaction (busy-writer test fails 3 of 3 on the old script). B3 runbook Part D, new disk or new machine. ADR-0028 Sections 4.2 and 4.3 amended (rename swap accepted). Merged `origin/main` (`d198a5a`). Owned files added: `tests/integration/backup_script_test.go`, `docs/adr/0028-operations-backup-metrics.md` (Sections 4.2, 4.3), `docs/runbooks/backup.md` (two sentences).

### V3-5j — `worker distrust`, the worker-side kill switch (ADR-0028 Section 21, slice V3-5j)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-5j`, from `origin/main` (`4ec5f13`). Status: built, awaiting audit.
- Goal: `worker distrust` (Section 21.2 steps 0 to 4), startup check before any network call and the running marker check (exit 78, nothing more sent), `worker enroll` refusing a distrusted CA and clearing the marker after a new-CA enrollment, `RestartPreventExitStatus=78` in the worker unit template, runbook (generic first, owner setup marked); every Section 21.5 test with a mutation proof, plus sends-nothing-more with a result ready, renewal during distrust, crash between steps, and the container cancel path.
- Owned files: `cmd/worker/main.go`, `cmd/worker/distrust_main_test.go`, `internal/worker/distrust.go`, `internal/worker/distrust_test.go`, `internal/worker/client.go`, `internal/worker/enroll.go`, `internal/worker/export_test.go`, `deployments/systemd/minicloud-worker.service`, `tests/docs/systemd_worker_test.go`, `tests/review/worker_clock_source_test.go` (one allowlist entry, see report), `docs/runbooks/worker-distrust.md`, `docs/runbooks/remote-worker.md`, `docs/configuration.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-5j.md`.
- Fix round 1 (V3-5j-fix1): F-V3-5j-audit-1 fixed (distrust runs every step on a failed write, empty marker fallback, key always removed, one retry after the removals, exit 1 naming each failed step and what to do; step 0 also accepts `distrusted-cas`, and `node.crt` is kept when nothing could be written so the second run finishes; a half-written list line is ended before the next append). F-V3-5j-audit-2 fixed (`Enroll` re-checks the list before removing the marker). Merged `origin/agent/gemini/V3-5j-audit` (`f1520b2`, includes `origin/main` `99ebdaf`). Owned files added: `internal/worker/distrust_audit_test.go`, `docs/adr/0028-operations-backup-metrics.md` (Sections 21.2, 21.4), `docs/agents/reviews/V3-5j-audit.md` (citation of the renamed test only).

### V3-5c-audit — Audit V3-5c `/metrics` endpoint
- Auditor: Gemini (`gemini`). Branch: `agent/gemini/V3-5c-audit`, from `origin/agent/claude/V3-5c` (`c4598f7`) + `origin/main` (`4ec5f13`). Status: done, verdict APPROVE (1 minor finding: `F-V3-5c-audit-1` on `CANCELLED` attempts in HELP text and `docs/protocol.md`).
- Owned files: `internal/api/metrics_audit_test.go`, `docs/agents/reviews/V3-5c-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5c-audit.md`.

### V3-5j-audit — Audit V3-5j `worker distrust` kill switch
- Auditor: Gemini (`gemini`). Branch: `agent/gemini/V3-5j-audit`, from `origin/agent/claude/V3-5j` (`d8b8218`) + `origin/main` (`99ebdaf`). Status: done, verdict CHANGES REQUIRED (`F-V3-5j-audit-1` major: full disk / failed write aborts `Distrust` before deleting key or writing empty marker; `F-V3-5j-audit-2` minor: `Enroll` removes `DISTRUSTED` without re-checking `distrustedCA`).
- Owned files: `internal/worker/distrust_audit_test.go`, `docs/adr/0028-operations-backup-metrics.md` (Section 21.4), `docs/agents/reviews/V3-5j-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5j-audit.md`.

### V3-5d — Runbooks, coordinator and local worker systemd units, F-V3-5c-audit-1, drop-box limit
- Builder: Gemini (`gemini`). Auditor: Claude Code. Branch: `agent/gemini/V3-5d`, from `origin/main` (`99ebdaf`). Status: fix2 done, awaiting re-audit.
- Goal: ADR-0028 slice V3-5d (Sections 14, 15, 16, 19): `docs/runbooks/README.md`, `docs/runbooks/coordinator.md`, `deployments/systemd/minicloud-coordinator.service`, `deployments/systemd/minicloud-worker-local.service` (with `RestartPreventExitStatus=78`), `docs/runbooks/metrics.md`, `docs/runbooks/two-place-network.md`, plus `F-V3-5c-audit-1` (`internal/coordinator/metrics.go` HELP text and `docs/protocol.md` Section 3.7), drop-box disk limit comparison/recommendation in `docs/runbooks/backup.md`, and `tests/docs/systemd_units_test.go` + `tests/docs/runbooks_test.go`.
- Owned files: `docs/runbooks/README.md`, `docs/runbooks/coordinator.md`, `docs/runbooks/metrics.md`, `docs/runbooks/two-place-network.md`, `docs/runbooks/backup.md`, `deployments/systemd/minicloud-coordinator.service`, `deployments/systemd/minicloud-worker-local.service`, `internal/coordinator/metrics.go`, `docs/protocol.md`, `tests/docs/systemd_units_test.go`, `tests/docs/runbooks_test.go`, `docs/adr/0028-operations-backup-metrics.md` (Section 15/20.3 key-permission amendment), `docs/agents/TASKS.md` (END), `reports/gemini/V3-5d.md`.
- Fix round 2 (`V3-5d-fix2`): E1 (`ca.key`/`server.key` `minicloud:minicloud 0400`, ADR-0028 Section 20.3 amended), E2 (`ca issue-server` via `systemd-run --uid=minicloud` into `0700` work dir with `/usr/bin/env` path overrides, chained with `&&`), E3 (defer `rm -f` of `ca.key`/`server.crt`/`server.key` until after `/readyz` + `sudo cmp -s`), E4–E7 (`coordinator.env` stale note, `mc.env` sourcing and `127.0.0.1` URL, `openssl x509 -ext subjectAltName` check before Section 4, `admin bootstrap` first-install-only), E8 (`worker-distrust.md` linked in `docs/runbooks/README.md`), plus `TestRunbooksKeyFilesHaveNoGroupOrOtherBits` in `tests/docs/runbooks_test.go`.

### V3-5h2 — Ordered coordinator URLs in the worker and `mc` (ADR-0028 Section 18.2 RA-6, slice V3-5h part 2)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-5h2`, from `origin/main` (`b73ae20`). Status: built, awaiting audit.
- Goal: `MINICLOUD_COORDINATOR_URL` (and `mc submit --coordinator-url`) takes an ordered list of `https` URLs; one shared transport (`internal/pki/failover.go`) sends each request to the URL that last worked and moves on only before any request byte was sent; per-attempt connection limit 3 s [Proposed]; the V3-5j kill switch applies to every URL tried. V3-5h1 (RA-1, runbooks) is Gemini's.
- Owned files: `internal/pki/failover.go`, `internal/pki/failover_test.go`, `internal/pki/pki.go`, `internal/pki/node.go`, `internal/pki/export_test.go`, `internal/config/config.go` (worker settings only), `internal/config/coordinator_urls_config_test.go`, `internal/worker/client.go`, `internal/worker/container.go`, `internal/worker/enroll.go`, `internal/worker/node.go`, `internal/worker/resource_check.go`, `internal/worker/failover_test.go`, `cmd/mc/main.go`, `cmd/mc/admin.go`, `cmd/mc/failover_test.go`, `tests/faultinject/url_failover_test.go`, `tests/security-tests.list` (one line), `docs/configuration.md` (one part, "Several coordinator URLs"), `docs/adr/0025-authentication-and-transport-security.md` (Section 3.5, AM-13 RA-6 part), `docs/agents/TASKS.md` (END), `reports/claude/V3-5h2.md`.
- Fix round 1 (V3-5h2-fix1): K1 fixed (a second `GotConn` from net/http's own retry no longer closes the fresh connection), K2 confirmed and fixed (no `Close` on `GotConn` at all; a `GotConn` after the limit counts as sent, so a shared HTTP/2 connection is never cut and the request is never sent to a second URL), 3 s limit Decided, CONNECT proxy executed, `mcbench` refuses a list. Owned files added: `internal/pki/failover_fix1_test.go`, `cmd/mcbench/guard.go`, `cmd/mcbench/mcbench_test.go`, `docs/adr/0028-operations-backup-metrics.md` (Sections 17 and 18.1). Status: fix round 1 done, awaiting audit.

### V3-5h1 — Several listen addresses (RA-1), remote-access runbook (RA-2, RA-4, RA-5), and doc fixes
- Builder: Gemini (`gemini`). Auditor: Claude Code. Branch: `agent/gemini/V3-5h1`, from `origin/main` (`b73ae20`). Status: done, awaiting audit.
- Goal: ADR-0028 slice V3-5h1 (split from V3-5h; V3-5h2 covers RA-6 later): `MINICLOUD_HTTP_ADDR` comma-separated list parsing/validation (`internal/config`), shared `ConnLimiter` across listeners (`internal/api/limits.go`, `flushOnce` in `internal/api/server.go`), bind-all-before-serving and shutdown across all listeners (`cmd/coordinator/main.go`), `ca init --force` check across all addresses (`cmd/coordinator/ca.go`), `docs/runbooks/remote-access.md` + `docs/runbooks/README.md`, `coordinator.md` (`sudo openssl x509` and `/var/lib/minicloud-issue` cleanup), `two-place-network.md` (`/var/lib/minicloud-issue` cleanup), `docs/configuration.md` + ADR-0025 AM-13, ADR-0028 Section 8 split and Section 14.3 router-reservation correction, end-to-end rehearsal, and mutation proofs.
- Owned files: `internal/config/config.go`, `internal/config/http_addr_test.go`, `internal/api/limits.go`, `internal/api/server.go`, `cmd/coordinator/main.go`, `cmd/coordinator/ca.go`, `cmd/coordinator/ca_test.go`, `cmd/coordinator/multi_addr_test.go`, `docs/runbooks/remote-access.md`, `docs/runbooks/README.md`, `docs/runbooks/coordinator.md`, `docs/runbooks/two-place-network.md`, `docs/configuration.md`, `docs/adr/0025-authentication-and-transport-security.md`, `docs/adr/0028-operations-backup-metrics.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5h1.md`.

### V3-5h1-audit — Audit V3-5h1 several listen addresses, shared cap and remote-access runbook
- Auditor: Claude Code (`claude`). Branch: `agent/claude/V3-5h1-audit`, from `origin/agent/gemini/V3-5h1` (`127acc4`) + `origin/main` (`b73ae20`, no-op). Status: done, verdict CHANGES REQUIRED. F1 (major: a listener failure called `Shutdown` with no limit, so one open request kept a coordinator that served nothing running) and F2 (major: the slot was taken before `Accept`, so an idle address held a slot; at `MINICLOUD_MAX_CONNS=1` with two addresses one address was locked out) are fixed on the audit branch, each with a test and mutation proofs. F3 (the 50 ms sleep in the cap test) and F5 (two runbook gaps) are fixed too. F4 (the single-address log line and bind message changed; exit codes did not) and F6 (nit: an empty port is accepted, and one address written two ways is only caught at bind) are for the builder.
- After the audit (2026-12-23): the orchestrator accepted F1 to F3 as fixed and F4 as it is; F6 moves to V3-5k. `origin/main` (V3-5b) is merged in; with the owner's approval this branch also fixes the red gate of `main` (`tests/integration/restore_drill_audit_test.go` skip message, `tests/db-integration-tests.list`).
- Owned files: `internal/api/limits.go` (F2), `cmd/coordinator/main.go` (F1), `cmd/coordinator/multi_addr_audit_test.go`, `cmd/coordinator/multi_addr_test.go` (F3), `internal/config/http_addr_audit_test.go`, `docs/runbooks/remote-access.md` (F5), `docs/agents/reviews/V3-5h1-audit.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-5h1-audit.md`.

### V3-5b-audit — Audit V3-5b restore drill, backup snapshot, restore runbook, and README index
- Builder: Claude Code (`claude`). Auditor: Gemini (`gemini`). Branch: `agent/gemini/V3-5b-audit`, from `origin/agent/claude/V3-5b` (`0d6eb6f`) + `origin/main` (`b73ae20`). Status: fix round 2 done (V3-5b-fix2).
- Owned files: `tests/integration/restore_drill_audit_test.go`, `docs/runbooks/restore.md`, `docs/runbooks/README.md`, `docs/agents/reviews/V3-5b-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5b-audit.md`.
- Fix round 2 (`V3-5b-fix2`): H1 (`scripts/backup-counts.sql` `ORDER BY line COLLATE "C"`, `LC_ALL=C sort` in `scripts/restore-drill.sh` and `docs/runbooks/restore.md` Part B3), H2 (`scripts/backup-mover.sh` cross-FS atomic staging via `.tmp-move.*` + checksum + `sync` + `mv -n`, stale temp cleanup, and `repair_broken_archive_dump` without replacing valid archived dumps), H3 (`cp --reflink=never` real copy on same FS too for `archive/` and `quarantine/`, `set_archive_meta` failing on `chmod`/`touch` errors, `check_archive_ownership` alert, and one-time `chown`/`chmod` in `docs/runbooks/backup.md`), plus tests in `tests/integration/restore_drill_audit_test.go` with 5 mutation proofs.

### V3-5k — Per-address limits at accept (RA-3)
- Builder: Claude Code (`claude`). Auditor: Gemini. Branch: `agent/claude/V3-5k`, from `agent/claude/V3-5h1-audit` (`bf780e4`). Status: done; fix round 1 done (V3-5k-fix1); awaiting audit.
- Goal: ADR-0028 slice V3-5k (Section 18.4, the two metrics of Section 5.2, AM-16): seven settings with validation and no hard-coded limits (`0` turns the connection limit or the ban off), the limits checked at accept and shared by all listen addresses, exempt addresses and loopback outside the table and the global cap, a full cap closes a connection at once; F6 of V3-5h1-audit.
- Owned files: `internal/api/connlimit.go`, `internal/api/limits.go`, `internal/api/server.go`, `internal/api/metrics.go`, `internal/api/audit.go`, `internal/api/auth.go`, `internal/api/handlers.go` (one field, two comments), `internal/config/config.go`, `cmd/coordinator/main.go`, `cmd/coordinator/ca.go`, their tests, `tests/integration/addr_limits_e2e_pg_test.go`, `tests/db-integration-tests.list`, `internal/pki/node.go` and `internal/pki/expired_client_cert_test.go` (V3-5k-fix1), `docs/configuration.md`, `docs/protocol.md`, `docs/runbooks/remote-access.md`, `docs/runbooks/coordinator.md`, `docs/adr/0025-authentication-and-transport-security.md`, `docs/adr/0028-operations-backup-metrics.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-5k.md`.
- Fix round 1 (`V3-5k-fix1`, 2026-12-23, before the audit): an expired client certificate signed by the MiniCloud CA no longer counts towards a ban (K-1, decided by the orchestrator); a full global cap counts `minicloud_address_limited_total{reason="cap"}`; `origin/main` (V3-5h1) merged in.

### V3-5h2-audit — Audit V3-5h2 ordered coordinator URLs in the worker and `mc` (RA-6)
- Builder: Claude Code (`claude`). Auditor: Gemini (`gemini`). Branch: `agent/gemini/V3-5h2-audit`, from `origin/agent/claude/V3-5h2` (`e738088`) + `origin/main` (`b73ae20`..HEAD). Status: APPROVE (after V3-5h2-fix2).
- Owned files: `internal/pki/failover_audit_test.go`, `internal/worker/failover_audit_test.go`, `tests/faultinject/url_failover_audit_test.go`, `tests/security-tests.list` (one line), `docs/agents/reviews/V3-5h2-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5h2-audit.md`, plus `internal/pki/failover.go` (V3-5h2-fix2).
- Fix round 1 (`V3-5h2-fix2`): merged `origin/main` (`2b70d66`), fixed `F-V3-5h2-audit-1` in `ParseCoordinatorURLs` (default `:443` dedup normalization including IPv6, empty-port refusal, returned URLs unchanged), added opposite/empty-port cases to `TestFailover_Audit_DefaultPortDuplicate` with mutation proof, re-ran `make gate` (`GATE PASSED`), `make test-db`, `make test-security`, and `make test-docs`.

### V3-5k-audit — Audit V3-5k per-address limits at accept (RA-3)
- Builder: Claude Code (`claude`). Auditor: Gemini (`gemini`). Branch: `agent/gemini/V3-5k-audit`, from `origin/agent/claude/V3-5k` (`6d02e0f`) + `origin/main` (`45d64bf`). Status: APPROVE.
- Owned files: `internal/api/connlimit_internal_audit_test.go`, `internal/api/connlimit_audit_test.go`, `internal/config/address_limits_audit_test.go`, `tests/integration/addr_limits_audit_test.go`, `docs/agents/reviews/V3-5k-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5k-audit.md`.

### V3-GATE-PLAN — What is missing for the V3 gate (docs only)
- Builder: Claude Code (`claude`). Reviewer: orchestrator. Branch: `agent/claude/V3-gate-plan`, from `origin/main` (`15621e4`). Status: done, awaiting review.
- Goal: one table row per V3 gate condition with its evidence and status, the amendments of ADR-0024 to ADR-0028 that are not applied, unmeasured numbers, known limits, the proposed gate run, the release preparation list, and the questions for the owner. The gate itself was not run.
- Owned files: `docs/security/v3-gate.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-gate-plan.md`.
- For the next V3-5k fix round (accepted, not done here): narrow the `docs/runbooks/remote-access.md` sentence about `ca init --force`, and add a [Proposed] TASKS item for a cap on exempt connections.

### V3-GATE-DOCS — Documents tell the truth for V3 (docs only, B5, G-35)
- Builder: Gemini (`gemini`). Reviewer: orchestrator. Branch: `agent/gemini/V3-gate-docs`, from `agent/gemini/V3-5k-audit` (`0fa2730`). Status: done, awaiting review.
- Goal: apply `docs/security/v3-gate.md` Section 3 amendments (except AM-15, AM-8, AM-16) and Section 4 fixes (ADR-0025 5.3 & 8, `remote-worker.md` Step 17+), add missing known limits to `coordinator.md` and `backup.md`, update `README.md` (except "From a clean checkout" and release badge), update `OPEN_DECISIONS.md` (OD-06, OD-13, cross-ref), audit V1 test-plan rows and outdated claims across `docs/`, and update `v3-gate.md` statuses.
- Owned files: `AGENTS.md` (section 2 SEC-004 line only), `README.md`, `docs/architecture.md`, `docs/protocol.md`, `docs/schema.md`, `docs/roadmap.md`, `docs/fault-injection-plan.md`, `docs/adr/0015-retry-policy-and-failure-classification.md`, `docs/adr/0022-node-capability-model.md`, `docs/adr/0023-resource-aware-placement.md`, `docs/adr/0025-authentication-and-transport-security.md`, `docs/adr/0027-multi-machine.md`, `docs/post-v1/OPEN_DECISIONS.md`, `docs/post-v1/ROADMAP.md`, `docs/runbooks/backup.md`, `docs/runbooks/coordinator.md`, `docs/runbooks/remote-worker.md`, `docs/security/field-limits.md`, `docs/security/test-plan.md`, `docs/security/threat-model.md`, `docs/security/v3-gate.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-gate-docs.md`.

### V3-GATE-G1 — Close three gate blockers (B2, B3, B4)
- Builder: Claude Code (`claude`). Auditor: Gemini (`gemini`). Branch: `agent/claude/V3-gate-g1`, from `origin/main` (`8970e7e`), merged with `c55d04d`. Status: done: PR #192, merge commit 541286e.
- Goal: A. `docs/runbooks/coordinator-compromised.md` (ADR-0028 Section 20.4) with one SQL file that revokes every credential, tests, mutation proofs and a rehearsal with real binaries. B. `make test-compat COMPAT_TAG=v1.4.0` on schema 17, default tag updated. C. README "From a clean checkout" run word for word, fixed, and run again. The ten owner answers are in `docs/security/v3-gate.md` Section 8.
- Owned files: `docs/runbooks/coordinator-compromised.md`, `scripts/revoke-all-credentials.sql`, `internal/storage/postgres/revoke_all_sql_test.go`, `docs/runs/2026-12-23-v3-gate-g1.md`, `README.md` ("Quick start", "From a clean checkout"), `Makefile` (`COMPAT_TAG`, `db-up` message), `scripts/test-compat.sh` (comment), `docs/release/RELEASE_CHECKLIST.md`, `docs/security/v3-gate.md`, `docs/security/threat-model.md` (one row), `docs/adr/0028-operations-backup-metrics.md` (build record), one link each in `docs/runbooks/README.md`, `docs/runbooks/restore.md`, `docs/runbooks/worker-distrust.md`, `docs/agents/TASKS.md` (END), `reports/claude/V3-gate-g1.md`.
- Fix round 1 (V3-GATE-G1-fix1, 2026-12-23): merged the audit branch (`45f9bd5`); the SQL locks with `ACCESS EXCLUSIVE`, with deterministic tests for renewal, enrollment, token creation and bootstrap, late requests and a deadlock (F-V3-gate-g1-audit-1); question labels in `docs/security/v3-gate.md` replaced by the answers (F-V3-gate-g1-audit-2).
- Whoever adds a migration must review `scripts/revoke-all-credentials.sql` for new credentials and raise its version; `TestRevokeAllSQL_MatchesSchema` fails until then.

### V3-GATE-G1-audit — Independent audit of V3-GATE-G1
- Builder: Claude Code (`claude`). Auditor: Gemini (`gemini`). Branch: `agent/gemini/V3-gate-g1-audit`, from `agent/claude/V3-gate-g1` (`74e9196`). Status: done: merged into V3-GATE-G1 (`45f9bd5`), PR #192, merge commit 541286e.
- Goal: Fix O1 (check GitHub and verify untagged/unsigned release commit before cloning) and O2 (remove Zorin's SSH key from Mint's `~/.ssh/authorized_keys` in Step 1) in `docs/runbooks/coordinator-compromised.md`; independently audit `scripts/revoke-all-credentials.sql` and all 16 migrations, concurrent races, expired rows, and `psql` without `ON_ERROR_STOP`; kill 6+ new mutants; audit runbook commands/flags/units/anchors; run README "From a clean checkout" in a new clone with an isolated second instance; run `make test-compat COMPAT_TAG=v1.4.0` and verify `v1.4.0` ignores `MINICLOUD_AUTH_MODE`; audit `docs/security/v3-gate.md`.
- Owned files: `docs/runbooks/coordinator-compromised.md` (O1, O2 text fixes), `internal/storage/postgres/zz_audit_v3_gate_g1_test.go`, `docs/agents/reviews/V3-gate-g1-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-gate-g1-audit.md`.

### V3-RELEASE-DOCS — Prepare v1.5.0 (docs and version string only)
- Builder: Claude Code (`claude`). Auditor: Gemini (`gemini`). Branch: `agent/claude/V3-release-docs`, from `agent/claude/V3-gate-g1` (`74e9196`). Status: done: PR #193, merge commit 0165f8a; released as v1.5.0 (tag on 0165f8a, 2026-12-24).
- Goal: `docs/security/v3-gate.md` Section 7: release notes for a v1.4.0 user, `CHANGELOG.md` `[1.5.0]`, `internal/version` at `v1.5.0`, release checklist, state documents. No tag, no release, no behaviour change. The V3 gate (B6) and the laptop upgrade are not part of it and have not been done.
- Owned files: `docs/release/v1.5.0-notes.md`, `docs/release/RELEASE_CHECKLIST.md`, `CHANGELOG.md`, `internal/version/version.go`, `Makefile` (version fallback), `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `README.md` (Status), `AGENTS.md` (ADR range), `docs/agents/TASKS.md`, `reports/claude/V3-release-docs.md`.

### V3-RELEASE-DOCS-audit — Audit v1.5.0 release docs and apply R1–R3
- Builder/Auditor: Gemini (`gemini`). Branch: `agent/gemini/V3-release-docs-audit`, from `agent/claude/V3-release-docs` (`6099488`). Status: done: PR #193, merge commit 0165f8a; released as v1.5.0 (tag on 0165f8a, 2026-12-24) (Verdict: APPROVE WITH FIXES APPLIED).
- Goal: Apply R1 (`docs/release/v1.5.0-notes.md` open test-plan items), R2 (`docs/runbooks/coordinator.md` Section 6 stop-before-migrate order), and R3 (`docs/schema.md` correcting note for `000013`, `000016`, `000017`); verify every Behaviour changes row and constant against `v1.4.0`..`HEAD`, run live Upgrade + Turn authentication on on loopback (`minicloud_gemini_test`), verify CHANGELOG PRs/commits and `TASKS.md` sorted diff, and verify `RELEASE_CHECKLIST.md`.
- Owned files: `docs/release/v1.5.0-notes.md`, `docs/runbooks/coordinator.md`, `docs/schema.md`, `docs/agents/TASKS.md`, `docs/agents/reviews/V3-release-docs-audit.md`, `reports/gemini/V3-release-docs-audit.md`.

### V3-GATE-RUN — V3 gate run on `0165f8a`
- Builders: Claude Code (`claude`, steps 1 to 9 on `agent/claude/V3-gate-run`), owner (steps 10 to 12 on 2026-12-24). Recorded by Gemini (`gemini`) in `POST-RELEASE-1.5.0`. Status: done (all 12 steps passed on `0165f8a`).
- Record: `docs/runs/2026-12-24-v3-gate-run.md`.

### POST-RELEASE-1.5.0 — Record the published `v1.5.0` release (docs only)
- Builder: Gemini (`gemini`). Branch: `agent/gemini/post-release-1.5.0`, from `origin/agent/claude/V3-gate-run` (`e4a89f9`). Status: done, ready to merge.
- Goal: Verify published `v1.5.0` release/tag/tarball checksum, fill steps 10 to 12 in `docs/runs/2026-12-24-v3-gate-run.md`, close B6 and update `docs/security/v3-gate.md`, complete Checklist Step 6 (`PROJECT_STATE.md`, `README.md`, `roadmap.md`), set release date 2026-12-24 in `CHANGELOG.md` and `docs/release/v1.5.0-notes.md`, update `worker-distrust.md`, `remote-worker.md`, and `coordinator.md`, and mark V3 tasks done in `TASKS.md`. Did not touch `docs/post-v1/` or new V4 ADR files.
- Owned files: `docs/runs/2026-12-24-v3-gate-run.md`, `docs/security/v3-gate.md`, `docs/PROJECT_STATE.md`, `README.md`, `docs/roadmap.md`, `CHANGELOG.md`, `docs/release/v1.5.0-notes.md`, `docs/runbooks/worker-distrust.md`, `docs/runbooks/remote-worker.md`, `docs/runbooks/coordinator.md`, `docs/agents/TASKS.md`, `reports/gemini/post-release-1.5.0.md`.

## Not started, not approved

- [Owner-approved 2026-12-03, next] V2-3a: migration 000009 (ADR-0023 §9, §15 slice 1).
- [Done by FLAKY-4, merge commit 2411342; see Done table] `TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart` (`tests/integration/postgres_wiring_test.go`): was intermittent (51 attempts for 50 jobs, 32.7 s instead of about 3 s, seen once in `make test-db` during C4 part 1, finding F-1 in `reports/claude/C4-PART1.md`); fixed to assert at-least-once guarantees per job (the extra attempt was a correct lease expiry after a claim lost to SIGKILL).
- [Owner-approved 2026-12-03, queued, not started] C4 part 2 (V2-2b): run the `make bench-db` matrix on an idle machine and record the results in `docs/benchmarks/`; the hold-time option for part 2 ((a), (b) or (c), `reports/claude/C4-PART1.md`) is the owner's decision. Gemini audits the results.
- [Taken by NODE-HARDEN] V2-1d audit follow-ups F-AUDIT-1 (four surviving mutants) and F-AUDIT-2 (`telT` not stopped in `apply()` on re-attach), citing `reports/gemini/V2-1d-audit.md`.
- [Fixed by FLAKY-3, merge commit `b97c07c`] `TestLocalCore_MultiProcessIntegration` (`tests/integration/local_core_test.go`, test-only) ran under `fifo_pull`, which does not promise spreading work; it now waits until both workers have polled and starts the queue with two 1 s sleep jobs (22/50 failures under CPU load before fix, 0/50 after).
- [Proposed, candidates for FLAKY-5] `TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal` (`internal/worker/zz_audit_v23d2b_test.go`, seen in DOC-SYNC-17), `TestWorker_Check_CheckMu_Barrier` (`internal/worker/resource_check_fix2_test.go:142`, seen in DOC-SYNC-18), and `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` (`tests/integration/worker_lease_e2e_test.go:237`); investigated in `FLAKY-5-investigate` (`reports/gemini/FLAKY-5-investigate.md`).
- [Proposed] `TestCoordinator_AssignmentLoop_SubmitBurstAddsOneRound` (`internal/coordinator/assignment_fix1_test.go:157`) uses a 200 ms sleep as a negative check; replace it with a deterministic wait if it ever fails.
- [Taken by NODE-HARDEN] Unicode format characters (for example U+202E, U+200B) are accepted in node display_name (allowed by ADR-0022 section 9); mc text output and logs escape them, mc JSON output and the API return them raw. Decide when mc nodes or V3 is designed. Source: reports/gemini/V2-1e-audit.md.

### V1.0.x maintenance candidates added by V2-0 (not started)
- O1 (ADR-0019 Section 7, inferred, not tested): `coordinator.WorkAssignment.Payload` is a `json.RawMessage` that keeps the HTML-escaped bytes the coordinator sends, so a legal payload with many `<`, `>` or `&` characters may reach the worker longer than 64 KiB and be rejected by `executor.Registry.Execute` before decoding. Needs a reproduction test first (break before fix).
- `TestLogSafe_AssignmentPassRefreshFailed_LogsClassOnly` (coordinator, pre-existing flake seen in `make test-db` during V2-0): its leak list contains "6543", which can match a log timestamp (for example `02:31:39.463654363`). Fix: use a sentinel that cannot appear in a timestamp.
- `TestConcurrency_RenewalPanicTreatsLeaseAsLost` (worker, pre-existing flake seen in V2-0b unset runs and once on main 26b440a under parallel load; evidence `docs/agents/handoffs/V2-0b-evidence/preexisting-flake-main.txt`): times out waiting for j1's renewal; inferred cause: `BlockUntil(1, ...)` can match another fake-clock timer.
- [Proposed] Candidate from V2-0b fix round 1 (ADR-0020 Section 2.3 amendment): map the refused fallback claim (`ErrWorkerNoCapacity`, now 503 `NO_WORKERS_AVAILABLE`) to 204 in a later patch, so the worker idles 200 ms instead of backing off up to `MaxPollBackoff` (3 s).
- [Proposed] Candidate from V2-0b (ADR-0020 Q8, not a slice): trigger an assignment pass when a full worker frees a slot, to cut the per-wave `round_robin` overhead measured in `docs/agents/handoffs/V2-0b.md`.
- F-V1x02-1 (V1x-02 audit, comment only): the `MaxPollResponseBytes` comment in `internal/worker/client.go` is stale after SEC-067 (poll payloads are no longer HTML-escaped, so the escaping headroom it describes no longer applies); update the comment.

### Follow-up candidates from V2-2 audit and ARCH-REVIEW-1 (not started)
- [Proposed] Refuse a second coordinator on the same database: currently no leader lock or startup guard exists in `cmd/coordinator/main.go:120-194` (only `pool.Ping` at line 163 and schema version check at line 176) or `internal/storage/postgres` (advisory locks are used only for migrations in `internal/storage/postgres/migrator.go:153` and round-robin pass serialization in `internal/storage/postgres/assignment.go:134`). A second coordinator connecting to the same database runs conflicting background sweeper/reaper loops and diverges memory state (SEC-028). Candidate: take a PostgreSQL advisory lock at coordinator startup (e.g. `pg_try_advisory_lock` on a dedicated connection) so a second coordinator exits immediately. Source: ARCH-REVIEW-1 weakness 3, SEC-028 (HA/fencing deferred unless an explicit HA requirement is introduced, 2026-12-01).
- [Proposed] At-least-once contract: author a short document for task authors clarifying that a job may run twice following a partition or crash, late results are rejected, but external side effects executed by workers are not undone (at-least-once execution semantics under retries). Source: ARCH-REVIEW-1 scenarios 3 and 9, ADR-0014.
- [Proposed] V4 design line: design a validation step before an attempt is accepted as successful; currently success is decided solely by exit code and error field (`domain.IsFailedOutcome` in `internal/domain/failure.go:7`). Source: ARCH-REVIEW-1 scenario 10.
- [Proposed, measurement approved in principle 2026-12-01] C4 (V2-2b): Measurement only, no production behaviour change: per operation (submit, empty poll, poll with work, commit, cancel, register) queries per operation, transaction duration, pool acquire wait, and for the coordinator service mutex (SEC-036) three separately labelled quantities: **measured wait time** (time from requesting the lock to acquiring it), **measured hold time** (time from acquiring to releasing it), and **derived estimates** (for example, latency at concurrency 1), never presented as measurements. Acquisition and release are instrumented separately if practical. If that needs a build-tagged hook inside a production package, the hook needs its own owner approval first. Every run checks the job and attempt invariants. Part 1 done (merge commit `36e0c84`, Done table); part 2 queued (Not started list above). C5: Narrow the service mutex only if C4 measures material contention and correctness-preserving concurrency tests exist for each invariant the mutex protects. [Conditional] Not started. (The V2-2 results in `docs/benchmarks/` are the first measurement; SEC-036 and SEC-037 are Informational. Source: ARCH-REVIEW-1, SEC-036, SEC-037.)
- [Proposed] A worker whose node certificate has expired should say so clearly and slow down its retries. Today it polls again every few seconds forever, because the TLS handshake refuses it and it never gets the 401 that stops a revoked worker. Source: V3-5k K-1, `reports/claude/V3-5k.md`.
- [Proposed] Cap for exempt connections (`MINICLOUD_LIMIT_EXEMPT_ADDRESSES` and loopback): a runaway local program or a proxy on the coordinator machine can use up file descriptors. Source: V3-5k-audit.

## Follow-ups

- **F-4c-a-A1 (Makefile `test-db` false-green risk; Resolved in P4-T1, PR #26, merge commit 9fbbbcf)**: Resolved by adding a `-list` pattern check to `Makefile` `test-db` target.
- **F-4c-a-A2 (`startBackground` top-level invocation test)**: The top-level invocation of `startBackground` in `cmd/coordinator/main.go` `main()` is not exercised by automated tests. Fix: add a smoke test in `cmd/coordinator/main_test.go` that briefly boots the binary with `MINICLOUD_STORAGE_DRIVER=memory` and verifies background loops start and shut down cleanly.
- **Review records citation checker scoping (Resolved in P4-T2, PR #27, merge commit 1e20143)**: Citation checker Rule A link check was scoped to live documents in P4-T2, allowing historical review records to be treated as immutable. Review records for P0-03 round 2 and round 3 (`P0-03-round2.md`, `P0-03-round2-evidence.txt`, `P0-03-round3.md`, `P0-03-round3-evidence.txt`) were imported byte-identical in P4-05.
- **F-4e-18 (CLI ANSI terminal escape sequence sanitization; Resolved in P4-07, PR #32, SEC-048 Confirmed, Fixed; status corrected by PV-01)**: CLI `cmd/mc` does not strip or sanitize ANSI escape sequences from task outputs or error strings before printing to stdout/stderr. Risk: untrusted tasks could emit terminal escape sequences (cursor relocation, clear screen, OSC title setting) when output is viewed in an interactive terminal. Fix: implement terminal sanitization in `cmd/mc` to escape or strip non-printable/control sequences.
- **F-4e-17 (Rate limiting and connection bounding on unauthenticated endpoints; OPEN)**: All HTTP endpoints currently lack application-level rate limiting or connection bounding. Risk: an aggressive client or network flooder could starve connection pool or saturate coordinator memory. Mitigated in V1 by default localhost binding (`127.0.0.1:8080`) under SEC-004 accepted risk. Planned for V2/V3 hardening.
- **`make test-security` shared database detection (Resolved in P4-12)**: `make test-security` prints a 5-line explanatory error refusing execution (exit 2) when run against the shared database (`minicloud_test`) or when unset. Override with `ALLOW_SHARED_DB=1` to run against the shared database.
- **Per-worktree test database note**: `make test-security` must be run from a worktree configured with its own `minicloud_<agent>_test` database (e.g. `minicloud_gemini_test` or `minicloud_claude_test`). `make test-db` is the appropriate suite for the shared database.
- **Next Slices (Post-Phase 4)**: Phase 4 core is complete. Next milestone is the Post-Phase 4 Assignment-Based Round-Robin Slice (Candidate A pre-assignment with bounded accept window) required before V1 release tagging.
- **Post-V1 (PV-01)**: V1 is released (`v1.0.0` on 166c719). The next work is V2-0 (worker concurrency semantics), then V2-1 (node and capability model, migration 000007 since V2-0b took 000006); sequence in `docs/roadmap.md` and `docs/post-v1/ROADMAP.md`.

### V3-5-run-records — Owner-run records (V3-5g Kolkata, V3-5f restore drill) and runbook corrections
- Builder: Gemini (`gemini`). Branch: `agent/gemini/V3-5-run-records`, from `origin/main` (`2b70d66`). Status: done.
- Goal: Record the owner's 2026-12-23 runs (`docs/runs/2026-12-23-two-places.md`, `docs/runs/2026-12-23-restore-drill.md`), replace `[Not run: V3-5g]` / `[Not run: V3-5f]` only for executed steps (keeping Durgapur, Tailscale-route job, and restore Parts B–D), apply the 7 real-run corrections to `metrics.md`, `audit-pull.md`, `backup.md`, `coordinator.md`, and `restore.md`, and add dated build-record lines to ADR-0028.
- Owned files: `docs/runs/2026-12-23-two-places.md`, `docs/runs/2026-12-23-restore-drill.md`, `docs/runbooks/two-place-network.md`, `docs/runbooks/metrics.md`, `docs/runbooks/audit-pull.md`, `docs/runbooks/backup.md`, `docs/runbooks/coordinator.md`, `docs/runbooks/restore.md`, `docs/adr/0028-operations-backup-metrics.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V3-5-run-records.md`.

### V4-S1-commands — Short `mc` commands, settings file and `GET /v1/jobs`
- Builder: Claude Code (`claude`). Branch: `agent/claude/V4-S1-commands`, from `origin/main` (`86356df`). Status: built, audited (Gemini, APPROVE), fix round 1 done. Not merged.
- Goal: the table "Old to new" of the V4-0 design with corrections C1 to C6, the settings file and `GET /v1/jobs`. Nothing from "New in V4". Migration `000018` (two indexes on `jobs`) approved by the owner on 2026-12-24 after the one-million-job query plan.
- Owned files: `cmd/mc/`, `internal/api/joblist.go`, `internal/storage/joblist.go`, `internal/storage/postgres/migrations/000018_jobs_owner_list_index.sql`, `tests/integration/mc_short_pg_test.go`, `docs/protocol.md` Section 3.8, `docs/configuration.md` (CLI), `docs/schema.md` Section 17, `reports/claude/V4-S1-commands.md`.
- Open: the manual gate row (a person who never used MiniCloud does five tasks with only `mc help`) needs a human.

### RISK-REGISTER-1 — Risk register, small gap closures, IPv6/attempt-isolation/fuzz tests, owner session checklist
- Builder: Gemini (`gemini`). Branch: `agent/gemini/risk-register-1`, from `origin/main` (`86356df`). Status: done.
- Goal: Answer the 2026-12-24 outside risk review (`R-01` to `R-24`) and owner's second list (`R-25` to `R-32`) in `docs/security/risk-register.md`; close R-04 and R-17 in docs; run R-11 large restore drill (100k jobs, count check + tampered failure) and R-23 100k `audit_events` sizing in `minicloud_gemini_test`; record owner's second drill in `docs/runs/2026-12-24-restore-drill.md`; inspect R-15 and name missing test for Claude; add R-22 IPv6 tests, killed-attempt isolation Docker test, and 5 Go fuzz targets (2m each, 0 crashes); write `docs/runbooks/owner-session.md`.
- Owned files: `docs/security/risk-register.md`, `docs/runs/2026-12-24-restore-drill.md`, `docs/runbooks/owner-session.md`, `docs/runbooks/README.md`, `docs/runbooks/mcworker-rootless-docker.md`, `docs/security/threat-model.md`, `docs/release/v1.5.0-notes.md`, `docs/protocol.md`, `README.md`, `internal/config/ipv6_test.go`, `cmd/coordinator/ipv6_test.go`, `internal/executor/container/isolation_attempt_docker_test.go`, `internal/api/fuzz_test.go`, `internal/executor/container/fuzz_test.go`, `internal/config/fuzz_test.go`, `internal/pki/fuzz_test.go`, `docs/agents/TASKS.md` (END), `reports/gemini/risk-register-1.md`.

### R15-CAPACITY — Real-Docker memory capacity e2e test (closes R-15) and owner-session.md ownership fix
- Builder: Gemini (`gemini`). Branch: `agent/gemini/R15-capacity`, from `origin/main` (`fea111f`). Status: done.
- Goal: Add `TestDocker_E2E_MemoryCapacity` (`cmd/worker/capacity_docker_test.go`, `Limited` K=2 with `ContainerOverheadMB=48` and `Control` with ample memory, 5 slots, N=5 `sleep 5` `128 MiB` jobs, real worker process, auth on, mTLS, rootless `mcworker`, deterministic `capRepo` telemetry), prove 5/5 consecutive passes and mutation failure (`domain.Admit` ignores demand -> `maxRunning=3`); fix restored file owners/modes and coordinator stop/start in `docs/runbooks/owner-session.md` Section 2; close R-15 in `docs/security/risk-register.md`. Test files and documents only.
- Owned files: `cmd/worker/capacity_docker_test.go`, `cmd/worker/e2e_docker_test.go` (expose `svc`, `slots`, `newE2EEnvWithRepo`), `docs/runbooks/owner-session.md`, `docs/security/risk-register.md`, `docs/agents/TASKS.md` (END), `reports/gemini/R15-capacity.md`.

### V4-S1-audit — Audit short `mc` commands, settings file, `GET /v1/jobs`, and migration `000018`
- Auditor: Gemini (`gemini`). Branch: `agent/gemini/V4-S1-audit`, from `agent/claude/V4-S1-commands` (`d2783c9`) with `origin/main` (`3cf2539`) merged. Status: done. Verdict: APPROVE (0 blocker, 0 major, 4 minor, 4 info).
- Scope: Re-ran all 6 suites (`make gate`, `make test-db`, `make test-security`, `make test-docker`, `make test-compat COMPAT_TAG=v1.5.0`, `make test-mixed-fleet`), 15 independent mutants (3 survived initially and were killed by added audit tests), foreign/pagination/`mc`/settings/100k-dispatch-plan attacks, live `mc run container` on `mcworker`, and orchestrator points O1–O7. Fixed O1/O2 runbooks and O7 test race.
- Files: `internal/api/joblist_audit_test.go`, `cmd/mc/short_audit_test.go`, `internal/api/connlimit_audit_test.go`, `docs/runbooks/coordinator-compromised.md`, `docs/runbooks/coordinator.md`, `docs/runbooks/restore.md`, `docs/agents/reviews/V4-S1-audit.md`, `docs/agents/TASKS.md` (END), `reports/gemini/V4-S1-audit.md`.

### LOAD-1 — How many workers can one coordinator serve (R-16)
- Builder: Claude Code (`claude`). Branch: `agent/claude/LOAD-1`, from `origin/main` (`4a60af6`). Status: done, waits for the audit. Measured on 2026-12-24 at `a002641`, results in `docs/benchmarks/README.md` (load results).
- Goal: a scenario `load` in `cmd/mcbench` (real worker agents against a real coordinator process and PostgreSQL), then the measurement of M1 to M5 for 2 to 1,000 workers. No product code, no migration, no new dependency, no target size.
- Owned files: `cmd/mcbench/load*.go`, `cmd/mcbench/lockstat_overlay.txt`, `cmd/mcbench/main.go`, `docs/benchmarks/`, `docs/security/risk-register.md` (R-16), `docs/agents/TASKS.md` (END), `reports/claude/LOAD-1.md`.
