# Handoff V3-1-ACCEPT
Task: V3-1-ACCEPT (record owner answers OD-30 to OD-35 in ADR-0024; design and docs only)
Branch: agent/claude/V3-1-ACCEPT (based on origin/main at ddf9688)
Work tip (last commit before this report): 287fbe8
Date: 2026-12-09

Branch / last commit: `agent/claude/V3-1-ACCEPT`, work tip `287fbe8` (this report is committed after it).

What changed (by file):
- `docs/adr/0024-docker-executor.md` (`3fc9b93`):
  - Status: **Accepted (2026-12-09)**, with an "Owner answers" list. The orchestrator design that follows from the answers is labelled [Proposed] until this task merges; at that merge the remaining [Proposed] statements become Decided, as ADR-0023 did.
  - New labels: `[Decided: owner OD-n]` and `[Unmeasured]`. The three `[Owner question OD-n]` labels (Sections 3.1, 5, 10.2) are now `[Decided: owner OD-n]`. In Section 15, each of OD-30 to OD-35 carries "Answered (owner, 2026-12-09): X"; the options are kept as the record, and the recommendations that were not taken (OD-30 A, OD-32 "A for dev slices") are marked "(not taken)".
  - OD-30 C: the coordinator does not register `container` before V3-2, in any configuration, and there is no coordinator or worker setting for it before V3-2 (`cmd/worker` never builds the task). V3-1 tests run the `container` task, self-check, reapers and stop path at worker package level under the `docker` tag. A worker-level end-to-end test that needs a coordinator uses a test-only path compiled only under that tag (an httptest fake, or an in-process coordinator with in-memory storage whose registry the test adds `container` to). The coordinator-to-container run through `POST /v1/jobs` with PostgreSQL moves to V3-2. V3-1a gets a guard test (planned) that every coordinator configuration still answers 400 unknown task type. Updated: Sections 2, 4.1, 4.2, 4.4, 11.1, 11.3, 11.4, 12, AM-5.
  - OD-31 A, OD-33 A: "operator" is now "owner"; option B and C branches removed from Sections 4.2, 5, 6.1, 14.
  - OD-32 B now: new Section 10.3 (design facts for the runbook, each marked [Unmeasured] unless it cites Section 1.2): the account, subordinate IDs, lingering, how the worker reaches the daemon (worker runs as `mcworker`, `DOCKER_HOST=unix:///run/user/<uid>/docker.sock`), cgroup v2 delegation, an AppArmor note, the image store (busybox pulled into the `mcworker` daemon), how `make test-docker` reaches the daemon (options T1, T2, T3; **pick T1**: one root-owned wrapper run as `mcworker` through a single sudoers rule, with reasons), and the owner's own `docker` group membership (not required by V3-1, out of scope). New slice **V3-1r** (Gemini writes the runbook, owner runs the sudo steps) before any V3-1 Docker test; V3-1e no longer has the runbook. Sections 1.2 and 1.3 note that every measurement was taken on the rootful daemon and that V3-1b repeats the probes the design depends on under `mcworker`. Sections 3.2, 3.3, 6.1, 6.3, 6.4, 7.1, 9, 14 and 16 are updated for rootless.
  - OD-34 A, OD-35 A: Section 7.5 rows (OOM kill PERMANENT; docker-init exec failure PERMANENT; every other 126 or 127 UNKNOWN), Section 11.3 OOM row, AM-2.
  - Self-check (Section 8.1): item 5 requires `rootless` in `docker info` `SecurityOptions`, with no setting to turn it off, so a rootful daemon or a wrong `DOCKER_HOST` fails closed. Item 4 no longer requires AppArmor. The canary (item 7) now requires exit 127 with the docker-init line instead of `AppArmorProfile == docker-default`, and only logs `AppArmorProfile`.
  - Section 7.2 step 1 now runs the joined-limits check on the worker (it was cited from Section 4.2 before but missing from the steps).
- `docs/agents/TASKS.md` (`287fbe8`): V3-1-ACCEPT row at the end of the Active table, and its entry at the end of the Active section.

