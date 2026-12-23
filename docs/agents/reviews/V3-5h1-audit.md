# Review V3-5h1

Commit reviewed: `127acc4` (`origin/agent/gemini/V3-5h1`; merging `origin/main` `b73ae20` was a no-op). Audit branch `agent/claude/V3-5h1-audit`.
Verdict: CHANGES REQUIRED. The two required code changes (F1 and F2) are already made on the audit branch, each with a test and a mutation proof. The remaining findings are minor.

Spec: 236 (V3-5h1-audit), against ADR-0028 Section 18.2 (RA-1, RA-2, RA-4, RA-5) and spec 232.
Labels: **executed**, **confirmed by code reading**, **inferred**, **designed, not executed**.

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `TestConfig_HTTPAddr_ListTable`, `TestMultiAddr_BothAnswerAndStopClosesBoth`, `TestMultiAddr_SecondInUseNamesItAndReleasesFirst`, `TestMultiAddr_SharedMaxConnsAcrossTwoAddresses`, `TestCA_InitForceRefusesSecondAddressInUse`, `TestServe_TLSListener` pass | `go test -race -count=1 ./cmd/coordinator/ ./internal/config/` (after F1/F2) | `ok` for both packages | yes |
| Gemini M3 (`coordinatorStopped` loop `addrs[:1]`) is killed | my mutant A7, same change | KILLED: `TestCA_InitForceRefusesSecondAddressInUse` fails | yes |
| Gemini M1 (`IsLocalOnlyAddrs` true if any entry is loopback) is killed | my mutant A5 is stricter: only the first entry is checked | KILLED: `TestConfig_HTTPAddr_ListTable`, `TestAuditHTTPAddr_OffCannotBeBypassed` | yes (stricter variant) |
| `TestMultiAddr_SharedMaxConnsAcrossTwoAddresses` proves one shared cap | read + executed | It passes, but it never noticed that the cap lost one slot per idle address (F2), and its 50 ms sleep is a timing dependency (item 7) | partly |
| "logs `addr` and `addrs` at startup", "A single address behaves as before" | real binaries, origin/main vs. this branch (item 6) | same exit codes; the log line gains `addrs` and the bind-failure message changed (F4) | partly |
| gate / test-db / test-security | see "Gates" below | see below | yes |

## Findings

### F1 (major, executed; fixed on this branch): a listener failure can keep the coordinator running forever
- **Location**: `cmd/coordinator/main.go` (V3-5h1: the `serveErr` branch calls `server.Shutdown(context.Background())`).
- **Evidence**: `TestAuditServeUntilStopped_ListenerFailureStopsWithinGrace` (`cmd/coordinator/multi_addr_audit_test.go`). One listener returns a permanent `Accept` error while a request on the other listener is stuck in its handler. Before the fix (the same logic, extracted unchanged into `serveUntilStopped`): `viaSignal=false: still running 5 s after the trigger with a 300 ms limit (hangs on the open request)`. `Shutdown` has already closed every listener at that point, so the coordinator serves nothing, never exits, and systemd never restarts it.
- **Severity**: major. The trigger is rare, because `http.Server` retries temporary `Accept` errors such as EMFILE and only a permanent listener error ends `Serve`. The impact is a dead coordinator that looks alive to systemd.
- **Fix (made)**: `serveUntilStopped(server, lns, sig, grace)` applies the same `shutdownGrace` (10 s) after a signal and after a listener failure. It returns the listener failure, or a shutdown error, so `main` exits 1. The test checks both paths (a stop within the limit, and an error returned). Mutants A3 (no limit on the failure path) and A4 (a failure exits 0) are KILLED.

### F2 (major, executed; fixed on this branch): an idle address holds a slot of the shared cap and can lock another address out
- **Location**: `internal/api/limits.go` `limitListener.Accept` (V3-5h1 took the slot before `l.Listener.Accept()`).
- **Evidence (before the fix, executed)**:
  - `MINICLOUD_MAX_CONNS=1` (valid: the setting only has to be positive) with two addresses: `TestAuditMultiAddr_IdleAddressCannotLockOutAnother` failed 3 runs in 3. Request 1 to one address got `context deadline exceeded`, because the other, idle listener held the only slot. The lock-out lasts until the idle address itself serves a connection.
  - MaxConns equal to the number of addresses (2): `TestAuditMultiAddr_CapIsSharedNotSplit` failed with `10 of 10 trials: a second concurrent connection on one address was not served (MaxConns 2, other address idle)`. Each address effectively got 1 connection, not a shared 2.
  - In general, with k addresses a busy address gets MaxConns − (k − 1) slots. At the default 256 with 2 addresses that costs 1 slot, which hardly matters. The full lock-out happens at MaxConns < k.
