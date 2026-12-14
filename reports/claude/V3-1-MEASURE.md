Task: V3-1-MEASURE
Branch: agent/claude/V3-1-MEASURE
Work tip (last commit before this report): deb6c6f
Date: 2026-12-14

# Handoff V3-1-MEASURE

Branch / last commit: `agent/claude/V3-1-MEASURE` from `origin/main` `bc29e22`; work tip `deb6c6f` (`782353e` fix, `1d5289c` docker test + docs, `deb6c6f` ADR wording).

Real Docker was used **only** through `sudo -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker` (compiled test binaries on stdin). No other sudo, no rootful daemon, no `minicloud-postgres`, no daemon or account change, no pull. Every container had `--network none`, `io.minicloud.managed=1` and `io.minicloud.test_run=v3-1-measure`. Every run ended with a check through the wrapper that no container with that label remains (all empty, output below).

## What changed (by package)

- `internal/executor/container/runner.go`: `verifyMismatches` accepts an absent `HostConfig.Mounts` (empty or absent). Every other path stays "missing = mismatch".
- `internal/executor/container/fakedocker_test.go`: `goodInspect` omits `HostConfig.Mounts`, like the real daemon.
- `internal/executor/container/runner_test.go`: `TestVerify_GoodPasses_EachMutationFails` also checks present `[]` and present `null` (both pass). The existing non-empty case `{"HostConfig.Mounts", [{"Type":"bind"}]}` still must mismatch. Absent is now the default good shape.
- `internal/executor/container/docker_test.go` (new, `//go:build docker`, not in `make gate`): `TestDocker_RunnerEndToEnd` and `TestDocker_VerifyCatchesMissingFlag`.
- `docs/adr/0024-docker-executor.md`:
  - Label `[Measured: mcworker]`.
  - Section 1.3 gets a "Measured under `mcworker` (rootless)" table for P1 to P12, plus the CLI forms the self-check uses.
  - Section 6.1 and 6.3 AppArmor statements are now measured.
  - Section 6.3 gets a separate `HostConfig.Mounts` row: "empty or absent".
  - Section 8.1 items 4 and 7 are now measured.
  - Section 10.3 items 1 to 7 get the 136b facts.
  - New Section 13.1 "Deviations recorded" (six items).
  - No owner answer changed.
- `docs/runbooks/mcworker-rootless-docker.md`:
  - Step 1: the prerequisite check is now one `command -v` per name. The old single call did not report two missing names.
  - Step 4: `machinectl` is often missing, so option B comes first, with the bus check run as `mcworker`. Note on the `rootless` CLI context.
  - Step 6: note on the transient DNS failure and retry.
  - Step 7: the template uses `{{json ...}}`, with a reason, and the expected output is the real output measured today.
- `docs/agents/TASKS.md`: row and entry at the end of Active.

## Design decisions and deviations

1. **The end-to-end test drives the runner's steps, not `Execute` itself.** `Execute` builds its own labels, so it cannot add `io.minicloud.test_run`, which the task requires on every container. Adding it would need a production test hook.
   - The test calls the same functions `Execute` calls, in the same order: `image inspect`, `remove`, `createAndVerify`, `startAttached`, `inspect`, `mapExit`, `remove`.
   - Only `DecodeAndValidate`/`ResolveLimits` and the context checks are skipped. The fake tests already cover them.
2. **Probes are a throwaway test binary** (source below), not a committed test. They print facts and assert nothing about them. V3-1d owns the real escape and limit tests.
3. **The self-check was not run on the real daemon.** Its canary container gets only the managed and worker_id labels, not test_run. Instead I measured the CLI forms it parses (`version`/`info` JSON keys). They match the struct tags in `selfcheck.go` (`ApiVersion`, `CgroupVersion`, `SecurityOptions`, `MemoryLimit`, `PidsLimit`, `CpuCfsQuota`).

## Differences rootless vs rootful (the facts that matter)

| Probe | Difference | Effect |
|---|---|---|
| P5 | `HostConfig.Mounts` **absent** (rootful `null`) | The old runner declined **every** job and marked the capability broken. Proven on the real daemon below. Fixed. |
| P5 | `HostConfig.AppArmorProfile` absent; top-level `AppArmorProfile` `""` after start (rootful `docker-default`) | None: it is not checked, only logged |
| P7 | `tmpfs` mounts show `uid=997,gid=985` | None |
| P9 | needs `DOCKER_HOST` | The runner already sets it |
| P1-P4, P6, P8, P10-P12 | same as rootful | |

## Tests added

| Test | File | Guards | Mutation proof |
|---|---|---|---|
| `TestVerify_GoodPasses_EachMutationFails` (extended) | `runner_test.go` | absent, `null` and `[]` `HostConfig.Mounts` pass; non-empty fails | M1 (old rule, absent = mismatch): `good inspect reported [HostConfig.Mounts]`, plus `TestExecute_HappyPath` FAIL. M2 (check removed): `mismatches [], want [HostConfig.Mounts]` FAIL. Both restored. |
| `TestDocker_RunnerEndToEnd` | `docker_test.go` | Real daemon: create + verify with no mismatch. `id` gives `uid=65534(nobody)...`. Exit 3 gives `ExitError` 3 UNKNOWN. `/nonexistent` gives 127 PERMANENT with the tini line. Remove, no leftover. | Pre-fix rule built into the docker binary: all 3 subtests FAIL with `container verification mismatch: [HostConfig.Mounts]` (output below) |
| `TestDocker_VerifyCatchesMissingFlag` | `docker_test.go` | A container created by hand without `--cap-drop ALL` gives exactly `[HostConfig.CapDrop]` on real inspect JSON | The positive control is the end-to-end test, where the full flag set gives no mismatch |

