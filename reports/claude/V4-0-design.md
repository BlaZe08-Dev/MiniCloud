Task: V4-0-DESIGN (the V4 plan, ready for the owner's decisions)
Branch: agent/claude/V4-0-design
Work tip (last commit before this report): 44f9d56
Date: 2026-12-24

# Handoff V4-0-DESIGN

Branch / last commit: `agent/claude/V4-0-design`, from `origin/main` `0165f8a` (the commit tagged `v1.5.0`). Not merged, no pull request opened. Documents only.

**Next step: the owner answers `docs/post-v1/V4_QUESTIONS.md` (12 questions, format "1 A, 2 B, ..."). Then Gemini audits.** Slices S1 (short commands) and S3 (a second coordinator does not start) need no answer.

## What changed

- `docs/post-v1/`: 13 existing documents corrected for V3; new `V4_QUESTIONS.md`, `V4_SLICES.md`, `V4_LOAD_PLAN.md`, `V4_MC_COMMANDS.md`; V4 threat table (15 rows) at the end of `SECURITY.md`; OD-67 to OD-70 added.
- ADR drafts: 0029 workflows, workspaces, artifacts; 0030 CLI adapters and approval; 0031 built-in planner; 0032 backup coordinator and emergency key.
- `docs/agents/TASKS.md`: entry V4-0-DESIGN.

## Main proposals

1. A step is a normal job; no second lease or retry system. The job-finish path never locks a workflow row.
2. The AI works on a copy, has no command tool, and cannot change the user's folder. The user applies the approved patch on a new branch.
3. The planner runs in `mc` on the user's computer. The coordinator never has a model key. Hand-written plans use the same door and the same checks.
4. Backup coordinator: one active, one waiting, with a replicated database and a takeover by one manual command.
5. Emergency key: a stop notice signed in advance, uploaded from a phone, checked by each worker about every minute.
6. Redis is last in a list of six choices; the limits are fixed before the measurement.

## Contradictions found

| # | Contradiction | What I did |
|---|---|---|
| 1 | "MiniCloud is for everyone" against D2 "the owner's own projects only" on the host | question 2; S8 is blocked until answered |
| 2 | "Nothing outside this list is added" against the roadmap's chat window and Go SDK (V4-5) | proposed out of V4; question 11 |
| 3 | An automatic backup against "Zorin works alone" (ADR-0028 Section 19): a travelling, offline Zorin would be replaced each time | manual takeover proposed; question 3 |
| 4 | "Stops all workers at once": a worker without internet cannot learn of the notice; online ones need up to about a minute | said plainly in ADR-0032 |
| 5 | The task text says each request takes the coordinator's lock. By the code it is poll, result, cancel, register and the assignment pass; submit, heartbeat and renewal do not | stated in the load plan |
| 6 | OD-12 recommends Git worktrees; a worktree shares `.git` with the user's checkout | snapshot proposed |
| 7 | OD-17, ADR-0018 item 11 and `AGENTS.md` ("Consensus/Raft/Paxos stays deferred") against the decided backup coordinator | OD-17 updated; the other two are outside this task and listed in ADR-0032 Section 13. Raft itself stays deferred |
| 8 | ADR-0018 items 9 and 10 (four interfaces, door for an external AI agent) against the 2026-12-23 decisions | listed for the owner; ADR-0018 not edited |
| 9 | `docs/post-v1/` still said that V3 was not built, named migration `000009` as next (it is `000018`), and called remote access disabled | corrected |

Also stale but not edited: `docs/roadmap.md` (V4 and "Later" rows) and the navigation line in `CLAUDE.md`.

## Only assumed or not checked

- All sizes, times and limits marked [placeholder] are chosen, not measured.
- The load estimate (lock busy at about 130 idle workers) is calculated from a dry run on a busy machine. It is not a result.
- `bubblewrap` for a service account was not tried. If it fails, the wall between the AI tool and the worker's node key is missing. An experiment comes before S8.
- The proposed Claude Code call was not run. Its flags are in the local help text; `--restricted` does not say what it does with `CLAUDE.md`.
- Codex CLI is not installed, so it was judged from documentation only. Its exit codes and spending limits were not found. Antigravity CLI was not evaluated.
- Reading Anthropic's terms is my reading, not legal advice. Nothing was found about a person's own scripts with a subscription.
- Plan cost ($0.112, $0.056, $0.0028) is calculated from assumed 8,000 input and 4,000 output tokens. The quality of planners was not compared.
- Replication was not tried, and neither was the time for a takeover.
- Statements about V3 code are confirmed by code reading, not by new tests.

## Tests added

None (documents only). Planned tests are named in the ADR drafts and in the threat table, each marked as planned.

## Commands run

| Command | Result |
|---|---|
| `go version`, `go build ./...` (before the first edit) | go1.27.4, ok |
| `make test-docs` before the first edit | ok |
| `claude --version`, `--help`; `gemini --version`, `--help` | 2.1.358; 0.71.1 |
| `make test-docs`, last | `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs` |

`make test-docs` failed on commits before the slices and questions existed (links to files that came later in this branch); it passes at the tip. Not run: `make gate`, race, database and outage suites, because no code changed. No sign-in, no model call by a CLI, no paid run.

## Security review

- **Assumptions challenged:** that a second coordinator helps without a second database (it does not); that a read-only mode of an AI tool is enough (Gemini's headless plan mode switches to `yolo` when it leaves plan mode, and Claude Code's plan mode can still run commands, both by their documentation); that a worker may tell the leader to step down (then a bad worker could switch it off).
- **Attacks thought through, not tried:** hostile settings, hooks and Git configuration in a project; late files of a lost attempt; approval of a swapped patch; a stolen planner key; two leaders; replay and blocking of the stop notice.
- **Left open, with no full answer:** two leaders on separated networks can run a job twice; a program running as the user can approve; the AI tool shares an account with its worker; the database copy opens a new port; a committed secret reaches the AI provider.
- **Findings in existing code:** none new. SEC-028 (a second coordinator on one database is not refused) is still open; S3 proposes the guard. Evidence: confirmed by code reading.

## Sources

Read 2026-12-23 and 2026-12-24. The full list is in the source section of each ADR draft.

- Claude Code: [headless](https://code.claude.com/docs/en/headless), [permission modes](https://code.claude.com/docs/en/permission-modes) (read in part), [legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)
- Claude API: [prices](https://platform.claude.com/docs/en/about-claude/pricing), [structured outputs](https://platform.claude.com/docs/en/build-with-claude/structured-outputs/troubleshooting), [token counting](https://platform.claude.com/docs/en/build-with-claude/token-counting), [workspaces](https://platform.claude.com/docs/en/manage-claude/workspaces)
- Codex CLI: [non-interactive mode](https://learn.chatgpt.com/docs/non-interactive-mode), [sandboxing](https://learn.chatgpt.com/docs/sandboxing), [repository](https://github.com/openai/codex)
- Gemini CLI: [headless](https://geminicli.com/docs/cli/headless/), [plan mode](https://geminicli.com/docs/cli/plan-mode/), [repository](https://github.com/google-gemini/gemini-cli)
- PostgreSQL 16: [standby servers](https://www.postgresql.org/docs/16/warm-standby.html), [failover](https://www.postgresql.org/docs/16/warm-standby-failover.html), [hot standby](https://www.postgresql.org/docs/16/hot-standby.html), [NOTIFY](https://www.postgresql.org/docs/16/sql-notify.html)
- [Redis licences](https://redis.io/legal/licenses/), [Valkey](https://github.com/valkey-io/valkey), [Ollama structured outputs](https://docs.ollama.com/capabilities/structured-outputs)

## Open questions for the orchestrator

1. Who applies the changes outside `docs/post-v1/` (ADR-0018, `AGENTS.md`, `docs/roadmap.md`, `CLAUDE.md`) after the owner's answers?
2. May the `bubblewrap` experiment run as its own small task before S8?
