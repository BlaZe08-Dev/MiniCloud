# Post-V1 Open Architecture Decisions

These questions are intentionally not guessed. Resolve them before the implementation slice that depends on them. The "Needed before" column uses the merged slice names of [`ROADMAP.md`](ROADMAP.md).

Already decided by the owner (2026-11-15, recorded in ADR-0018): D1 version placement, D2 trust model for AI CLI tasks (narrows OD-13 for the owner-only case), D3 device model (frames OD-07, OD-08, OD-09).

## By slice

| Needed before | Decisions |
|---|---|
| V2-1 | OD-08 telemetry libraries and platform support (Linux first is acceptable), OD-09 reservation model (node-level resources, worker-level slots), OD-19 node identity before V3 authentication, OD-23 time-to-live values (telemetry part) |
| V2-3 | OD-21 score function and tie-break, OD-22 smoothing and hysteresis parameters (after V2-2), OD-23 time-to-live values, OD-24 job constraint fields |
| V2-2b / C5 | OD-29 target scale and contention threshold |
| V2 security gate | OD-27 request JSON strictness, OD-28 attempt response redaction |
| V3-2 / V3-3 | OD-06 node and API authentication, OD-07 Node Agent deployment model, OD-20 workers per node and agent-process model, OD-13 sandbox (D2 covers the owner-only case), OD-25 first non-Linux target |
| V3-5 | OD-26 recovery objectives (decided), OD-57 to OD-66 (answered; ADR-0028 Section 12; ADR-0028 Accepted by the owner 2026-12-18) |
| V4-0 / V4-1 | OD-10 workflow-to-job mapping, OD-11 artifact store, OD-12 workspace isolation |
| V4-2 | OD-04 first provider, OD-05 verified CLI versions and invocation modes, OD-14 approval policy |
| V4-4 | OD-02 planner model location, OD-03 planner credential ownership |
| V4-5 | OD-01 primary-agent ingress, OD-15 UI technology, OD-16 SDK language |
| V4-0 (owner answers in [`V4_QUESTIONS.md`](V4_QUESTIONS.md)) | OD-01 to OD-05, OD-14, OD-15 and OD-16, OD-29, and the new OD-67 to OD-70 |
| V4 backup coordinator | OD-17 (requirement decided 2026-12-23), OD-68, OD-69, OD-70 |
| Load plan | OD-18 Redis only if a measurement shows a need (owner, 2026-12-23): [`V4_LOAD_PLAN.md`](V4_LOAD_PLAN.md) |

## Decision table

