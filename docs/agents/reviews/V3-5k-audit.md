# Review V3-5k

- **Commit reviewed:** `agent/claude/V3-5k` tip `6d02e0f` (after `V3-5k-fix1` `2bfd8b5` and merge of `origin/main` `45d64bf` at `adf7c05`).
- **Verdict:** **APPROVE**

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `make gate` on base (`adf7c05`) | `make gate` | `PASS 1220 SKIP 269 FAIL 0`, `DB COVERAGE OK: 835 database skips`, `GATE PASSED` | yes |
| `make test-db` on base (`adf7c05`) | `flock ~/.minicloud-heavy.lock make test-db` | `PASS 422 SKIP 0 FAIL 0` | yes |
| `make test-security` on base (`adf7c05`) | `flock ~/.minicloud-heavy.lock make test-security` | `PASS 93 SKIP 0 FAIL 0` | yes |
| `make gate` after audit tests (`cef21d4`) | `make gate` | `PASS 1232 SKIP 269 FAIL 0`, `DB COVERAGE OK: 835 database skips`, `GATE PASSED` | yes |
| `make test-db` after audit tests (`cef21d4`) | `flock ~/.minicloud-heavy.lock make test-db` | `PASS 422 SKIP 0 FAIL 0` | yes |
| `make test-security` after audit tests (`cef21d4`) | `flock ~/.minicloud-heavy.lock make test-security` | `PASS 93 SKIP 0 FAIL 0` | yes |

## Audit checks (ADR-0028 Section 18.4, specs 240 and 243)

1. **Bypass (executed & confirmed by code reading):**
   - IPv4-mapped IPv6 (`[::ffff:192.0.2.10]`), IPv6 zones (`[fe80::1%eth0]`), concurrent `Close()` on `limitedConn`, and failures on already-open connections do not bypass or double-free slots (`TestAudit_V35k_Bypass_IPv4MappedAndZone`, `TestAudit_V35k_Bypass_CloseAtOddMomentsAndOpenConnFailures` `[executed]`).
   - Two listen addresses share one `ConnLimiter` (`cmd/coordinator/main.go:303-312`, `TestMultiAddr_PerAddressCountShared` `[executed]`).
   - Slow TLS handshakes are bounded by `DefaultReadHeaderTimeout` (2 s, `internal/api/server.go:25,134`, `TestConnLimits_SilentPeerFreesItsSlot` `[executed]`).
   - Coordinator uses `tls.NewListener` without `NextProtos: []string{"h2"}` (`cmd/coordinator/main.go:165`), so it serves `HTTP/1.1` only `[confirmed by code reading]`; even with HTTP/2 enabled on `ConnLimiter`, multiple requests over the HTTP/2 connection stay within the per-address limit (`TestAudit_V35k_Bypass_HTTP2MultiplexingTakesOneSlot` `[executed]`).
2. **Lock-out (executed):**
   - With `TableMax` full of active bans AND `MaxConns` full of held connections, non-exempt connections are closed at accept while loopback (`127.0.0.1`, `::1`) and `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` (`10.20.0.0/16`, including IPv4-mapped `::ffff:10.20.5.7`) still get HTTP 200 (`TestAudit_V35k_Lockout_TableFullCapFull_LoopbackAndExemptStillWork` `[executed]`).
   - Requests without a credential (`causeMissing`) do not count toward bans (`internal/api/audit.go:86`, `TestConnLimits_WhatCountsAsFailedAuthentication` `[executed]`).
3. **Bookkeeping & clock jumps (executed):**
   - 8 goroutines × 500 random opens/closes/failures/clock advances under `-race` return `open=0`, `len(table)=0`, `idle.Len()=0`, `bans.Len()=0`, with no goroutine leak (`TestAudit_V35k_Bookkeeping_RandomFuzzUnderRace` `[executed]`).
   - Production `ConnLimiter` uses `time.Now()`, preserving Go's monotonic clock reading (`m=+`) on `banEnd` and `failures`, so NTP steps backward do not make a ban endless and laptop suspend pauses monotonic time (`TestAudit_V35k_Bookkeeping_MonotonicClockPreventsEndlessBan` `[executed]`).