## Commands run + real output

`make test-docs`:
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.824s
```
`make gate` (on `1d5289c`):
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
`go test -race -count=3 ./internal/executor/container/`:
```
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/executor/container	11.094s
```
`make test-db` was not run: no storage, API or migration code changed.

Docker-tag tests, on `1d5289c`:
```
$ go test -c -tags docker -o container.test ./internal/executor/container/
$ sudo -n -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.v '-test.run=^TestDocker_' -test.count=1 < container.test
=== RUN   TestDocker_RunnerEndToEnd
=== RUN   TestDocker_RunnerEndToEnd/id
    docker_test.go:98: stdout "uid=65534(nobody) gid=65534(nobody) groups=65534(nobody)\n" stderr "" AppArmorProfile ""
=== RUN   TestDocker_RunnerEndToEnd/exit3
    docker_test.go:98: stdout "before\n" stderr "" AppArmorProfile ""
=== RUN   TestDocker_RunnerEndToEnd/missing
    docker_test.go:98: stdout "" stderr "[FATAL tini (7)] exec /nonexistent failed: No such file or directory\n" AppArmorProfile ""
--- PASS: TestDocker_RunnerEndToEnd (0.96s)
    --- PASS: TestDocker_RunnerEndToEnd/id (0.36s)
    --- PASS: TestDocker_RunnerEndToEnd/exit3 (0.29s)
    --- PASS: TestDocker_RunnerEndToEnd/missing (0.31s)
=== RUN   TestDocker_VerifyCatchesMissingFlag
    docker_test.go:143: HostConfig.Mounts present: false
--- PASS: TestDocker_VerifyCatchesMissingFlag (0.11s)
PASS
rc=0
```
Pre-fix rule on the real daemon (temporarily restored `empty(h, "Mounts")` semantics, built, file restored; `git status` clean afterwards):
```
$ sudo -n -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.v '-test.run=^TestDocker_RunnerEndToEnd$' < prefix.test
=== RUN   TestDocker_RunnerEndToEnd
=== RUN   TestDocker_RunnerEndToEnd/id
    docker_test.go:91: createAndVerify: container verification mismatch: [HostConfig.Mounts]
=== RUN   TestDocker_RunnerEndToEnd/exit3
    docker_test.go:91: createAndVerify: container verification mismatch: [HostConfig.Mounts]
=== RUN   TestDocker_RunnerEndToEnd/missing
    docker_test.go:91: createAndVerify: container verification mismatch: [HostConfig.Mounts]
--- FAIL: TestDocker_RunnerEndToEnd (0.45s)
    --- FAIL: TestDocker_RunnerEndToEnd/id (0.17s)
    --- FAIL: TestDocker_RunnerEndToEnd/exit3 (0.14s)
    --- FAIL: TestDocker_RunnerEndToEnd/missing (0.14s)
FAIL
```

### Probes P1 to P12 under `mcworker`

Built with `go test -c -o probes.test .` in a throwaway module outside the repo and run with `sudo -n -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.v -test.timeout=10m < probes.test`. Source:
```go
package probes

// V3-1-MEASURE: ADR-0024 Section 1.3 probes P1 to P12 repeated under the mcworker rootless daemon.
// Throwaway; run only through the T1 wrapper. Every container: --network none, labels
// io.minicloud.managed=1 and io.minicloud.test_run=v3-1-measure, name mc-measure-<n>.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"time"
)

const img = "busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"

var lbl = []string{"--network", "none", "--label", "io.minicloud.managed=1", "--label", "io.minicloud.test_run=v3-1-measure"}

var n int

func name() string { n++; return fmt.Sprintf("mc-measure-%d", n) }

// dk runs docker and returns stdout, stderr, rc.
func dk(env []string, args ...string) (string, string, int) {
	cmd := exec.Command("/usr/bin/docker", args...)
	if env != nil {
		cmd.Env = env
	}
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	rc := 0
	if x, ok := err.(*exec.ExitError); ok {
		rc = x.ExitCode()
	} else if err != nil {
		rc = -1
	}
	return o.String(), e.String(), rc
}

func run(t *testing.T, args ...string) (string, string, int) {
	o, e, rc := dk(nil, args...)
	t.Logf("$ docker %s\n  stdout: %q\n  stderr: %q\n  [rc=%d]", strings.Join(args, " "), o, e, rc)
	return o, e, rc
}

func st(t *testing.T, n string) {
	o, _, _ := dk(nil, "inspect", n, "--format", `ExitCode={{.State.ExitCode}} Error={{printf "%q" .State.Error}} OOMKilled={{.State.OOMKilled}} Status={{.State.Status}}`)
	t.Logf("  state: %s", strings.TrimSpace(o))
}