| ID | Decision | Recommendation / constraint | Needed before |
|---|---|---|---|
| OD-01 | How does the user's primary AI agent submit work? | Start with stable HTTP API and `mc` CLI. Consider MCP as an optional adapter after verifying support in the chosen primary agent. Never assume process interception. **Narrowed by the owner (2026-12-23):** no connector for Claude or ChatGPT chats. | V4-5 |
| OD-02 | Where does the Intelligence Dispatcher LLM run? | Provider-neutral interface; allow a hosted model or a local model later. Keep credentials out of domain/job records. | V4-4 |
| OD-03 | Who pays for/owns planner model credentials? | Explicit owner-level configuration and quota policy; do not silently reuse a user's local CLI credentials. | V4-4 |
| OD-04 | First supported AI CLI adapter? | Choose one provider for the first end-to-end vertical slice, then add the others behind the same interface. | V4-0 (used by V4-2) |
| OD-05 | Exact CLI versions and invocation modes? | Verify official docs and installed binary behavior per adapter/version. Do not guess flags. | V4-2 |
| OD-06 | Authentication for remote nodes? | mTLS or another reviewed authenticated node identity mechanism, plus API client authorization. V1 unauthenticated endpoints are not acceptable remotely. **Answered by V3-2 (`docs/adr/0025-authentication-and-transport-security.md`): mTLS node certificates + bearer API tokens.** | V3-2 (before any remote execution) |
| OD-07 | Node Agent deployment model? | Evolve/extend the worker runtime while preserving V1 worker compatibility; avoid two daemons with conflicting responsibilities. **Answered by the roadmap V3-3 row ("extend the worker runtime, no second daemon"), recorded in ADR-0026 (2026-12-16).** | V3-3 |
| OD-08 | Hardware telemetry libraries and platform support? | Define Linux-first support if necessary, but design versioned cross-platform capability contracts. **Answered 2026-11-20, ADR-0022.** | V2-1 |
| OD-09 | Resource reservation model? | Hard constraints and reservation accounting in deterministic scheduler; do not use stale telemetry as a hard guarantee. **Answered 2026-11-20, ADR-0022.** | V2-1 (used by V2-3) |
| OD-10 | Workflow-to-job relational model? | Prefer workflow parent + task DAG with each runnable task mapped to existing job/attempt lifecycle. Validate schema and lock-order implications before migration. **Proposed answer: ADR-0029 draft Sections 2 to 4.** | V4-1 |
| OD-11 | Artifact store for initial deployment? | Local filesystem content-addressed store with PostgreSQL metadata is a reasonable first step; keep an object-store interface. **Proposed answer: ADR-0029 draft Section 6** (local files; no interface until a second store exists). | V4-1 |
| OD-12 | Workspace isolation mechanism? | Git worktrees for Git repos, provider abstraction for other workspaces; do not share mutable working directories. **Proposed answer: ADR-0029 draft Section 5** (a snapshot instead of a worktree). | V4-1 |
| OD-13 | Execution sandbox? | Least-privilege OS user plus explicit workspace boundary; container isolation before accepting untrusted arbitrary project execution. **Answered for container jobs by V3-1 (`docs/adr/0024-docker-executor.md`, rootless Docker under `mcworker`); D2 covers the owner-only AI CLI case.** | V3-2 / V3-3 (D2 covers the owner-only case) |
| OD-14 | Approval policy? | Default to approval for writes, scripts, external network actions, and protected-branch changes. | V4-2 |
| OD-15 | UI technology? | Keep it a small API client. Choose stack only when the UI task is approved; no IDE features. | V4-5 |
| OD-16 | SDK language? | Go SDK first is the natural default; add other languages only with concrete need. | V4-5 |
| OD-17 | Coordinator failover? | Defer. If needed, evaluate Raft or database-backed leader leases with fencing. Design PostgreSQL HA separately. **Owner decision (2026-12-23): V4 gets a second coordinator as a backup.** Proposed design: ADR-0032 draft. | V4 |
| OD-18 | Redis Streams? | Preserve the existing V2 evaluation. Do not introduce Redis as source of truth or before a measured need. **Owner decision (2026-12-06):** V2 is released without Redis; V2-4 (Redis) is a separate decision after the release. **Owner decision (2026-12-23):** Redis only if a measurement shows a need; any alternative must be free. | V2-4 |
| OD-19 | Node identity before V3 authentication | How a stable node ID is chosen and kept (for example a configured ID or a persisted generated ID). V3-2 later binds it to an authenticated enrollment. **Answered 2026-11-20, ADR-0022.** | V2-1 |
| OD-20 | Workers per node | How many worker processes one node runs, and whether one agent process hosts several worker identities. **Answered 2026-12-16 (ADR-0026 Section 15): A.** One worker identity per process; several processes per machine allowed. Owner: owner. | V3-3 |
| OD-21 | Placement score function and tie-break (proposed filter-and-score, [`NODE_CAPABILITIES.md`](NODE_CAPABILITIES.md)) | **Answered 2026-12-03:** capacity-only scoring (most free RAM/CPU headroom), with ties in ADR-0017 round-robin order. Speed comes later, once it is measured. Amended 2026-12-03 by the owner (ADR-0023 OV-6): capacity is a filter, then round-robin; no ranking. Owner: owner. | V2-3 |
| OD-22 | Smoothing parameters, hysteresis thresholds and N for median-of-N benchmarks | **Answered 2026-12-03:** measure first. No smoothing in the first V2-3 version: the latest fresh sample plus a fixed safety margin. A V2-3 benchmark measures flip-flopping, and smoothing is added only if needed. Owner: owner. | V2-3 (after V2-2) |
| OD-23 | Time-to-live values for capability and telemetry records | Answered 2026-11-30 (ADR-0022 Section 18): coordinator-assigned interval, default 10 s, 1 s to 5 min, stale after 3 intervals. Owner: owner. | V2-1 (telemetry) / V2-3 |
| OD-24 | Job constraint field names and syntax (additive `/v1`) | **Answered 2026-12-03:** structured, optional, additive job requirement fields (for example `min_free_memory_mb`, `os`, `arch`). Labels may come later. Owner: owner. | V2-3 |
| OD-25 | First non-Linux target, and when it is built and tested | Options: Linux arm64, macOS, Windows. Needs its own build, tests and approved task. Not answered. Owner: owner. | V3-3 |
| OD-26 | Recovery objectives (RPO, RTO) for PostgreSQL state | **Answered 2026-12-18: RPO at most 6 hours of data loss, RTO back within 1 hour** (ADR-0028 Section 2, OD-57). Owner: owner. | V3-5 (C8) |
| OD-27 | Request JSON strictness | Answered 2026-12-01: reject trailing values and duplicate keys, tolerate unknown fields, keep other v1 semantics. Implementation gated on the executed go1.27.4 probe (`C3-PROBE`, `98ad488`) across seven decode paths with before/after compatibility tests. Owner: owner. Implemented by C3 (`9d62e3e`); invalid UTF-8 on submit by C3b (`3434d1d`). | V2 security gate (C3) |
| OD-28 | Remove `lease_token_hash` from public `/v1` attempt responses | Answered 2026-12-01: yes, through an API response type, with tests proving neither the hash nor the raw lease token is exposed. Owner: owner. Implemented by C1 (merge `6dd1cc8`). | V2 security gate (C1) |
| OD-29 | Target scale for V2 measurements (nodes, workers, jobs per second) and the contention threshold for C5 | Not answered. Owner: owner. | C5 |
| OD-47 | What the Node Agent manages in V3-3 (scope) | **Answered 2026-12-16 (ADR-0026 Section 15): B.** Minimal scope (version stamping, worker-ID lock, coordinator-side drain with agent awareness, mixed-fleet proof) plus capability refresh without restart (Section 8a); no local health endpoint. Owner: owner. | V3-3 |
| OD-48 | Must `on` mode refuse old workers? | **Answered 2026-12-16 (ADR-0026 Section 15): B.** Old workers are refused in `on`, and the coordinator logs a sampled diagnostic line (`"worker request without a node certificate (pre-V3-2 worker?)"`). Owner: owner. | V3-3 |
| OD-49 | Drain mechanism and where it is available | **Answered 2026-12-16 (ADR-0026 Section 15): A.** Coordinator-side drain through `mc admin worker drain/undrain`, available in `on` mode only. Owner: owner. | V3-3 |
| OD-50 | Does a drain survive the worker's re-registration? | **Answered 2026-12-16 (ADR-0026 Section 15): B.** A drain survives re-registration and heartbeats; only `undrain` clears it. Owner: owner. | V3-3 |
| OD-51 | Upgrade with running containers | **Answered 2026-12-16 (ADR-0026 Section 15): A.** Drain first, then stop/replace/start/undrain; running containers are not adopted across a restart. Owner: owner. | V3-3 |
| OD-57 | Restore time objective (RTO) | **Answered 2026-12-18: back within 1 hour** (ADR-0028 Section 2). Owner: owner. | V3-5b, V3-5f |
| OD-58 | Who runs the 6-hourly backup | **Answered 2026-12-18: automatic, with catch-up** after Zorin was off or asleep; a systemd system timer with `Persistent=true`, service as the owner (ADR-0028 Section 3.3). Owner: owner. | V3-5a |
| OD-59 | How backup copies reach Mint | **Answered 2026-12-18: the existing Samba share**, over the home Wi-Fi in Kolkata, over Tailscale when away, into a drop box emptied by a mover on Mint; retention on Mint per OD-65 (ADR-0028 Sections 3.4, 3.5, 20.1). Owner: owner. | V3-5a |
| OD-60 | Encrypt the copy on Mint | **Answered 2026-12-18: no encryption, private files (owner-only permissions)** (ADR-0028 Section 3.6). Owner: owner. | V3-5a |
| OD-61 | Run a Prometheus server | **Answered 2026-12-18: one Prometheus, on Mint**, scraping Zorin; graphs viewed over Tailscale (ADR-0028 Section 16). Owner: owner. | V3-5d |
| OD-62 | Coordinator as a systemd service on Zorin | **Answered 2026-12-18: starts automatically under systemd, like the Mint worker**, as a system service under its own account `minicloud` (not in `docker`, files in `/etc/minicloud/`), with a local worker started with it (ADR-0028 Sections 15, 19, 20.3). Owner: owner. | V3-5d, V3-5g |
| OD-63 | How Mint's worker finds Zorin at home and away | **Answered 2026-12-18: both ways** (home Wi-Fi at home, Tailscale away), kept for reliability; generic features only, no Tailscale logic in Go (ADR-0028 Sections 14, 17). Owner: owner. | V3-5d, V3-5g |
| OD-64 | How safe a public coordinator address must be before it is supported (remote developer access) | **Answered 2026-12-18: B, with limits the deployment controls**: per-address connection limit, ban after failed logins, ban length, allowlist, all settings with documented defaults, `0` = off (ADR-0028 Section 18.4). Owner: owner. | V3-5k |
| OD-65 | Keep some backups longer than 7 days (attack noticed late) | **Answered 2026-12-18: retention is a setting** (days plus weekly dumps, never fewer than the newest N, run on Mint); owner's own setup 7 days + 4 weekly (ADR-0028 Section 20.1). Owner: owner. | V3-5a |
| OD-66 | Recovery time after a hacked coordinator | **Answered 2026-12-18: A, as a principle**: each deployment chooses; MiniCloud gives the tools and enforces no time. Owner's own target "same day"; 1 hour stays for database loss (ADR-0028 Section 20.5). Owner: owner. | V3-5d |
| OD-67 | Does the AI tool exception for the host (D2, "the owner's own projects") cover every person who installs MiniCloud? | Not answered. Question 2 of [`V4_QUESTIONS.md`](V4_QUESTIONS.md). | V4-2 |
| OD-68 | How is the database kept on the backup machine, and who switches over? | Not answered. Question 3. | V4 backup coordinator |
| OD-69 | Does the backup machine hold the CA key? | Not answered. Question 8. | V4 backup coordinator |
| OD-70 | Where do workers look for the emergency notice, and who holds the key? | Not answered. Question 9. | V4 emergency key |

*(Note: OD-30 to OD-36 are recorded in [ADR-0024](../adr/0024-docker-executor.md), OD-37 to OD-46 in [ADR-0025](../adr/0025-authentication-and-transport-security.md), and OD-52 to OD-56 in [ADR-0027](../adr/0027-multi-machine.md).)*

## Approval rule

A recommendation in this table is not an implementation decision. Record the owner's answer in a numbered ADR amendment or a new ADR before changing code. OD-27 and OD-28 are recorded here as owner answers; each implementing task records them in an ADR amendment before changing code, as this rule requires.
