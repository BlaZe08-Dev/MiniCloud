# Restore drill run, 2026-12-23 (V3-5f)

Recorded by task `V3-5-run-records` (Gemini) from the owner's terminal output on 2026-12-23 (IST). Only facts observed in that output are recorded here; anything not present is marked **not recorded**. Evidence labels follow `AGENTS.md` Section 2.

**Scope:** Part A of [the restore runbook](../runbooks/restore.md) (`scripts/restore-drill.sh --serve --no-counts`) using the newest archived dump copied back from Mint. **Not run:** Parts B to D (real restore, lost admin token G1, and new-machine setup timing).

## Result

| Step | What it measured | Result | Label |
|---|---|---|---|
| Copy from Mint (`archive/`) | `minicloud-20261223T130427Z-schema17.dump` (`55338` bytes) + `.sha256` copied back | 3.2 s (including typed SSH password) | executed |
| `restore-drill.sh --serve --no-counts` (at `8a49a38`) | `copy+checksum` 0.048 s, `start` 2.624 s, `pg_restore` 0.359 s, `checks` 0.441 s, `serve` 0.702 s | **PASS**, total **4.176 s** | executed |
| Cleanup | Drill container and drill directory after run | No container left, empty drill directory | executed |

Notes:
- Ran between **19:30 and 19:37** IST under `~/.minicloud-heavy.lock` (the command waited a few minutes for an agent's test; lock wait time is not part of the drill timings above).
- Goal in ADR-0028: RTO 1 h. This drill covers the restore only; setting up a new machine (Part D) was not timed.

## Output and restored counts

```text
PASS restore drill: COUNTS NOT COMPARED (--no-counts); ... copy+checksum 0.048s, start 2.624s, pg_restore 0.359s, checks 0.441s, serve 0.702s; total 4.176s
```

Restored table counts:
- `api_clients`: 1
- `api_tokens`: 1
- `attempts`: 6
- `audit_events`: 13
- `job_events`: 30
- `jobs`: 6 (all `SUCCEEDED`)
- `node_credentials`: 3
- `nodes`: 2
- `results`: 6
- `schema_version`: 17

## Not recorded / not run

- **Not run:** Parts B, C, and D of `docs/runbooks/restore.md` (real live database replacement, break-glass admin token recovery, and full new-machine setup timing).
- **Not recorded:** exact `sha256` digest of `minicloud-20261223T130427Z-schema17.dump`, and the exact wall-clock start/end seconds of the `restore-drill.sh` invocation.
