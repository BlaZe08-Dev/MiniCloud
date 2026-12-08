Task: V3-1a-audit
Branch: agent/claude/V3-1a-audit
Work tip (last commit before this report): e9d7fc6
Date: 2026-12-09

# Review V3-1a

Commit reviewed: `f9ae347` (`origin/agent/gemini/V3-1a`; work tip `baeae99`).

Verdict: **CHANGES REQUIRED** (a small fix round). 2 major, 3 minor, 1 nit. No blocker. Nothing runs a
container, nothing registers `container` in production code, and every ADR-0024 Section 4.2 number is
enforced at the right boundary. Fix F1 and F2 before merge. F3 to F6 can go in the same round.

Method: static review against ADR-0024 Sections 4.1 to 4.4, 5, 7.7, 11 and 12 (V3-1a row), then Go
attack tests and mutation proofs in a throwaway detached worktree of `f9ae347` under my scratchpad. The
worktree was removed afterwards (`git worktree remove --force`, `git worktree prune`). No Docker, no
`sudo`, no change to Gemini's files. The attack tests are in Appendix A.

## Findings

### F1 (major): the strict decoder matches keys case-insensitively, so "unknown payload fields rejected" is looser than the ADR

`DecodeAndValidate` (`internal/executor/container/container.go:150-166`) uses `encoding/json` v1 with
`DisallowUnknownFields`. v1 matches member names case-insensitively, so `Image`, `COMMAND` and
`limits.CPUS_MILLI` are accepted as known fields. ADR-0024 Section 4.2 says unknown payload fields are
rejected, and the payload is a new schema, so nothing needs v1 leniency.

Evidence (attack test, `DecodeAndValidate` directly):

```text
case_variant_key_Image    err=<nil> image="docker.io/library/busybox@sha256:0123…cdef" cmd=["a"]
case_variant_key_COMMAND  err=<nil> …
case_variant_limits_key   err=<nil> …   (payload {"limits":{"CPUS_MILLI":100}})
```

End to end, with `container` registered in a test-only registry (Appendix A, `TestAudit_APIBoundary`),
`POST /v1/jobs` stores a payload whose bytes disagree with what Go will run:

```text
dup_image            -> 400 MALFORMED_JSON        (ADR-0004 OD-27 rejects exact duplicates)
dup_case_image       -> 201 {"payload":{"image":"x","IMAGE":"docker.io/library/busybox@sha256:…"}}
case_variant_Image   -> 201 {"payload":{"Image":"docker.io/library/busybox@sha256:…"}}
lone_surrogate       -> 400 MALFORMED_JSON        (C3b)
raw_invalid_utf8     -> 400 MALFORMED_JSON        (C3b)
```

Impact: no allowlist bypass today. Go validates the value Go decodes, and the worker decodes the same
way. But any case-sensitive reader of the stored payload (`payload->>'image'` in SQL, `mc` output, a
future audit or dispatch tool) sees `image: "x"` while the worker runs the other image. That is a parser
differential on the one field the image policy depends on. It is unreachable before V3-2 (OD-30 C) and
becomes reachable when V3-2 registers the task.

Related: the task layer itself silently turns invalid UTF-8 into U+FFFD (`\udc00`, raw `\xff`, raw
`\xc3` in an env value all give `err=<nil>`). The `utf8.ValidString` checks at `container.go:289` and
`:319` are only reachable from `ValidatePayload` with a Go-built struct. The API boundary catches this
today (C3b), but the worker's E1 check should not depend on how the coordinator decoded the body.

Suggested fix (proved in the throwaway worktree): decode with `encoding/json/v2`, which the API already
uses (`internal/api/handlers.go:111`). Its defaults are case-sensitive, reject duplicate names, reject
invalid UTF-8, and reject trailing data.

```go
var p Payload
if err := jsonv2.Unmarshal(payload, &p, jsonv2.RejectUnknownMembers(true)); err != nil {
	return Payload{}, fmt.Errorf("invalid container payload: %w", err)
}
```

