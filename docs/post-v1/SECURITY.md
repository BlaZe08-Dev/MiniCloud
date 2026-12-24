# Post-V1 Security and Trust Model

Status: the V3 controls (V3-1 isolation, V3-2 authentication, V3-4 remote execution, V3-5 operations) are implemented; their evidence and gate are in [v3-gate.md](../security/v3-gate.md). Everything about AI CLI tasks, planning, workspaces and artifacts is designed, not executed (V4 security gate; the V4 threat table is at the end).

## Security posture

V1.0.0 explicitly accepted unauthenticated HTTP endpoints (SEC-004) on localhost. Since V3-2 that mode (`MINICLOUD_AUTH_MODE=off`) starts on loopback addresses only; several machines need `on`.

**Do not connect remote nodes to a V1 or V2 coordinator, or expose one to an untrusted network.** `v1.4.0` ignores `MINICLOUD_AUTH_MODE` and serves plain HTTP, so a rollback must first bind to loopback.

## Trust boundaries

1. User/primary AI agent to MiniCloud ingress.
2. Planner/model provider to workflow orchestrator.
3. Coordinator to Node Agent.
4. Node Agent to local CLI executable.
5. CLI executable to workspace, filesystem, network, and local credentials.
6. Node to node artifact transfer.
7. Workflow/task result to artifact integration and protected repository.

Natural-language prompts, LLM output, CLI output, filenames, patches, and artifacts are all untrusted data.

## Required controls before remote execution

- authenticated API clients
- node identity and authenticated enrollment
- worker/node authentication and TLS (mTLS is a candidate)
- authorization scopes for submit, inspect, cancel, approve, enroll, and administer
- replay protection and request limits
- leader/epoch fencing if multiple coordinators are ever supported
- audit events for approvals, tool launches, cancellations, artifact commits, and administrative changes

Built in V3-2 (ADR-0025): node certificates over mTLS, bearer tokens with scopes, audit events. The `approve` scope and leader fencing do not exist yet (ADR-0030 and ADR-0032 drafts).

## Trust model for AI CLI tasks (owner decision D2)

Exception, owner decision D2 (ADR-0018): from V4-2, after the V3-1 isolation gate, a registered AI CLI execution kind may run on the host for the owner's own projects only, under a dedicated restricted OS account, in a per-task workspace, read-only profile first, file changes needing approval; any other user's or untrusted workload still requires Docker isolation.

The owner approved this as an explicit exception, recorded in `AGENTS.md` invariant 7 and hard rule 3 in the same words.

## Standing rules (also in `AGENTS.md`)

- No LLM-generated shell strings: adapters run a registered executable with an argument array.
- Provider credentials never leave their node.
- One mutable workspace per attempt; no two attempts share a mutable working directory.

## Local process execution controls

- No LLM-generated shell string execution.
- Invoke registered executables directly with argument arrays.
- Restrict working directory and filesystem access to the task workspace.
- Run the Node Agent and CLI under a least-privilege OS account.
- Use explicit environment allowlists.
- Never export local CLI credentials to the coordinator or another node.
- Use explicit execution profiles and approval modes.
- Default to deny for unsupported adapters, unknown flags, missing authentication, or unrecognized capabilities.
- Bound CPU, memory, runtime, disk, output, process count, and concurrent slots.
- Kill the full child-process tree on cancellation/lease loss where platform APIs allow.
- Keep network access restricted according to task profile.
- Treat an AI CLI's own sandbox/approval flags as an additional layer, not the only boundary.

## Approval policy

Human approval should be required at minimum for:
- first-time enrollment of a node/tool
- execution profiles with write access
- arbitrary project scripts or build/test commands not in an approved profile
- network access outside approved destinations
- actions that modify protected branches or external systems
- retries that may repeat non-idempotent side effects

Read-only analysis can have a less restrictive policy once identity and workspace controls are proven.

## Secret handling

- Provider credentials stay local to the node and the provider CLI.
- Store only readiness status and last probe metadata centrally.
- Never log raw tokens, API keys, credential files, environment dumps, or full command lines if they contain secrets.
- Redact process output before persistence.
- Do not put secrets in workflow manifests or task prompts.

## Threats to test

- forged node identity and replayed registration
- unauthorized task submission and cancellation
- malicious prompt requesting filesystem escape or credential exfiltration
- malicious adapter output and terminal escape sequences
- executable path replacement/PATH hijacking
- workspace symlink/path traversal
- archive bomb and oversized artifact
- stale/duplicate task result
- worker kill during CLI execution
- coordinator outage during artifact upload
- task retry after partial external side effect
- node resource exhaustion and process-tree leakage
- split-brain coordinator and stale leader writes

## AI noise controls (proposed)

Status: the table mixes labels on purpose. [Decided] rows cite their source; [Proposed] rows need an ADR and owner approval. Nothing here is implemented. Recorded by PV-02 (owner question of 2026-11-17). Pipeline: [`INTELLIGENCE_DISPATCHER.md`](INTELLIGENCE_DISPATCHER.md) section "Validation pipeline (proposed)".

