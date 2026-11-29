Task: DEV-GOPIN-1 (quality gate refuses the wrong Go version; tooling only)
Branch: agent/claude/DEV-GOPIN-1
Work tip (last commit before this report): 9ee7099
Date: 2026-11-29

# DEV-GOPIN-1 final report

## Files changed (git diff --stat origin/main, before this report commit)
```
 Makefile                    | 14 +++++++++-----
 scripts/check-go-version.sh | 22 ++++++++++++++++++++++
 scripts/gate.sh             |  9 +++++++++
 3 files changed, 40 insertions(+), 5 deletions(-)
```
Only owned files changed. go.mod, go.sum, docs/agents/TASKS.md and all .go files are untouched.

## Verification (executed; output pasted from the scratchpad files)

1. Right Go, `make gate` (go1.22.2):
```
ok:     go version go1.22.2
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
PASS 574 SKIP 136 FAIL 0
GATE PASSED (136 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
   Matches the V2-1d baseline (PASS 574 SKIP 136 FAIL 0).

2. Wrong Go, `PATH=/usr/local/go/bin:$PATH make gate`:
```
GO VERSION MISMATCH: go.mod wants go1.22.2, but /usr/local/go/bin/go reports go1.27.4
see docs/adr/0009-postgres-persistence-and-driver.md (Toolchain guardrail)
make: *** [Makefile:30: go-version] Error 1
exit=2
```
   Mismatch names go1.27.4. No go test ran. **Deviation:** because `gate` depends on `go-version`, make stops before `scripts/gate.sh` starts, so **.gate.log is not created or touched** in this path. The "no go test ran" evidence is the same script run directly:
```
GO VERSION MISMATCH: go.mod wants go1.22.2, but /usr/local/go/bin/go reports go1.27.4
see docs/adr/0009-postgres-persistence-and-driver.md (Toolchain guardrail)
GATE FAILED (wrong Go version)
exit=1
```
   and .gate.log then contained those three lines only (0 test lines). The setup's expectation that make's path writes .gate.log conflicts with the Makefile prerequisite the setup also asks for; I kept the prerequisite and did not change the design silently.

3. Wrong Go plus `GOTOOLCHAIN=go1.22.2`: same mismatch, exit 2. The probe forces `GOTOOLCHAIN=local`, so the env override does not change the result. No toolchain was downloaded.

4. `PATH=/usr/local/go/bin:$PATH make test-db` exit=2 and `make test-security` exit=2, both stopping at the version message with no test output.

5. Right Go:
```
make test-db        exit=0   PASS 212 SKIP 0 FAIL 0   (ok ... ./internal/storage/postgres, ./internal/coordinator, ./tests/integration)
make test-security  exit=0   PASS 80 SKIP 0 FAIL 0    (ok ... ./tests/faultinject, ./tests/abuse)
```
   Counts are from grep of the -v output files. Logs: /tmp/claude-1000/-home-neelesh-MiniCloud-claude/58d0ea27-0257-49ab-8b37-5b718ba203bd/scratchpad/v5-test-db.txt and /tmp/claude-1000/-home-neelesh-MiniCloud-claude/58d0ea27-0257-49ab-8b37-5b718ba203bd/scratchpad/v5-test-security.txt.

6. Mutant (throwaway worktree ~/mc-mut-claude, created and removed): `check-go-version.sh` made to `exit 0` at the top. Wrong Go, `make gate`:
```
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
FAILED: env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
PASS 571 SKIP 136 FAIL 3
GATE FAILED (full log: .gate.log)
--- FAIL: TestAPI_PollPayloadIsNotHTMLEscaped
--- FAIL: TestAbuse_PathParameters
--- FAIL: TestAbuse_HeaderAbuse
```
   The tests ran and the three known go1.27.4 failures appeared. After restoring the real script the same wrong-Go command fails again at the version check (see case 2). The worktree was removed.

7. `git diff --stat origin/main`: see Files changed above.

## Not verified / gaps
- go.mod with a two-part `go 1.22` line would not match `go1.22.2` (exact match only). Recorded as a shortcut comment in the script; upgrade when go.mod drops the patch.
- The mismatch is checked against the Go on PATH only; no other Go install was tried.
- `docs/agents/TASKS.md` has no DEV-GOPIN-1 row (DOC-SYNC-3 owns it, per the setup).
- The `.gate.log` gap in case 2 is open for the owner: either accept that make-path failures leave no log, or have the prerequisite call gate.sh instead.

## AGENTS.md or ADR conflicts
- None against AGENTS.md. The setup's expected `.gate.log` result (case 2) conflicts with its own Makefile prerequisite design. Reported above, not resolved silently.

# Fix round 1

Work tip (last commit before this report): 688dbb7
Date: 2026-11-29

## Change
- F-01 (Minor, from orchestrator review of 0537814): a GOTOOLCHAIN value other than `local`
  was only a warning, so `make test-db` / `make test-security` could run under go1.27.4 and
  download it. `scripts/check-go-version.sh` now exits 1 with one line naming the value and
  ADR-0009 (condition 2). Nothing else changed. Commit 688dbb7.
- Decision on the .gate.log conflict (orchestrator): kept the `go-version` prerequisite; no
  .gate.log on the make path is accepted.

## Verify (executed)
1. `GOTOOLCHAIN=go1.27.4 make test-db`:
```
GOTOOLCHAIN is 'go1.27.4', must be 'local' (docs/adr/0009-postgres-persistence-and-driver.md, condition 2)
make: *** [Makefile:30: go-version] Error 1
exit=2
```
   Module cache `ls ~/go/pkg/mod/golang.org/` before and after: identical (`toolchain@v0.0.1-go1.22.2.linux-amd64`, `x`). No toolchain downloaded.
2. `GOTOOLCHAIN=go1.27.4 make test-security`: same message, exit=2.
   `GOTOOLCHAIN=auto make gate`: `GOTOOLCHAIN is 'auto', must be 'local' (...)`, exit=2.
   Module cache unchanged after all three.
3. `GOTOOLCHAIN=local make gate` (go1.22.2):
```
PASS 574 SKIP 136 FAIL 0
GATE PASSED (136 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
exit=0
```
   `GOTOOLCHAIN=local make test-db`: PASS 212 SKIP 0 FAIL 0, exit=0.
   `GOTOOLCHAIN=local make test-security`: PASS 80 SKIP 0 FAIL 0, exit=0.
   Note: the gate prints `ok: go version go1.22.2` twice, once from the make prerequisite and once from gate.sh. Harmless.
4. Mutant (throwaway worktree `~/mc-mut-claude`, removed afterwards): warning restored.
```
mutant, check 1 (expect past check):
warning: GOTOOLCHAIN is not 'local'
ok:     go version go1.22.2
exit=0
```
   Restored script after the same run:
```
GOTOOLCHAIN is 'go1.27.4', must be 'local' (docs/adr/0009-postgres-persistence-and-driver.md, condition 2)
make: *** [Makefile:30: go-version] Error 1
exit=2
```
5. `git diff --stat origin/main` (on 688dbb7): Makefile, scripts/check-go-version.sh, scripts/gate.sh, reports/claude/DEV-GOPIN-1.md. Only owned files.