With that change, all of Gemini's tests still pass. The case-variant, duplicate (`image` twice, `env`
name twice) and invalid-UTF-8 attacks are all rejected. Add one test each for a case-variant key, a
duplicate key and a lone surrogate on the JSON path.

### F2 (major): the import guard misses an indirect import

`TestGuard_OD30C_BinariesDoNotImportContainerPackage` (`tests/review/container_disabled_guard_test.go:106-133`)
parses only the files under `cmd/coordinator` and `cmd/worker`. A binary that reaches the package
through another package is not caught.

Mutation A25 (throwaway worktree): I added `internal/wiring/wiring.go` (imports `container`, returns
`&container.Task{}`) and, in `cmd/worker/main.go`, `registry.Register(wiring.Task())`.

```text
worker builds with container registered
ok  	…/internal/executor/container
ok  	…/tests/review                      <- guard stays green
$ go list -deps ./cmd/worker | grep executor/container
github.com/BlaZe08-Dev/MiniCloud/internal/executor/container
```

The direct-import case is caught (A26: `cmd/coordinator/main.go imports forbidden package … (OD-30 C)`).
Aliases, dot and blank imports are handled, because the check reads `imp.Path`. Build-tagged files are
parsed too, which is correct.

Suggested fix: check the transitive closure. For example, run `go list -deps ./cmd/coordinator ./cmd/worker`
in the test (`tests/integration/local_core_test.go` already runs `go`) and fail if the container import
path appears. Keep the AST check as a fast first signal if you like. Add a positive control, for example
assert that `./internal/executor/container` itself lists `internal/domain`, so a wrong module path or an
empty output cannot pass silently.

### F3 (minor): the guard skips one dispatch policy that exists on main

The guard covers `fifo_pull` (default and explicit), `round_robin`, admission on and off, and
`WithLocalOnly` true and false. It does not cover `round_robin_fallback` (`internal/domain/assignment.go:9`),
which is a valid `MINICLOUD_DISPATCH_POLICY` value. Registry lookup happens before any policy code
(`internal/coordinator/service.go:268`), so the risk is low, but the brief and ADR 4.4 say "every
documented setting". The memory strategy and node-reporting settings also do not touch the registry.
Postgres storage is not covered either, which is acceptable because the lookup comes before storage.

Suggested fix: add `round_robin_fallback` rows with admission on and off.

Positive control: verified. Registering any `"container"` task in `executor.NewRegistry` fails all 8
subtests, each with `error.code = "INVALID_REQUEST", want "UNKNOWN_TASK_TYPE"` (G6 below). Gemini's G6
proof matches.

### F4 (minor): the `Execute` stub fails quietly and is retryable

`container.go:144-146` returns `errors.New("container execution is not implemented")`. It never runs
anything, which is correct. But the error wraps no sentinel, so `executor.Classify` gives `UNKNOWN`,
which is retried up to `max_attempts`, with exit code 1 and no log line:

```text
code=1 err=container execution is not implemented class=UNKNOWN
```

The task is not registered anywhere (`grep -rn executor/container` over non-test code finds only the
package itself; `go list -deps ./cmd/coordinator ./cmd/worker` does not include it), so this cannot
happen in production today. If it is ever reached by mistake, it should fail once and loudly.

Suggested fix: `return "", fmt.Errorf("%w: container execution is not implemented before V3-1b", domain.ErrUnknownTaskType)`
(PERMANENT, no retry loop), plus a one-line test asserting `Classify` is `PERMANENT`.

### F5 (minor): `env` values may be JSON `null`

`{"env":{"A":null}}` is accepted as `A=""` (attack `env_value_null`, `err=<nil>`; also 201 through the
API). ADR 4.2 allows only string values of at most 4096 bytes. `command: [null]` is rejected, but only by
accident through the 1-byte minimum. json/v2 (F1) still maps `null` to the zero value, so the F1 fix
alone does not close this.

