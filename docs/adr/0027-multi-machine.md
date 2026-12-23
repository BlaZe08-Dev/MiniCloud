# ADR 0027: Multi-Machine Operation and Network Fault Tests (V3-4)

## Status

**Accepted (2026-12-17; owner answers to OD-52 to OD-56 and on machine 2's readiness recorded in Section 14; design only, not implemented).** Task V3-4-ADR (branch `agent/claude/V3-4-ADR`, based on `origin/main` at `690879b`), fix round 1 V3-4-ADR-fix1 (audit `docs/agents/reviews/V3-4-ADR-audit.md`). Builder: Claude Code. Auditor: Gemini.

Design only. No Go code, no migration, no setting and no test ships with this ADR. It edits no other document: every change elsewhere is listed as AM-n (Section 13) and applied by the slice that implements it. Owner questions are OD-52 to OD-56 (Section 14). Accepted covers the owner's answers and the decisions they fix; every design detail still labelled [Proposed] stays a proposal the implementing slice may refine, and the items in Section 15 stay open.

Builds on [ADR 0012](0012-security-and-adversarial-testing-workflow.md) (fault evidence), [ADR 0014](0014-lease-model-and-expiry.md) (leases, grace), [ADR 0019](0019-worker-concurrency-semantics.md) (slots, shutdown), [ADR 0022](0022-node-capability-model.md) (node identity, telemetry), [ADR 0023](0023-resource-aware-placement.md) (placement, decline), [ADR 0024](0024-docker-executor.md) (container task), [ADR 0025](0025-authentication-and-transport-security.md) (mTLS, enrollment, `on`) and [ADR 0026](0026-node-agent-evolution.md) (drain, upgrade).

### Labels

- **[Decided: owner OD-n]** or **[Decided: owner, 2026-12-17]**: an owner answer recorded in Section 14.
- **[Decided: source]**: an accepted ADR, the roadmap, `AGENTS.md`, an owner answer, or merged code at `690879b` (confirmed by code reading unless marked otherwise).
- **[Proposed]**: this ADR's design choice; the implementing slice may refine it and records any change in its report.
- **[Proposed; placeholder]**: a number chosen for the design, not measured.
- **[Executed: probe]**: run for this task on machine 1, on loopback, with a scratch test that is not committed; output is in `reports/claude/V3-4-ADR.md`.
- **[Inferred]**: reasoning from the cited code or general system knowledge, not run.
- **needs machine 2**: the step cannot be done until the second laptop is ready. Nothing else in this ADR depends on it.
- A label on the first line of a section or table covers every statement in it that has no label of its own.

The only measurements in this ADR are those marked [Executed: probe]. Every other duration is derived from a default or a constant in the code.

## 1. Context

- V3-4 is "Multi-machine networking and network fault tests"; its exit criterion is "partitions and reconnects tested" [Decided: `docs/roadmap.md` V3-4 row]. Its precondition, V3-1 and V3-2 passed, is met [Decided: `docs/roadmap.md` V3-1 and V3-2 rows].
- No multi-machine claim may be made before mTLS and token authentication are validated with negative vectors [Decided: `docs/roadmap.md` section 6 item 3]. Those vectors are recorded as executed in `docs/security/test-plan.md` Section 3.2; its "Network Partition / Split-Brain" row is still "designed, not executed".
- **Machine 1** is the owner's Zorin OS laptop: coordinator, PostgreSQL and the agents' worktrees [Decided: ADR-0024 Section 1.2 records the machine].
- **Machine 2** is the owner's old Linux Mint laptop, intended as a worker [Decided: owner, task V3-4-ADR]. No committed document describes it, so its Mint release, CPU, memory, glibc, cgroup version and Wi-Fi are unknown here, and its readiness is not confirmed. The owner expects it on 2026-12-18 [Decided: owner, 2026-12-17, as an expectation].
- Tailscale's package repository is configured on machine 1 [Decided: owner, task V3-4-ADR, as a fact]. No committed document mentions Tailscale, and it is not used in V3-4 [Decided: owner OD-52]. *(Amended, ADR-0028 AM-10, V3-5d: Tailscale is now used as the second network path for away-from-home operation; see ADR-0028 Sections 14 and 19.)*

## 2. Baseline

### 2.1 What already works across machines

[Decided: merged code]

| Capability | Evidence |
|---|---|
| With `on`, the coordinator may listen on any address, over TLS 1.3 only, and needs PostgreSQL and the four TLS files | `internal/config/config.go:502-512`, `internal/pki/pki.go:187`, `cmd/coordinator/main.go:161` |
| The worker and `mc` accept an `https://` URL with any host, trust only the MiniCloud CA file, and refuse redirects | `internal/pki/pki.go:219-220`, ADR-0025 Section 4.4 |
| A server certificate can carry several names and IP addresses | `cmd/coordinator/ca.go:44`, `internal/pki/pki.go:314` |
| Enrollment works over the network: one-time token, owner approval by fingerprint, then a node certificate bound to the node UUID | ADR-0025 Sections 6.2 and 6.5 |
| Real binaries have run with `on` and a coordinator bound to `0.0.0.0` | `TestEnrollE2E_RealBinariesPostgres`, `tests/integration/enroll_e2e_pg_test.go:60`; both processes were on one machine |
| The worker only makes outgoing connections, so machine 2 needs no open port | the worker has a client and no listener, `internal/worker/client.go:238` |
| Lease decisions use the database clock only | ADR-0014 "Clock Drift Immunity" |
| A partitioned worker's late commit is refused after the sweep | `TestFault_WorkerPartition_ProxyBlackhole_ZombieAbortsAndLateCommit409`, `tests/faultinject/realproc_test.go`; plain HTTP only |

### 2.2 Loopback-only by design

[Decided: merged code]. None of these changes in V3-4.

| Item | Evidence |
|---|---|
| `off` refuses every non-loopback address, host names included | `internal/config/config.go:505`, OD-40 A |
| PostgreSQL is published on `127.0.0.1` only | `deployments/docker-compose.yml:11` |
| `mcbench` accepts only a loopback API and database | `cmd/mcbench/guard.go:13`, `cmd/mcbench/guard.go:68` |
| Default addresses on both sides are `127.0.0.1:8080` | `internal/config/config.go:658` for the worker |

### 2.3 Places that assume one machine

| Assumption | Where | Effect across machines |
|---|---|---|
| Shared clock | Only `jobs.created_at` and similar display or audit times use the coordinator's process clock (SEC-065) | None while coordinator and PostgreSQL stay on machine 1. The worker's own clock matters only for certificates and the container reaper (Section 5) |
| Shared paths | Enrollment token file, CA file, worker state directory, Docker socket | Each is read locally by the worker, so the CA certificate and token must be copied to machine 2 |
| Loopback and free ports | `tests/faultinject/realproc_test.go:36`, `tests/internal/sectest/proxy.go:55`, `scripts/test-mixed-fleet.sh:119`, `scripts/test-mixed-fleet.sh:173` | Test harness only; kept as the one-machine layer |
| Binaries built in this checkout | `Makefile:12`, the real-process tests | Machine 2 needs a copied binary (G8) |
| The T1 wrapper and its sudo rule | `docs/runbooks/mcworker-rootless-docker.md` Steps 8 to 10 | Test-only, machine 1 only. Never installed on machine 2 |
| Images present where the coordinator allows them | ADR-0024 Section 5 "Multi-machine" | Two image stores can differ (G7) |

### 2.4 Gaps

Confirmed by code reading unless marked.

| ID | Gap | Evidence | Where handled |
|---|---|---|---|
| G1 | The certificate renewal loop computes its wait once (about 60 days) and arms one timer. Linux monotonic timers do not advance during suspend and do not follow clock changes [Inferred], so a laptop that sleeps a lot can pass the 90-day expiry before it renews. The expired certificate then fails in the TLS handshake [Executed: probe], so the worker retries forever and never sees the 401 that would stop it; only re-enrollment recovers it | `internal/worker/enroll.go:190`, `internal/pki/node.go:21` | Section 5.3, V3-4a |
| G2 | If the worker's clock is far enough ahead that a fresh certificate already looks due, each successful renewal is followed at once by another: the wait is `max(d, 0)` with no floor after a success [Inferred] | `internal/worker/enroll.go:190-194` | Section 5.3, V3-4a |
| G3 | No partition or reconnect test runs over TLS or with node certificates. No test covers a flapping link, worker-side latency, a changed coordinator address, or worker suspend | `tests/faultinject/realproc_test.go:36` uses `http://` | Section 6, V3-4b |
| G4 | The in-test proxy is not a faithful partition. In blackhole mode it reads and discards bytes, so TCP sees them acknowledged, and a connection opened during the blackhole never recovers. A real network drop leaves bytes unacknowledged and TCP resends them after healing | `tests/internal/sectest/proxy.go:21-23`, `tests/internal/sectest/proxy.go:198` | Section 7, V3-4d |
| G5 | The TLS handshake must finish within 2 s, because `net/http` uses the smallest of the three server timeouts. [Executed: probe] a 400 ms one-way delay connected (2.01 s for the whole request) and 800 ms failed | `internal/api/server.go:119-121` | Section 6 F4 |
| G6 | Any device that can reach the port can compete for the 256 connection slots; there is no per-address limit. Unauthenticated responses close the connection and a silent one is dropped after about 2 s, so the attacker must keep reconnecting | `internal/config/config.go:137`, ADR-0025 Sections 8.3 and 18 | Section 4.3 (firewall) |
| G7 | Placement does not know which images a node has | ADR-0024 Section 5 "Multi-machine" | OD-55 |
| G8 | The default worker build links to the C library and needs glibc 2.34 or newer [Executed: probe]. An older Mint may be below that [Inferred], and the binary would not start | `Makefile:12` | Section 8.1, V3-4c |
| G9 | A static build fixes G8 but uses Go's own resolver, which does not do mDNS, so `.local` names stop resolving (Go 1.27.4 `net/conf.go` comment) | Go standard library | OD-52 |
| G10 | Server certificate names, bind address and worker URL are each fixed at start. An address change needs up to three manual edits and restarts | `cmd/coordinator/ca.go:142`, `cmd/coordinator/main.go:153` | Sections 3.3 and 6 F5 |
| G11 | A proxy environment variable is ignored for loopback but applies to a LAN address, because the transport is cloned from Go's default | `internal/pki/pki.go:219` | Section 8.1 (runbook) |
| G12 | A worker that is already approved exits if its first registration fails, for example when it boots before the network is up | `internal/worker/client.go:327` | OD-56 |
| G13 | There is no runbook, service unit or uninstall procedure for a remote worker | `docs/runbooks/` has only the `mcworker` runbook | Section 8, V3-4c |

Not a gap: a partitioned worker keeps running its attempt until it hears otherwise, so a job can run twice. Delivery is at least once, and lease expiry means the coordinator lost trust, not that the worker stopped [Decided: ADR-0014 invariant 6, `AGENTS.md`].

## 3. Topology

### 3.1 Layout

[Proposed]

```
machine 1 (Zorin)                              machine 2 (Mint)
  PostgreSQL  127.0.0.1:5433
      ^ loopback only
  coordinator <LAN or VPN address>:8443  <---- worker (outgoing TLS 1.3, node certificate)
      ^                                         no listening port
  mc, optional local worker (same https URL)
```

- One coordinator. A second one stays out of scope because grace state is per process (SEC-028).
- Port 8443 is an example; `MINICLOUD_HTTP_ADDR` sets it.
- A worker on machine 1 is optional. It has its own enrollment and connects to the same LAN address, because the coordinator listens on that address only (Section 3.2). Its URL may use the IP address, which the certificate also carries, so machine 1 needs no hosts-file entry. It therefore loses its connection too when machine 1's Wi-Fi is off (Section 9.2, T4).
- No new setting, route or migration is needed for the topology.

### 3.2 Bind address

[Proposed] Bind to the one address machine 2 uses, not `0.0.0.0`. Machine 1 is a laptop that joins other networks, and a specific address is not served there unless that network happens to assign the same one. The cost: the coordinator fails to start while that address is absent, and must restart if the address changes.

*(Amended, ADR-0028 AM-9, V3-5d: when `MINICLOUD_AUTH_MODE=on` serves both home LAN and Tailscale — or loopback for a local worker — bind `0.0.0.0:8443` (or a comma-separated `MINICLOUD_HTTP_ADDR` list, V3-5h1) and restrict incoming traffic per interface and source address with `ufw`. One specific LAN address cannot exist in both places, and a `0.0.0.0:8443` bind also lets the machine 1 worker use `https://127.0.0.1:8443` without depending on Wi-Fi, reversing the V3-4 rejection of loopback in Section 9.2.)*

### 3.3 How the worker finds the coordinator

[Proposed] The certificate must contain exactly the host used in `MINICLOUD_COORDINATOR_URL`. [Decided: owner OD-52 A and B] The first two rows are used together: the router reserves machine 1's address, and machine 2 reaches it as `mc-coord` through its hosts file. The other rows are kept for comparison:

| Way | Example URL | Certificate `--host` | If machine 1's address changes |
|---|---|---|---|
| LAN IP, reserved in the router | `https://192.168.1.20:8443` | `192.168.1.20` | Prevented by the reservation. Otherwise: reissue, new bind address, new URL, restart both |
| Name in machine 2's hosts file | `https://mc-coord:8443` | `mc-coord` | Edit the hosts file and the bind address, restart the coordinator. No reissue, no worker restart |
| mDNS | `https://zorin.local:8443` | `zorin.local` | Nothing on machine 2, but needs the C-library build (G9) |
| Tailscale | `https://100.64.0.5:8443` | that address or the MagicDNS name | The address stays stable [Inferred] |

Issue the certificate with every name that may be used, for example `--host 192.168.1.20 --host mc-coord --host 127.0.0.1`. Adding a name later needs `issue-server --force` and a coordinator restart. Workers need no change, because they trust the CA and not the server certificate.

[Decided: V3-4e2] An address change needs no new certificate for the worker (it uses `mc-coord`, which T7 proved on 2026-12-18). `mc` on machine 1 does need a new server certificate if it uses the IP and the new address is not already in the certificate's SANs.

## 4. Security

### 4.1 What the code enforces

[Decided: merged code] A non-loopback listener requires `on`; `off` refuses to start (`internal/config/config.go:505`). `TestConfig_AuthMode_Address` covers it. With `on` there is no plain-HTTP listener, and every route except `/healthz`, `/readyz` and `POST /v1/enroll` needs a credential; enrollment checks its own one-time token (`internal/api/server.go:161-162`, `internal/api/server.go:206`).

### 4.2 A device on the same Wi-Fi

| It can | It cannot |
|---|---|
| See that the two machines talk, when, and how much | Read or change the traffic (TLS 1.3) |
| Reach the port, complete a server-only handshake, and call `/healthz` and `/readyz`; the second makes one database ping per call | Call a client, admin or worker route (401) |
| Send guesses to `POST /v1/enroll` | Enroll without a token, or get work while its node is pending approval |
| Compete for connection slots (G6), or drop traffic by spoofing addresses on the LAN | Make a worker accept a false coordinator: the CA check fails |
| Cause leases to expire, so jobs retry | Commit a result for another node's attempt |

Denial of service from the same network remains possible. The firewall rule narrows it; address spoofing on the LAN is not prevented. [Proposed: accepted risk for a home network; OD-52 C reduces it]

### 4.3 Rules

[Proposed]

1. **Firewall on machine 1 (the owner runs it; needs root and machine 2's address).** Allow only machine 2 to reach the port (its address should be reserved in the router as well, because the rule names it), for example `sudo ufw allow from 192.168.1.30 to any port 8443 proto tcp`, with incoming traffic denied by default. The runbook first shows how to read the current rules and how to undo the change.
2. **PostgreSQL stays on `127.0.0.1`.** No step ever gives machine 2 a database URL. The two-machine run proves it: a connection from machine 2 to port 5433 must fail.
3. **What is copied to machine 2:** the worker binary, `ca.crt` and a short-lived enrollment token file with mode 0600. **Never** `ca.key`, the server key, an API token or `.env`.
4. **Issue the token for one node, expiring in 1 hour**, and compare the fingerprint shown on both machines before approving (ADR-0025 Section 6.2).
5. **Lost or stolen machine 2:** `mc admin node revoke <node_id>`. Its next request gets 401 (ADR-0025 Section 18).
6. **Never clone machine 2's disk after first start:** the copy shares its `node_id` (ADR-0022 Section 13 T7).

No per-address connection limit is proposed. The firewall already reduces the callers to one machine, and ADR-0025 Section 8.3 gives the reason not to keep a per-address table.

## 5. Clocks

### 5.1 Who uses which clock

[Decided: merged code]

| Decision | Clock | Effect of skew on machine 2 |
|---|---|---|
| Lease expiry, sweep, retry time, assignment expiry, telemetry freshness, token expiry | PostgreSQL, on machine 1 | None |
| Renewal interval, task timeout, delivery budget, backoff | Worker's elapsed time | None from skew; suspend stops it [Inferred] |
| Is the node certificate valid | Coordinator process, machine 1 | None |
| Is the server certificate valid | Worker's wall clock | Yes (5.2) |
| When to renew the node certificate | Worker's wall clock | Yes (G1, G2) |
| Container deadline reaper | Worker's wall clock against its own Docker daemon (`internal/executor/container/reaper.go:143`) | Skew has no effect, since both are on machine 2. A forward step larger than the remaining time plus two leases could remove a live container [Inferred] |

### 5.2 Tolerance

[Inferred from `internal/pki/pki.go:34-36`]

- **Worker behind:** up to 5 minutes is always safe. Beyond that, a certificate issued more recently than the skew is "not yet valid" and the worker cannot connect. An old laptop with a dead clock battery can start years behind.
- **Worker ahead:** fine until the server certificate looks expired (1 year from issue). From about 60 days ahead, G2 applies.
- Both failures are closed: no connection and no wrong commit. The job stays queued, or is swept and retried.

### 5.3 Design

[Proposed]

1. **Fix G1 and G2 in the renewal loop (V3-4a):** wait at most 1 hour at a time and recompute the due time after each wait; after a successful renewal, wait at least 1 hour before the next. No new setting: the existing 1-hour constant `renewRetryMax` is reused.
2. **Check:** `timedatectl` on both machines must show the clock as synchronized before enrollment. The two-machine script compares the clocks and refuses a difference over 60 s [Proposed; placeholder].
3. **No skew detection in the protocol.** No scheduling decision reads the worker's clock, so a warning would be the only use.
4. **SEC-065** stays harmless while the coordinator and PostgreSQL share machine 1. V3-4e records that condition.

## 6. Network faults

Defaults used below: lease 30 s, renewal every 10 s, sweep every 5 s, heartbeat every 2 s, worker timeout 10 s, startup and outage grace 30 s, worker HTTP timeout 15 s, result delivery budget 60 s [Decided: `internal/config/config.go`, `internal/worker/client.go:38`, `internal/worker/client.go:238`]. The outcomes are [Decided: ADR-0014 and the cited code]; the timings are [Inferred], not measured.

**Invariants for every fault:** at most one accepted result per job; a swept attempt never becomes current again; every job ends in a terminal state once the link heals; no process crashes; a worker that was approved needs no new enrollment.

| ID | Fault | Expected behaviour | What proves it | Gap |
|---|---|---|---|---|
| F1 | Full partition **shorter** than the lease | Renewals fail and retry without aborting the task (`internal/worker/client.go:938`). The next renewal after healing extends the lease. Attempt 1 commits. The worker may show `UNHEALTHY` after 10 s and recovers on its next heartbeat | Attempt 1 `COMPLETED`, no second attempt, no `LEASE_EXPIRED` event | G3. A cut of up to about 10 s always leaves a renewal before expiry; from 10 s to 30 s the outcome depends on when it starts, so the test fixes the start just after a renewal |
| F2 | Full partition **longer** than the lease | The sweep marks attempt 1 `LOST`, the job retries on another worker, and the healed worker gets 409, aborts and reports nothing (`internal/worker/client.go:856-857`) | Attempt 1 `LOST`, attempt 2 `COMPLETED`, one result row, the abort line in the worker log | G3. Both attempts may run at the same time |
| F2b | The task **finishes** during a long partition | Delivery is retried for 60 s. Healed before the sweep: accepted. After the sweep: 409 and at most one late-result diagnostic. Beyond 60 s: the worker drops the result and the job retries | Event list and attempt states | None; the work is repeated |
| F3 | Coordinator restarts while the worker is cut off | Startup grace delays the sweep for 30 s. Healed within it: the lease is renewed and attempt 1 commits. Still cut off: swept as in F2 | Two subtests: heal inside and after the grace | G3. `TestFault_CoordinatorKill9_StartupGrace_SurvivingCommit` covers the restart without a partition |
| F4 | Flapping link; slow link | Flapping: each up period long enough for one renewal keeps the lease, otherwise F2. Slow: works while the handshake fits in 2 s (G5) and each request in the 5 s read and 10 s write limits. Beyond that the worker cannot connect and its jobs go elsewhere | Flap: one accepted result, worker `HEALTHY` at the end. Slow: success at 200 ms one-way, a clean failure at 1500 ms, recovery when the delay ends | G3, G5. No timeout change is proposed: a LAN or VPN is expected to be far below the limit [Inferred] |
| F5 | Coordinator address or DNS changes | Every attempt to connect fails until the name resolves to the new address. With a name in the URL, the next connection resolves it again and the worker needs no restart [Inferred]. With an IP address, its URL must be changed. A certificate without the new name is refused | Refusal with the wrong certificate, then recovery after reissue; on two machines, the hosts-file change | G10. Changing name resolution needs root, so one machine covers only the certificate part |
| F6 | Worker machine sleeps and resumes | Shorter than the remaining lease: continues. Longer: as F2 on resume. The task timeout does not count the sleep [Inferred] | Real suspend by hand (**needs machine 2**). `SIGSTOP` and `SIGCONT` on one machine show the process part only, since timers keep running | G1 |
| F7 | Machine 1 sleeps and resumes | The sweeper sees a database-time gap over three intervals and opens the 30 s outage grace, so leases are not expired at once (`internal/coordinator/sweeper.go:224`) | Real suspend by hand, during the two-machine run | The grace has a cooldown, so two sleeps close together may expire leases |

## 7. How faults are injected

| Method | Root | Fidelity | Risk to the machines | Use |
|---|---|---|---|---|
| In-test proxy on loopback (`tests/internal/sectest/proxy.go`) | no | Medium (G4) | None | All automated tests |
| Real processes with `SIGKILL`, `SIGSTOP`, `SIGCONT` | no | High for crash, low for sleep | None; only processes the test started | F3, part of F6 |
| Turning Wi-Fi off and on, or suspending, by hand | no | High | That laptop is offline until it is turned on again | Two-machine run |
| `nft` or `iptables` drop rule on machine 2 | **yes** | Highest, and scriptable | A wrong rule can cut the machine off | Not used (OD-54 A) |
| `tc netem` | **yes** | Highest for delay and loss | As above | Not proposed |

[Proposed]

- **One machine first.** Protocol behaviour is proven by repeatable tests on loopback. The two-machine run then confirms what loopback cannot show: a real network stack, two clocks and real suspend.
- **No network change on machine 1 by any agent or script**, at any time. The firewall rule of Section 4.3 is the owner's.
- **Which side loses Wi-Fi matters.** With Wi-Fi off on machine 2, its worker gets immediate errors while the coordinator sees silence. With Wi-Fi off on machine 1, machine 2's worker sees the silence, but machine 1 normally loses its LAN address, so a worker on machine 1 is cut off as well [Inferred]. The run does both.
- **Faults on machine 2 are made by hand, without root** [Decided: owner OD-54 A]. No `nft` rule is written.

## 8. Operating machine 2

All of this section is [Proposed] and **needs machine 2**, except writing the runbook and building the binary.

### 8.1 Install

1. **Check** (read-only): Mint release, `uname -m`, `ldd --version`, `timedatectl`, free disk, and that `env | grep -i proxy` is empty (G11). For containers (later, OD-53) also the preflight in `docs/runbooks/mcworker-rootless-docker.md` Step 1.
2. **Build on machine 1** with `CGO_ENABLED=0`, which gives a statically linked worker [Executed: probe] and removes the glibc requirement (G8). V3-4c adds a `make` target for it; `make build` does not change.
3. **Copy** the files listed in Section 4.3 item 3 by USB stick or `scp`, and compare SHA-256 sums. Machine 2 needs no Go toolchain and no checkout.
4. **Containers only, not in the first setup** [Decided: owner OD-53 A]: runbook Steps 1 to 7 on machine 2, not Steps 8 to 10. The worker then runs as `mcworker`, the only account that can reach that Docker socket (ADR-0024 Section 10.3).
5. **Settings:** `MINICLOUD_COORDINATOR_URL`, `MINICLOUD_CA_FILE`, and an explicit `MINICLOUD_WORKER_ID` such as `mint-1`. Without an ID the name changes at every start (`cmd/worker/main.go:99`), so drain and container cleanup cannot follow it.
6. **Enroll and approve:** `mc admin enroll-token create` on machine 1, `worker enroll` on machine 2, compare fingerprints, `mc admin node approve`.
7. **Start** by hand for the two-machine run, after the network is up (G12). A systemd service follows once that run has passed [Decided: owner OD-56 C]. A revoked worker and a failed first registration both exit with status 1 (`cmd/worker/main.go:124`), so the unit cannot tell them apart by exit code: it must limit restarts, and wait between them long enough for the network to come up.
8. **Smoke test:** `mc workers` shows `mint-1` `HEALTHY`, and one job runs on it.

### 8.2 Upgrade

The ADR-0026 Section 7.5 procedure, run from machine 1 except the file copy: drain with `--wait`, stop, replace the binary, start with the same worker ID, undrain. Keep the previous binary until the smoke test passes. An upgraded coordinator and an older worker may coexist (ADR-0026 Section 5).

### 8.3 Uninstall

Drain, stop, `mc admin node revoke <node_id>`, remove the service if there is one, the worker's state directory, the CA file and the binary, then the firewall rule on machine 1. For containers also runbook Step 11. The database keeps the node's history.

## 9. Testing plan

Every test in this section is designed, not executed.

### 9.1 One machine, automated

[Proposed] Real coordinator and worker binaries with `on`, node certificates, the proxy between them, the agent's own database and the 3 s lease of the existing real-process tests. The planned names start with `TestFault_`, so they run in `make test-security` and must be added to `tests/security-tests.list`. `make gate` compiles them and reports them as skipped without a database. The V3-4a unit tests need no database and do run in `make gate`.

| Test | Fault | Positive control or mutant that must make it fail |
|---|---|---|
| `TestWorker_CertRenew_ClockJump` (planned test, fake clock) | G1 | Restore the single long timer: no renewal after the wall clock jumps past the due time |
| `TestWorker_CertRenew_NoHotLoop` (planned test, fake clock) | G2 | Remove the 1-hour floor: more than one renewal request in the window |
| `TestFault_TLS_PartitionShort_AttemptSurvives` (planned test) | F1 | Keep the partition past the sweep: attempt 1 must become `LOST` |
| `TestFault_TLS_PartitionLong_RetryAndLate409` (planned test) | F2, F2b | Heal before expiry: no second attempt. Mutant: accept a commit on a `LOST` attempt |
| `TestFault_TLS_CoordinatorRestartDuringPartition` (planned test) | F3 | Set startup grace to its minimum and heal after it: attempt 1 must be swept |
| `TestFault_TLS_FlappingLink` (planned test) | F4 | Up periods too short for a renewal: the attempt must be swept |
| `TestFault_TLS_SlowLink` (planned test) | F4 | The 1500 ms subtest must fail to connect, which proves that the delay is applied |
| `TestFault_TLS_ServerNameChange` (planned test) | F5 | Certificate without the used name: no request reaches a handler. Mutant: skip server verification in the worker's transport |
| `TestFault_TLS_WorkerFrozen` (planned test) | F6, process part | Freeze for less than the lease: attempt 1 commits |

Each partition test also checks that the proxy really carried traffic before the fault and none during it, so a proxy that was bypassed cannot pass.

### 9.2 Two machines (needs machine 2)

[Proposed] A script on machine 1, with the name `scripts/test-two-machine.sh`, modelled on `scripts/test-mixed-fleet.sh`: own test database, new schema per run, the heavy lock, full cleanup on exit. It never logs in to machine 2 and never changes a network setting. It prints each manual step, waits for the **database** to show the expected state, and fails on a timeout. It is not part of `make gate` or any default target.

| Step | Evidence | Positive control |
|---|---|---|
| T0 Preconditions | `on`; certificate names; clock difference; port 5433 refused from machine 2 | Port 8443 is reachable from machine 2 in the same check, so "refused" is not just a dead network |
| T1 Enroll, approve, run a job | The job's attempt belongs to a node ID different from machine 1's | Before approval the job stays `QUEUED` |
| T2 Wi-Fi off on machine 2 for less than the lease | Attempt 1 `COMPLETED` | The worker is seen `UNHEALTHY` during the cut |
| T3 Wi-Fi off on machine 2 for longer than the lease | Attempt 1 `LOST`, the job finishes on another worker, one result | The same job without a cut finishes on attempt 1 |
| T4 Wi-Fi off on machine 1 for longer than the lease | **Both** workers are cut off. During the cut: attempt 1 `LOST`, the job waits in the queue, no attempt 2. After Wi-Fi is back: machine 2's worker aborts attempt 1 on the 409, attempt 2 runs on **either** worker and is `COMPLETED`, one result | The script records that the LAN address was gone during the cut; the same job without a cut finishes on attempt 1 |
| T5 Coordinator killed while machine 2 is cut off | As F3 | A job on the machine 1 worker, whose link is not cut, commits on attempt 1 after the same restart |
| T6 Suspend machine 2, then machine 1 | As F6 and F7 | Wall time of the gap is recorded on both machines |
| T7 Address change (machine 2 uses the name, OD-52) | Worker recovers without a restart | Before the hosts-file change it stays disconnected |
| T8 Drain, upgrade, undrain | ADR-0026 Section 7.5 sequence | No attempt is given to the drained worker |
| T9 Revoke the node | Worker stops with the rejection error | The same worker finishes a job just before the revoke |

T3 needs a second worker, which runs on machine 1. All steps use in-process tasks [Decided: owner OD-53 A].

**Notes for V3-4d on T4** (audit finding F-1) [Inferred; the run must confirm them]:

- Turning Wi-Fi off normally removes machine 1's LAN address, so the machine 1 worker cannot take over during the cut as it does in T3. The script must not wait for attempt 2 before it asks for Wi-Fi to be turned on again.
- Giving the machine 1 worker a loopback URL was considered and rejected: the coordinator listens on the LAN address only (Section 3.2), so this would need a `0.0.0.0` bind that the real setup does not have.
- The script reads the database over `127.0.0.1`, so it can check the cut while it lasts. `mc` uses the LAN address and cannot.
- If the address stays during the cut, the step is not a valid T4: the machine 1 worker can finish the job, as in T3. The script reports this instead of passing.
- The router reservation should bring the same address back, and the coordinator's open listener should then work without a restart. If a restart is needed, record it as a finding.

T7 must force a change that the reservation normally prevents: the owner changes the reservation, restarts the coordinator with the new bind address, edits the hosts file on machine 2, and puts everything back afterwards.

**Exit criterion.** "Partitions and reconnects tested" is met when Section 9.1 passes under `make test-security` **and** T0 to T5 have one recorded passing run with real output. Until then the claim is limited to "partitions and reconnects tested on one machine over mTLS". That narrower claim does not close V3-4: V3-4 waits for the real two-machine run [Decided: owner, 2026-12-17].

## 10. Storage and compatibility

[Proposed] No migration, no schema change, no new route or field, and no new dependency. `/v1` is unchanged. `off` keeps its behaviour and stays the default in V3-4.

## 11. Slicing

[Proposed] Each slice is one build plus one audit, with `make gate` green at every merge. The audit goes to the agent that did not build the slice.

All owner questions are answered (Section 14), so no slice waits for one.

| Slice | Content | Needs machine 2 | Needs first |
|---|---|---|---|
| V3-4a | Renewal loop fix for G1 and G2, two unit tests | no | — |
| V3-4b | One-machine fault tests over mTLS (Section 9.1), list and fault-plan entries | no | — |
| V3-4c | Static worker build target; runbook for a remote worker (Sections 4.3, 5.3 item 2 and 8), for in-process tasks and a start by hand | no to write it | — (OD-52, OD-53, OD-56 answered) |
| V3-4d | Two-machine script, the recorded run, and corrections to the runbook from that run | **yes** | V3-4b and V3-4c merged (OD-54 answered) |
| V3-4e | systemd unit for the worker (OD-56 C) with a short test: starts at boot, recovers when the network is late, does not restart forever after a revoke. Amendments of Section 13, build record in this ADR, state and roadmap | **yes**, for the unit test | V3-4d merged with a passing run (OD-55 answered) |

V3-4a, V3-4b and V3-4c can start now. V3-4a comes first because V3-4b keeps workers running against it. The script in V3-4d can be written and checked for syntax without machine 2, but must not be reported as executed.

## 12. Consequences

[Proposed]

- **Good:** the first remote worker needs one small code fix, no protocol change and no schema change. Most of the evidence is repeatable on one machine. The database is never exposed.
- **Cost:** certificate and address handling is manual. The two-machine run needs a person at both laptops and is not repeatable in automation.
- **Limits that stay:** one coordinator; if machine 1 is off, nothing is scheduled; duplicate execution during long partitions; denial of service from the same network (Section 4.2); links whose handshake takes over 2 s do not work.

## 13. Proposed amendments (not applied here)

| ID | Target | Change | Slice |
|---|---|---|---|
| AM-1 | `docs/security/test-plan.md` Section 3.2, "Network Partition / Split-Brain" row | Set to executed with test names. Correct "drop execution context": a worker aborts when it hears 409 after healing, not during the partition | V3-4b, then V3-4d |
| AM-2 | `docs/fault-injection-plan.md` | Add scenarios F1 to F7 with their tests | V3-4b |
| AM-3 | ADR-0025 Section 4.5 | Renewal waits at most 1 hour at a time and recomputes the due time | V3-4a |
| AM-4 | `docs/configuration.md` `on` runbook | Several `--host` values, bind address advice, link to the remote-worker runbook | V3-4c |
| AM-5 | `docs/security/findings.md` SEC-065 | Revisited: harmless while the coordinator and PostgreSQL share one machine; reopen if they are separated | V3-4e |
| AM-6 | ADR-0024 Section 5 "Multi-machine" | Record the answer to OD-55 | V3-4e |
| AM-7 | `docs/security/threat-model.md` | Add the same-network attacker of Section 4.2 | V3-4e |
| AM-8 | `docs/roadmap.md`, `docs/PROJECT_STATE.md` | V3-4 status and the exact claim proven (Section 9.2) | V3-4e |

## 14. Owner questions

The owner answered every question below on 2026-12-17. The options are kept as they were asked; the answer follows each recommendation.

### OD-52: How machine 2 reaches machine 1

- **A. LAN address, reserved in the router.** Example: the router always gives machine 1 `192.168.1.20`; the worker uses `https://192.168.1.20:8443`. Consequences: nothing to install and no third party; works only while both laptops are on the same home network; needs access to the router's settings.
- **B. LAN with a name in machine 2's hosts file.** Example: `192.168.1.20 mc-coord` in `/etc/hosts` and `https://mc-coord:8443`. Consequences: as A, but an address change needs one edited line on machine 2 and a new bind address on machine 1, with no new certificate. One root edit on machine 2. This is also the only LAN option that can run step T7.
- **C. Tailscale.** Example: `https://100.64.0.5:8443` from any network. Consequences: works away from home, with a stable address, and the port is not open on the Wi-Fi at all; but it needs a third-party account and a root service on both machines, and cluster reachability then depends on that account.
- **D. mDNS name.** Example: `https://zorin.local:8443`. Consequences: follows address changes by itself; needs the C-library build, so it fails if machine 2's glibc is older than 2.34, and some routers block mDNS.

Recommendation: **B**, together with the router reservation if it is easy. It has no third party and the cheapest recovery. Changing to C later needs only a new certificate and URL.

**Owner answer, 2026-12-17: A and B together.** The router reserves machine 1's address, and machine 2 uses the hosts-file name `mc-coord` (Section 3.3).

### OD-53: What machine 2 runs first

- **A. In-process tasks only, containers later.** Example: machine 2 runs the built-in `sleep` and hash tasks under an ordinary account. Consequences: no Docker setup on an unknown old laptop; network faults are tested without Docker as a second cause of failure; container jobs on machine 2 stay unproven.
- **B. Containers from the start.** Example: set up `mcworker` and rootless Docker, pull the pinned busybox image, run a container job in T1. Consequences: proves the real use; more root steps before the first test; fails if the old laptop lacks cgroup v2 or the needed controllers.
- **C. In-process first, then containers as a second part of the same slice.** Example: T0 to T9 in-process, then T1 and T3 again with a container. Consequences: both are proven, but V3-4 cannot close until Docker works on machine 2.

Recommendation: **A**. The exit criterion is about the network, and containers are already proven on machine 1.

**Owner answer, 2026-12-17: A.** In-process tasks only on machine 2 at first; containers later.

### OD-54: Which fault methods are allowed on machine 2

- **A. By hand only, no root.** Example: the script prints "turn Wi-Fi off on machine 2 now" and waits. Consequences: no risk to the machine's configuration; timing is accurate to a few seconds; needs a person present.
- **B. Also one root `nft` rule that removes itself.** Example: drop traffic to `192.168.1.20:8443` for 45 s, with the removal timer started first. Consequences: exact timing and a true silent drop on the worker's side; the owner runs a root command, and a mistake can cut the laptop off until reboot.
- **C. A userspace proxy on machine 2.** Example: the worker connects to a small local proxy that can stop forwarding. Consequences: no root and exact timing, but it repeats the one-machine test and its limits (G4), and needs a new program.

Recommendation: **A**. Exact timing is already covered by the automated tests.

**Owner answer, 2026-12-17: A.** Faults by hand on machine 2, no root.

### OD-55: Container images on several machines

Matters only once a second node runs containers.

- **A. Same images everywhere, by procedure.** Example: the runbook has the owner pull every allowlisted digest on each container node. If one is missing, the worker declines with `container_unavailable` and another node may take the job. Consequences: no code; a forgotten pull costs declines, and a job no node can run ends at the decline cap.
- **B. Nodes report their images and placement uses that.** Example: machine 2 reports only busybox, so a Debian job goes to machine 1. Consequences: correct placement; an additive contract field, a scheduler change and a schema change for two nodes.
- **C. One container node only.** Example: only machine 1 advertises `container`. Consequences: the question disappears; machine 2 never runs containers.

Recommendation: **A**. The decline path already handles the mistake safely.

**Owner answer, 2026-12-17: A.** The same images on every container node, by procedure.

**How big B would be** (the owner asked). [Proposed: future work, no decision; an estimate from code reading, nothing was built.] Medium: two slices, each with its own audit, roughly 300 to 500 lines of production code and 600 to 1000 lines of tests.

- **Worker:** check every allowlisted image. Today the self-check stops at the first one present (`internal/executor/container/selfcheck.go:95`), so a node that lacks one image still advertises `container`. The worker must also register again when its list changes.
- **Protocol:** one optional, bounded list in worker registration. A worker that does not send it keeps today's behaviour.
- **Database:** one migration, for the images of a worker and for the image of a job. The job's image is inside the payload, which is stored as bytes, so SQL cannot filter on it today.
- **Scheduling, the largest part:** the same rule in at least six PostgreSQL statements and seven in-memory checks that filter on `supported_tasks` today, in both dispatch modes, plus a reason to show when no node has the image.
- **For comparison:** V3-3c2 (capability refresh, PR #166) added 625 lines in 13 files, tests included, with no migration and no new placement rule.

B is worth its cost only if container nodes must hold different images.

### OD-56: How the worker starts on machine 2

- **A. By hand in a terminal.** Example: the owner runs the worker before a test. Consequences: simplest and visible; after a reboot nothing runs, and starting before the network is up makes it exit (G12).
- **B. A systemd service with automatic restart.** Example: a unit with `Restart=on-failure` starts the worker at boot and retries until the network is up. Consequences: solves G12 without code; one unit file to write and review; a revoked worker must not restart in a loop, so the slice must check its exit code or limit restarts.
- **C. A first, B after the two-machine run passes.** Example: run T0 to T9 by hand, then install the unit. Consequences: no service in the way of the tests; the unit itself needs a short test of its own later.

Recommendation: **C**.

**Owner answer, 2026-12-17: C.** By hand for the tests; a systemd service after the two-machine run passes (slice V3-4e).

### If machine 2 is never ready

Asked in Section 15 of the proposed version: does V3-4 close with the claim "tested on one machine over mTLS", or wait?

**Owner answer, 2026-12-17: wait.** V3-4 stays open until the real two-machine run has passed (Section 9.2). Machine 2 is expected on 2026-12-18.

## 15. What this ADR could not decide

[Open] The owner questions are answered (Section 14). These items stay open:

- **Whether machine 2 is usable:** its glibc, cgroup version, Wi-Fi and clock battery are unknown. Until it is ready, V3-4d cannot run and V3-4 stays open.
- **Real numbers:** round-trip time, recovery time after healing, and loss on the owner's Wi-Fi. They exist only after V3-4d.
- **How timers behave across a real suspend on either laptop.** G1, F6 and F7 rest on documented Linux behaviour and were not run.
- **Whether `off` survives, or the default changes.** ADR-0025 Section 12 leaves it until V3-4 exists. This ADR keeps both as they are.
- **A second coordinator (SEC-028), or PostgreSQL on another machine.** Out of scope.

## 16. Build record (V3-4a to V3-4e and two-machine run)

[Decided: V3-4e2] Merged slices:

- **V3-4a** (PR #171 `50c24bc`): certificate renewal loop waits at most 1 hour at a time and recomputes the due time (G1, G2).
- **V3-4c** (PR #172 `ca494c6`): static worker build target (`build-worker-static`) and remote-worker runbook (`docs/runbooks/remote-worker.md`).
- **V3-4d** (PR #173 `41bfb9f`): two-machine test script (`scripts/test-two-machine.sh`).
- **V3-4b** (PR #174 `4f18290`): one-machine network fault tests over mTLS (Section 9.1, F1–F6).
- **V3-4e** (PR #175 `eb0d064`, [Decided: orchestrator]): `deployments/systemd/minicloud-worker.service` (`Restart=on-failure`, `RestartSec=30`, `StartLimitBurst=5`, `StartLimitIntervalSec=600`), two-machine run record, script fixes, and ADR-0027 Section 13 amendments.

**Two-machine run (2026-12-18, `main` `4f18290`):** recorded in [2026-12-18-two-machine.md](../runs/2026-12-18-two-machine.md) (V3-4e1).

- **PASS:** T0, T1, T2, T5a, T5b, T7, T8, T9.
- **PASS on a later try:** T3 (try 2), T4 (try 3), T6b (try 2).
- **FAIL:** T6a.

**Owner decision 2026-12-18 (A):** accept the run. T6a is recorded as a hardware limit of machine 2: the Mint laptop rebooted instead of resuming. The first half of T6a (the job `LOST`, then finished once by machine 1) passed. Overall: no job failed, and none had two successful attempts, in any step.

**systemd service checks (2026-12-18, `main` `eb0d064`, owner-run, orchestrator-recorded; [2026-12-18-two-machine.md](../runs/2026-12-18-two-machine.md#systemd-service-checks-v3-4e-runbook-part-6)):** runbook Steps 2–16 and Part 6 all passed on Mint (`mint-1`):

- **Boot:** PASS (`sudo reboot` without login; `mint-1` `HEALTHY` at 15:11:31).
- **Late network:** PASS (Wi-Fi off, service restarted, Wi-Fi on after 90 s; `NRestarts=0`, `active`, `HEALTHY` later in the session).
- **Revoke:** PASS (service stopped with `Start request repeated too quickly`, `failed`, `NRestarts=4`, 3 starts in 5 min after boot + check 2 manual restart + 3 automatic restarts reached `StartLimitBurst=5` in 600 s; re-enrolled and `HEALTHY` at 15:27:00).

V3-4 is complete.
