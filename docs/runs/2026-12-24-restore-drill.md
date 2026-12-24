# Restore drill run (second drill, with row counts), 2026-12-24

Recorded by task `RISK-REGISTER-1` (Gemini) from the owner's run on 2026-12-24, about 11:12 IST, on Zorin (checkout `86356df`).

**Scope:** Part A of [the restore runbook](../runbooks/restore.md) (`scripts/restore-drill.sh --serve`) with row-count comparison enabled (no `--no-counts`), using the local dump `minicloud-20261224T051045Z-schema17.dump` (`56250` bytes). **Evidence label:** executed by the owner (2026-12-24).

## Command and output

```text
flock ~/.minicloud-heavy.lock ./scripts/restore-drill.sh --serve
```

```text
restored counts: api_clients|3 api_tokens|3 attempts|8 audit_events|17 job_events|40 jobs_state_SUCCEEDED|8 jobs|8 node_credentials|3 nodes|2 results|8 schema_version|17
PASS restore drill: minicloud-20261224T051045Z-schema17.dump (56250 bytes) into minicloud, schema 17; copy+checksum 0.042s, start 2.578s, pg_restore 0.354s, checks 0.435s, serve 0.706s; total 4.117s
```

## Notes

- Row counts were compared against the `.counts` file and matched.
- Dataset is still small (`8` jobs, `56250` bytes); the large-dump restore drill with count comparison and tampered-count failure test is recorded separately under `RISK-REGISTER-1` (`docs/security/risk-register.md`, R-11).
- Parts B to D of [the restore runbook](../runbooks/restore.md) remain `[Not run]`.