Suggested fix: decode `Env` as `map[string]*string` (or check with `jsontext`) and reject a nil value.
For `limits`, treating `null` as absent matches `domain.Requirements`, which is fine. Say so in a comment.

### F6 (nit): missing test cases and one undocumented stricter rule

- No unit test for an allowlisted image with a prefix or suffix added. Behaviour is correct (my attacks
  `allowlisted_plus_suffix`, `allowlisted_with_prefix` are rejected); add them as regression cases.
- The UTF-8 tests use only `ValidatePayload` (`value_invalid_utf8_rejected`, `invalid_utf8_in_command_rejected`).
  After F1, add JSON-path cases.
- Stricter than the ADR: the image must have at least 1 byte before `@sha256:` (`only_digest_no_repo_rejected`).
  This is harmless, because no allowlist entry would be a bare digest. Number forms `1e3`, `1000.0` and
  `32.0` are rejected by the int decode, which is fine. Note both in the package doc.

## Check 1: every ADR 4.2 rule

| ADR rule | Code | Both sides tested? | vs ADR |
|---|---|---|---|
| image required | `:230` | `empty_rejected` / `valid_allowed` | exact |
| image ≤ 255 bytes | `:233` | `max_255_bytes` / `256_bytes_rejected` | exact |
| printable ASCII, no whitespace | `:239-244` | space, tab, newline, DEL, non-ASCII / valid | exact |
| not starting with `-` | `:236` | `leading_dash_rejected` / valid | exact |
| ends `@sha256:` + 64 lowercase hex | `:245-259` | 63, 65 hex, uppercase, non-hex / valid | exact (stricter: needs a name, F6) |
| in allowlist, exact match | `:261-269` | `not_in_allowlist`, empty list / valid | exact; prefix/suffix untested (F6) |
| command 1 to 64 elements | `:273-278` | nil, empty, 65 / 1, 64 | exact |
| element 1 to 4096 bytes | `:280-285` | empty element, 4097 / 1 byte, 4096 | exact |
| element no NUL, valid UTF-8 | `:286-291` | NUL, invalid UTF-8 (Go struct only) | JSON path replaces bad UTF-8 (F1) |
| env ≤ 32 entries | `:297` | 33 / 32 | exact |
| env name regex | `:326-341` | empty, digit first, hyphen, `=`, 65 bytes / 64 bytes | exact |
| env value ≤ 4096, no NUL, valid UTF-8 | `:313-321` | 4097, NUL, invalid UTF-8 / 4096 | `null` accepted (F5); UTF-8 as above |
| cpus_milli default 1000, 100 to 64000 | `:347-352`, `:199` | 0, 99, 64001 / 100, 64000 | exact |
| pids default 256, 16 to 4096 | `:353-358`, `:200` | 0, 15, 4097 / 16, 4096 | exact |
| tmpfs_mb default 16, 1 to 4096 | `:359-364`, `:201` | 0, 4097 / 1, 4096 | exact |
| tmpfs_mb + 8 < memory_mb | `:214` | 24 vs 32 fails / 23 vs 32, 24 vs 33 pass | exact (Gemini's reading of the 130b example is right) |
| memory_mb required, ≥ 32 | `:188-194` | nil req, nil field, 31 / 32 | exact; coordinator call is V3-2 per ADR 4.2 |
| unknown payload fields rejected | `:153` | unknown top-level and `limits` fields | **looser: case-variant keys accepted (F1)** |
| 64 KiB payload cap (E1) | `executor.Registry.Execute`, `SubmitJobWithRequirements` | `TestRegistry_PayloadCapApplies`; my 64 KiB + 1 → `ErrPayloadTooLarge` | exact |

## Check 2: attack results (`DecodeAndValidate`, Appendix A)

| Input | Result | Verdict |
|---|---|---|
| `image: null` | `image is required` | ok |
| `command: null`, `[]`, absent | `command must have at least 1 element` | ok, all three the same |
| `command: [null]` | `command[0] must be at least 1 byte` | ok (incidental) |
| `env: null`, `limits: null`, each limit `null` | accepted, defaults | ok (null = absent, like `Requirements`) |
| `env: {"A": null}` | accepted as `""` | F5 |
| duplicate `image`, bad value last | rejected by allowlist | ok in Go; API rejects exact duplicates anyway |
| duplicate `image`, good value last | accepted | parser differential; API rejects (OD-27); F1 fix rejects at task level |
| duplicate `env` name | last wins, one entry | as above |
| `Image`, `COMMAND`, `CPUS_MILLI` | accepted | **F1** |
| `env` name `ſ` (U+017F, folds to `s`) | rejected by name regex | ok |
| `1e3`, `1000.0`, `32.0` | `cannot unmarshal number … of type int` | ok (stricter) |
| `pids: -1` | range error | ok |
| `tmpfs_mb: 9223372036854775807` | range error before `+ 8`, so no overflow | ok |
| `tmpfs_mb: 99999999999999999999` | decode error | ok |
| `ResolveLimits` with `tmpfs 1<<62` | rejected by `validateLimits` before the sum | ok |
| `\udc00`, raw `\xff\xfe`, raw `\xc3` | accepted, replaced by U+FFFD | F1 (API catches today) |
| `\u0000` in command, in image | rejected | ok |
| uppercase digest hex | rejected | ok |
| allowlisted image + suffix, prefix + allowlisted image | rejected | ok (F6: add tests) |
| empty allowlist; allowlist `[""]` | rejected | ok, fails closed |
| `{…}{}`, `{…}x` | `trailing data after JSON object` | ok |
| `{…}` + whitespace | accepted | ok |
| `null`, `[]`, empty payload | rejected | ok |
| 64 KiB + 1 via `Registry.Execute` | `ErrPayloadTooLarge` | ok |

## Check 3: absent vs zero

Correct for all three limits. `Limits` uses `*int` (`container.go:111-115`). `ResolveLimits` applies a
default only when the pointer is nil (`:202-212`). A present zero fails `validateLimits` (`:347-364`),
and `ResolveLimits` calls `validateLimits` itself (`:195`), so a caller that skips `Validate` still
cannot pass a zero (mutation A22 killed by `present_zero_cpus_rejected`). Probe: `Limits{}` and nil
`Limits` both give `{CPUsMilli:1000 PIDs:256 TmpfsMB:16}`. `{CPUsMilli:&0}`, `{PIDs:&0}` and
`{TmpfsMB:&0}` are each rejected.

## Check 4: `Execute` stub and registration

It never runs anything: it returns an error without reading the payload. It is registered nowhere in
production code: `cmd/coordinator/main.go:150` and `cmd/worker/main.go:38` use `executor.NewRegistry()`,
which registers echo, sleep and sha256_loop only (`internal/executor/executor.go:43-51`), and
`go list -deps ./cmd/coordinator ./cmd/worker` does not contain the package. "Fails loudly" is only half
true (F4).

## Check 5: guard test

Configuration coverage: F3. Positive control: yes (G6, all 8 subtests fail). Import check: robust to
aliases, not to indirect imports (F2).

## Check 6: error mapping

Consistent with the other tasks. `Task.Validate` returns plain errors. Both callers wrap them in
`domain.ErrInvalidRequest`: `Registry.Execute` (`internal/executor/executor.go:90-92`) and
`SubmitJobWithRequirements` (`internal/coordinator/service.go:273-275`). That maps to 400
`INVALID_REQUEST` (`internal/api/handlers.go:162-163`) and to PERMANENT (`internal/executor/classify.go:24-27`).
`ResolveLimits` wraps `domain.ErrInvalidRequest` itself. Probe `TestAudit_InvalidMapsToInvalidRequest`:
an invalid payload through `Registry.Execute` and a failing `ResolveLimits` (tmpfs 24, memory 32) both
satisfy `errors.Is(err, domain.ErrInvalidRequest)` and `Classify == PERMANENT`. Exception: the stub's
error is UNKNOWN (F4).

## Check 7: mutation proofs

Each mutant was applied to a clean copy of `f9ae347`, then I ran
`go test -count=1 ./internal/executor/container/ ./tests/review/ -run 'Test(Validate|Decode|Resolve|Registry|Task|Guard_OD30C)'`.
A mutant counts as killed only on an assertion failure. A build failure does not count: my first G6
attempt failed to compile, so I redid it with a stub that compiles.

| # | Mutation | Result (first failing subtest) |
|---|---|---|
| G1 | drop the leading `-` check | killed: `TestValidate_ImageRules/leading_dash_rejected` |
| G2 | drop `len(cmd) > MaxCommandArgs` | killed: `TestValidate_CommandRules/65_args_rejected` |
| G3 | drop `len(env) > MaxEnvEntries` | killed: `TestValidate_EnvRules/33_entries_rejected` |
| G4 | drop `v < MinCPUsMilli` | killed: `TestValidate_LimitsAndStrictDecoding/cpus_zero_rejected` |
| G5 | drop `+TmpfsReserveMB` | killed: `TestResolveLimits/tmpfs_24_vs_memory_32_fails` |
| G6 | `r.tasks["container"] = &EchoTask{}` in `NewRegistry` | killed: all 8 guard subtests, `error.code = "INVALID_REQUEST", want "UNKNOWN_TASK_TYPE"` |
| A1 | tmpfs join `>=` → `>` | killed: `TestResolveLimits/tmpfs_24_vs_memory_32_fails` |
| A2 | `MinMemoryMB` off by one | killed: `TestResolveLimits/memory_31_rejected` |
| A3 | nil `memory_mb` defaults instead of failing | killed: `TestResolveLimits/nil_requirements_rejected` |
| A4 | accept uppercase hex | killed: `TestValidate_ImageRules/uppercase_hex_rejected` |
| A5 | allow space (0x20) in image | killed: `TestValidate_ImageRules/space_rejected` |
| A6 | image length off by one | killed: `TestValidate_ImageRules/256_bytes_rejected` |
| A7 | command element length off by one | killed: `TestValidate_CommandRules/4097_byte_element_rejected` |
| A8 | drop command NUL check | killed: `TestValidate_CommandRules/nul_byte_rejected` |
| A9 | drop command UTF-8 check | killed: `TestValidate_CommandRules/invalid_utf8_in_command_rejected` |
| A10 | drop env value NUL check | killed: `TestValidate_EnvRules/value_nul_rejected` |
| A11 | drop env value UTF-8 check | killed: `TestValidate_EnvRules/value_invalid_utf8_rejected` |
| A12 | env value length off by one | killed: `TestValidate_EnvRules/value_4097_bytes_rejected` |
| A13 | env name length off by one | killed: `TestValidate_EnvRules/name_65_bytes_rejected` |
| A14 | allow a digit as the first env name char | killed: `TestValidate_EnvRules/name_starts_digit_rejected` |
| A15 | drop `DisallowUnknownFields` | killed: `TestValidate_LimitsAndStrictDecoding/unknown_top_level_field_rejected` |
| A16 | ignore trailing data | killed: `TestValidate_LimitsAndStrictDecoding/trailing_data_rejected` |
| A17 | drop `v > MaxPIDs` | killed: `pids_4097_rejected` |
| A18 | drop `v > MaxTmpfsMB` | killed: `tmpfs_4097_rejected` |
| A19 | drop `v > MaxCPUsMilli` | killed: `cpus_64001_rejected` |
| A20 | drop `v < MinPIDs` | killed: `pids_zero_rejected` |
| A21 | drop `v < MinTmpfsMB` | killed: `tmpfs_zero_rejected` |
| A22 | `ResolveLimits` skips `validateLimits` | killed: `TestResolveLimits/present_zero_cpus_rejected` |
| A23 | command element minimum off by one | killed: `TestValidate_CommandRules/empty_element_rejected` |
| A24 | drop the `@sha256:` separator check | killed: `TestValidate_ImageRules/65_hex_rejected` |
| A25 | indirect import: `cmd/worker` → `internal/wiring` → `container`, registered | **survived** (F2) |
| A26 | `cmd/coordinator/main.go` imports and registers `container` | killed: `TestGuard_OD30C_BinariesDoNotImportContainerPackage` |

Gemini's 6 proofs reproduce. 29 of my 30 extra mutants (24 rule mutants + A25 + A26 + the G6 redo + the
A14 redo) are killed. The one survivor is A25.

