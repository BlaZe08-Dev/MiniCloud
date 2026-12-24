# ADR 0031: Built-in Planner (V4-4)

## Status

**Draft (Proposed), 2026-12-24.** Task V4-0-DESIGN, builder Claude Code, auditor Gemini (later). Design only; no model was called. Nothing here is decided except lines labelled [Decided]. Builds on [ADR-0018](0018-ai-assisted-workflow-dispatch.md) and the drafts [ADR-0029](0029-workflows-workspaces-artifacts.md) and [ADR-0030](0030-cli-adapters-and-approval.md). Concerns OD-02 and OD-03.

Labels: **[Decided: source]**, **[Proposed]** (default), **[placeholder]** (chosen, not measured), **[Docs]** (vendor documentation, Section 9), **[Inferred]**.

Fixed by the owner on 2026-12-23: MiniCloud gets its own planner; no connector for Claude or ChatGPT chats; an AI only proposes; no credentials leave a machine.

## 1. Main idea

**The planner runs in `mc`, on the user's own computer. The coordinator never talks to a model and never has a key.**

```text
mc plan "add a test for the login page"   ->  plan.json   (a file the user can read and change)
mc run plan.json                          ->  coordinator checks it, asks for a yes, runs it
```

| | Planner in `mc` (proposed) | Planner in the coordinator |
|---|---|---|
| Where the key is | on the user's computer only | on the server, for all users |
| Hacked coordinator | gets no key | gets the key |
| Who pays, for several users | each person | one key for everybody, needs a share-out |
| Coordinator needs internet | no | yes |
| Works when the user's computer is off | planning no, running yes | yes |

The coordinator cannot see whether a plan came from a model or from a person. That is wanted: **there is one door, and every plan goes through the same checks.** So MiniCloud is fully usable without any AI from the first slice (V4-1).

## 2. Plan format

JSON, because the standard library reads it and it can refuse unknown fields. YAML would need a new dependency.

```json
{
  "version": 1,
  "name": "login test",
  "max_cost_usd": 2.00,
  "steps": [
    {"id": "write", "type": "ai_cli", "profile": "write", "tool": "claude-code",
     "goal": "Add a test for a wrong password on the login page.",
     "writes": ["internal/login/**"], "timeout": "15m", "max_cost_usd": 1.00},
    {"id": "test", "type": "container", "needs": ["write"],
     "image": "registry.example/go@sha256:<digest>", "command": ["go", "test", "./internal/login/"]}
  ]
}
```

- `needs` gives the order. No loops, no conditions, no variables.
- `command` is a list of words for a container that has no network, never a shell line. A person may write it. **A model may not:** the planner's own schema has no `command` field; it may only name a command from a list in the project (`minicloud.json`, for example `"run": "test"`). This keeps "no shell strings from an AI".
- `minicloud.json` comes from the project, so a hostile project can fill it. Its commands run only in the container, and the user sees them before the yes.

## 3. Checks that a bad plan cannot pass

Done by the coordinator at submit, for every plan. The whole plan is refused at the first error, with step and field named.

| # | Check |
|---|---|
| 1 | At most 256 KiB; `version` known; no unknown, double or missing field |
| 2 | 1 to 32 steps; IDs match `^[a-z0-9_]{1,64}$` and are unique |
| 3 | Every `needs` exists; no circle (topological sort) |
| 4 | `type`, `tool`, `profile` and image are in the fixed lists; the image passes the existing digest allowlist |
| 5 | The user has the scope for each step type (`container:submit`, and `ai:submit` for `ai_cli`) |
| 6 | Time, memory and attempts are inside today's limits |
| 7 | `writes` has no absolute path and no `..`; steps that may run together do not overlap (ADR-0029 Section 7) |
| 8 | The sum of `max_cost_usd` times the attempts is not above the plan's own limit, and that is not above the server's limit |
| 9 | Some worker offers each step type now; if not, a **warning** and not an error |

Then the person sees steps, commands, files that may change and the highest cost, and approves **the SHA-256 of the plan**.

**What no check can do:** decide whether the plan is wise. A valid plan can be useless or can ask for the wrong change. Protection against that is the approval of the patch and the limits on cost, not the check.

## 4. What the model may see

By default:

- the user's sentence;
- names of files that Git tracks, at most 2,000 [placeholder];
- the names in `minicloud.json`;
- which step types and tools exist, **without** machine names, addresses, user names or IDs.

**Not sent:** file contents, Git history, environment variables, tokens, job results. `--with <file>` adds one file, by the user's choice. `mc plan --show` prints exactly what would be sent and sends nothing.

File names and project files are text from others and can carry instructions for the model (prompt injection). The answer is treated as untrusted for that reason, not because it can be filtered.

## 5. Which model (OD-02)