- **Now versus V3-5k**: the full lock-out (MaxConns < k) and the split cap could not wait for V3-5k, so they are fixed here. RA-3 (per-address limits and the authentication-failure ban) is still V3-5k's job and is unchanged.
- **Fix (made)**: `Accept` first accepts the connection, then takes a slot; when the listener closes during the wait, it closes that connection. While the cap is full, each listener holds at most one accepted connection waiting for a slot (at most k above the cap); the rest stay in the kernel backlog as before. After the fix, both tests pass `-race -count=3`. Mutant A1 (the V3-5h1 order) is KILLED by `TestAuditMultiAddr_CapIsSharedNotSplit`. A2 (no slot at all) is KILLED by `TestMultiAddr_SharedMaxConnsAcrossTwoAddresses`. `go test -race ./internal/api/` passes.

### F3 (minor, executed; fixed on this branch): `TestMultiAddr_SharedMaxConnsAcrossTwoAddresses` depended on a 50 ms sleep
- **Evidence**: with the sleep set to 0, after F2, `go test -race -count=20` gave `1` failure. When a held connection has not been accepted yet, the "must block" third request takes the free slot. Before F2 the same race was hidden by the lock-out.
- **Fix (made)**: the test wraps each listener in `acceptSignal` and waits until `Accept` has returned both held connections (each then holds its slot). Result: `flock … go test -race -count=100 -run TestMultiAddr_SharedMaxConnsAcrossTwoAddresses` gave `ok` (21.3 s). The test's 200 ms "must not be served" check is a negative timeout: a slow machine can only make it pass, never fail falsely.

### F4 (minor, executed): a single address does not behave exactly as before (log line and bind-failure message)
- **Evidence**: memory driver, one address, real binaries built from `origin/main` and this branch:
  - Start and SIGTERM: both print `{"status":"ok"}` for `/healthz`, exit `0` and log `coordinator stopped cleanly`. The start line was `{"msg":"coordinator listening for requests","addr":"127.0.0.1:42999"}` and is now `…,"addr":"127.0.0.1:35339","addrs":["127.0.0.1:35339"]}`.
  - Port already in use: both exit `1`. Before: `coordinator listening for requests`, then `"msg":"http server failed","err":"listen tcp …: bind: address already in use"`. Now: no "listening" line, and `"msg":"failed to bind coordinator listener","err":"listen 127.0.0.1:39351: listen tcp …"`.