Design decisions and deviations from the brief:
- I read "no production setting may enable them before V3-2" as covering the worker too: before V3-2 there is no worker environment setting for container jobs either, and V3-1b gets its worker configuration as Go values set by tests. This is stricter than the brief's text, which names only the coordinator. If the orchestrator wants a worker setting in V3-1, Sections 4.4 and 12 (V3-1b row) are the places to change.
- Canary check (Section 8.1 item 7): under rootless Docker there may be no AppArmor profile at all, so the old requirement `AppArmorProfile == docker-default` would always fail. It is replaced by the exit-127 and docker-init-line check. That exit behaviour under rootless is [Unmeasured]; V3-1b repeats the probe.

**OD-36 (new, open):** may agents run `make test-docker` without the owner's password? A: NOPASSWD sudoers rule for the T1 wrapper (agents can run Docker tests and mutation proofs; a compromised agent session gets `mcworker` rights, never root). B: password required (only the owner runs Docker tests; agents report them as designed, not executed). Recommendation: **A**.

Tests added: none (design and docs only).

Commands run + real output:
```
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.730s
```
`make gate` (exit 0), tail of the output as printed:
```
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 875 SKIP 239 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.054s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 660 database skips, each in exactly one target
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
`make test-db` was not run: the task touches no persistence.

Known gaps / TODOs:
- Every Section 10.3 fact about the `mcworker` daemon is [Unmeasured]. No Docker command, no sudo and no account change was run (as the brief requires). V3-1r measures these facts.
- The T1 wrapper is described, not written. Its argument validation and handling of stdin are V3-1r work and need a security review when they are written.
- AGENTS.md, ADR-0015, ADR-0023 and the other targets are unchanged; amendments AM-1 to AM-6 stay listed in Section 13.

Open questions for the orchestrator:
1. OD-36 (above) for the owner.
2. Confirm the stricter reading (no worker setting before V3-2 either).

Security review:
- Assumptions challenged: (1) Can a wrong `DOCKER_HOST` silently put containers on the rootful, root-equivalent daemon? It could before; now the self-check requires `rootless` with no override (Section 8.1 item 5, Section 14 row). (2) Does any option for running tests make the owner's account root-equivalent? No: T1, T2 and T3 each give it `mcworker` rights only (Section 10.3 item 7). (3) Could the test path enable container jobs in production? It compiles only under the `docker` tag, uses no database and is reachable from no binary (Section 11.1). (4) Could the canary rely on AppArmor, which may be missing under rootless? It no longer does (Section 8.1 item 7).
- Not tested: everything; this is a design change (designed, not executed).
- Findings: none new. The T1 sudoers rule is a new trust boundary (owner's account to `mcworker`), recorded as OD-36 and as a Section 14 row (inferred).

## Fix round 1

Date: 2026-12-09. One commit on `agent/claude/V3-1-ACCEPT` (ADR and this report).

What changed in `docs/adr/0024-docker-executor.md`:
- Status: owner answer **OD-36 A** (2026-12-09): a NOPASSWD `sudoers` rule for the T1 test wrapper; agents may run `make test-docker` without the owner's password. Also the **orchestrator confirmation** (2026-12-09) that V3-1 has no worker setting for container jobs; tests configure the worker in code. This settles open question 2 of the handoff (the stricter reading stands).
- Section 4.4: the "no worker setting before V3-2" sentence cites the orchestrator confirmation.
- Section 10.3 item 7: the "Pick: T1" paragraph records `[Decided: owner OD-36]`, rule is NOPASSWD.
- Section 12 (V3-1r row) and Section 14 (test wrapper row): refer to OD-36 A instead of the open question.
- Section 15: intro says OD-30 to OD-36 were answered; OD-36 carries "Answered (owner, 2026-12-09): A."; its options stay as the record.

Not changed: `docs/agents/TASKS.md` (not in this round's brief).

Commands run + real output:
```
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.697s
```
`make gate` (exit 0), tail:
```
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 875 SKIP 239 FAIL 0
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
