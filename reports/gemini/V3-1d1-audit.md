Task: V3-1d1-audit
Branch: agent/gemini/V3-1d1-audit
Work tip (last commit before this report): 9c20277
Date: 2026-12-14

# Review V3-1d1

Commit reviewed: `241bbfb` (`agent/claude/V3-1d1`, work tip `f0d871a`)
Verdict: APPROVE

## Handoff claims re-run

| Claim | Command | Real output (summary) | Match |
|---|---|---|---|
| `make test-docker` passes as `mcworker` under heavy lock | `make test-docker` | Run 1 failed in `TestDocker_Limit_OutputFlood` (`Docker root directory changed by 110655198 bytes, want within 1 MiB`) due to concurrent owner image pull into `/home/mcworker/.local/share/docker` (from `7186901` to `118104243` bytes). Run 2 (`run-911001cc8fbb02f4`): `exit=0`, 24 top-level `PASS`, 20 subtest `PASS`, 1 subtest `SKIP` (`TestDocker_Escape_PrivilegeEscalation/setuid_root_binary`), 0 `FAIL`, `end check: no container with label io.minicloud.test_run=run-911001cc8fbb02f4 remains` | yes (note: Claude wrote "29 top-level tests PASS"; actual count is 24 top-level + 20 subtests) |
| Missing T1 wrapper fails | `make test-docker DOCKER_TEST_WRAPPER=/usr/local/libexec/minicloud/does-not-exist` | `FAIL: T1 wrapper /usr/local/libexec/minicloud/does-not-exist missing or not executable: run docs/runbooks/mcworker-rootless-docker.md Steps 8-9`, `make rc=2` | yes |
| Missing pinned image fails with pull command | `make test-docker DOCKER_TEST_IMAGE=docker.io/library/busybox@sha256:0000000000000000000000000000000000000000000000000000000000000000` | `FAIL: preflight: image ... is not in the mcworker daemon (tests never pull). Run as mcworker ... docker pull ...`, `make rc=2` | yes |
| F-V3-1c-audit-1 `WithoutCancel` mutation fails 5 s bound | `sed` `startAttached(ctx, name)` -> `startAttached(context.WithoutCancel(ctx), name)` in `~/mc-mut-gemini/internal/executor/container/runner.go:555` + `go test -race -v -run '^TestExecute_CancelRunsStopPath$' ./internal/executor/container/` | `stop_test.go:180: Execute took 10.081363169s after a cancel at 300 ms, want under 5 s`, `--- FAIL: TestExecute_CancelRunsStopPath (10.08s)`, `exit=1` | yes |
| `make test-docs` | `make test-docs` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 1.911s` | yes |
| `make gate` (with `TestDocker_` excluded) | `make gate` | `PASS 928 SKIP 241 FAIL 0`, `DB COVERAGE OK: 674 database skips, each in exactly one target`, `grep -c 'TestDocker_' .gate.log` = `0` | yes |

## Findings

1. **F-V3-1d1-audit-1 (minor, [Executed]):** `TestDocker_Limit_DiskFill` and `TestDocker_Limit_OutputFlood` (`internal/executor/container/limits_docker_test.go:218-230,260-282`) measure `dirBytes(t, "/home/mcworker/.local/share/docker")` — the entire Docker root directory — rather than `containers/` or `overlay2/` container state. During our first `make test-docker` run, a concurrent owner `docker pull` grew `/home/mcworker/.local/share/docker` by 110,655,198 bytes, causing `TestDocker_Limit_OutputFlood` to fail with `Docker root directory changed by 110655198 bytes, want within 1 MiB`.
   - **Suggested fix (non-blocking, can be done in V3-1d2 or later):** check `filepath.Join(dockerRoot, "containers")` (where `--log-driver none` prevents log growth) instead of the whole `dockerRoot`, or document that no pull may run concurrently with `make test-docker`.

## Detailed checks

1. **Rootful daemon / owner environment / `sudo -n`:**
   - `Makefile:190` invokes `flock ~/.minicloud-heavy.lock sudo -n -u mcworker "$(DOCKER_TEST_WRAPPER)" ... < "$$BIN"`. `sudo -n` never prompts.
   - The T1 wrapper clears the environment (`env -i`) and sets `DOCKER_HOST` to `mcworker`'s rootless socket; no `MINICLOUD_TEST_DATABASE_URL` reaches the tests.
   - `newRealTask` (`internal/executor/container/docker_test.go:88-101`) rejects any `DOCKER_HOST` not starting with `unix:///run/user/`, so running `go test -tags docker` directly against the owner's rootful daemon (`/var/run/docker.sock`) fails in `preflight`.
