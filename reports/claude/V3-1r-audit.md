Task: V3-1r-audit
Branch: agent/claude/V3-1r-audit
Work tip (last commit before this report): 185bf8b
Date: 2026-12-09

# Review V3-1r

Commit reviewed: `1aabbc8` (`origin/agent/gemini/V3-1r`; work tip `a5c7112`).

Verdict: **CHANGES REQUIRED** (approve after fixes). 2 major and 7 minor findings. No blocker. Nothing
gives the owner's account root, and nothing puts `mcworker` in `sudo` or `docker`. Fix F1 and F2 before
the owner runs the runbook.

Method: static review plus bash and Go probes, run as my own account (`neelesh`). No `sudo`, no account
creation, no `machinectl`, no Docker commands, no install. To probe the wrapper's runtime behaviour I
used a copy in the throwaway worktree `~/mc-mut-claude/v31r`. Only two lines differ from the reviewed
script (`diff` output below): `TARGET_USER="neelesh"` and `mc_home` pointing at a scratch directory.
Everything else is byte-identical. The probe test binary (`~/mc-mut-claude/probe`) has `TestEnv`, which
logs `os.Environ()` and the working directory, and `TestSleep`, which writes its PID, sleeps 8 s, then
writes `child.done`.

```text
10c10
< readonly TARGET_USER="mcworker"
---
> readonly TARGET_USER="neelesh"
87c87
<     mc_home="$(getent passwd "${TARGET_USER}" | cut -d: -f6)"
---
>     mc_home="/home/neelesh/mc-mut-claude/home"
```

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| 35 validation subtests + 2 tests pass | `go test -v -race -count=1 ./tests/review -run TestMcworkerWrapper` | `rc=0`, `PASS 38 FAIL 0`, 35 `ValidateArgs/` subtests, `ok github.com/BlaZe08-Dev/MiniCloud/tests/review 1.080s` | yes |
| `make test-docs` ok | `make test-docs` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.726s` | yes |
| `make gate` PASS 878 SKIP 239 FAIL 0 | `make gate` (on this branch) | `PASS 878 SKIP 239 FAIL 0`, `GATE PASSED (239 skipped; ...)` | yes |
| Mutation: accept `-test.coverprofile` fails the test | similar mutants run here (table under F6) | single-check mutants are caught; 4 survive | partly (F6) |
| "stdin cap, cleanup on SIGTERM: designed, not executed" | executed here (F1, attacks list) | cap correct; SIGTERM cleanup is **late**, SIGKILL leaks | n/a: was untested; F1 |

## Findings

### F1 — major — wrapper signals: the test binary is never signalled, and SIGKILL leaves it running as `mcworker`
- Location: `scripts/mcworker/mc-test-as-mcworker:98-101`, `:119-126`.
- Evidence label: **executed** (harness copy; see Method).
- Bash postpones a trap until the foreground child exits. The traps `exit 129/130/143` never signal the
  child. SIGTERM, SIGINT or SIGHUP sent to the wrapper (sudo relays these to its command) therefore
  waits for the whole test run. SIGKILL of the wrapper, or the death of sudo's parent, orphans the
  binary, which keeps running as `mcworker`, and leaves `mc-test.*` behind. A compiled test binary has
  **no timeout by default**: `$GOROOT/src/testing/testing.go:476` reads
  `flag.Duration("test.timeout", 0, "... (default 0, timeout disabled)")`. The 10 m default comes from
  `go test`, not from the binary. So nothing bounds the run.
- Repro: `~/mc-mut-claude/sigtest.py` starts the wrapper with `-test.run=^TestSleep$`, waits for
  the child PID, sends the signal to the wrapper, and checks.
  ```text
  harness.sh SIGTERM: wrapper rc=143 after 7.8s child_alive=no tmpdirs_left=0 child_finished=True
  harness.sh SIGINT: wrapper rc=130 after 7.8s child_alive=no tmpdirs_left=0 child_finished=True
  harness.sh SIGHUP: wrapper rc=129 after 7.8s child_alive=no tmpdirs_left=0 child_finished=True
  harness.sh SIGKILL: wrapper rc=-9 after 0.0s child_alive=yes tmpdirs_left=1 child_finished=False
  ```
  (`child_finished=True` means the 8 s test ran to completion despite the signal.)
- Suggested fix (smallest safe design, proven below): run the child in the background under
  `setpriv --pdeathsig KILL` (util-linux, `/usr/bin/setpriv` 2.39.3 present). In the traps, kill the
  child and reap it. `|| true` is needed because a non-zero `wait` inside a trap trips `set -e`; I hit
  this in the first try, where INT and HUP returned 143.
  ```bash
  local rc=0 child
  setpriv --pdeathsig KILL env -i \
      PATH="/usr/bin:/bin" HOME="${mc_home}" \
      XDG_RUNTIME_DIR="/run/user/${mc_uid}" \
      DOCKER_HOST="unix:///run/user/${mc_uid}/docker.sock" \
      "${bin_path}" "$@" &
  child=$!
  trap 'kill -TERM "${child}" 2>/dev/null; wait "${child}" || true; exit 129' HUP
  trap 'kill -TERM "${child}" 2>/dev/null; wait "${child}" || true; exit 130' INT
  trap 'kill -TERM "${child}" 2>/dev/null; wait "${child}" || true; exit 143' TERM
  wait "${child}" || rc=$?
  exit "${rc}"
  ```
  (Delete the three old `trap 'exit 1xx'` lines.) Same probe on that variant:
  ```text
  harness-fix.sh SIGTERM: wrapper rc=143 after 0.0s child_alive=no tmpdirs_left=0 child_finished=False
  harness-fix.sh SIGINT: wrapper rc=130 after 0.0s child_alive=no tmpdirs_left=0 child_finished=False
  harness-fix.sh SIGHUP: wrapper rc=129 after 0.0s child_alive=no tmpdirs_left=0 child_finished=False
  harness-fix.sh SIGKILL: wrapper rc=-9 after 0.0s child_alive=no tmpdirs_left=1 child_finished=False
  ```
  Exit codes still pass through (`TestEnv` rc=0). After SIGKILL the temp directory still leaks. No
  in-process fix exists for that; a later run of the wrapper could delete `mc-test.*` directories
  older than a day. Even with the fix, `docker` CLI grandchildren and the containers they started
  survive: the Docker daemon owns containers, not the process tree. Cleaning them up stays with the
  tests' per-run label and the V3-1c reapers (ADR 7.6, 11.1). Not using `exec`: it would make the
  binary the sudo command (good for signals), but then nothing removes the temp directory. The
  background-and-wait design gives both. Add a test that sends SIGTERM to the wrapper
  (harness-style, with `TARGET_USER` and the home directory made injectable for the test only, or
  as an owner step in the runbook).

### F2 — major — runbook: `uidmap` (`newuidmap`/`newgidmap`) is not installed, so Step 4 aborts
- Location: `docs/runbooks/mcworker-rootless-docker.md:14-32` (preflight) and `:124-130` (Step 4).
- Evidence label: **executed** (read-only queries on the owner's machine).
  ```text
  $ dpkg -s uidmap
  dpkg-query: package 'uidmap' is not installed and no information is available
  $ ls -l /usr/bin/newuidmap
  ls: cannot access '/usr/bin/newuidmap': No such file or directory
  $ grep -n 'newuidmap' /usr/bin/dockerd-rootless-setuptool.sh
  121:	if ! command -v newuidmap > /dev/null 2>&1; then
  127:					apt-get install -y uidmap
  ```
  `dockerd-rootless-setuptool.sh install` stops and prints `apt-get install -y uidmap` as an
  instruction. Neither the runbook nor ADR 10.3 mentions it. (`dbus-user-session 1.14.10-4ubuntu4.1`
  and `docker-ce-rootless-extras 5:29.10.1-1~ubuntu.24.04~noble` are installed. `iptables` is at
  `/usr/sbin/iptables`. No slirp4netns or pasta is installed: `dockerd-rootless.sh:13-14,145` falls
  back to `gvisor-tap-vsock`, so nothing is needed there.)
- Suggested fix: Step 1 adds `command -v newuidmap newgidmap`. Before Step 4, a new owner step runs
  `sudo apt-get install -y uidmap` and pastes back `ls -l /usr/bin/newuidmap /usr/bin/newgidmap`
  (both are setuid-root by design; this does not touch rootful Docker). Step 11 says whether to keep
  it or remove it (`sudo apt-get remove uidmap`). ADR 10.3 item 1 should list the package; the
  orchestrator owns the ADR.

### F3 — minor — wrapper depends on sudo's `secure_path` and on sudo dropping `BASH_ENV`; its own checks are locale-dependent
- Location: `scripts/mcworker/mc-test-as-mcworker:1`, `:75-125` (`id`, `getent`, `cut`, `mktemp`,
  `chmod`, `head`, `wc`, `env`, `rm` are looked up through `PATH`), `:40` (`[A-Za-z]`).
- Evidence label: **executed** (direct invocation, without sudo) + **confirmed by doc reading**
  (`sudoers(5)`, sudo 1.9.15p5, `/usr/share/man/man5/sudoers.5.gz`).
  - `sudoers(5)` "Command environment": env_reset keeps "DISPLAY, PATH and TERM ... preserved from
    the invoking user's environment". `secure_path`: "If set, sudo will use this value in place of
    the user's PATH ... This option is not set by default." Ubuntu's stock `/etc/sudoers` sets
    `secure_path` (**inferred**: `/etc/sudoers` is mode 0440 and gave `Permission denied` to me).
  - With env_reset on (the default, `sudoers(5)` line 149), `BASH_ENV`, `ENV`, `SHELLOPTS` and
    `BASHOPTS` are not in the kept set, so they are dropped. With `!env_reset` the compiled-in
    `env_delete` list applies ("displayed when sudo is run by root with the -V option"; I could not
    run that).
  - What happens if those sudo defaults are missing (run directly):
    ```text
    ## BASH_ENV honoured by #!/bin/bash when not stripped:
    BASH_ENV-RAN
    ## same with bash -p:
    (nothing printed)
    ## caller PATH used for env/mktemp/id:
    FAKE-ENV-RAN-AS-neelesh
    rc=0
    ```
    With the fake `env`, the wrapper reported rc=0 and no test ran.
  - `LANG`/`LC_*` pass sudo's `env_check` (values without `/` or `%`). Under them the "ASCII-only"
    class is not ASCII:
    `LC_ALL=en_US.UTF-8 bash -c '[[ "é" =~ ^[A-Za-z0-9_]+$ ]]'` → `en_US.UTF-8 match`
    (`C.UTF-8 nomatch`).
- Impact: no privilege gain, because under OD-36 A the caller can already run any code as `mcworker`.
  But the "fixed environment" and the wrapper's own checks rest on a host setting the repository does
  not control.
- Suggested fix (3 lines): shebang `#!/bin/bash -p`, then right after `set -euo pipefail`:
  `PATH=/usr/bin:/bin; LC_ALL=C; export PATH LC_ALL`. Optionally pin it in sudoers too (F-N1).

