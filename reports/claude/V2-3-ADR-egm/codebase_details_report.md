# Stage 9 codebase details (summary): 9 Major, 7 Nit
CD-1 skipped set semantics (admission failure -> recheckIneligible, only lock timeout -> skipped); CD-2 node lock inside savepoint;
CD-3 commit takes no worker lock (jobs->attempts->events); CD-4 backoff uses raw attempt_no at 4 sites; CD-5 decode errors are MALFORMED_JSON, nested strict decode mechanism;
CD-6 worker probe only in nodeRun; CD-7 recognizedNotFound reuse, decline retry policy, after renewal start; CD-8 break->continue in assignReserve, per-job eligibility signature;
CD-9 DispatchJob path missing; CD-10 fifo lock B rows/one node lock; CD-11 boot vs migrate split; CD-12 repeat decline on terminal job; CD-13 no results row, current_attempt_id;
CD-14 sweepAttemptLocked name; CD-15 list all six RESOURCE keys; CD-16 reuse validateOSArch, DISTINCT ON hardware, expires_at, existing helpers.
