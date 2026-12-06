Task: BENCH-FIX-1 (`idle_check` is always "passed")
Branch: agent/claude/BENCH-FIX-1
Base: `origin/main` at `f6571a0` (fetched at start; V2-3e merged, `cmd/mcbench/s6.go` is on `main`)
Work tip (last commit before this report): 84f60cf
Date: 2026-12-06

# Handoff BENCH-FIX-1

**Summary.** `mcbench` now writes `idle_check: "overridden"` when `-max-load` is above the default, and `"passed"` otherwise. This follows ADR-0021 Section 3 rule 4 and `docs/benchmarks/README.md`. The load check (`CheckIdle`) is unchanged. Nothing under `internal/**` changed. **Gates (executed):** baseline `make gate` on `f6571a0`: PASS 821 / SKIP 224 / FAIL 0, `DB COVERAGE OK: 562`. Final `make gate` on `84f60cf`: PASS 824 / SKIP 224 / FAIL 0, `DB COVERAGE OK: 562`. The +3 are the 3 new tests. `go test ./cmd/mcbench -race -count=5`: PASS 175 / FAIL 0. **Mutants:** 6, all killed by a named test. No benchmark was run. Labels: **[Decided]** = fixed by the task file or ADR-0021. **[Proposed]** = my choice.

## Commits

- `84f60cf` fix(mcbench): idle_check is "overridden" for a -max-load above the default

## What changed

- `cmd/mcbench/report.go`: `const DefaultMaxLoad = 1.0` and the pure function `IdleCheckFor(maxLoad)`. It returns "overridden" when `maxLoad > DefaultMaxLoad` and "passed" otherwise. [Decided]
- `cmd/mcbench/main.go`: the `-max-load` flag default is `DefaultMaxLoad`, and `env.IdleCheck = IdleCheckFor(*maxLoad)`. [Decided]
- `Environment.Validate` does not check the `idle_check` value; it has no list of allowed values. So "overridden" is accepted and nothing needed to change there.
- `cmd/mcbench/idlecheck_test.go` (new): three tests, listed below.
- `docs/agents/TASKS.md`: my Active row and entry.
- `docs/benchmarks/README.md`: unchanged. No kept result is affected (see below).

## Effect on s1 to s6 output [Decided]

Only the `idle_check` field changes, and only when `-max-load` is above 1.0. With the default, or a lower value, every scenario's output is the same as before. A lowered `-max-load` is stricter, not an override, so it stays "passed". The value 1.0 itself is the default and stays "passed". s6 gets the same field from the same line. There is no other s6 change.

## Tests

- `TestIdleCheckFor`: the default and the boundary 1.0 give "passed"; 1.01 and 2.5 give "overridden"; 0.5 and 0 give "passed". It also checks that `DefaultMaxLoad` is 1.0.
- `TestMaxLoadFlagDefaultIsTheConstant`: a source check on `main.go`. The flag default is `DefaultMaxLoad`, and `env.IdleCheck` is set from `IdleCheckFor(*maxLoad)`. [Proposed: a source check, because the flag set is local to `run` and the test needs no change to `run`.]
- `TestS1EnvironmentUnchangedAtDefaultMaxLoad`: reads the `environment` object of the kept `docs/benchmarks/s1-20261119-deaa293.json` as raw bytes. It sets `idle_check` from `IdleCheckFor(DefaultMaxLoad)` and marshals the object the way the report writer does. The result must be byte-identical to the kept file. [Proposed: the kept s1 file is the "before" record. A live s1 run needs a database and a coordinator.]

## Mutants (each applied alone, `go test ./cmd/mcbench`, then reverted)

| # | Mutant | Killed by |
|---|---|---|
| M1 | `>` replaced by `>=` | `TestIdleCheckFor`, `TestS1EnvironmentUnchangedAtDefaultMaxLoad` |
| M2a | the constant set to 2.0 | `TestIdleCheckFor`, `TestS1EnvironmentUnchangedAtDefaultMaxLoad` |
| M2b | the flag default set to the literal 2.0 (no longer the constant) | `TestMaxLoadFlagDefaultIsTheConstant` |
| M3 | "overridden" never produced (`IdleCheckFor` returns "passed") | `TestIdleCheckFor` |
| M3b | `main.go` writes the literal "passed" again | `TestMaxLoadFlagDefaultIsTheConstant` |
| M4 | a value below the default marked overridden (`!=` in place of `>`) | `TestIdleCheckFor` |

## Kept results [Decided]

I opened every `docs/benchmarks/*.json` and read `environment.max_load` and `environment.idle_check`:

| file | max_load | idle_check |
|---|---|---|
| s1-20261119-deaa293.json | 1 | passed |
| s2-20261119-d07c59e.json | 1 | passed |
| s3-20261119-deaa293.json | 1 | passed |
| s4-20261119-deaa293.json | 1 | passed |
| s5-10s-jobs-20261130-a5192b1.json | 1 | passed |
| s5-10s-none-20261130-a5192b1.json | 1 | passed |
| s5-2s-jobs-20261130-a5192b1.json | 1 | passed |
| s5-2s-none-20261130-a5192b1.json | 1 | passed |

None was made with `max_load` above 1.0, so none is affected. No result file was edited, and the README's "Kept results" section is unchanged.

## Open questions

None.