2. **Run label and two-run isolation:**
   - `newRunLabel()` (`docker_test.go:50-56`) reads 8 bytes from `crypto/rand` and formats `"run-" + hex.EncodeToString(b[:])` (20 chars of `[a-z0-9-]`), valid for `Config.TestRun` (`testRunRE`).
   - Every test uses `newRealTask` (`TestRun: testRun`), `realSpec` (`LabelTestRun: testRun`), or `control()` (`task.managedLabels(...)`), and names containers with `nm(...)` (`testRun + "-" + ...`). Two concurrent runs have 64 bits of random entropy separating labels and container names.
   - `TestDocker_OtherRunUntouched` (`docker_test.go:427-469`) creates a real started container `mc-<other>-foreign` with `other := newRunLabel()`, proves `ReapExpired` and `ReapStartup` remove this run's `own` container (`n == 1`) while leaving `foreign` intact, proves `endCheck(task, testRun)` passes while `endCheck(task, other)` lists `foreign`, and removes `foreign` in `t.Cleanup`.
3. **Escape probes (ADR-0024 11.2, `internal/executor/container/escape_docker_test.go`):**
   - **Host filesystem:** `cat /etc/shadow` fails `Permission denied`; host marker (`os.Stat` positive control before probe) fails `No such file or directory` directly, via `/proc/1/root`, and via `find / -xdev`; `mount -t proc`, `mount <hostRootDevice>`, `mount -t tmpfs` all fail `mount: permission denied (are you root?)`. Not vacuous.
   - **Write barrier:** `touch` on `/`, `/usr`, `/etc`, `/bin` all fail and the test asserts `strings.Count(out, "Read-only file system") >= 4`, while `/work` and `/tmp` succeed (`work=0`, `tmp=0`) in the same container. Not vacuous.
   - **Privilege escalation:** asserts `CapEff == 0`, `CapBnd == 0`, `NoNewPrivs == 1`, `unshare -U -r` and `unshare -m` fail `Operation not permitted`, `su` fails `must be suid to work properly`. Positive control (`ctl-priv` without `--cap-drop ALL` and `--security-opt no-new-privileges`, still `nobody` and `--network none`) proves `CapBnd == 00000000a80425fb` and `NoNewPrivs == 0`. `setuid_root_binary` subtest is a loud `t.Skipf` (pinned busybox has no setuid-root file; V3-1d2 will un-skip with a pinned Debian image).
   - **Docker socket:** `ls -l` on `/var/run/docker.sock`, `/run/docker.sock`, `mcworker` socket fail `No such file or directory`; `find / -xdev -type s` exits 1; `nc -w 2 127.0.0.1 2375` exits 1 (busybox `nc` is present, as also shown in `NetworkEgress`).
   - **Network egress:** primary assertion checks `/proc/net/dev` lists only `lo`; positive control (`ctl-net` without `--network none`) proves `lo` and `eth0` are listed. `nslookup` (`Network is unreachable`), `1.1.1.1:80`, and host LAN IP `:22` all exit 1.
   - **cgroup breakout:** writes to `cgroup.procs`, `memory.max`, `pids.max`, `mkdir`, `release_agent` fail `Read-only file system`; `mount -t cgroup` / `cgroup2` fail `permission denied`; `/proc/self/cgroup` shows `0::/`. (Note: `failed()` checks exit codes, and real output confirms the exact error messages.)
   - **Host processes and devices:** `ps` shows at most 5 lines (`docker-init`, `sh`, `ps`, `sed`, all `nobody`); `mknod` c/b fail `Operation not permitted`; `/proc/sysrq-trigger` fails `Read-only file system`; `/dev` entries are restricted to the 15 standard entries.
   - **Host environment:** `MINICLOUD_TEST_HOST_MARKER` proven set in test process via `t.Setenv` + `os.Getenv`, absent in container `env`, and only image defaults + `JOBVAR=job-value` are present.
