# Stage 9 codebase details: ADR-0023 rev 3 (saved by orchestrating session; reviewer read-only)
Verdict: 0 Blocker, 5 Major, 6 Nit. All requested factual claims verified correct.
- M1 marking UPDATE locks rows (pass holds candidates FOR UPDATE); use sweeper pattern with SKIP LOCKED, RETURNING CTE for events.
- M2 deadline FAILED writes must clear assignment/backoff columns (chk_jobs_assignment_shape, 000005); reuse CancelJob SET list + assigned_node_id.
- M3 no path for `unplaceable` into 201 reply / fails_at; domain.Job fields, SubmitJob RETURNING, coordinator fills fails_at.
- M4 sweeper integration unspecified: method names, error handling vs failedSince, grace suppression after restart (stale heartbeats -> spurious no_node).
- M5 holdable in Go and SQL contradiction; give SQL expression and parity test.
- N1 reuse present predicate fragment; N2 migration precedent loose (cite 000007); N3 waiting index does not serve pass filter; N4 idx_attempts_declined maybe redundant vs idx_attempts_job_id; N5 DispatchJob uses CURRENT_TIMESTAMP; N6 event fields from_state/to_state, JOB_FAILED shape change to state-machine.md.
