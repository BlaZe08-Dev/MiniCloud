Task: V3-1-MEASURE-audit
Branch: agent/gemini/V3-1-MEASURE-audit
Work tip (last commit before this report): bea40e0
Date: 2026-12-14

# Review V3-1-MEASURE

Commit reviewed: `24e1029` (work tip `deb6c6f`, branch `agent/claude/V3-1-MEASURE`)
Verdict: APPROVE

Real Docker was used **only** through `sudo -n -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker` with compiled test binaries on stdin. All containers created by audit tests used `--network none`, `io.minicloud.managed=1`, and `io.minicloud.test_run=v3-1-measure-audit`, and every run ended with an assertion that no container with that `test_run` label remained.

## Handoff claims re-run

1. **Fix scope (`verifyMismatches` in `internal/executor/container/runner.go`):**
   - Confirmed by code reading (`internal/executor/container/runner.go:260-330`): only `HostConfig.Mounts` uses `if v, ok := field(c, h, "Mounts"); ok && !isEmptyList(v, ok)`. Every other path (`str`, `boolean`, `number`, `empty`, `list`, `ulimitsOK`, `tmpfsOK`) still treats a missing field as a mismatch.
   - Mutation proof (executed in throwaway `~/mc-mut-gemini`):
     - M1 (old rule `empty(h, "Mounts")`):
       ```
       === RUN   TestVerify_GoodPasses_EachMutationFails
           runner_test.go:97: good inspect reported [HostConfig.Mounts]
       --- FAIL: TestVerify_GoodPasses_EachMutationFails (0.00s)
       === RUN   TestExecute_HappyPath
       2026/12/14 13:09:48 WARN container: declining the attempt step=create_verify err="container verification mismatch: [HostConfig.Mounts]"
           runner_test.go:279: Execute = "", declined: container_unavailable; want "hi\n", nil
       --- FAIL: TestExecute_HappyPath (0.01s)
       FAIL
       MUT1_RC=1
       ```
     - M2 (remove `HostConfig.Mounts` check):
       ```
       === RUN   TestVerify_GoodPasses_EachMutationFails/HostConfig.Mounts
           runner_test.go:181: mismatches [], want [HostConfig.Mounts]
       --- FAIL: TestVerify_GoodPasses_EachMutationFails (0.00s)
       FAIL
       MUT2_RC=1
       ```
   - Match: yes.

2. **Claude's `docker`-tag tests re-run through T1 wrapper (executed):**
   ```
   $ go test -c -tags docker -o /tmp/container-audit.test ./internal/executor/container/
   $ sudo -n -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.v '-test.run=^TestDocker_' -test.count=1 < /tmp/container-audit.test
   === RUN   TestDocker_RunnerEndToEnd
   === RUN   TestDocker_RunnerEndToEnd/id
       docker_test.go:98: stdout "uid=65534(nobody) gid=65534(nobody) groups=65534(nobody)\n" stderr "" AppArmorProfile ""
   === RUN   TestDocker_RunnerEndToEnd/exit3
       docker_test.go:98: stdout "before\n" stderr "" AppArmorProfile ""
   === RUN   TestDocker_RunnerEndToEnd/missing
       docker_test.go:98: stdout "" stderr "[FATAL tini (7)] exec /nonexistent failed: No such file or directory\n" AppArmorProfile ""
   --- PASS: TestDocker_RunnerEndToEnd (1.29s)
       --- PASS: TestDocker_RunnerEndToEnd/id (0.60s)
       --- PASS: TestDocker_RunnerEndToEnd/exit3 (0.34s)
       --- PASS: TestDocker_RunnerEndToEnd/missing (0.35s)
   === RUN   TestDocker_VerifyCatchesMissingFlag
       docker_test.go:143: HostConfig.Mounts present: false
   --- PASS: TestDocker_VerifyCatchesMissingFlag (0.13s)
   PASS
   ```
   - Old rule (`empty(h, "Mounts")`) built into `/tmp/prefix-audit.test` and run through the wrapper:
   ```
   $ sudo -n -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.v '-test.run=^TestDocker_RunnerEndToEnd$' -test.count=1 < /tmp/prefix-audit.test
   === RUN   TestDocker_RunnerEndToEnd
   === RUN   TestDocker_RunnerEndToEnd/id
       docker_test.go:91: createAndVerify: container verification mismatch: [HostConfig.Mounts]
   === RUN   TestDocker_RunnerEndToEnd/exit3
       docker_test.go:91: createAndVerify: container verification mismatch: [HostConfig.Mounts]
   === RUN   TestDocker_RunnerEndToEnd/missing
       docker_test.go:91: createAndVerify: container verification mismatch: [HostConfig.Mounts]
   --- FAIL: TestDocker_RunnerEndToEnd (0.54s)
       --- FAIL: TestDocker_RunnerEndToEnd/id (0.20s)
       --- FAIL: TestDocker_RunnerEndToEnd/exit3 (0.17s)
       --- FAIL: TestDocker_RunnerEndToEnd/missing (0.17s)
   FAIL
   OLD_RULE_RC=1
   ```
   - Match: yes.