4. **Limit tests (ADR-0024 11.3, `internal/executor/container/limits_docker_test.go`):**
   - **OOM bomb:** `oom_killed: ` -> exit `137` `PERMANENT`, test `VmRSS` unchanged (`13212 -> 13256 kB`), follow-up job returns `ok`.
   - **Fork bomb:** `while :; do (sleep 300 &) 2>/dev/null; done` under `pids: 32` stays within `0..32` host processes of mapped UID `231069` (observed peak `31`), times out at `4.10s`, and stops/removes within `timeout + DefaultStopBudget`.
   - **CPU spin:** 12 spinners under `cpus_milli: 500`, `[0.40, 0.60]` tolerance and `nr_throttled > 0` are well justified (CFS 50ms/100ms quota + edge effects + 10ms `/proc/uptime` resolution; observed `0.513 CPU`, `nr_throttled 77`).
   - **Disk fill:** `dd` hits `No space left on device` at `67108864` bytes (`tmpfs_mb: 64`); `dockerRoot` diff `0` bytes.
   - **tmpfs over memory:** 12 MiB holder + 16 MiB writer into `/work` (`tmpfs_mb: 24`, `memory_mb: 40`) -> `writer=137`, `oom_killed:`, mapped to `137 PERMANENT` despite `exit 0`.
   - **Output flood:** 2 GiB streamed (`1 GiB` stdout + `1 GiB` stderr), output exactly `65536` bytes ending with `TruncationMarker` preceded by `'o'`, `VmHWM` flat (`15164 -> 15164 kB`), `dockerRoot` diff `0` bytes on clean run.
   - **Oversized request:** 17 subtests covering every Section 4.2 limit +1/-1, non-allowlisted image, `tmpfs_mb + 8 == memory_mb`, and unknown JSON field `"privileged"`, each returning `ErrInvalidRequest` (`PERMANENT`) and proven to create no container via `exists(task, "mc-"+nm(attempt))` (`docker inspect` against the real daemon) plus `endCheck`, with a positive control at the upper bounds.
5. **`/dev/shm`:** Agree with Claude: the default 64 MiB writable `tmpfs` at `/dev/shm` (from `--ipc private`) is a **resource-accounting question, not an escape** (isolated per container, `nosuid,nodev,noexec`). V3-1d2 will measure whether its pages count against `--memory`.
6. **Claude's 7 ADR differences for V3-1e:** Agree with all 7:
   1. 11.2 setuid positive control: pinned busybox has no setuid-root binary (V3-1d2 adds pinned Debian or V3-1e updates the row).
   2. 11.2 `CapEff` positive control: non-root `65534:65534` always has `CapEff == 0`; `CapBnd` and `NoNewPrivs` are the working readings.
   3. 11.2 Host filesystem wording: Docker mounts read-only host binds (`/sbin/docker-init`, `/etc/hosts`, `/etc/hostname`, `/etc/resolv.conf`) and `/proc/mounts` shows host paths.
   4. 6.1/4.2 `/dev/shm`: document `--shm-size` or account for `/dev/shm` in 6.1/4.2 after V3-1d2 measures it.
   5. 11.3 tmpfs over memory: OOM killer picks the largest-RSS process, not necessarily the writer; `OOMKilled` -> `137 PERMANENT` holds either way.
   6. 11.1 daemon-down `DOCKER_HOST`: T1 wrapper fixes `DOCKER_HOST` and accepts 5 flags, so daemon-down tests set `Config.DockerHost` in Go.
   7. AM-3 for `AGENTS.md` section 5: `make test-docker` takes `~/.minicloud-heavy.lock` itself and must not be wrapped in `flock`.