4. **Expired certificates (executed):**
   - Only expired client certificates (`ExtKeyUsageClientAuth`) signed by our own CA are skipped from ban counting (still refused in TLS); expired server certificates of our CA and expired client certificates of another CA still trigger bans (`TestAudit_V35k_ExpiredCert_OnlyOwnCANotCounted` `[executed]`).
5. **Settings (executed):**
   - Invalid values for all 7 settings refuse startup and name the offending variable; an old environment without any of the 7 new names starts with defaults; `MINICLOUD_MAX_CONNS=100000` without a larger `MINICLOUD_LIMIT_TABLE_MAX` refuses startup and succeeds once `MINICLOUD_LIMIT_TABLE_MAX=100001` is set (`TestAudit_V35k_Config_EveryInvalidSettingNamesIt`, `TestAudit_V35k_Config_OldEnvStartsAndHighMaxConnsRefuses` `[executed]`).
6. **Behaviour change (executed):**
   - Full `MINICLOUD_MAX_CONNS` closes connections immediately instead of queueing; `mc submit` exits non-zero printing `Error submitting job: Post ".../v1/jobs": EOF` (or `connection reset by peer`); a running worker recovers automatically once slots open and completes the job with 1 `COMPLETED` attempt and no lost or duplicate result (`TestAudit_V35k_BehaviourChange_FullCapClosesAndClientSeesError`, `TestAudit_V35k_BehaviourChange_WorkerRecoversAndMCPrints` `[executed]`).
7. **Logs and metrics (executed):**
   - Secret tokens never appear in logs; 50 rejected requests from a banned address produce 1 sampled `connection closed by the per-address limits` log line; `/metrics` uses closed `reason`/`kind` labels and never includes an IP address (`TestAudit_V35k_LogsAndMetrics_NoFloodNoTokenNoAddrLabel`, `TestAddrLimits_RealCoordinatorPostgres` `[executed]`).
8. **Runbook "Choosing the limits" (`docs/runbooks/remote-access.md` Section 7):**
   - Sensible for 50 people + 10 workers behind one address: formula `(50 + 10) × 4 = 240` plus margin, plus guidance to raise `MINICLOUD_MAX_CONNS` above `MINICLOUD_MAX_CONNS_PER_ADDRESS` or exempt the office NAT (`MINICLOUD_LIMIT_EXEMPT_ADDRESSES`).

## Findings

None (no blocker, major, or minor findings).

## Mutation proofs (executed, throwaway worktree `~/mc-mut-gemini`, removed)

4 mutants, 4 KILLED, 0 survived:
- `M-A1` (skip `.Unmap()` in `sourceAddr`, `internal/api/connlimit.go`): KILLED by `TestAudit_V35k_Bypass_IPv4MappedAndZone`.
- `M-A2` (skip `c.once.Do` in `limitedConn.Close`, `internal/api/connlimit.go`): KILLED by `TestAudit_V35k_Bypass_CloseAtOddMomentsAndOpenConnFailures` (`open=-15`).
- `M-A3` (replace `ExtKeyUsageClientAuth` with `ExtKeyUsageAny` in `ExpiredClientCert`, `internal/pki/node.go`): KILLED by `TestAudit_V35k_ExpiredCert_OnlyOwnCANotCounted`.
- `M-A4` (change `LimitTableMax <= MaxConns` to `<`, `internal/config/config.go`): KILLED by `TestAudit_V35k_Config_EveryInvalidSettingNamesIt` and `TestAudit_V35k_Config_OldEnvStartsAndHighMaxConnsRefuses`.

## Tests added

Branch `agent/gemini/V3-5k-audit` (`3eb836d`, `cef21d4`):
- `internal/api/connlimit_internal_audit_test.go`
- `internal/api/connlimit_audit_test.go`
- `internal/config/address_limits_audit_test.go`
- `tests/integration/addr_limits_audit_test.go`