## Gate

```text
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.707s

$ make gate   (on e9d7fc6)
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 890 SKIP 239 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.749s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 660 database skips, each in exactly one target
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

## Appendix A: attack tests (not committed; ran in the throwaway worktree)

<details><summary><code>internal/executor/container/audit_attack_test.go</code></summary>

```go
package container_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
)

const (
	img = testImage
	hex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func TestAudit_Attacks(t *testing.T) {
	I := `"` + img + `"`
	cases := []struct {
		name    string
		payload string
		wantOK  bool
	}{
		{"image_null", `{"image":null,"command":["a"]}`, false},
		{"command_null", `{"image":` + I + `,"command":null}`, false},
		{"command_empty", `{"image":` + I + `,"command":[]}`, false},
		{"command_absent", `{"image":` + I + `}`, false},
		{"env_null", `{"image":` + I + `,"command":["a"],"env":null}`, true},
		{"limits_null", `{"image":` + I + `,"command":["a"],"limits":null}`, true},
		{"cpus_null", `{"image":` + I + `,"command":["a"],"limits":{"cpus_milli":null}}`, true},
		{"pids_null", `{"image":` + I + `,"command":["a"],"limits":{"pids":null}}`, true},
		{"tmpfs_null", `{"image":` + I + `,"command":["a"],"limits":{"tmpfs_mb":null}}`, true},
		{"command_elem_null", `{"image":` + I + `,"command":[null]}`, false},
		{"env_value_null", `{"image":` + I + `,"command":["a"],"env":{"A":null}}`, false},
		{"dup_image_bad_last", `{"image":` + I + `,"image":"evil@sha256:` + hex + `","command":["a"]}`, false},
		{"dup_image_good_last", `{"image":"evil@sha256:` + hex + `","image":` + I + `,"command":["a"]}`, true},
		{"case_variant_key_Image", `{"Image":` + I + `,"command":["a"]}`, false},
		{"case_variant_key_COMMAND", `{"image":` + I + `,"COMMAND":["a"]}`, false},
		{"case_variant_limits_key", `{"image":` + I + `,"command":["a"],"limits":{"CPUS_MILLI":100}}`, false},
		{"dup_env_names", `{"image":` + I + `,"command":["a"],"env":{"A":"1","A":"2"}}`, true},
		{"cpus_1e3", `{"image":` + I + `,"command":["a"],"limits":{"cpus_milli":1e3}}`, false},
		{"cpus_1000.0", `{"image":` + I + `,"command":["a"],"limits":{"cpus_milli":1000.0}}`, false},
		{"tmpfs_32.0", `{"image":` + I + `,"command":["a"],"limits":{"tmpfs_mb":32.0}}`, false},
		{"pids_negative", `{"image":` + I + `,"command":["a"],"limits":{"pids":-1}}`, false},
		{"tmpfs_maxint64", `{"image":` + I + `,"command":["a"],"limits":{"tmpfs_mb":9223372036854775807}}`, false},
		{"tmpfs_overflow", `{"image":` + I + `,"command":["a"],"limits":{"tmpfs_mb":99999999999999999999}}`, false},
		{"lone_surrogate_cmd", `{"image":` + I + `,"command":["\udc00"]}`, false},
		{"raw_invalid_utf8_cmd", "{\"image\":" + I + ",\"command\":[\"\xff\xfe\"]}", false},
		{"raw_invalid_utf8_env", "{\"image\":" + I + ",\"command\":[\"a\"],\"env\":{\"A\":\"\xc3\"}}", false},
		{"nul_escape_cmd", `{"image":` + I + `,"command":["a\u0000b"]}`, false},
		{"nul_escape_image", `{"image":"x\u0000@sha256:` + hex + `","command":["a"]}`, false},
		{"upper_hex", `{"image":"` + strings.ToUpper(img) + `","command":["a"]}`, false},
		{"allowlisted_plus_suffix", `{"image":"` + img + `0","command":["a"]}`, false},
		{"allowlisted_with_prefix", `{"image":"x` + img + `","command":["a"]}`, false},
		{"trailing_object", `{"image":` + I + `,"command":["a"]}{}`, false},
		{"trailing_garbage", `{"image":` + I + `,"command":["a"]}x`, false},
		{"trailing_whitespace", `{"image":` + I + `,"command":["a"]}` + " \n\t", true},
		{"top_level_null", `null`, false},
		{"top_level_array", `[]`, false},
		{"empty", ``, false},
		{"env_name_unicode_fold", `{"image":` + I + `,"command":["a"],"env":{"ſ":"x"}}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := container.DecodeAndValidate([]byte(tc.payload), testConfig())
			t.Logf("err=%v image=%q cmd=%q env=%q", err, p.Image, p.Command, p.Env)
			if (err == nil) != tc.wantOK {
				t.Errorf("ADR-expected ok=%v, got err=%v", tc.wantOK, err)
			}
		})
	}
}

func TestAudit_EmptyAllowlist(t *testing.T) {
	_, err := container.DecodeAndValidate([]byte(`{"image":"`+img+`","command":["a"]}`), container.Config{})
	if err == nil {
		t.Fatal("empty allowlist accepted")
	}
	_, err = container.DecodeAndValidate([]byte(`{"image":"`+img+`","command":["a"]}`), container.Config{AllowedImages: []string{""}})
	if err == nil {
		t.Fatal("allowlist with empty entry accepted")
	}
}

func TestAudit_PayloadCap(t *testing.T) {
	reg := executor.NewRegistry()
	reg.Register(&container.Task{Config: testConfig()})
	pad := strings.Repeat("a", executor.MaxPayloadSizeBytes)
	big := `{"image":"` + img + `","command":["a"],"env":{"A":"` + pad + `"}}`
	big = big[:executor.MaxPayloadSizeBytes+1]
	_, _, err := reg.Execute(context.Background(), "container", []byte(big), 0)
	if !errors.Is(err, domain.ErrPayloadTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestAudit_ExecuteStub(t *testing.T) {
	reg := executor.NewRegistry()
	reg.Register(&container.Task{Config: testConfig()})
	_, code, err := reg.Execute(context.Background(), "container", []byte(`{"image":"`+img+`","command":["a"]}`), 0)
	t.Logf("code=%d err=%v class=%s", code, err, executor.Classify(err))
	if err == nil {
		t.Fatal("stub returned nil")
	}
	_, err = (&container.Task{}).Execute(context.Background(), []byte(`garbage`))
	t.Logf("direct stub err=%v class=%s", err, executor.Classify(err))
}

func TestAudit_InvalidMapsToInvalidRequest(t *testing.T) {
	reg := executor.NewRegistry()
	reg.Register(&container.Task{Config: testConfig()})
	_, _, err := reg.Execute(context.Background(), "container", []byte(`{"image":"bad"}`), 0)
	if !errors.Is(err, domain.ErrInvalidRequest) || executor.Classify(err) != domain.ClassPermanent {
		t.Fatalf("got %v class %s", err, executor.Classify(err))
	}
	m := int64(32)
	tm := 24
	_, err = container.ResolveLimits(container.Payload{Limits: &container.Limits{TmpfsMB: &tm}}, &domain.Requirements{MemoryMB: &m})
	if !errors.Is(err, domain.ErrInvalidRequest) || executor.Classify(err) != domain.ClassPermanent {
		t.Fatalf("ResolveLimits got %v", err)
	}
}

func TestAudit_ResolveLimitsAbsentVsZero(t *testing.T) {
	m := int64(1 << 31)
	zero := 0
	for _, l := range []*container.Limits{{CPUsMilli: &zero}, {PIDs: &zero}, {TmpfsMB: &zero}} {
		if _, err := container.ResolveLimits(container.Payload{Limits: l}, &domain.Requirements{MemoryMB: &m}); err == nil {
			t.Errorf("zero accepted: %+v", l)
		}
	}
	r, err := container.ResolveLimits(container.Payload{Limits: &container.Limits{}}, &domain.Requirements{MemoryMB: &m})
	t.Logf("empty limits -> %+v %v", r, err)
	r, err = container.ResolveLimits(container.Payload{}, &domain.Requirements{MemoryMB: &m})
	t.Logf("nil limits -> %+v %v", r, err)
	big := 1 << 62
	if _, err := container.ResolveLimits(container.Payload{Limits: &container.Limits{TmpfsMB: &big}}, &domain.Requirements{MemoryMB: &m}); err == nil {
		t.Error("huge tmpfs accepted")
	}
	neg := int64(-1)
	if _, err := container.ResolveLimits(container.Payload{}, &domain.Requirements{MemoryMB: &neg}); err == nil {
		t.Error("negative memory accepted")
	}
	// boundaries on default tmpfs 16: memory 24 fails (16+8=24), 25 passes; MinMemoryMB 32 dominates
	for _, mm := range []int64{31, 32} {
		mm := mm
		_, err := container.ResolveLimits(container.Payload{}, &domain.Requirements{MemoryMB: &mm})
		t.Logf("memory %d default tmpfs -> %v", mm, err)
	}
}
```
</details>

<details><summary><code>tests/review/audit_api_attack_test.go</code> (registers <code>container</code> in a test-only registry)</summary>

```go
package review_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

func TestAudit_APIBoundary(t *testing.T) {
	const img = "docker.io/library/busybox@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	reg := executor.NewRegistry()
	reg.Register(&container.Task{Config: container.Config{AllowedImages: []string{img}}})
	svc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), reg, 10*time.Second)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	defer ts.Close()
	I := `"` + img + `"`
	for name, p := range map[string]string{
		"control_valid":       `{"image":` + I + `,"command":["a"]}`,
		"case_variant_Image":  `{"Image":` + I + `,"command":["a"]}`,
		"dup_image":           `{"image":"x","image":` + I + `,"command":["a"]}`,
		"dup_case_image":      `{"image":"x","IMAGE":` + I + `,"command":["a"]}`,
		"dup_env":             `{"image":` + I + `,"command":["a"],"env":{"A":"1","A":"2"}}`,
		"lone_surrogate":      `{"image":` + I + `,"command":["\udc00"]}`,
		"raw_invalid_utf8":    "{\"image\":" + I + ",\"command\":[\"\xff\"]}",
		"env_value_null":      `{"image":` + I + `,"command":["a"],"env":{"A":null}}`,
	} {
		body := `{"task_type":"container","payload":` + p + `,"timeout_seconds":60,"max_attempts":1}`
		resp, err := http.Post(ts.URL+"/v1/jobs", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Logf("%-20s -> %d %s", name, resp.StatusCode, strings.TrimSpace(string(b))[:min(140, len(strings.TrimSpace(string(b))))])
	}
}
```
</details>