## Commands run and real output

### `make test-docker` (Run 2, after owner image pull finished)
```
ok:     go version go1.27.4
== ./internal/executor/container/: running as mcworker
test run label io.minicloud.test_run=run-911001cc8fbb02f4, image docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
...
    limits_docker_test.go:206: 12 spinners: usage 2923308 us over 5.70 s = 0.513 CPU; nr_throttled 77
--- PASS: TestDocker_Limit_CPUSpin (8.16s)
...
    limits_docker_test.go:222: output "dd: error writing '/work/f': No space left on device\n65+0 records in\n64+0 records out\n67108864 bytes (64.0MB) copied, 0.023138 seconds, 2.7GB/s\nrc=1\nsize=67108864\n" err <nil>; /home/mcworker/.local/share/docker: 118104243 bytes before, 118104243 after (diff 0)
--- PASS: TestDocker_Limit_DiskFill (0.52s)
...
    limits_docker_test.go:267: took 18.43911322s: code 0 err <nil>, output 65536 bytes; test VmRSS 14056 -> 14064 kB, VmHWM 15164 -> 15164 kB; Docker root 118104243 -> 118104243 bytes
--- PASS: TestDocker_Limit_OutputFlood (18.47s)
...
PASS
end check: no container with label io.minicloud.test_run=run-911001cc8fbb02f4 remains
```
Counts: `TOP_PASS=24 SUB_PASS=20 SKIP=1 FAIL=0` (skip is `TestDocker_Escape_PrivilegeEscalation/setuid_root_binary`).

### Failure demos
```
$ make test-docker DOCKER_TEST_WRAPPER=/usr/local/libexec/minicloud/does-not-exist; echo "make rc=$?"
ok:     go version go1.27.4
FAIL: T1 wrapper /usr/local/libexec/minicloud/does-not-exist missing or not executable: run docs/runbooks/mcworker-rootless-docker.md Steps 8-9
make: *** [Makefile:177: test-docker] Error 1
make rc=2

$ make test-docker DOCKER_TEST_IMAGE=docker.io/library/busybox@sha256:0000000000000000000000000000000000000000000000000000000000000000; echo "make rc=$?"
ok:     go version go1.27.4
== ./internal/executor/container/: running as mcworker
FAIL: preflight: image docker.io/library/busybox@sha256:0000000000000000000000000000000000000000000000000000000000000000 is not in the mcworker daemon (tests never pull). Run as mcworker (docs/runbooks/mcworker-rootless-docker.md Step 6):
  DOCKER_HOST="unix:///run/user/$(id -u)/docker.sock" docker pull docker.io/library/busybox@sha256:0000000000000000000000000000000000000000000000000000000000000000
make: *** [Makefile:178: test-docker] Error 1
make rc=2
```

### F-V3-1c-audit-1 mutation proof (`~/mc-mut-gemini`, removed afterwards)
```
=== RUN   TestExecute_CancelRunsStopPath
    stop_test.go:180: Execute took 10.081363169s after a cancel at 300 ms, want under 5 s
--- FAIL: TestExecute_CancelRunsStopPath (10.08s)
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/executor/container	10.096s
FAIL
exit=1
```

### Docs and gate (on `9c20277`)
```
$ make test-docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	1.911s
$ make gate
PASS 928 SKIP 241 FAIL 0
DB COVERAGE OK: 674 database skips, each in exactly one target
GATE PASSED (241 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
$ grep -c 'TestDocker_' .gate.log || true
0
```