3. **`make test-docs` and `make gate` (executed on `bea40e0`):**
   ```
   go test ./tests/docs
   ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.919s
   ```
   ```
   ok:     go version go1.27.4
   ok:     gofmt -l .
   ok:     go vet ./...
   ok:     go build ./...
   ok:     make test-docs
   ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
   ok:     DB COVERAGE OK: 674 database skips, each in exactly one target
   PASS 918 SKIP 241 FAIL 0
   GATE PASSED (241 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
   ```
   - Match: yes.

## Findings

None.

## Attacks attempted that did NOT find issues

All executed against the real `mcworker` rootless daemon via `mc-test-as-mcworker` from a throwaway `audit_attack_test.go` in `~/mc-mut-gemini` (not committed; worktree removed and temp binaries deleted afterwards):

1. **Real-daemon weakened-flag attacks (`TestAudit_RealDaemonAttacks`):**
   - `no_readonly` (omit `--read-only`) -> `mismatches=[HostConfig.ReadonlyRootfs]`
   - `cap_add_net_raw` (add `--cap-add NET_RAW`) -> `mismatches=[HostConfig.CapAdd]`
   - `no_memory_swap` (omit `--memory-swap`) -> `mismatches=[HostConfig.MemorySwap]`
   - `bind_mount_flag` (add `--mount type=bind,src=/tmp,dst=/mnt,readonly`) -> `mismatches=[HostConfig.Mounts Mounts]` (confirms relaxing absent `HostConfig.Mounts` did not open a bind-mount hole)
   - `bind_volume_flag` (add `-v /tmp:/mnt:ro`) -> `mismatches=[HostConfig.Binds Mounts]`
   - `no_init` (omit `--init`) -> `mismatches=[HostConfig.Init]`
   - `no_security_opt` (omit `--security-opt no-new-privileges`) -> `mismatches=[HostConfig.SecurityOpt]`
   - `user_root` (`--user 0:0`) -> `mismatches=[Config.User]`
   ```
   === RUN   TestAudit_RealDaemonAttacks
   === RUN   TestAudit_RealDaemonAttacks/no_readonly
       audit_attack_test.go:125: mismatches=[HostConfig.ReadonlyRootfs]
   === RUN   TestAudit_RealDaemonAttacks/cap_add_net_raw
       audit_attack_test.go:125: mismatches=[HostConfig.CapAdd]
   === RUN   TestAudit_RealDaemonAttacks/no_memory_swap
       audit_attack_test.go:125: mismatches=[HostConfig.MemorySwap]
   === RUN   TestAudit_RealDaemonAttacks/bind_mount_flag
       audit_attack_test.go:125: mismatches=[HostConfig.Mounts Mounts]
   === RUN   TestAudit_RealDaemonAttacks/bind_volume_flag
       audit_attack_test.go:125: mismatches=[HostConfig.Binds Mounts]
   === RUN   TestAudit_RealDaemonAttacks/no_init
       audit_attack_test.go:125: mismatches=[HostConfig.Init]
   === RUN   TestAudit_RealDaemonAttacks/no_security_opt
       audit_attack_test.go:125: mismatches=[HostConfig.SecurityOpt]
   === RUN   TestAudit_RealDaemonAttacks/user_root
       audit_attack_test.go:125: mismatches=[Config.User]
   --- PASS: TestAudit_RealDaemonAttacks (0.87s)
   ```

