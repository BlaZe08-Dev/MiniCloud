# Stage 7 design critic: ADR-0023 rev 3 (saved by orchestrating session; reviewer read-only)
Verdict: 1 Blocker, 8 Major, 8 Nit.
- B1 holdable (total - reserve) admits jobs rule 5 (available - reserve) never admits; B such jobs fill the batch forever (T-D6 reopened). Fix: skipped jobs don't use up B (bounded larger scan) / wait limit / derated capacity; owner question.
- M1 marking UPDATE locks rows, unbounded, rewrites; use lease-sweeper pattern, bounded, IS DISTINCT FROM, per-tuple evaluation; episode detection split.
- M2 static filter cost O(U x workers) per pass/poll; use unplaceable_since IS NULL pre-filter.
- M3 holdable undefined when memory not configured; reserve change effect.
- M4 decline endpoint must reject zero-demand jobs; CHECK memory => node_id.
- M5 presence flaps with heartbeat jitter -> episodes/events churn; hysteresis.
- M6 assigned_node_id never cleared where assigned_worker_id is.
- M7 state-machine invariants 2, 4, 5 become false; amend.
- M8 bounded-scan lock order underspecified (nodes vs jobs).
- N1 NULL total reason stage; N2 FAILED must clear assignment cols; N3 view shows unplaceable on cancelled/succeeded; N4 cap >=; N5 cool-down effective min 20 s; N6 deadline re-check unlocked / timeout lowered; N7 requirements {} ; N8 fails_at absent in event when limit 0.