| Problem | Control | Label |
|---|---|---|
| Malformed model output | Strict schema validation, bounded repair retries, then a clear failure | [Proposed] |
| Invented tasks or tools | Fixed allowlist; no model-written shell strings | [Decided, ADR-0018] |
| Cyclic or dangling plan | Acyclicity check by topological sort before anything runs | [Proposed] |
| Prompt injection from repo or file content | Model output is untrusted advisory data; the deterministic scheduler decides; writes need approval | [Decided, ADR-0018 and D2] |
| Noisy tool output | Normalize and truncate. Today `mc` strips terminal escapes from worker-supplied text (SEC-048, `docs/security/findings.md`, fixed in P4-07) and task output is capped at 64 KiB (`AGENTS.md` invariant 4). Applying the same normalization to AI CLI output is not built. | [Decided] for the SEC-048 `mc` sanitization and the 64 KiB cap; [Proposed] for AI CLI output |
| Jumping CPU/RAM readings | Moving average with hysteresis | [Proposed] |
| Stale device data | Time-to-live; expired counts as unknown | [Proposed] |
| Noisy benchmark timings | Median of several runs | [Proposed] |
| Repeated side effects on retry | One mutable workspace per attempt, plus backoff with jitter (worker poll loop `internal/worker/client.go` func `ComputeBackoffWithJitter`; job retries ADR-0015). Retry can still repeat external side effects; semantics stay at-least-once. | [Decided] (`AGENTS.md` post-V1 standing rules, invariant 5) |
| Cost and run-time variance | Per-task timeouts and budgets enforced by the scheduler | [Proposed] for budgets; the V1 per-job timeout is [Decided] (`AGENTS.md` invariant 4) |

## V1 controls remain

Preserve the existing V1, V2 and V3 limits, lease semantics, state-machine validation, database lock ordering, secret redaction, security test workflow, and break-before-fix process. New AI execution must not weaken them.

## V4 threats (proposed)

Status: **[Proposed]**, designed, not executed. Added by V4-0-DESIGN, 2026-12-24. Every test is planned; none exists. Slices: [`V4_SLICES.md`](V4_SLICES.md). "Left over" is what stays possible even when the control works.

| # | Threat | Control | Left over | Test (all planned) | Slice |
|---|---|---|---|---|---|
| T1 | **Prompt injection:** a file in the project tells the AI to do something else | no commands and no web access for the AI; project settings ignored; every change needs a yes | a wrong but harmless-looking change that a person approves; the AI can write what it read into its report | `TestAICLI_ProjectSettingsIgnored` (planned) and a project full of hostile texts | S9, S10 |
| T2 | **Hostile output of a tool:** terminal codes, endless text, false success, broken JSON | cleaned before display, size limit, five conditions for success | misleading plain text | `TestAICLI_FloodingOutputStopped` (planned), `TestAICLI_SuccessNeedsAllChecks` (planned) | S8 |
| T3 | **Way out of the workspace:** links, `..`, archives, Git hooks | strict unpacking; Git data outside the workspace; own account; `bubblewrap` | an error in the tool, in `bubblewrap` or in the kernel | `TestSnapshot_UnpackRefusesEscapes` (planned), `TestAICLI_CannotReadNodeKey` (planned) | S7, S8 |
| T4 | **Stolen planner key** | the key is only on the user's computer; file mode 0600; monthly limit at the provider | use up to that limit until it is noticed; a program running as the user can read it | `TestPlanner_KeyNeverInOutputOrRequestToCoordinator` (planned) | S11 |
| T5 | **Malicious or broken plan** | nine checks for every plan, whoever wrote it; approval bound to the content; cost limit | a valid but foolish plan | `TestPlan_CheckTable` (planned), `FuzzPlanParse` (planned) | S6 |
| T6 | **AI writes a command into a plan** | the planner's form has no command field, only names from the project's list | a hostile project's own list; shown before the yes, runs in a container without network | `TestPlan_ModelCannotAddCommand` (planned) | S11 |
| T7 | **Split brain:** two leaders | one lock per database; terms; workers refuse a lower term; partners ask each other | an isolated old leader and its local worker go on; a job can run twice | `TestSplit_WorkerRefusesLowerTerm_AfterRestart` (planned), `TestSplit_IsolatedLeaderGoesOn` (planned) | S13 |
| T8 | **A bad worker switches off the leader** with an invented term | only the partner's own certificate counts | none known | `TestSplit_WorkerCannotDemoteLeader` (planned) | S13 |
| T9 | **Database copy as a new door:** a second port, everything readable on machine 2 | private address, TLS with certificates, one account that can only replicate | whoever controls machine 2 has all data | connection test from an address and an account that are not allowed (planned) | S14 |
| T10 | **Emergency notice** forged, changed or replayed | signature over the whole text; names one CA; no "start again" message | whoever steals the ready notice can stop all workers once | `TestNotice_WrongCA_WrongKey_ChangedByte_TooLarge` (planned) | S12 |
| T11 | **Emergency channel blocked** | warning in log and `mc machines`; notice by hand | workers go on until then | `TestNotice_ChannelDownKeepsWorking` (planned) | S12 |
| T12 | **Approval for something else:** the change is swapped after it was shown | the yes carries the hash of what was shown | a program that runs as the user can approve | `TestApproval_StaleHashRefused` (planned) | S10 |
| T13 | **Files of another person or attempt** | only the own workflow (404), certificate and lease for workers, rows only with the accepted result | the coordinator's administrator can read all files | `TestArtifact_LateAttemptGetsNoRow` (planned), cross-owner test (planned) | S5 |
| T14 | **Disk or money used up** | limits for each file, workflow, folder and plan; at most two attempts for AI steps | cost of a killed attempt; the tool's own limit is not exact | `TestArtifact_FolderFullRefusesNew` (planned), `TestPlanner_NothingSentAboveCostLimit` (planned) | S5, S11 |
| T15 | **Secrets in the snapshot** | only files that Git tracks; `.env` is normally ignored | a secret that was committed goes to the worker and to the AI provider | `TestSnapshot_IgnoredFilesNotIncluded` (planned) | S7 |