| | Online: Claude API | Local: a program such as Ollama | None |
|---|---|---|---|
| Key | the user's own | none | none |
| Forced JSON form | yes, structured outputs [Docs] | yes, a JSON schema in `format` [Docs] | not needed |
| Leaves the computer | Section 4 list | nothing | nothing |
| Cost of one plan | below | electricity | none |
| Quality of plans | not measured | not measured; expected lower on a small laptop [Inferred] | the person's own |
| Licence | service | Ollama is MIT [Docs]; each model has its own | |

**Proposed:** first the hand-written plan (V4-1), then the online planner (V4-4), then local as an add-on of the same slice if it is cheap to do. No model is chosen silently: `mc setup` asks, and without an answer `mc plan` explains the hand-written way.

**Cost example** [calculated from the price page, not measured], for 8,000 tokens in and 4,000 out:

| Model | Price in / out per million tokens | One plan |
|---|---|---|
| `claude-opus-5-6` | $4 / $20 | $0.112 |
| `claude-sonnet-5-6` | $2 / $10 | $0.056 |
| `claude-haiku-5-5` | $0.10 / $0.50 | $0.0028 |

Thinking counts as output, so a real plan can cost more. Default proposed: `claude-opus-5-6`, because a bad plan wastes far more in the steps than it saves here; the model is one setting. V4-4 compares them on 10 fixed requests before the default is fixed. The Claude API has no free tier [Docs], so the online planner is never required.

**The reply is used only when `stop_reason` is `end_turn`** [Docs]. `max_tokens`, `refusal` and `schema_enforcement_failed` are clear errors and never a half plan. The schema only shapes the reply; Section 3 is the check.

**Library:** one HTTPS request with the standard library. The official Go SDK is the usual choice and would also handle retries, but it is a new dependency and needs the owner's yes under `AGENTS.md`. V4-4 may ask for it with a reason.

## 6. Whose key, and where (OD-03)

- Each person's own key, in a file readable only by them (mode 0600), named by `MINICLOUD_PLANNER_KEY_FILE`. Never as a command argument, never in a plan, log, artifact or request to the coordinator.
- `mc` refuses a key file that others can read, as it does for a private key today.
- It does not use a Claude subscription login. Developers may not route requests through such plan credentials for their users [Docs].
- Recommended: an own workspace at the provider with a monthly spend limit [Docs], so that a stolen key has a ceiling that MiniCloud does not have to enforce.

## 7. Cost limits

Three, from strong to weak:

1. **At the provider:** the monthly limit of the workspace. The only one that also stops a thief.
2. **In `mc plan`:** `max_tokens` fixed; one repair try at most when the plan fails Section 3; input counted before sending. Counting is free but an estimate [Docs]. If the highest possible cost is above `--max-cost` (default $0.50 [placeholder]) nothing is sent.
3. **In the workflow:** check 8. The tool's own limit can be passed a little (ADR-0030), so the real cost can be slightly higher than approved. The approval text says so.

MiniCloud shows cost as "about". It never claims to know the bill.

## 8. Failure

No network, no key, refusal, broken reply, limit reached: one sentence, exit code not 0, no file written, nothing submitted. Running workflows do not notice.

**Tests (planned),** all against a fake model server on loopback:

- `TestPlan_CheckTable` (planned: one bad plan per row of Section 3), `FuzzPlanParse` (planned)
- `TestPlan_ModelCannotAddCommand` (planned), `TestPlan_ApprovalBoundToHash` (planned)
- `TestPlanner_ShowEqualsSent` (planned: what `--show` prints is byte for byte what is sent)
- `TestPlanner_KeyNeverInOutputOrRequestToCoordinator` (planned)
- `TestPlanner_OnlyEndTurnIsUsed` (planned), `TestPlanner_NothingSentAboveCostLimit` (planned)
- `TestPlanner_InjectionInFileName` (planned)

## 9. Sources (read 2026-12-24)

- Claude API: [prices](https://platform.claude.com/docs/en/about-claude/pricing), [structured outputs, troubleshooting](https://platform.claude.com/docs/en/build-with-claude/structured-outputs/troubleshooting), [token counting](https://platform.claude.com/docs/en/build-with-claude/token-counting), [workspaces and spend limits](https://platform.claude.com/docs/en/manage-claude/workspaces), [Claude Code legal page on plan credentials](https://code.claude.com/docs/en/legal-and-compliance).
- Ollama: [structured outputs](https://docs.ollama.com/capabilities/structured-outputs), [repository and licence](https://github.com/ollama/ollama).

## 10. Changes to other documents when accepted

[`INTELLIGENCE_DISPATCHER.md`](../post-v1/INTELLIGENCE_DISPATCHER.md) (the planner is in `mc`; no external agent door), ADR-0025 scope list (`ai:submit`), `docs/security/field-limits.md`.
