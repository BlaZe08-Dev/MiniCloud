# ADR 0030: CLI Adapters and Approval (V4-2, V4-3)

## Status

**Draft (Proposed), 2026-12-24.** Task V4-0-DESIGN, builder Claude Code, auditor Gemini (later). Design only: no code, no migration, no tool was signed in and no paid run was started. Nothing here is decided except lines labelled [Decided]. Builds on [ADR-0018](0018-ai-assisted-workflow-dispatch.md), [ADR-0024](0024-docker-executor.md), [ADR-0025](0025-authentication-and-transport-security.md), [ADR-0026](0026-node-agent-evolution.md) and the [ADR-0029](0029-workflows-workspaces-artifacts.md) draft. Concerns OD-04, OD-05, OD-14.

Labels: **[Decided: source]**, **[Proposed]** (default), **[placeholder]** (a number chosen, not measured), **[Docs]** (stated by the vendor's documentation, Section 9), **[Executed]** (run on this machine: `--version` and `--help` only), **[Inferred]**.

## 1. Fixed before this ADR

- An AI proposes; the scheduler decides. No shell strings from an AI. No credentials leave a machine. Read-only first; the owner approves changes to files. [Decided: owner, 2026-12-23]
- An AI CLI may run on the host only for the owner's own projects, under a dedicated restricted account, in a workspace per task. Anything else needs Docker isolation. [Decided: D2, ADR-0018]
- A tool is not a worker. [Decided: D3]

**Open conflict:** the owner also decided that MiniCloud is for everyone. D2 names one owner. This draft reads D2 as "the person who installed this MiniCloud, for their own projects", and [`V4_QUESTIONS.md`](../post-v1/V4_QUESTIONS.md) question 2 asks. Until it is answered, V4-2 must not start.

## 2. Which tool first (OD-05)

| | Claude Code | Codex CLI | Gemini CLI |
|---|---|---|---|
| Here [Executed] | 2.1.358 | not installed | 0.71.1 |
| Run without a terminal [Docs] | `-p` | `codex exec` | `-p` |
| Output for programs [Docs] | `--output-format json`, `--json-schema` | `--json` (JSON lines), `--output-schema` | `--output-format json` |
| Read-only | no command tools with `--restricted`; exact tools with `--tools` [Executed: help text] | `--sandbox read-only`, enforced by the system [Docs] | `plan` mode, **but a headless plan run switches to `yolo` when it leaves plan mode** [Docs] |
| Signed in? | `claude auth status`, exit 0 or 1 [Docs] | `codex login status`, exit 0 when signed in; other codes not found [Docs] | no command found |
| Spending limit | `--max-budget-usd`; the vendor says spend can pass it [Docs] | not found | not found; a turn limit has exit code 53 [Docs] |
| Exit codes | 0 or non-zero [Docs] | not found | 0, 1, 42, 53 [Docs] |
| Open for new users | yes | yes | replaced by Antigravity CLI on 2026-06-18 for unpaid and Google One users [Docs] |

**Proposed: Claude Code first, Codex CLI second, Gemini CLI not in V4.** Codex has the stronger read-only mode, but it is not installed here, so nothing about it could be checked even by `--help`. Its two documentation pages disagree about the default sandbox of `exec`, so an adapter must always pass `--sandbox read-only`. Antigravity CLI was not evaluated.

**Which account pays.** Anthropic's page says that developers may not route requests through Free, Pro, Max or Ultra plan credentials on behalf of their users, and that this does not stop an end user from signing in to the unmodified Claude Code with their own subscription. It says nothing found about a person's own scripts. So: MiniCloud never collects, stores or forwards a login. Each person signs in on their own machine, in the tool itself. An API key is the clearly permitted way for automation. **This is a reading of a public page, not legal advice.**

## 3. How it runs

### 3.1 The account

A **second worker process** under its own system account, for example `mcagent`, that offers only the task type `ai_cli`. Several worker processes on one machine are already allowed (OD-20 A), so no new daemon and no switching of users is needed.

- Not in the `docker`, `sudo` or any login user's group; no login shell. It owns its workspace folder and its own home, nothing else.
- The systemd unit adds `ProtectHome=yes`, `ProtectSystem=strict`, memory, CPU and process limits to what `deployments/systemd/minicloud-worker-local.service` has.
- The tool is signed in once by a person, as this account. The tool keeps its own credential file; MiniCloud never reads it.
- Off by default (`MINICLOUD_WORKER_AI_CLI_ENABLED`), and refused unless authentication is on, like the container task.

**What this does not solve, stated plainly.** The worker and the tool share the account, so a tool that escapes its own limits could read the worker's node key and its own login. The answer is a second wall: start the tool inside `bubblewrap` with only the workspace, its own configuration folder and the system's read-only folders visible. `bwrap` is installed on this machine [Executed]; whether it works for a service account on the supported systems is **not tested**. V4-2 must test it first. If it does not work, the residual risk goes to the owner before the slice goes on.

**Network.** The tool must reach its provider, so it has network access. The no-network rule of containers cannot hold here. Restricting it to the provider's addresses is not designed.

### 3.2 The contract

The existing `executor.Task` interface (`Name`, `Validate`, `Execute`) stays. The task `ai_cli` picks an adapter from a fixed list in the code:

```go
type Adapter interface {
    ID() string                                   // "claude-code"
    Probe(ctx context.Context) Readiness          // Section 4
    Command(req Request, workspace string) ([]string, error) // argument array, never a shell string
    Parse(exitCode int, stdout []byte) (Outcome, error)
}
```

Start, wait, cancel, limits and output handling are the same for every tool, so they live once in the task and not in each adapter. This is smaller than the eight methods in [`CLI_ADAPTERS.md`](../post-v1/CLI_ADAPTERS.md).

**Payload:** `{"adapter":"claude-code","profile":"read","goal":"...","model":"...","max_cost_usd":1.00}`. Unknown fields are refused. There is no field for flags, environment variables or paths. The goal goes to the tool on standard input, never as an argument, so that text beginning with `-` cannot become a flag and it does not show in the process list. `model` must match a list set by the machine's owner.

### 3.3 Two profiles

| Profile | Tools of Claude Code | Result |
|---|---|---|
| `read` (V4-2) | `Read`, `Grep`, `Glob` | a report |
| `write` (V4-3) | the same and `Edit`, `Write`, inside the workspace | a patch that waits for approval |

**No profile can run commands.** Tests are a separate `container` step. An AI that cannot run a command cannot be talked into running a bad one.

Proposed call for `read`; every flag is in the local help text [Executed], and the combination was **not run**:

```text
claude -p --restricted --strict-mcp-config --tools Read,Grep,Glob
       --permission-mode dontAsk --permission-prompts none
       --no-session-persistence --output-format json --max-budget-usd <n> --model <m>
```

`--restricted` ignores the settings files of user, project and folder. This matters because a hostile project can bring its own settings with hooks. It does not say that it ignores `CLAUDE.md`, so instructions in a project still reach the model: treat every answer as untrusted. `--safe-mode` switches that off too; V4-2 decides after a test with a fake project.

Plan mode is not used as protection: its documentation says a command run during planning can change files.

### 3.4 Limits

| Limit | Value [placeholder] | When passed |
|---|---|---|
| Time | the job's timeout, default 15 min | whole process group stopped, `TRANSIENT` |
| Goal | 16 KiB | refused at submit |
| Standard output and error | 8 MiB each | process group stopped, `PERMANENT` |
| Text kept in the job result | 64 KiB, the existing limit | the rest only in the `log` artifact |
| Patch | 1 MiB, 200 files | step fails |
| Cost | `max_cost_usd`, default 1.00 | the tool stops; not exact |

The process starts in its own process group. On cancel or lost lease it gets SIGTERM, then SIGKILL after 5 s. The environment is built from an allowlist. Output is cleaned as in SEC-048 before a terminal shows it, and known key patterns are masked. **Masking is a help, not a guarantee.**

### 3.5 When is it a success?

Exit code 0 alone is not enough. All must hold: exit code 0; valid JSON; the tool's own error field is false (Claude Code can report `subtype` "success" with `is_error` true [Docs]); in `read`, the workspace is unchanged; in `write`, the patch passes the checks of ADR-0029 Section 7. This check runs in the worker before it reports, so the coordinator's rule (exit code and error text) stays as it is. It is the "validation step" asked for in the V4 line of `docs/agents/TASKS.md`. It proves the form of the answer, **not that the answer is right**.

## 4. Is the tool ready? (`node_tools`)

The table is designed in ADR-0022 Section 3.5. Readiness is `READY`, `NEEDS_LOGIN`, `EXPIRED`, `UNKNOWN` or `UNAVAILABLE`.

1. Find the program at the absolute path set by the machine's owner; it must not be writable by the worker's account.
2. Run `--version`, 5 s limit. Versions outside the tested range count as `UNAVAILABLE`, because flags change.
3. Run the sign-in check, 5 s limit. Only its exit code is kept: its output can contain an email address.
4. Repeat every 10 minutes [placeholder] and after a run that failed because of sign-in.

**No probe calls a model**, so `READY` means "signed in", not "will work" (quota is unknown). Anything unclear is `UNKNOWN`, and `UNKNOWN` never gets work.

**Placement:** the worker offers `ai_cli:claude-code` only while the tool is `READY`, through the capability refresh that exists (ADR-0026 Section 8a). The scheduler needs no change. `node_tools` is then only for display (`mc machines`) and can be cut without losing function.

## 5. Approval

1. A `write` step ends with a patch and its SHA-256. The step becomes `AWAITING_APPROVAL`. It has no lease and holds no slot, so waiting costs nothing.
2. `mc review <workflow>` shows the changed files, warnings first (Section 5.1), then the patch, with control characters removed.
3. `mc approve <workflow>` sends **the SHA-256 of what was shown**. If it is no longer the current patch, the answer is 409 and nothing is approved.
4. The approval is one row in `approvals` and one audit event, in the transaction that settles the step.
5. `mc apply` changes the user's folder, on a new branch (ADR-0029 Section 7).

**Who may approve:** a client with the new scope `jobs:approve` who owns the workflow. It is not in the default scopes. A worker certificate can never approve. An approval cannot be taken back; `mc stop` stops what has not run yet. Unanswered approvals expire after 7 days [placeholder] and count as "no".

**The limit of this protection:** an AI program that runs as the user on the user's own computer and can read the user's token file can also approve. MiniCloud cannot see the difference. Keep the approving token in a separate file.

### 5.1 Changes that always get a warning

Files that run by themselves or that others trust: `.git*`, `.github/`, `.claude/`, `CLAUDE.md`, `AGENTS.md`, `Makefile`, `*.sh`, files that become executable, dependency lists, links and binary files. The list warns; it is not a filter that makes the rest safe.

### 5.2 Default mode (OD-14)

Every write needs one yes, per patch. A plan is approved once, as a whole, before it starts. Steps that only read need no further yes after that. Commit, push, deploy and delete are not offered at all in V4.

## 6. Running twice

A worker can die after the tool finished and before the result is stored. Then the step runs again.

- **Files:** harmless. Each attempt has its own workspace, and only the attempt that commits gets artifact rows.
- **The outside world:** the tools have no commands and no web access, so there is nothing to repeat [Inferred from the tool list; tested in V4-2].
- **Money: spent twice.** This cannot be prevented, only limited: `ai_cli` steps default to `max_attempts` 2, not 3, and the plan's cost limit counts every attempt at its full limit.

C10 already requires the test: kill the worker after the tool ends and before the commit.

## 7. Failure classes

| What | Class |
|---|---|
| Wrong payload, output too large, changed files in `read`, patch outside its list | `PERMANENT` |
| Not signed in, expired | `PERMANENT` for the job; readiness changes, so no more work arrives |
| Timeout, provider overloaded, network | `TRANSIENT` |
| Cost limit reached | `PERMANENT` (a retry would spend again) |
| Anything else | `UNKNOWN` |

## 8. Tests (planned)

All with a **fake tool**, a small program in the test folder. No test signs in or calls a model. One manual run by the owner with a real sign-in is a gate row, with its cost written down.

- `TestAICLI_GoalNeverInArguments` (planned), `TestAICLI_EnvironmentAllowlist` (planned)
- `TestAICLI_KilledAfterToolBeforeCommit` (planned), `TestAICLI_CancelStopsWholeProcessGroup` (planned)
- `TestAICLI_FloodingOutputStopped` (planned), `TestAICLI_SuccessNeedsAllChecks` (planned)
- `TestAICLI_CannotReadNodeKey` (planned), `TestAICLI_ProjectSettingsIgnored` (planned)
- `TestApproval_StaleHashRefused` (planned), `TestApproval_WorkerCertRefused` (planned)
- `TestProbe_NeverStoresOutput` (planned)

## 9. Sources (read 2026-12-23 and 2026-12-24)

- Claude Code: [headless](https://code.claude.com/docs/en/headless), [CLI reference](https://code.claude.com/docs/en/cli-reference), [permission modes](https://code.claude.com/docs/en/permission-modes), [authentication](https://code.claude.com/docs/en/authentication), [sandboxing](https://code.claude.com/docs/en/sandboxing), [legal and compliance](https://code.claude.com/docs/en/legal-and-compliance).
- Codex CLI: [non-interactive mode](https://learn.chatgpt.com/docs/non-interactive-mode), [authentication](https://learn.chatgpt.com/docs/auth), [sandboxing](https://learn.chatgpt.com/docs/sandboxing), [approvals and security](https://learn.chatgpt.com/docs/agent-approvals-security), [repository](https://github.com/openai/codex).
- Gemini CLI: [headless](https://geminicli.com/docs/cli/headless/), [plan mode](https://geminicli.com/docs/cli/plan-mode/), [authentication](https://geminicli.com/docs/get-started/authentication/), [terms](https://geminicli.com/docs/resources/tos-privacy/), [repository](https://github.com/google-gemini/gemini-cli).

## 10. Changes to other documents when accepted

`docs/protocol.md` (approval routes, scope `jobs:approve`), `docs/security/field-limits.md`, ADR-0025 scope list, ADR-0018 and `AGENTS.md` hard rule text for D2 according to question 2, [`CLI_ADAPTERS.md`](../post-v1/CLI_ADAPTERS.md) (smaller contract).
