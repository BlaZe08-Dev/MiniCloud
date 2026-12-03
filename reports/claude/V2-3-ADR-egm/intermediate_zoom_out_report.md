# Stage 8 Intermediate Zoom Out: ADR-0023 revision 3 (saved by the orchestrating session; reviewer was read-only)
Verdict: 0 Blocker, 3 Major, 5 Nit.
- M-1 holdable written three times (Go, SQL EXISTS in candidate reads, SQL marking); rounding drift risk. Fix: one SQL boolean, reason/detail in Go when marking, SQL-vs-Go conformance test.
- M-2 "marking takes no lock on job rows" is false; set-based UPDATE locks rows and can stall the lease sweep. Fix: CTE FOR UPDATE SKIP LOCKED, update only changed rows, own transaction after lease sweep.
- M-3 OV-4 still open but Labels/Section 15 say only OV-14a-d are open.
- N-1 reason refresh is an extra write path. N-2 AM-2 wording looser than holdable. N-3 in-memory sweeper not stated. N-4 timeout floor vs MINICLOUD_WORKER_TIMEOUT. N-5 test/mutant tables are slice detail (optional).
Earlier Stage 5 concerns F-1..F-5, IC-1..IC-3: handled.
