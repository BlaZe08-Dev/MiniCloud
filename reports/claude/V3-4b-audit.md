Task: V3-4b-audit
Branch: agent/claude/V3-4b-audit
Work tip (last commit before this report): 5a0cd71
Date: 2026-12-18

# V3-4b-audit: CHANGES REQUIRED

Audited `agent/gemini/V3-4b` at `d32c2a7`. 2 major and 7 minor findings, all in the tests; no production bug found. Full evidence: `docs/agents/reviews/V3-4b-audit.md`.

**Major:**

- **F-1:** a test can pass with the proxy bypassed. Enrollment traffic alone satisfies "traffic before the fault". With the workers of three positive subtests connected straight to the coordinator, the short-partition, restart and flapping tests all still passed. Fix: also require that the worker tried to use the proxy during the fault.
- **F-2:** `TestFault_TLS_PartitionShort_AttemptSurvives` does not prove that renewal survives the cut. It still passes when the worker aborts, or stops renewing, after one failed renewal, because the 3 s job ends first. Fix: a 6 s job.

Both fixes were tried once in a throwaway worktree: the real code passes and the broken versions fail.

**Minor:**

- F-3: the 1500 ms slow-link phase still passes with the server timeouts raised to 60 s; its 6 s wait is too short to show a refusal.
- F-4: the "heal before expiry" control is missing from the long-partition test, and the report records only one mutant.
- F-5: F2b does not assert that the late result arrived, and "healed before the sweep: accepted" is untested.
- F-6: no entries in `docs/fault-injection-plan.md`. The ADR asks for them but spec 197 did not assign the file, so the orchestrator should.
- F-7: four helpers are copied from `realEnv` instead of reused.
- F-8: the proxy counter has a small race that could cause a rare false failure; none was seen in 20 runs.
- F-9: the restart test forces lease expiry with a database UPDATE, and the report does not say so.

**Works (executed):** accepting a commit on a LOST attempt (F2b), grace at minimum (F3) and skipped server verification (F5) each make their test fail. After SIGKILL and SIGTERM mid-run, no process or port was left; one test schema and about 39 MB of temp files stay, which is existing harness behaviour.

**Runs:**

- The seven tests 20 times: PASS 140 SKIP 0 FAIL 0 (340 with subtests), no flake.
- `make test-security`: PASS 91 SKIP 0 FAIL 0 (257 with subtests).
- `make test-db`: PASS 414 SKIP 0 FAIL 0 (1200 with subtests).
- `make gate`: GATE PASSED, PASS 1056 SKIP 261 FAIL 0.
- `make test-docs`, run last with this report present: passed.

**Not tested:** Ctrl-C during a run, the suggested fixes over 20 runs, and anything that needs machine 2. `origin/main` moved to `41bfb9f` during the audit and was not merged again.