func rm(n string) { dk(nil, "rm", "-f", n) }

func create(t *testing.T, n string, flags ...string) int {
	a := append([]string{"create", "--name", n}, lbl...)
	_, _, rc := run(t, append(a, flags...)...)
	return rc
}

func full(tmpfs string) []string {
	return []string{"--read-only", "--tmpfs", "/work:rw,nosuid,nodev,size=" + tmpfs + ",mode=1777", "--workdir", "/work",
		"--tmpfs", "/tmp:rw,nosuid,nodev,size=8m", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--user", "65534:65534", "--memory", "256m", "--memory-swap", "256m", "--cpus", "1", "--pids-limit", "256",
		"--ulimit", "nofile=1024:1024", "--ulimit", "core=0", "--ipc", "private", "--cgroupns", "private", "--init",
		"--entrypoint", "", "--log-driver", "none", "--restart", "no"}
}

func TestProbes(t *testing.T) {
	o, _, _ := dk(nil, "info", "--format", "{{.ServerVersion}} {{.SecurityOptions}} cgroup={{.CgroupVersion}} driver={{.CgroupDriver}}")
	t.Logf("uid=%d DOCKER_HOST=%s daemon: %s", os.Getuid(), os.Getenv("DOCKER_HOST"), strings.TrimSpace(o))

	t.Log("=== P1 attach with --log-driver none")
	N := name()
	create(t, N, "--log-driver", "none", img, "sh", "-c", "echo to-stdout; echo to-stderr >&2")
	run(t, "start", "-a", N)
	run(t, "logs", N)
	rm(N)

	t.Log("=== P2 missing / non-executable command")
	for _, c := range []struct {
		lab  string
		args []string
	}{
		{"nonexistent, --init", []string{"--init", img, "/nonexistent"}},
		{"nonexistent, no init", []string{img, "/nonexistent"}},
		{"non-executable, --init", []string{"--init", img, "/etc/passwd"}},
		{"non-executable, no init", []string{img, "/etc/passwd"}},
		{"sh -c nonexistent, --init", []string{"--init", img, "sh", "-c", "nonexistent"}},
		{"sh -c nonexistent, no init", []string{img, "sh", "-c", "nonexistent"}},
		{"sh -c 'exit 126', --init", []string{"--init", img, "sh", "-c", "exit 126"}},
	} {
		t.Log("--- " + c.lab)
		N := name()
		create(t, N, append([]string{"--log-driver", "none"}, c.args...)...)
		run(t, "start", "-a", N)
		st(t, N)
		rm(N)
	}

	t.Log("=== P3 tmpfs writes vs --memory")
	N = name()
	create(t, N, "--log-driver", "none", "--memory", "32m", "--memory-swap", "32m", "--tmpfs", "/work:rw,size=64m", img,
		"sh", "-c", "dd if=/dev/zero of=/work/f bs=1M count=48; echo dd_rc=$?; ls -l /work/f")
	run(t, "start", "-a", N)
	st(t, N)
	rm(N)

	t.Log("=== P4 smallest --memory")
	for _, m := range []string{"4m", "5m", "6m", "8m"} {
		N := name()
		if create(t, N, "--log-driver", "none", "--memory", m, "--memory-swap", m, img, "true") == 0 {
			run(t, "start", "-a", N)
			st(t, N)
		}
		rm(N)
	}

	t.Log("=== P5/P6 full ADR 6.1 flag set, created not started")
	N = name()
	create(t, N, append(full("64m"), img, "sh", "-c", "echo hello")...)
	raw, _, _ := dk(nil, "inspect", N)
	var arr []map[string]any
	if err := json.Unmarshal([]byte(raw), &arr); err != nil || len(arr) != 1 {
		t.Fatalf("inspect: %v", err)
	}
	c := arr[0]
	hc, _ := c["HostConfig"].(map[string]any)
	cf, _ := c["Config"].(map[string]any)
	stt, _ := c["State"].(map[string]any)
	pick := map[string]any{}
	for _, k := range []string{"NetworkMode", "ReadonlyRootfs", "CapDrop", "CapAdd", "SecurityOpt", "Privileged", "Memory", "MemorySwap",
		"NanoCpus", "PidsLimit", "Binds", "Tmpfs", "Devices", "IpcMode", "PidMode", "UTSMode", "UsernsMode", "CgroupnsMode",
		"Init", "Ulimits", "RestartPolicy", "LogConfig", "VolumesFrom", "AppArmorProfile"} {
		v, ok := hc[k]
		if !ok {
			v = "<ABSENT>"
		}
		pick["HostConfig."+k] = v
	}
	if v, ok := hc["Mounts"]; ok {
		pick["HostConfig.Mounts"] = v
	} else {
		pick["HostConfig.Mounts"] = "<ABSENT>"
	}
	pick["Mounts"] = c["Mounts"]
	pick["AppArmorProfile"] = c["AppArmorProfile"]
	pick["Created"] = c["Created"]
	for _, k := range []string{"User", "WorkingDir", "Entrypoint", "Cmd"} {
		pick["Config."+k] = cf[k]
	}
	pick["State.Status"], pick["State.StartedAt"] = stt["Status"], stt["StartedAt"]
	keys := make([]string, 0, len(pick))
	for k := range pick {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		j, _ := json.Marshal(pick[k])
		fmt.Fprintf(&b, "\n  %s: %s", k, j)
	}
	t.Logf("P5 inspect:%s", b.String())
	t.Log("--- P5 start it once")
	run(t, "start", "-a", N)
	run(t, "inspect", N, "--format", "after start: AppArmorProfile={{json .AppArmorProfile}} StartedAt={{.State.StartedAt}}")
	rm(N)

	t.Log("=== P7 non-root + read-only write barrier")
	N = name()
	create(t, N, "--log-driver", "none", "--user", "65534:65534", "--read-only",
		"--tmpfs", "/work:rw,nosuid,nodev,size=16m,mode=1777", "--workdir", "/work", "--tmpfs", "/tmp:rw,nosuid,nodev,size=8m", img, "sh", "-c",
		`id; for p in /work/a /tmp/a /a /etc/a; do if echo x > $p 2>/tmp/e; then echo "write $p: ok"; else echo "write $p: FAIL $(cat /tmp/e)"; fi; done; ls -ld /work /tmp; grep -E "/work|/tmp" /proc/mounts`)
	run(t, "start", "-a", N)
	rm(N)

	t.Log("=== P8 per-run cost, 10 runs, full flags, true")
	var tot, cr, in, sa, rmd []time.Duration
	for i := 0; i < 10; i++ {
		N := name()
		t0 := time.Now()
		dk(nil, append(append(append([]string{"create", "--name", N}, lbl...), full("16m")...), img, "true")...)
		t1 := time.Now()
		dk(nil, "inspect", N)
		t2 := time.Now()
		_, _, rc := dk(nil, "start", "-a", N)
		t3 := time.Now()
		dk(nil, "rm", N)
		t4 := time.Now()
		if rc != 0 {
			t.Errorf("P8 run %d start rc=%d", i, rc)
		}
		cr, in, sa, rmd, tot = append(cr, t1.Sub(t0)), append(in, t2.Sub(t1)), append(sa, t3.Sub(t2)), append(rmd, t4.Sub(t3)), append(tot, t4.Sub(t0))
	}
	med := func(d []time.Duration) string {
		s := append([]time.Duration(nil), d...)
		sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
		return fmt.Sprintf("min %v median %v max %v", s[0].Round(time.Millisecond), ((s[4] + s[5]) / 2).Round(100*time.Microsecond), s[9].Round(time.Millisecond))
	}
	t.Logf("P8 total: %s\n  create: %s\n  inspect: %s\n  start -a: %s\n  rm: %s", med(tot), med(cr), med(in), med(sa), med(rmd))

	t.Log("=== P9 minimal env + empty config")
	cfg := t.TempDir()
	env := []string{"PATH=/usr/bin:/bin", "DOCKER_HOST=" + os.Getenv("DOCKER_HOST")}
	N = name()
	for _, a := range [][]string{
		append(append([]string{"--config", cfg, "create", "--name", N}, lbl...), "--log-driver", "none", img, "echo", "p9-ok"),
		{"--config", cfg, "start", "-a", N},
		{"--config", cfg, "rm", N},
	} {
		o, e, rc := dk(env, a...)
		t.Logf("$ env -i %s docker %s\n  stdout: %q stderr: %q [rc=%d]", strings.Join(env, " "), strings.Join(a, " "), o, e, rc)
	}
	ents, _ := os.ReadDir(cfg)
	t.Logf("config dir entries after: %d", len(ents))

	t.Log("=== P10 flag smuggling after image")
	N = name()
	create(t, N, "--log-driver", "none", img, "echo", "--privileged")
	run(t, "start", "-a", N)
	run(t, "inspect", N, "--format", "HostConfig.Privileged={{.HostConfig.Privileged}} Config.Cmd={{json .Config.Cmd}}")
	rm(N)

	t.Log("=== P11 OOM kill (anonymous memory past --memory 32m)")
	N = name()
	create(t, N, "--log-driver", "none", "--memory", "32m", "--memory-swap", "32m", img, "sh", "-c", `x=$(head -c 64000000 /dev/zero | tr "\0" a); echo len=${#x}`)
	run(t, "start", "-a", N)
	st(t, N)
	rm(N)

	t.Log("=== P12 --entrypoint \"\" with --init")
	for _, cmd := range [][]string{{"echo", "p12-ok"}, {"/nonexistent"}} {
		N := name()
		create(t, N, append([]string{"--log-driver", "none", "--init", "--entrypoint", ""}, append([]string{img}, cmd...)...)...)
		run(t, "inspect", N, "--format", "Config.Entrypoint={{json .Config.Entrypoint}} Config.Cmd={{json .Config.Cmd}}")
		run(t, "start", "-a", N)
		st(t, N)
		rm(N)
	}

	o, _, _ = dk(nil, "ps", "-a", "--filter", "label=io.minicloud.test_run=v3-1-measure", "--format", "{{.Names}}")
	t.Logf("=== end check: containers with test_run=v3-1-measure: %q", o)
	if strings.TrimSpace(o) != "" {
		t.Fatalf("leftovers: %s", o)
	}
}
```
Output (exit 0):
```
=== RUN   TestProbes
    probes_test.go:74: uid=997 DOCKER_HOST=unix:///run/user/997/docker.sock daemon: 29.10.1 [name=seccomp,profile=builtin name=rootless name=cgroupns] cgroup=2 driver=systemd
    probes_test.go:76: === P1 attach with --log-driver none
    probes_test.go:47: $ docker create --name mc-measure-1 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c echo to-stdout; echo to-stderr >&2
          stdout: "c66e313267200a408daaf6ba5f6e3f324ef741daf6e1ce2ebcbbfe76b9c91d25\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-1
          stdout: "to-stdout\n"
          stderr: "to-stderr\n"
          [rc=0]
    probes_test.go:47: $ docker logs mc-measure-1
          stdout: ""
          stderr: "Error response from daemon: configured logging driver does not support reading\n"
          [rc=1]
    probes_test.go:83: === P2 missing / non-executable command
    probes_test.go:96: --- nonexistent, --init
    probes_test.go:47: $ docker create --name mc-measure-2 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --init busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec /nonexistent
          stdout: "348ad5ff8a61ca7ccfd0ae0efbc563af095e3bb7c29aadc3c6d11ac9994e0643\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-2
          stdout: ""
          stderr: "[FATAL tini (7)] exec /nonexistent failed: No such file or directory\n"
          [rc=127]
    probes_test.go:53:   state: ExitCode=127 Error="" OOMKilled=false Status=exited
    probes_test.go:96: --- nonexistent, no init
    probes_test.go:47: $ docker create --name mc-measure-3 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec /nonexistent
          stdout: "4978fa5ee299f8d34946ae15379020a391d0493953de6bcc47efaedffbd19180\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-3
          stdout: ""
          stderr: "Error response from daemon: failed to create task for container: failed to create shim task: OCI runtime create failed: runc create failed: unable to start container process: error during container init: exec: \"/nonexistent\": stat /nonexistent: no such file or directory\n"
          [rc=1]
    probes_test.go:53:   state: ExitCode=127 Error="failed to create task for container: failed to create shim task: OCI runtime create failed: runc create failed: unable to start container process: error during container init: exec: \"/nonexistent\": stat /nonexistent: no such file or directory" OOMKilled=false Status=created
    probes_test.go:96: --- non-executable, --init
    probes_test.go:47: $ docker create --name mc-measure-4 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --init busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec /etc/passwd
          stdout: "f305b08e154e5edd17667e0f62139cb1f81a873ecafc9297a7420e12c839457e\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-4
          stdout: ""
          stderr: "[FATAL tini (7)] exec /etc/passwd failed: Permission denied\n"
          [rc=126]
    probes_test.go:53:   state: ExitCode=126 Error="" OOMKilled=false Status=exited
    probes_test.go:96: --- non-executable, no init
    probes_test.go:47: $ docker create --name mc-measure-5 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec /etc/passwd
          stdout: "01a9eee6452248f0aaf373a6fd2e51aa56692271ea9edef2829bb8b2060ff7d0\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-5
          stdout: ""
          stderr: "Error response from daemon: failed to create task for container: failed to create shim task: OCI runtime create failed: runc create failed: unable to start container process: error during container init: exec: \"/etc/passwd\": permission denied\n"
          [rc=1]
    probes_test.go:53:   state: ExitCode=126 Error="failed to create task for container: failed to create shim task: OCI runtime create failed: runc create failed: unable to start container process: error during container init: exec: \"/etc/passwd\": permission denied" OOMKilled=false Status=created
    probes_test.go:96: --- sh -c nonexistent, --init
    probes_test.go:47: $ docker create --name mc-measure-6 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --init busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c nonexistent
          stdout: "a25ff3afba8a88d2c654caa51ffd64a75221c84d4e282c2b25b8c0a232301ed7\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-6
          stdout: ""
          stderr: "sh: nonexistent: not found\n"
          [rc=127]
    probes_test.go:53:   state: ExitCode=127 Error="" OOMKilled=false Status=exited
    probes_test.go:96: --- sh -c nonexistent, no init
    probes_test.go:47: $ docker create --name mc-measure-7 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c nonexistent
          stdout: "06b4a3f49297e4f15fb8908037c6f607d3fdd22caf8286fb73335668ff203366\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-7
          stdout: ""
          stderr: "sh: nonexistent: not found\n"
          [rc=127]
    probes_test.go:53:   state: ExitCode=127 Error="" OOMKilled=false Status=exited
    probes_test.go:96: --- sh -c 'exit 126', --init
    probes_test.go:47: $ docker create --name mc-measure-8 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --init busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c exit 126
          stdout: "ca3d93632f965c1bc8111a84375529891a777d2d624b6acbe703a9585a1908ac\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-8
          stdout: ""
          stderr: ""
          [rc=126]
    probes_test.go:53:   state: ExitCode=126 Error="" OOMKilled=false Status=exited
    probes_test.go:104: === P3 tmpfs writes vs --memory
    probes_test.go:47: $ docker create --name mc-measure-9 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --memory 32m --memory-swap 32m --tmpfs /work:rw,size=64m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c dd if=/dev/zero of=/work/f bs=1M count=48; echo dd_rc=$?; ls -l /work/f
          stdout: "da3adfa87a8c9988f3c486b4bef1a59d6c71ec4bf1f3ea556bba011753c6637f\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-9
          stdout: "dd_rc=137\n-rw-r--r--    1 root     root      31436800 Dec 14 07:17 /work/f\n"
          stderr: "Killed\n"
          [rc=0]
    probes_test.go:53:   state: ExitCode=0 Error="" OOMKilled=true Status=exited
    probes_test.go:112: === P4 smallest --memory
    probes_test.go:47: $ docker create --name mc-measure-10 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --memory 4m --memory-swap 4m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec true
          stdout: ""
          stderr: "Error response from daemon: Minimum memory limit allowed is 6MB\n"
          [rc=1]
    probes_test.go:47: $ docker create --name mc-measure-11 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --memory 5m --memory-swap 5m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec true
          stdout: ""
          stderr: "Error response from daemon: Minimum memory limit allowed is 6MB\n"
          [rc=1]
    probes_test.go:47: $ docker create --name mc-measure-12 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --memory 6m --memory-swap 6m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec true
          stdout: "9fc3867ff1b7c708d99e4b2db25e7d7745c39709b3f842707bba3ad866d309f1\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-12
          stdout: ""
          stderr: ""
          [rc=0]
    probes_test.go:53:   state: ExitCode=0 Error="" OOMKilled=false Status=exited
    probes_test.go:47: $ docker create --name mc-measure-13 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --memory 8m --memory-swap 8m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec true
          stdout: "cf41bfee338dd3a2106eab9166002188be9d8829c46d66bb2526100d23e7d1a3\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-13
          stdout: ""
          stderr: ""
          [rc=0]
    probes_test.go:53:   state: ExitCode=0 Error="" OOMKilled=false Status=exited
    probes_test.go:122: === P5/P6 full ADR 6.1 flag set, created not started
    probes_test.go:47: $ docker create --name mc-measure-14 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --read-only --tmpfs /work:rw,nosuid,nodev,size=64m,mode=1777 --workdir /work --tmpfs /tmp:rw,nosuid,nodev,size=8m --cap-drop ALL --security-opt no-new-privileges --user 65534:65534 --memory 256m --memory-swap 256m --cpus 1 --pids-limit 256 --ulimit nofile=1024:1024 --ulimit core=0 --ipc private --cgroupns private --init --entrypoint  --log-driver none --restart no busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c echo hello
          stdout: "2a1061f411f36d86a15cffe28c51276fdc02e3cd01991a2df00595bccd6c8d20\n"
          stderr: ""
          [rc=0]
    probes_test.go:166: P5 inspect:
          AppArmorProfile: ""
          Config.Cmd: ["sh","-c","echo hello"]
          Config.Entrypoint: null
          Config.User: "65534:65534"
          Config.WorkingDir: "/work"
          Created: "2026-12-14T07:17:38.805532139Z"
          HostConfig.AppArmorProfile: "\u003cABSENT\u003e"
          HostConfig.Binds: null
          HostConfig.CapAdd: null
          HostConfig.CapDrop: ["ALL"]
          HostConfig.CgroupnsMode: "private"
          HostConfig.Devices: []
          HostConfig.Init: true
          HostConfig.IpcMode: "private"
          HostConfig.LogConfig: {"Config":{},"Type":"none"}
          HostConfig.Memory: 268435456
          HostConfig.MemorySwap: 268435456
          HostConfig.Mounts: "\u003cABSENT\u003e"
          HostConfig.NanoCpus: 1000000000
          HostConfig.NetworkMode: "none"
          HostConfig.PidMode: ""
          HostConfig.PidsLimit: 256
          HostConfig.Privileged: false
          HostConfig.ReadonlyRootfs: true
          HostConfig.RestartPolicy: {"MaximumRetryCount":0,"Name":"no"}
          HostConfig.SecurityOpt: ["no-new-privileges"]
          HostConfig.Tmpfs: {"/tmp":"rw,nosuid,nodev,size=8m","/work":"rw,nosuid,nodev,size=64m,mode=1777"}
          HostConfig.UTSMode: ""
          HostConfig.Ulimits: [{"Hard":0,"Name":"core","Soft":0},{"Hard":1024,"Name":"nofile","Soft":1024}]
          HostConfig.UsernsMode: ""
          HostConfig.VolumesFrom: null
          Mounts: []
          State.StartedAt: "0001-01-01T00:00:00Z"
          State.Status: "created"
    probes_test.go:167: --- P5 start it once
    probes_test.go:47: $ docker start -a mc-measure-14
          stdout: "hello\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker inspect mc-measure-14 --format after start: AppArmorProfile={{json .AppArmorProfile}} StartedAt={{.State.StartedAt}}
          stdout: "after start: AppArmorProfile=\"\" StartedAt=2026-12-14T07:17:38.867089502Z\n"
          stderr: ""
          [rc=0]
    probes_test.go:172: === P7 non-root + read-only write barrier
    probes_test.go:47: $ docker create --name mc-measure-15 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --user 65534:65534 --read-only --tmpfs /work:rw,nosuid,nodev,size=16m,mode=1777 --workdir /work --tmpfs /tmp:rw,nosuid,nodev,size=8m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c id; for p in /work/a /tmp/a /a /etc/a; do if echo x > $p 2>/tmp/e; then echo "write $p: ok"; else echo "write $p: FAIL $(cat /tmp/e)"; fi; done; ls -ld /work /tmp; grep -E "/work|/tmp" /proc/mounts
          stdout: "40db1f4c06619ce549650ea73ade35c2767ada87debb5a0111fef40ad0eccec8\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-15
          stdout: "uid=65534(nobody) gid=65534(nobody) groups=65534(nobody)\nwrite /work/a: ok\nwrite /tmp/a: ok\nwrite /a: FAIL \nwrite /etc/a: FAIL \ndrwxrwxrwt    2 root     root            80 Dec 14 07:17 /tmp\ndrwxrwxrwt    2 root     root            60 Dec 14 07:17 /work\noverlay / overlay ro,relatime,lowerdir=/home/mcworker/.local/share/docker/containerd/daemon/io.containerd.snapshotter.v1.overlayfs/snapshots/39/fs:/home/mcworker/.local/share/docker/containerd/daemon/io.containerd.snapshotter.v1.overlayfs/snapshots/2/fs,upperdir=/home/mcworker/.local/share/docker/containerd/daemon/io.containerd.snapshotter.v1.overlayfs/snapshots/40/fs,workdir=/home/mcworker/.local/share/docker/containerd/daemon/io.containerd.snapshotter.v1.overlayfs/snapshots/40/work,redirect_dir=nofollow,userxattr 0 0\ntmpfs /tmp tmpfs rw,nosuid,nodev,noexec,relatime,size=8192k,uid=997,gid=985,inode64 0 0\ntmpfs /work tmpfs rw,nosuid,nodev,noexec,relatime,size=16384k,uid=997,gid=985,inode64 0 0\n"
          stderr: "sh: can't create /a: Read-only file system\nsh: can't create /etc/a: Read-only file system\n"
          [rc=0]
    probes_test.go:180: === P8 per-run cost, 10 runs, full flags, true
    probes_test.go:203: P8 total: min 215ms median 224.1ms max 237ms
          create: min 40ms median 43.7ms max 54ms
          inspect: min 14ms median 16.3ms max 18ms
          start -a: min 135ms median 139.2ms max 148ms
          rm: min 22ms median 23.6ms max 25ms
    probes_test.go:205: === P9 minimal env + empty config
    probes_test.go:215: $ env -i PATH=/usr/bin:/bin DOCKER_HOST=unix:///run/user/997/docker.sock docker --config /tmp/TestProbes1176941532/001 create --name mc-measure-26 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec echo p9-ok
          stdout: "6969ec7dc64c0a89830c961cc2813c7a93d5cf859351b6f94f8bd9e2ba781945\n" stderr: "" [rc=0]
    probes_test.go:215: $ env -i PATH=/usr/bin:/bin DOCKER_HOST=unix:///run/user/997/docker.sock docker --config /tmp/TestProbes1176941532/001 start -a mc-measure-26
          stdout: "p9-ok\n" stderr: "" [rc=0]
    probes_test.go:215: $ env -i PATH=/usr/bin:/bin DOCKER_HOST=unix:///run/user/997/docker.sock docker --config /tmp/TestProbes1176941532/001 rm mc-measure-26
          stdout: "mc-measure-26\n" stderr: "" [rc=0]
    probes_test.go:218: config dir entries after: 0
    probes_test.go:220: === P10 flag smuggling after image
    probes_test.go:47: $ docker create --name mc-measure-27 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec echo --privileged
          stdout: "275547f1bdaa0738c46d795398b955ef04f958d2a436a1f5cb2b4c126deb1fb3\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-27
          stdout: "--privileged\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker inspect mc-measure-27 --format HostConfig.Privileged={{.HostConfig.Privileged}} Config.Cmd={{json .Config.Cmd}}
          stdout: "HostConfig.Privileged=false Config.Cmd=[\"echo\",\"--privileged\"]\n"
          stderr: ""
          [rc=0]
    probes_test.go:227: === P11 OOM kill (anonymous memory past --memory 32m)
    probes_test.go:47: $ docker create --name mc-measure-28 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --memory 32m --memory-swap 32m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c x=$(head -c 64000000 /dev/zero | tr "\0" a); echo len=${#x}
          stdout: "ff00dfbe17bac470bc9fdbb526d51ca61cef068b5db05ac726be8896ee0b6a52\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-28
          stdout: ""
          stderr: "Killed\nKilled\n"
          [rc=137]
    probes_test.go:53:   state: ExitCode=137 Error="" OOMKilled=true Status=exited
    probes_test.go:234: === P12 --entrypoint "" with --init
    probes_test.go:47: $ docker create --name mc-measure-29 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --init --entrypoint  busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec echo p12-ok
          stdout: "93f73980148d0d3f885501c37645ccbc916c487fc29444c5e5e534c8366e80f1\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker inspect mc-measure-29 --format Config.Entrypoint={{json .Config.Entrypoint}} Config.Cmd={{json .Config.Cmd}}
          stdout: "Config.Entrypoint=null Config.Cmd=[\"echo\",\"p12-ok\"]\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-29
          stdout: "p12-ok\n"
          stderr: ""
          [rc=0]
    probes_test.go:53:   state: ExitCode=0 Error="" OOMKilled=false Status=exited
    probes_test.go:47: $ docker create --name mc-measure-30 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-measure --log-driver none --init --entrypoint  busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec /nonexistent
          stdout: "3f7a0110d5dff1db523f32e54ba661a83156a661f489136c4bc010353965cfb0\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker inspect mc-measure-30 --format Config.Entrypoint={{json .Config.Entrypoint}} Config.Cmd={{json .Config.Cmd}}
          stdout: "Config.Entrypoint=null Config.Cmd=[\"/nonexistent\"]\n"
          stderr: ""
          [rc=0]
    probes_test.go:47: $ docker start -a mc-measure-30
          stdout: ""
          stderr: "[FATAL tini (7)] exec /nonexistent failed: No such file or directory\n"
          [rc=127]
    probes_test.go:53:   state: ExitCode=127 Error="" OOMKilled=false Status=exited
    probes_test.go:245: === end check: containers with test_run=v3-1-measure: ""
--- PASS: TestProbes (6.55s)
PASS
```
CLI forms used by `selfcheck.go` (throwaway binary, same wrapper):
```
docker version --format {{json .Server}}  -> ApiVersion=1.57, Version=29.10.1
docker info --format {{json .}}           -> CgroupVersion=2, SecurityOptions=[name=seccomp,profile=builtin name=rootless name=cgroupns],
                                             MemoryLimit=true, PidsLimit=true, CpuCfsQuota=true (key "CpuCfsQuota"; "CPUCfsQuota" absent), CPUSet=false
docker image inspect --format {{.Id}} busybox@sha256:a7dbc319... -> sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
docker rm -f mc-measure-does-not-exist    -> "" exit 0
docker ps -a --filter label=io.minicloud.managed=1 --format {{.Names}} -> "" (nothing managed on the mcworker daemon before or after)
```
Runbook Step 7 template check (same flags as the runbook, label `test_run=v3-1-measure`): plain `{{.HostConfig.Mounts}}` fails (136b). `{{json .HostConfig.Mounts}}` and `{{json (index .HostConfig "Mounts")}}` both print `null`. The full new template printed exactly the "Expected output" now in the runbook. `start -a` printed `uid=65534(nobody) gid=65534(nobody) groups=65534(nobody)`. `docker ps -a --filter label=io.minicloud.test_run=v3-1-measure` printed only the header.

## Known gaps / TODOs

- `make test-docker` does not exist yet (V3-1d). The docker-tag tests run only through the manual command above.
- `SelfCheck` (canary) has not run on the real daemon (decision 3). V3-1d should run it once a per-run label can be added to the canary, or should accept the canary's own labels as the end-check filter.
- `Execute` itself (payload decoding plus labels) has not run on the real daemon (decision 1). The difference from the tested path is covered only by the fake tests.
- The `HostConfig.Mounts` rule is now "empty or absent". If a future daemon puts a bind mount in another field, verify still catches it only through `Binds`/top-level `Mounts`. That is the same as before.

## Open questions for the orchestrator

1. Should V3-1d add a test-only way to give `Execute` and the canary an extra label (for example an unexported package variable set by `docker`-tag tests)? That would let the real-daemon test call `Execute` and `SelfCheck` directly.
2. ADR-0024 Section 13.1 item 6 records that the decline endpoint accepts `container_unavailable` for any task type until V3-2, as told. I checked `domain.DeclineReason.Valid()`: there is no task-type check. Should V3-2 add one, or is that intended?

## Security review

- **Assumption challenged: "missing = mismatch" for every path.** It was wrong for `HostConfig.Mounts` on the target daemon. The fail-closed side was safe (every job declined), but nothing worked. The relaxation applies to that one key only. A present non-empty value still fails, both in the fake test and through `isEmptyList`. A missing `HostConfig` object still fails through the other ~25 HostConfig checks.
- **Attacks tried on the real daemon:**
  - Missing `--cap-drop ALL`: caught (`TestDocker_VerifyCatchesMissingFlag`).
  - `--privileged` smuggled after the image: it reached the program as data, and `Privileged` stayed false (P10).
  - Write to `/` and `/etc`: EROFS (P7).
  - Memory past the limit: `OOMKilled` (P3, P11).
  - Missing command: PERMANENT only with the tini line (end-to-end `missing` case).
- **Identity:** every real call ran as uid 997 with `DOCKER_HOST=unix:///run/user/997/docker.sock` (printed by the ping and probe binaries). The daemon reports `rootless`. The rootful daemon and `minicloud-postgres` were not touched.
- **Not tested:** escape probes, fork bomb, CPU spin, disk fill, output flood, stop path (V3-1d, V3-1c); an image with an `ENTRYPOINT`; AppArmor (none is applied under rootless, by design).
- **Findings:** none new. [Measured] The `HostConfig.Mounts` problem was an availability defect (fail closed), fixed here.
