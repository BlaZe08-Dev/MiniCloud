Task: V3-GATE-G1-audit
Branch: agent/gemini/V3-gate-g1-audit
Work tip (last commit before this report): eb7f7cb
Date: 2026-12-23

# Audit Report: V3-GATE-G1-audit

**Verdict: CHANGES REQUIRED** (not ready to merge until `F-V3-gate-g1-audit-1` is fixed by Claude).

## Summary

- **O1 & O2 fixed** in `docs/runbooks/coordinator-compromised.md`:
  - **O1 (Medium):** Moved GitHub password reset, session revocation, token/SSH-key revocation, and commit/PR/tag verification **before** `git clone` in Step 3 (from a clean device), noting honestly that tags are not signed and explaining how to verify `<release tag>` from an external source (e.g. Mint clone or saved `SHA256SUMS.txt`). Kept a short cross-reference in Step 8.
  - **O2 (Low):** Added removal/verification of Zorin's SSH key in Mint's `~/.ssh/authorized_keys` to Step 1 (and its check), leaving only new key creation in Step 8.
- **Blocker found (`F-V3-gate-g1-audit-1`):** `scripts/revoke-all-credentials.sql` uses `LOCK TABLE ... IN EXCLUSIVE MODE`, which does not conflict with `ACCESS SHARE` (`SELECT`). In `make test-db`, `TestAudit_RevokeAllSQL_ConcurrentOpsAndExpiredRows` (`internal/storage/postgres/zz_audit_v3_gate_g1_test.go:114`) failed (`renewed cred before SQL must be revoked, got <nil>`): `RenewNodeCredential` reads `node_credentials` under `ACCESS SHARE`, `revoke-all-credentials.sql` acquires `EXCLUSIVE`, revokes existing rows, and commits, and then `RenewNodeCredential` inserts a new `approved` credential and commits. Suggested fix for Claude: use `IN ACCESS EXCLUSIVE MODE`.
- **Minor finding (`F-V3-gate-g1-audit-2`):** `docs/security/v3-gate.md` `G-24` still says `"will change on the coordinator side (V3-5k)"` and retains `question 3` / `question 7` labels even though V3-5k is merged and Section 8 answers them.
- **Mutation proofs (in `~/mc-mut-gemini` at `74e9196`, removed afterwards):** 7 mutants killed (M2, M3, M4, M5, M6, M7b, M8); M1 (omitting `api_tokens` from `LOCK TABLE`) survived because `api_tokens` FK to `api_clients` already holds `ROW SHARE` on `api_clients`.
- **README clean checkout:** Passed in `~/mc-clean-audit` with isolated Compose project `minicloud-audit-clean`, container `minicloud-postgres-audit-clean`, port `55434`, volume `minicloud_pgdata_audit_clean`. Clone and container removed (`make db-down` + `rm -rf ~/mc-clean-audit`). **Owner cleanup needed:** `docker volume rm minicloud_pgdata_audit_clean`.
- **Rollback (`v1.4.0`):** `flock ~/.minicloud-heavy.lock make test-compat COMPAT_TAG=v1.4.0` passed (`PASS: test-compat v1.4.0`). Confirmed `v1.4.0` has zero references to `MINICLOUD_AUTH_MODE`.
- **Gates:**
  - `make gate`: `PASS 1232 SKIP 275 FAIL 0`, `DB COVERAGE OK: 841 database skips, each in exactly one target`, `GATE PASSED`.
  - `flock ~/.minicloud-heavy.lock make test-db`: exited 2 due to `TestAudit_RevokeAllSQL_ConcurrentOpsAndExpiredRows` catching `F-V3-gate-g1-audit-1`; `TestAudit_RevokeAllSQL_NoOnErrorStop_Schema16` passed.
