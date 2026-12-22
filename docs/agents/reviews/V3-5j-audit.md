# Review V3-5j

Commit reviewed: `d8b8218` (`origin/agent/claude/V3-5j`, code tip `bcc1bae`, merged with `origin/main` `99ebdaf`)
Verdict: CHANGES REQUIRED

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `gofmt`, `go vet`, `go build`, `make test-docs`, `go test -race ./...` | `make gate` | `PASS 1140 SKIP 264 FAIL 0` (pre-edit); re-run on `f93b016` | yes |
| `make test-db` | `flock ~/.minicloud-heavy.lock make test-db` | `PASS 419 SKIP 0 FAIL 0` (`minicloud_gemini_test`) | yes |
| `make test-security` | `flock ~/.minicloud-heavy.lock make test-security` | `PASS 91 SKIP 0 FAIL 0` | yes |
| Audit tests (`-race`) | `go test -v -race ./internal/worker` | `PASS` (5 audit tests / 4 subtests, `2.091s`) | yes |

## Findings

### F-V3-5j-audit-1 (major, executed): `Distrust` aborts on the first failed write, leaving identity and worker running on a full disk
- **Location**: `internal/worker/distrust.go:162-194` (`Distrust`)
- **Evidence**: `TestAuditDistrust_WriteFailureStillDistrusts` (renamed and inverted in V3-5j-fix1) (`internal/worker/distrust_audit_test.go`). When step 1 (`appendSync` on `distrusted-cas`) or step 2 (`pki.WriteFile` on `DISTRUSTED`) fails, `Distrust` returns immediately without attempting an empty marker and without deleting `node.key` / `node.crt` (or continuing past a failed `os.Remove` in step 3). On a host whose disk is full (e.g., filled by a compromised coordinator via the backup drop box), the kill switch fails to stop the running worker or destroy its key.
- **Fit with Section 21.2**: Violates Section 21.2's kill-switch guarantee that a single `worker distrust` call stops the worker and destroys the node identity.
- **Suggested fix**: Do not abort on a failed list or marker write. If `appendSync` fails, record the error and continue; if `pki.WriteFile(marker, lines.Bytes(), ...)` fails, try writing an empty `DISTRUSTED` marker (`0` bytes) and record the error; continue through all `os.Remove(f)` calls in step 3 recording any error; then, if any step failed, exit non-zero (`1`), print exactly which step(s) failed, and instruct the operator to stop the worker service manually (`systemctl stop <worker-unit>`).

### F-V3-5j-audit-2 (minor, confirmed by code reading): `Enroll` removes `DISTRUSTED` without re-checking `distrustedCA`
- **Location**: `internal/worker/enroll.go:467` (`Enroll`)
- **Evidence**: `Enroll` checks `distrustedCA(dir, cfg.CAFile)` at line 408 before sending `POST /v1/enroll`, then removes `DISTRUSTED` at line 467 after `writeNodePair`. If `worker distrust` runs while `Enroll` is in flight against the old CA, `Enroll` deletes `DISTRUSTED`. The end state remains fail-closed because `distrusted-cas` still holds the old CA's fingerprint, so `CheckDistrusted` and `Enroll` still refuse it, though `DISTRUSTED` is absent until `worker distrust` is run again.
- **Suggested fix**: Re-check `distrustedCA(dir, cfg.CAFile)` before removing `DISTRUSTED` (and if distrusted, destroy the newly written pair and return the distrusted error).

## Checklist verification (items 1–8)

1. **Full disk**: Reproduced (`F-V3-5j-audit-1`, major).
2. **"Sends nothing more"**: Verified every HTTP path in `internal/worker/` (`client.go`, `enroll.go`, `node.go`, `resource_check.go`) goes through `a.httpClient` wrapped with `distrustGate`. `Enroll` is a separate CLI command that checks `distrustedCA` before its single `POST /v1/enroll`. Container tasks use local Docker CLI only. In-flight requests on `a.httpClient` use contexts derived from `Run`'s `ctx`, which `stopRun()` cancels immediately on first sighting. Executed in `TestAuditDistrust_BlocksAgentRequestsDirectly`.
3. **Races**:
   - During renewal: `renewNodeCert` calls `a.distrustSeen()` after `writeNodePair` and removes all `identityFiles` (`TestDistrust_RenewalDuringDistrust`).
   - During start-up: `CheckDistrusted` runs before any network call; `watchMarker` and `distrustGate` guard everything after (`TestDistrust_StartupRefuses`).
   - Two distrusts at once: executed under `-race` in `TestAuditDistrust_TwoDistrustsAtOnce`; both end fail-closed.
   - During enroll: `F-V3-5j-audit-2` (still fail-closed via `distrusted-cas`).