2. **Probe table comparison & spot-checks (`TestAudit_SpotCheckProbes`, executed):**
   - ADR-0024 Section 1.3 "Measured under `mcworker` (rootless)" P1-P12 matches `reports/claude/V3-1-MEASURE.md` output across all probes.
   - Spot-checked P3, P7, and P11 directly on the real daemon:
   ```
   === RUN   TestAudit_SpotCheckProbes
   === RUN   TestAudit_SpotCheckProbes/P3_tmpfs_memory
       audit_attack_test.go:151: stdout="dd_rc=137\n-rw-r--r--    1 root     root      31629312 Dec 14 07:40 /work/f\n" stderr="Killed\n" startErr=0 state=map[Dead:false Error: ExitCode:0 FinishedAt:2026-12-14T07:40:40.014808289Z OOMKilled:true Paused:false Pid:0 Restarting:false Running:false StartedAt:2026-12-14T07:40:39.903949727Z Status:exited] inspectErr=<nil>
   === RUN   TestAudit_SpotCheckProbes/P7_tmpfs_owner_uid997
       audit_attack_test.go:167: stdout="overlay / overlay ro,relatime,lowerdir=/home/mcworker/.local/share/docker/containerd/daemon/io.containerd.snapshotter.v1.overlayfs/snapshots/119/fs:/home/mcworker/.local/share/docker/containerd/daemon/io.containerd.snapshotter.v1.overlayfs/snapshots/2/fs,upperdir=/home/mcworker/.local/share/docker/containerd/daemon/io.containerd.snapshotter.v1.overlayfs/snapshots/120/fs,workdir=/home/mcworker/.local/share/docker/containerd/daemon/io.containerd.snapshotter.v1.overlayfs/snapshots/120/work,redirect_dir=nofollow,userxattr 0 0\ntmpfs /tmp tmpfs rw,nosuid,nodev,noexec,relatime,size=8192k,uid=997,gid=985,inode64 0 0\ntmpfs /work tmpfs rw,nosuid,nodev,noexec,relatime,size=16384k,uid=997,gid=985,inode64 0 0\n" stderr="" startErr=0
   === RUN   TestAudit_SpotCheckProbes/P11_OOM
       audit_attack_test.go:185: stdout="" stderr="Killed\n" startErr=0 state=map[Dead:false Error: ExitCode:137 FinishedAt:2026-12-14T07:40:40.693539847Z OOMKilled:true Paused:false Pid:0 Restarting:false Running:false StartedAt:2026-12-14T07:40:40.409678167Z Status:exited] inspectErr=<nil>
   --- PASS: TestAudit_SpotCheckProbes (0.96s)
   ```

## ADR-0024, runbook, and open questions

- **136b facts & ADR-0024:** Every fact from `136b` (Steps 1-10: `uid=997`/`gid=985`, `subuid`/`subgid` `mcworker:165536:65536`, `Linger=yes`, `uidmap` 1:4.13+dfsg1-4ubuntu3.2, `machinectl` absent, Option B session, rootlesskit 3.3.0 flags, Engine 29.10.1 API 1.57, `rootless` context, `SecurityOptions`, `/run/user/997` `drwx------` & socket `srw-rw---T mcworker 165661`, `cgroup.controllers` `cpu memory pids`, transient DNS failure on pull, `HostConfig.Mounts` absent, wrapper permissions/flags/positive control/exit 2) is accurately recorded in Sections 1.3, 6.1, 6.3, 8.1, 10.3, and 13.1. Section 13.1 lists all six deviations. No owner answer (OD-30 to OD-36) was changed.
- **Runbook (`docs/runbooks/mcworker-rootless-docker.md`):** Steps 1, 4, 6, and 7 updates are accurate, and Step 7's expected output matches the real `docker inspect` output in `136b`.
- **`deb6c6f` (`<owner>` in sudoers fact):** Good for a public repository; avoids hardcoding the owner's local OS username in committed docs while keeping the exact `sudoers` rule syntax clear.
- **Claude's open questions:**
  1. *Test-only label field for `Execute` and canary:* Orchestrator already decided: a test-only label field in the code-only worker config, in V3-1d. Agreed — clean, no production env/flag surface, lets V3-1d exercise `Execute` and `SelfCheck` directly against the real daemon.
  2. *`domain.DeclineReason.Valid()` accepting `container_unavailable` for any task type until V3-2:* Keep as-is for V3-1 and enforce the task-type check in V3-2 (at the coordinator decline handler once `container` is registered, per OD-30 C).

## Tests added

None committed (`TestAudit_RealDaemonAttacks` and `TestAudit_SpotCheckProbes` ran in throwaway `~/mc-mut-gemini`, which was removed cleanly).
