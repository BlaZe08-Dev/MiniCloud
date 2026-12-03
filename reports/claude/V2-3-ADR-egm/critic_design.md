# Stage 7 design critic (summary): 1 Blocker, 8 Major, 7 Nit
F-1 Blocker batch-head stall (same as zoom-out F-1); F-2 post-sample wrong for CPU (load avg smoothed), leaky for memory (claim->alloc gap);
F-3 skipped set breaks S1 at pass level; F-4 pass lock order across decisions, node move mismatch, node lock timeout cost, contention unmeasured;
F-5 fallback arm LIMIT 1 cannot skip, INV-14; F-6 fifo B row locks; F-7 backoff grows with declines; F-8 roll-forward undercount of v1.2.0-era attempts;
F-9 per-job eligibility removes early break; F-10..F-16 nits: multi-slot worker check, own-arm mismatch, 404 ambiguity, probe_unknown reasoning, OV-1 across intervals, three copies of admission logic, goals/risks/cmd migrate.