### F4 — minor — `-test.timeout` accepts zero, which turns Go's timeout off
- Location: `scripts/mcworker/mc-test-as-mcworker:20`, `:56-61`.
- Evidence label: **executed**.
  ```text
  -test.timeout=0s                 validate=0 go: PASS
  -test.timeout=0                  validate=2 go: PASS
  -test.timeout=99999999999h       validate=0 go: invalid value "99999999999h" for flag -test.timeout: parse error
  -test.timeout=0.0000000001ns     validate=0 go: PASS
  ```
  The comment says "positive Go duration", but `0s` and `0.0000000001ns` pass and disable the timeout
  (`testing.go:2700`, `if *timeout > 0`). Huge values pass `validate_args` but Go rejects them (exit 2,
  nothing runs), which is safe.
- Suggested fix: also require a non-zero digit (`[[ "${dur}" =~ [1-9] ]]`) and add reject cases
  `0s` and `0.0ns`. Open question Q1: should the wrapper append a default cap when none is given,
  since a binary's default is "no timeout" (F1)?

### F5 — minor — allowlist is wider than ADR 10.3 item 7
- Location: `scripts/mcworker/mc-test-as-mcworker:15-20`; ADR-0024 Section 10.3 item 7 ("a validated
  `-test.run` / `-test.v` argument list"; "no arguments the caller controls beyond a validated test
  filter").
- Evidence label: **confirmed by code reading**.
- The wrapper also allows `-test.count=1..1000`, `-test.timeout` and `-test.failfast`. None of them
  writes a path, and the caller controls the whole binary anyway, so the risk is nil. But the wrapper
  and the ADR disagree, and the handoff does not record it as a deviation.
- Suggested fix: Q2 for the orchestrator. Either amend ADR 10.3 item 7 to list the five flags
  (recommended: `-test.timeout` is needed because of F1/F4), or remove the three extras. Also note
  that `-test.v=test2json` (what `go test -json` passes) is rejected, so V3-1d cannot use JSON output
  unless it is allowed.

### F6 — minor — rejection tests do not prove they reach the rejection branch; 4 mutants survive
- Location: `tests/review/mcworker_wrapper_test.go:70-103`.
- Evidence label: **executed** (mutants in `~/mc-mut-claude/v31r`, restored after each;
  `go test -count=1 ./tests/review -run TestMcworkerWrapper`).
  ```text
  M1_no_dollar_paren: go test rc=1 reject_run_subshell
  M2_no_run_newline_check: go test rc=0
  M3_no_len_check: go test rc=1 reject_run_257_chars
  M4_no_count_upper: go test rc=1 reject_count_1001
  M5_timeout_any: go test rc=1 reject_timeout_negative reject_timeout_alpha
  M6_no_timeout_newline: go test rc=0
  M7_allow_space_in_run: go test rc=1 no_args test_v test_failfast ... all_allowed_combined
  M8_allow_backslash_in_run: go test rc=0
  M9_no_empty_run_check: go test rc=0
  M10_no_identity_check: go test rc=1
  ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	0.074s   (restored)
  ```
  - M7 broke the script's syntax. Bash exits **2** on a syntax error, so all 23 reject subtests still
    passed; only the accept subtests caught it. The reject cases assert the exit code only, so they
    pass for the wrong reason whenever the script is broken.
  - M2, M6, M9: the newline checks and the empty-regex check are redundant (the anchored `+` class
    already rejects them). Harmless, but untested code. The `$(` check (M1) defends against a shell
    that never sees the argument.
  - M8: no reject case for `\` (also none for `[`, `{`, `'`, `"`, `,`).
- Suggested fix: each reject case also asserts its specific `error:` message, which proves the branch.
  Add reject cases `-test.run=a\b`, `a[b]`, `a{2}`. Either delete the redundant checks or leave them
  but stop claiming they are needed in the handoff.

### F7 — minor — Step 10 leak test has no positive control and leaves `set -e` on in the owner's shell
- Location: `docs/runbooks/mcworker-rootless-docker.md:311-314`, `:325`, `:327-330`.
- Evidence label: **executed** (harness) + **confirmed by code reading** (runbook).
  - The marker is removed twice (sudo env_reset, then `env -i`). If the check were broken (wrong
    variable name, test not run), "absent" would still print. Through the harness, the wrapper hides
    the marker, and the same binary run directly does see it (count of `MC_LEAK_MARKER` lines):
    ```text
    ## env probe (MC_LEAK_MARKER=1 in caller)
        p_test.go:12: ENV PATH=/usr/bin:/bin
        p_test.go:12: ENV HOME=/home/neelesh/mc-mut-claude/home
        p_test.go:12: ENV XDG_RUNTIME_DIR=/run/user/1000
        p_test.go:12: ENV DOCKER_HOST=unix:///run/user/1000/docker.sock
    ## positive control: same binary directly
    1
    ```
  - Line 330 runs `set -e` in the owner's interactive shell. Bash then exits that shell on the next
    failing command, which closes the owner's terminal partway through the runbook.
- Suggested fix: before the sudo line, run `MC_LEAK_MARKER=1 "${SMOKE_DIR}/smoke.test" -test.run=TestWrapperSmoke`
  as the owner and require `FAIL` with `MC_LEAK_MARKER leaked`. Replace `set +e … set -e` with
  `rc=0; sudo … || rc=$?; echo "disallowed flag exit=${rc}"`.

### F8 — minor — the undo (Step 11) does not undo everything, and its uninstall command never runs
- Location: `docs/runbooks/mcworker-rootless-docker.md:349-361`.
- Evidence label: **executed** (simulation, sudo not run) + **confirmed by doc reading** (`sudo(8)`).
  - `sudo(8)` `-i`: "The command and any args are concatenated, separated by spaces, after escaping
    each character (including white space) with a backslash". An escaped newline is a line
    continuation, so the multi-line `bash -c '…'` collapses to one line:
    `systemctl … || true  dockerd-rootless-setuptool.sh uninstall || true`. The uninstall becomes
    arguments to `true`. Simulation (`~/mc-mut-claude/sudoi_sim.py` applies the documented escaping,
    then runs the result with `bash -c`):
    ```text
    stdout: 'STEP-A-disable\n' rc: 0
    ```
    (`STEP-B-uninstall` never printed.)
  - The `Delegate=` drop-in (Step 5, `/etc/systemd/system/user@.service.d/delegate.conf`, which
    applies to every user) is never removed.
  - `/usr/local/libexec` does not exist today (`ls: cannot access '/usr/local/libexec'`). Step 8's
    `install -d` creates it, and Step 11 removes only `minicloud/`.
  - `loginctl disable-linger` stops the user manager asynchronously. If `mcworker` processes are still
    running, `userdel` refuses (`userdel(8)` exit value 8, "user currently logged in").
  - There is no check at the end. `userdel` lists `/etc/subuid` and `/etc/subgid` among its files;
    that it removes the ranges is **inferred**.
- Suggested fix: `sudo -u mcworker env XDG_RUNTIME_DIR=… DBUS_SESSION_BUS_ADDRESS=… sh -c 'systemctl --user disable --now docker; dockerd-rootless-setuptool.sh uninstall'`
  (`-u` does not escape the arguments), or two separate `sudo -iu` lines. Then
  `sudo loginctl terminate-user mcworker`, and before `userdel` check that `pgrep -u mcworker` prints
  nothing. If the drop-in was added: `sudo rm /etc/systemd/system/user@.service.d/delegate.conf` and
  `sudo systemctl daemon-reload`. Use `sudo rmdir /usr/local/libexec/minicloud /usr/local/libexec`.
  Finish with checks: `id mcworker` fails, `grep mcworker /etc/subuid /etc/subgid` prints nothing,
  `sudo ls /etc/sudoers.d`.

### F9 — minor — Step 7 shows the flags are accepted, not that they are applied
- Location: `docs/runbooks/mcworker-rootless-docker.md:193-232`, `:147-157`.
- Evidence label: **confirmed by code reading** + **inferred** (rootless resource limits need the
  systemd cgroup driver).
- The smoke container has the full Section 6.1 flag set plus `--entrypoint ""`, which I checked row
  by row. But it uses `docker run` and prints only `id`. ADR 10.3 item 4 names the rootless risk:
  limits "silently not applied". V3-1r is the slice meant to measure that.
- Suggested fix: in Step 7, run `docker create` with the same flags, then
  `docker inspect --format '{{.HostConfig.Memory}} {{.HostConfig.MemorySwap}} {{.HostConfig.NanoCpus}} {{.HostConfig.PidsLimit}} {{.HostConfig.CgroupnsMode}} {{.HostConfig.SecurityOpt}}'`,
  then `docker start -a` and `docker rm`. Also `cat /sys/fs/cgroup/…/memory.max` from inside, or skip
  that. Add `CgroupDriver={{.CgroupDriver}}` to the Step 5 `docker info` format and expect `systemd`.

## Notes (no change required)
- **N1 sudoers.** **Executed:** `/usr/sbin/visudo -cf` (not sudo) on the rendered template printed
  `parsed OK`. A command with no arguments in the rule allows any arguments (`sudoers(5)` line 522:
  arguments must match only "If a Cmnd has associated command line arguments"). That is intended, and
  the wrapper validates them. With only the first Runas_List, `-g` is limited to the target user's
  groups (line 692). There is no SETENV, so `-E` is refused and variables on the command line go
  through env_check/env_keep (lines 940-948). `closefrom` defaults to 3 (line 2110). `use_pty` "has no
  effect" without a terminal (line 2068). With a terminal it relays stdin through a pipe, which is
  binary-safe. So no `Defaults!` line is needed on stock Ubuntu. To pin the settings anyway, this line
  also printed `parsed OK`:
  `Defaults!/usr/local/libexec/minicloud/mc-test-as-mcworker env_reset, !setenv, secure_path="/usr/bin:/bin"`.
- **N2 Residual risk under OD-36 A (inherent, not a wrapper bug).** The binary is arbitrary code as
  `mcworker`. It can daemonize, install `systemd --user` units (the wrapper hands it
  `XDG_RUNTIME_DIR`, and lingering keeps the manager running), or edit `~/.config/docker/daemon.json`
  of the daemon the production worker will use. So code can keep running as `mcworker` after the
  wrapper exits, and the daemon's settings are only as trustworthy as every past test run. ADR §14
  accepts "mcworker rights". The V3-1b self-check (seccomp, `rootless`, verify-after-create) must
  stay the authority and never trust the daemon's configuration. Worth one sentence in the runbook.
  Disk: concurrent calls can each write 256 MiB into `/home`. Also inherent.
- **N3 Install integrity.** Since NOPASSWD trusts the installed copy, Step 8 should run from
  `~/MiniCloud` on merged `main` and paste back `git rev-parse HEAD` and `sha256sum` of both the source
  and the installed file. Step 9 could paste `sudo -l` showing `(mcworker) NOPASSWD: …`.
- **N4 For V3-1d.** The binary runs with its working directory set to the temp directory, so tests that
  read `testdata/` by relative path will fail. `TMPDIR` is unset, so `t.TempDir()` uses the shared
  `/tmp`, not the cleaned-up temp directory.
- **N5 Root-equivalence (item 6): none added.** `useradd` has no `-G`. The sudoers rule is
  `(mcworker)` only. The owner was already in `sudo` and `docker` before this task (`id`:
  `27(sudo) … 126(docker)`). `dockerd-rootless-setuptool.sh:92-93` aborts if `/var/run/docker.sock`
  is writable by `mcworker`, a useful tripwire, so the runbook must never add `--force`. No step
  restarts or stops rootful Docker or `minicloud-postgres`: Step 5's `daemon-reload` and
  `restart user@<mcworker uid>` touch only systemd units and `mcworker`'s manager. Owner home is
  `drwxr-x---` and every `.env` is `-rw-------` (executed `ls`), so the "mcworker cannot read" claim
  holds on this machine. `HOME_MODE 0750` in `/etc/login.defs` applies to `/home/mcworker` too.

## Attacks attempted that did NOT find issues
- Size cap, **executed**: exactly 268435456 bytes (an ELF padded with `truncate`) → `PASS rc=0`;
  268435457 → `error: test binary exceeds 268435456 bytes (256 MiB) limit rc=2`; empty →
  `error: empty test binary on stdin rc=2`. No temp directory left in any case.
- Environment, **executed**: the child saw exactly `PATH`, `HOME`, `XDG_RUNTIME_DIR`, `DOCKER_HOST`.
  The marker was absent, and the positive control showed it present (F7). Working directory = the
  temp directory.
- `-test.run`, **executed**: values are passed as argv, not through a shell, so there is no injection.
  An invalid regex (`(`) makes Go print `testing: invalid regexp ...` and run nothing. RE2 is
  linear, and the 256-character cap holds.
- Arguments are validated before stdin is read or the temp directory is made (line 82). The identity
  check also refuses root (M10 is caught by `TestMcworkerWrapper_RefusesNonMcworker`).
- Symlinks and races in `mcworker`'s home: only `mcworker` and root can write there (0750). `mktemp -d`
  creates the directory atomically with 0700. The only race actor is `mcworker` code, which is the
  same privilege, so no boundary is crossed. `tmp_dir` comes from `getent` (root-controlled), so the
  quoting inside the EXIT trap string is safe.
- `sudo -i/-s/-D/-C/-E` cannot get a shell or a different directory, file descriptors or environment
  with this rule (N1).

## Tests added
None. My owned files are the report and the `TASKS.md` row. The probe harness, `sigtest.py`,
`sudoi_sim.py` and the mutants were in `~/mc-mut-claude` (removed after the run).

## Open questions for the orchestrator
- Q1 (F4): should the wrapper append a default `-test.timeout` when none is given, and what cap?
- Q2 (F5): amend ADR 10.3 item 7 to the five flags (and `-test.v=test2json`?), or narrow the wrapper?
- Q3 (F2): add `uidmap` to ADR 10.3 item 1 as a host prerequisite.

## Gate output (this branch, tip `185bf8b`)
```text
$ make test-docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.726s
$ make gate
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 878 SKIP 239 FAIL 0
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
`go version go1.27.4 linux/amd64`. `make test-db` was not run because no persistence code was touched.
