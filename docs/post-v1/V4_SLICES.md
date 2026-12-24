# V4 slices

Status: **[Proposed]**, designed, not executed (V4-0-DESIGN, 2026-12-24). It refines the V4 rows of [`ROADMAP.md`](ROADMAP.md). Nothing starts before the owner has answered [`V4_QUESTIONS.md`](V4_QUESTIONS.md) and accepted the ADR a slice needs. No time estimates.

## 1. The slices

Size: S = one package, M = several packages, L = several packages and a migration or a new trust boundary.

| Slice | What | Needs | Size | Design |
|---|---|---|---|---|
| **S1 commands** | short `mc` commands for what exists, settings file, `GET /v1/jobs` | nothing | M | [`V4_MC_COMMANDS.md`](V4_MC_COMMANDS.md) |
| **S2 load** | the measurement; no change to production code | OD-29 | M | [`V4_LOAD_PLAN.md`](V4_LOAD_PLAN.md) |
| **S3 one coordinator** | a second coordinator on the same database does not start | nothing | S | ADR-0032 Section 5, case 1 |
| **S4 workflow tables** | migration, states, storage in memory and PostgreSQL | ADR-0029 | L | ADR-0029 Sections 2, 3 |
| **S5 files** | artifact folder, upload and download, cleanup, limits | S4 | L | ADR-0029 Sections 6, 8 |
| **S6 running** | workflow pass, cancel, retry, plan checks, `mc run plan.json` | S4 | L | ADR-0029 Section 4, ADR-0031 Sections 2, 3 |
| **S7 workspaces** | snapshot, unpack, patch, join, `mc apply`; container steps get input files | S5, S6 | L | ADR-0029 Sections 5, 7 |
| **S8 AI task** | `ai_cli` with a fake tool: account, walls, limits, stop | ADR-0030, OD-67 | L | ADR-0030 Section 3 |
| **S9 first tool** | Claude Code adapter, readiness, `read` profile | S7, S8, OD-04 | M | ADR-0030 Sections 2, 4 |
| **S10 changes** | `write` profile, `mc review`, `approve`, `reject` | S9, OD-14 | L | ADR-0030 Section 5 |
| **S11 planner** | `mc plan`, online model | S6, OD-02, OD-03 | M | ADR-0031 |
| **S12 emergency** | signed notice, `mc emergency` | ADR-0032, OD-70 | M | ADR-0032 Part B |
| **S13 term** | term in every answer, worker refuses a lower one, partner check, start without CA key | S3, OD-69 | L | ADR-0032 Sections 5, 7 |
| **S14 takeover** | database copy, `mc takeover`, handover, runbook, run on two machines | S13, OD-68 | L | ADR-0032 Sections 4, 6 |
| **S15 waiting** | long polling | S2 says so | M | load plan, choice C |
| **S16 gate** | demo on two machines, security gate, release documents | all that are built | M | Section 4 |

**What today's roadmap has and this does not:** `node_tools` as a table (V4-3; display only, ADR-0030 Section 4), and the Go SDK and the chat window (V4-5). The owner's list of 2026-12-23 does not name them and says that nothing else is added. Question 11 asks.

## 2. What can run at the same time

Two builders, Claude and Gemini. Each pair shares no package, except the files named.

| Round | One builder | The other | Shared files |
|---|---|---|---|
| 1 | S4 workflow tables | S1 commands | `docs/protocol.md` |
| 2 | S6 running | S5 files | routes in `internal/api/server.go`: S5 first |
| 3 | S7 workspaces | S8 AI task | none |
| 4 | S9 first tool | S12 emergency | worker start-up in `cmd/worker/main.go` |
| 5 | S10 changes | S3, then S13 term | `docs/schema.md` |
| 6 | S11 planner | S14 takeover | none |
| 7 | S15 if needed | audit of what is left | |
| 8 | S16 gate | S16 audit | |

- **S2 (load) needs a quiet machine,** so it runs alone, best between rounds 1 and 2.
- The builder of a slice never audits it.
- **Migrations:** S4 and S13 each add one. The number is given at the start of the slice by the orchestrator, first come first served from `000018`. Each one also reviews `scripts/revoke-all-credentials.sql`.
- S12 is independent of everything and can move forward if the owner wants the safety part first.

## 3. The smallest useful V4

**S1, S4, S5, S6, S7, S8, S9, S10, and the gate for them.** With that a person can write a plan by hand, let Claude Code change a copy of the project, run the tests in a container, look at the change, say yes and get it on a new branch.

A first stop is already useful after **S6**: several normal jobs in an order, without any AI.

**The owner has decided that planner, emergency key and backup coordinator belong to V4.** So this is an order, not a proposal to drop them. If something has to go, cut in this order:

1. S15 long polling, if the measurement does not ask for it (then it is not cut, it is not needed).
2. The local model in S11 (the online one and hand-written plans stay).
3. The handover mode in S14 (only the emergency takeover stays; planned repairs then use backup and restore).
4. S14 itself, keeping S3 and S13: then there is no second machine, but nobody can start two leaders by mistake. **Needs the owner's decision.**
5. S11 planner: plans by hand. **Needs the owner's decision.**

Not to be cut: the walls in S8, the approval in S10, the threat tests in Section 4.

## 4. Gate rows

One row per slice, in a V4 gate document made in S16. "Shown by" means a recorded run with real output on the commit to be released.

| Slice | The gate asks | Shown by |
|---|---|---|
| S1 | Old commands unchanged; a new user can do five tasks | tests of the command table; one recorded try |
| S2 | Numbers exist and the rule was applied as written | benchmark report |
| S3 | A second coordinator refuses to start; the first goes on | test with two processes |
| S4 | Upgrade from schema 17 with existing jobs; an old worker still works | migration test |
| S5 | A late attempt gets no file in; cleanup deletes nothing that is used; limits hold | race and limit tests |
| S6 | No step starts twice, also with a killed coordinator; every bad plan is refused | fault test, table of bad plans |
| S7 | No way out of the workspace; a conflict names both steps | archive tests, conflict test |
| S8 | The tool cannot read the node key; stop ends the whole process group; killed before commit is harmless (C10) | tests with a fake tool, **as the real restricted account** |
| S9 | Not signed in means no work; no sign-in data in database, log or file | tests; **one paid run by the owner, with its cost** |
| S10 | Nothing changes without a yes to exactly this content | hash test, stale approval test |
| S11 | What is shown is what is sent; the key is nowhere else; nothing sent above the limit | tests with a fake model; one paid plan by the owner |
| S12 | Every online worker stops; a wrong or old notice does nothing | test, and one run on two machines |
| S13 | An old leader can neither save nor give orders | split tests |
| S14 | Kill machine 1, take over, run a job, bring machine 1 back: it refuses | **one recorded run on two real machines** |
| S15 | The limits of the load plan hold; old workers work | the measurement again |
| S16 | Every row of the V4 threat table in [`SECURITY.md`](SECURITY.md) has a passed test or an accepted risk | gate document |

**Tests for every slice:** `make gate`, database tests with the own test database, a race run, one mutation proof for each new rule, `make test-docs`. A skipped database suite is not a pass.

## 5. Before the first slice

1. `v1.5.0` is tagged and this branch is merged.
2. The owner's answers are written into the ADRs and [`OPEN_DECISIONS.md`](OPEN_DECISIONS.md); Gemini audits the drafts; the owner accepts them one by one. S1 and S3 need no answer.
3. One short experiment before S8: does `bubblewrap` work for a service account on both laptops? If not, ADR-0030 Section 3.1 goes back to the owner.
