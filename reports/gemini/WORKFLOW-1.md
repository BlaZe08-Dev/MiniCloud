Task: WORKFLOW-1
Branch: agent/gemini/WORKFLOW-1
Work tip (last commit before this report): fef7393
Date: 2026-12-03

# Handoff WORKFLOW-1

Branch / last commit: `agent/gemini/WORKFLOW-1` / `fef7393` (`ci: run CLI walkthrough only on workflow_dispatch and v* tags`, branched from `origin/main` at `2411342`)

## What changed (by package)

- `.github/workflows/cli-walkthrough.yml`:
  - Replaced the `push: branches: [main]` + `paths:` trigger with `push: tags: ["v*"]`, keeping `workflow_dispatch:`.
  - Updated `actions/checkout@v4` to check out `ref: main` with `fetch-depth: 0`, with a YAML comment explaining that even on tag-triggered runs the job checks out and pushes to `main` (never the tag) because the GIF documents the current README and release tags must stay immutable.
  - Updated the push command in `Commit updated walkthrough` from `git push --quiet` to `git push --quiet origin HEAD:main` (after `git pull --rebase origin main`), with a YAML comment noting that pushing explicitly to `main` prevents tag-triggered runs from moving or touching the tag.
  - Kept `permissions: contents: write`, the `concurrency` group (`minicloud-live-cli-walkthrough`, `cancel-in-progress: false`), Go `1.27.4`, `make demo`, `scripts/render_cli_walkthrough.py`, and the `git diff --cached --quiet` ("nothing to commit") check.

Final `on:` block:
```yaml
on:
  workflow_dispatch:
  push:
    tags:
      - "v*"
```

Final checkout step:
```yaml
      # Check out and push to main (never the tag) even on tag-triggered runs:
      # the GIF documents the current README, and release tags must stay immutable.
      - uses: actions/checkout@v4
        with:
          ref: main
          fetch-depth: 0
```

Final push step:
```yaml
          git commit --quiet --message "docs: refresh live CLI walkthrough"
          git pull --rebase origin main
          # Push explicitly to main so tag-triggered runs never move or touch the tag.
          git push --quiet origin HEAD:main
```

## Expected behaviour by event & manual trigger

- **Push to `main`:** the workflow does not run (neither `push.branches` nor `paths` is configured).
- **Pushing tag `v1.3.1`:** `push.tags: ["v*"]` triggers the workflow; the job checks out `main` (`ref: main`, `fetch-depth: 0`), runs `make demo` and renders `assets/readme/minicloud-cli.gif`, and if the GIF changed, commits and pushes `HEAD:main` after `git pull --rebase origin main`. At most one commit lands on `main`, and tag `v1.3.1` is never moved or touched.
- **Manual run (`workflow_dispatch`):** behaves identically to a tag run—checks out `main`, renders the GIF, and pushes at most one commit to `main` if changed.
- **How the owner can trigger it manually:**
  ```bash
  gh workflow run "Live CLI walkthrough"
  ```

## Design decisions and deviations from the design doc (with reasons)

None. Followed the WORKFLOW-1 specification verbatim. Note: `origin/main` had advanced to `2411342` (merge of `agent/claude/FLAKY-4` on top of `04a5565`), so `agent/gemini/WORKFLOW-1` was branched from `origin/main` at `2411342`.

## Tests added (name, file, what property it guards, mutation proof)

None (workflow-only change; no Go code or Go tests modified).

## Commands run + real output

- Preflight (`minicloud_gemini_test`):
  ```
  worktree: /home/neelesh/MiniCloud-gemini
  test URL: postgres://***@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable
  test DB:  minicloud_gemini_test
  preflight OK
  ```
- `actionlint` (`go install github.com/rhysd/actionlint/cmd/actionlint@latest && "$(go env GOPATH)/bin/actionlint" .github/workflows/cli-walkthrough.yml`):
  ```
  Command exited with code 0.
  ACTIONLINT OK
  ```
- `make gate` (note: the Go gate does not cover GitHub Actions workflows):
  ```
  ok:     go version go1.27.4
  ok:     gofmt -l .
  ok:     go vet ./...
  ok:     go build ./...
  ok:     make test-docs
  ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
  ok:     DB COVERAGE OK: 265 database skips, each in exactly one target
  PASS 601 SKIP 144 FAIL 0
  GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
  ```
- `git diff --stat origin/main`:
  ```
   .github/workflows/cli-walkthrough.yml | 19 +++++++++----------
   1 file changed, 9 insertions(+), 10 deletions(-)
  ```

## What could not run locally / Known gaps / TODOs

- Live GitHub Actions execution (triggering via `workflow_dispatch` or pushing a `v*` tag and observing the runner push to `origin/main`) cannot be executed locally and was not run.

## Open questions for the orchestrator

None.

## Security review

- **Assumptions challenged:**
  - *Tag-triggered checkout/push safety:* Verified by code reading (`.github/workflows/cli-walkthrough.yml` lines 22-25, 52-55) that `actions/checkout@v4` pins `ref: main` and the push step explicitly specifies `origin HEAD:main`, so a tag push cannot accidentally check out a detached tag commit or push/force-push a tag ref.
  - *Concurrency and race on `main`:* Confirmed by code reading (lines 12-14, 53-55) that `concurrency: group: minicloud-live-cli-walkthrough` (`cancel-in-progress: false`) serializes workflow runs, and `git pull --rebase origin main` precedes `git push --quiet origin HEAD:main` to handle concurrent merges to `main`.
- **Attacks / checks tried:**
  - Ran `actionlint .github/workflows/cli-walkthrough.yml` (**executed**, exit 0, `ACTIONLINT OK`) to check YAML syntax, GitHub Actions expression/context usage, and shellcheck on inline `run:` blocks.
- **Not tested:**
  - End-to-end GitHub Actions runner execution with `GITHUB_TOKEN` (`contents: write`) against `origin/main` (cannot run locally).
- **Findings:** None.