- **Assessment**: the exit codes are the same and the new order is better (nothing claims to be listening before it binds), but it is not "exactly as before". Anyone matching `http server failed` for a bind failure must change. **Suggested fix**: none in code. Write the change down in the handoff and `docs/configuration.md` (I did not change these, because they are the builder's documents).
- **Decision (orchestrator, 2026-12-23)**: accepted as it is; no change needed. The same decision accepts F1 to F3 as fixed. F6 is handled in V3-5k.

### F5 (minor, executed; fixed on this branch): `remote-access.md` left out two things an admin needs
- I followed Sections 3–6 word for word against a real coordinator (`MINICLOUD_AUTH_MODE=on`, Postgres schema `ra2audit` in `minicloud_claude_test`, `MINICLOUD_HTTP_ADDR="127.0.0.1:P1, 127.0.0.1:P2"`, the admin on address 1 and the developer on address 2). Every command worked as written: client create, token create into a `0600` file (`600 48 bytes`), the developer's `mc.env` with `$HOME`, `mc submit` (`QUEUED`), enroll-token create, `worker enroll --token-file --display-name`, node list, node approve with `--fingerprint`, token list, client list, client revoke (`client disabled`). After that the developer's `mc submit` got `HTTP 401 … UNAUTHENTICATED` straight away. Node revoke and `audit --since 24h --limit 100` (8 events, `admin.bootstrap` … `node.revoked`) also worked. The rehearsal script was a throwaway in my session scratchpad (it ran in `~/mc-mut-claude/ra2.*`, which it removed, and it dropped the schema afterwards).
- **Gap 1**: `node approve <id> --fingerprint …` without `--yes` asks `Approve? [y/N]`. The runbook does not say it will ask. Fixed: one sentence added.
- **Gap 2**: offboarding does not cover an enrollment token that was handed out but never used. `mc admin enroll-token revoke <token_id>` exists, but there is no `enroll-token list`, so the ID that `create` prints on stderr is the only handle; otherwise the token expires (at most 24 h). Fixed: a step added to Section 6.
- Checked against the code: the scopes (`internal/storage/auth.go`), `cluster:read` for `GET /v1/workers` and `/v1/nodes` (`internal/api/server.go`), `EnvironmentFile=/etc/minicloud/coordinator.service.env`, the token defaults (`--expires 2160h`, at most `8760h`), the `audit` flags, and the `coordinator.md#3-…` anchor. All match.
- **Not executed**: what node revoke does to a running worker (no worker ran in the rehearsal); `sudo` and `systemctl` steps (Section 2; no sudo allowed).

### F6 (nit, executed; pre-existing): some addresses are written differently but mean the same, and an empty port is accepted
- `ParseHTTPAddrs` compares strings, so `localhost:P` + `127.0.0.1:P`, `[::ffff:127.0.0.1]:P` + `127.0.0.1:P`, `0.0.0.0:P` + `127.0.0.1:P` and `[::]:P` + `127.0.0.1:P` all pass the parser. All four are refused at bind with an error naming the second entry, and the first entry is released (`TestAuditListenAll_BindCases`). Startup fails, so nothing is silently skipped, but `address already in use` can send an admin looking for another process.
- `127.0.0.1:` (empty port) is accepted and binds a random port. The `ca --force` guard then checks a random free port and passes (executed by accident: exit 0, CA replaced). This was already true of a single address before V3-5h1.
- **Suggested fix** (later, small): refuse an empty or zero port in `ParseHTTPAddrs`; optionally add "(a wildcard and a specific address on one port, or one address written two ways, also collide)" to the bind error.

## Checklist (spec 236 items 1–8)

1. **Failed listener**: F1, reproduced, major, fixed.
2. **Shared cap**: F2, reproduced for MaxConns = 1 (full lock-out) and MaxConns = number of addresses (split), fixed now; RA-3 stays with V3-5k.
3. **Bind**: all addresses are bound before `Serve` (confirmed by code reading: `listenAll` runs before `startBackground`; executed: on a bind failure no "listening" line appears). The first address is released when the second fails (`TestMultiAddr_SecondInUseNamesItAndReleasesFirst`, `TestAuditListenAll_BindCases`). IPv6 `[::1]` binds next to `127.0.0.1` (executed; IPv6 is available here). Wildcard plus specific, and one address written two ways: F6.
4. **`off` rule**: `TestAuditHTTPAddr_OffCannotBeBypassed` tries 11 mixed lists, with the non-loopback entry first, last or middle, and including `0.0.0.0`, `[::]`, `:P`, `localhost`, `127.0.0.1.nip.io`, `[::1%lo]`, `[::ffff:0.0.0.0]`, a LAN IP and a missing port. All are refused. Loopback-only lists (including `127.0.0.2` and `[::ffff:127.0.0.1]`) load. A5 is KILLED.
5. **`ca --force`**: executed with the binary. With only the second listed address in use: `MINICLOUD_HTTP_ADDR 127.0.0.1:54311 is in use; stop the coordinator before replacing the CA`, exit 1. With a repeated entry: refused, exit 1. `TestCA_InitForceRefusesSecondAddressInUse`; A7 is KILLED. Empty port: F6.
6. **Single address**: F4.
7. **Timing**: F3 (fixed). The new audit tests use only negative timeouts (2 s, 500 ms), and channel waits that end the moment the event happens. One exception: `TestAuditMultiAddr_CapIsSharedNotSplit` sleeps 20 ms before each trial. The sleep is only there to let both Accept loops start (the case where the original bug showed up). The test does not depend on it after the fix, because the slot is taken only for an accepted connection.
8. **Runbook**: F5.

## Attacks attempted that did NOT find issues
- Bypassing the `off` rule with any mixed list (item 4).
- Leaving a listener bound after a failed start (`TestAuditListenAll_BindCases`; A6 is KILLED).
- Stopping with a signal while a request hangs: bounded by the limit both before and after the fix (`TestAuditServeUntilStopped_ListenerFailureStopsWithinGrace`, `viaSignal=true`).
- Admin and developer using different listed addresses with `MINICLOUD_AUTH_MODE=on`: the TLS server certificate and token checks are the same on both (rehearsal, F5).

## Mutation proofs (executed; throwaway worktree `~/mc-mut-claude/v35h1-audit`, under the heavy lock, removed afterwards)

| Mutant | Result | Killed by |
|---|---|---|
| A1 slot taken before Accept again (the V3-5h1 order) | KILLED | `TestAuditMultiAddr_CapIsSharedNotSplit` |
| A2 no slot taken at all | KILLED | `TestMultiAddr_SharedMaxConnsAcrossTwoAddresses` |
| A3 no limit on the listener-failure path (the V3-5h1 behaviour) | KILLED | `TestAuditServeUntilStopped_ListenerFailureStopsWithinGrace` |
| A4 a listener failure exits 0 | KILLED | `TestAuditServeUntilStopped_ListenerFailureStopsWithinGrace` |
| A5 the `off` rule checks only the first address | KILLED | `TestAuditHTTPAddr_OffCannotBeBypassed`, `TestConfig_HTTPAddr_ListTable` |
| A6 a bind failure keeps the earlier listeners open | KILLED | `TestAuditListenAll_BindCases`, `TestMultiAddr_SecondInUseNamesItAndReleasesFirst` |
| A7 `ca --force` checks only the first address | KILLED | `TestCA_InitForceRefusesSecondAddressInUse` |

## Tests added or changed (branch `agent/claude/V3-5h1-audit`)
- `cmd/coordinator/multi_addr_audit_test.go`: `TestAuditMultiAddr_IdleAddressCannotLockOutAnother`, `TestAuditMultiAddr_CapIsSharedNotSplit`, `TestAuditServeUntilStopped_ListenerFailureStopsWithinGrace`, `TestAuditListenAll_BindCases`. All pass.
- `internal/config/http_addr_audit_test.go`: `TestAuditHTTPAddr_OffCannotBeBypassed`. Passes.
- `cmd/coordinator/multi_addr_test.go`: `TestMultiAddr_SharedMaxConnsAcrossTwoAddresses` now waits for Accept instead of sleeping (F3). Passes 100 runs in 100.

## Code changed on this branch
- `internal/api/limits.go`: F2 (the slot is taken after Accept).
- `cmd/coordinator/main.go`: F1 (`serveUntilStopped`, `shutdownGrace`, exit 1 on a listener failure).
- `docs/runbooks/remote-access.md`: F5.

## Gates
All three under `flock ~/.minicloud-heavy.lock`, one command per lock, on code tip `18e1160` (F1, F2 and the tests; the runbook commit came after and changes only docs). Counts are top-level `--- PASS/SKIP/FAIL` lines.

| Command | Result |
|---|---|
| `make gate` | `GATE PASSED (264 skipped …)`; PASS 1163 SKIP 264 FAIL 0 |
| `make test-db` (`minicloud_claude_test`) | PASS 419 SKIP 0 FAIL 0 (`internal/storage/postgres` 291.3 s, `internal/coordinator`, `tests/integration`, `tests/review` ok) |
| `make test-security` | PASS 91 SKIP 0 FAIL 0 (`tests/faultinject` 274.1 s, `tests/abuse` 49.8 s) |
| `make test-docs` | run last, before the push (see the report) |

## Merge of `origin/main` (2026-12-23, `8a49a38`, V3-5b)
- `docs/agents/TASKS.md` conflicted; both sides are kept.
- `make gate` failed on `origin/main` itself (executed): `TestRestoreDrill_Audit_CountsOrderUnderParallelPlan` had a skip message that `scripts/check-db-coverage.sh` does not know, and it was not in `tests/db-integration-tests.list`, so no target ran it. Fixed here in a separate commit, with the owner's approval (the two files belong to V3-5b).