4. **Fail-open spots**:
   - `Run` skipping `CheckDistrusted` when `nodeStateDir` errors (`client.go:275`): safe on `https://` or `NodeReportingEnabled`, where `a.usesStateDir()` (`client.go:293-301`) immediately returns an error before any network call (`TestAuditDistrust_FailOpenSpotsOnHTTPS/node-state-dir-error`).
   - Unreadable CA file returning `nil` in `distrustedCA` (`distrust.go:254-257`): safe on `https://` because `setupTLS` / `NodeClientTransport` fails before any network call (`TestAuditDistrust_FailOpenSpotsOnHTTPS/unreadable-ca-file`).
5. **Exit 78**: Every exit from `Run` passes through the first-registered `defer` (`client.go:262-266`) which overwrites `err` with `a.distrusted.Load()`, exiting 78 in `cmd/worker/main.go:166-168`. Verified when the slot pool is full (`TestAuditDistrust_FullSlotPoolExits78`). Latency is up to `markerCheckInterval` (`1s`) + `a.drain(&attempts)` (container stop budget or an in-process task that ignores `ctx.Done()`).
6. **Logs and files**: `DISTRUSTED` and `distrusted-cas` are `0600`; no key or token is logged or printed; `ValidateDistrustReason` rejects >200 bytes, invalid UTF-8, and all `unicode.IsControl` runes (`\n`, `\r`, `\t`, ANSI escapes).
7. **Orchestrator decisions**:
   - **Q1** (override cert/key paths in `identityFiles`): implemented properly in `distrust.go:114-126` and `cmd/worker/main.go:105`, tested by `TestDistrust_OverridePaths`.
   - **Q2** (allowlist entry in `tests/review/worker_clock_source_test.go`): reason holds (`a.clock` lacks `NewTicker` and adding a timer to `a.clock` breaks fake-clock timer-count tests of `Run`); no simpler alternative without changing `FakeClock`.
   - **Q3** (ADR Section 21.4 wording): fixed on this audit branch in `docs/adr/0028-operations-backup-metrics.md`.
8. **Runbook `docs/runbooks/worker-distrust.md`**: Clear, concise, copy-pasteable Mint SSH command, `systemctl status` verification, generic vs owner-setup labels, and undo steps. Usable from a phone during an incident (minor suggestion: if `worker distrust` fails on a full disk, mention `systemctl stop` once `F-V3-5j-audit-1` is fixed).

## Attacks attempted that did NOT find issues
- Full slot pool (`acquireSlot` blocked) when `DISTRUSTED` appears (`TestAuditDistrust_FullSlotPoolExits78`).
- Missing/unreadable CA file and `nodeStateDir` error on `https://` (`TestAuditDistrust_FailOpenSpotsOnHTTPS`).
- Concurrent `Distrust` invocations under `-race` (`TestAuditDistrust_TwoDistrustsAtOnce`).
- Direct `RegisterForTest` / `SendHeartbeatForTest` after `DISTRUSTED` (`TestAuditDistrust_BlocksAgentRequestsDirectly`).

## Tests added (branch `agent/gemini/V3-5j-audit`)
- `internal/worker/distrust_audit_test.go`:
  - `TestAuditDistrust_WriteFailureStillDistrusts` (renamed and inverted in V3-5j-fix1) (reproduces `F-V3-5j-audit-1`)
  - `TestAuditDistrust_FullSlotPoolExits78`
  - `TestAuditDistrust_FailOpenSpotsOnHTTPS`
  - `TestAuditDistrust_TwoDistrustsAtOnce`
  - `TestAuditDistrust_BlocksAgentRequestsDirectly`

## Mutation proofs (executed in `~/mc-mut-gemini/v35j-audit`, removed afterwards)
- `M-A1` (`distrustSeen` skips `a.stopRun()`): **KILLED** by `TestAuditDistrust_FullSlotPoolExits78` (`Run did not return after marker while slot pool was full`).
- `M-A2` (`distrustGate.RoundTrip` skips `distrustSeen()`): **KILLED** by `TestAuditDistrust_BlocksAgentRequestsDirectly` (`RegisterForTest succeeded after marker`).
- `M-A3` (`Enroll` skips `distrustedCA` check): **KILLED** by `TestDistrust_EnrollNewCAClearsMarker` (`enroll with the old CA = enrollment token refused..., want refused`).
- `M-A4` (`ValidateDistrustReason` disables `unicode.IsControl`): **KILLED** by `TestDistrust_ReasonValidated` (`reason "a\nb" accepted`, `reason "tab\there" accepted`).
