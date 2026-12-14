package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

// Tests of the V3-1b runner against the fake docker program (ADR-0024 Sections 6.1, 6.3, 6.4, 7.2,
// 7.3, 7.5). No real Docker daemon.

func intp(v int) *int { return &v }

// TestCreateArgs_ExactList pins the full docker create argument list of Section 6.1 for a sample
// payload. Every flag comes before the image; payload values appear only after the image or as the
// value of an --env pair, so "--privileged" in command and env stays data (P10).
func TestCreateArgs_ExactList(t *testing.T) {
	s := spec{
		name:    "mc-att_1",
		labels:  [][2]string{{LabelManaged, "1"}, {LabelJobID, "job_1"}, {LabelAttemptID, "att_1"}, {LabelWorkerID, "w1"}, {LabelTimeoutSeconds, "60"}},
		image:   testImage,
		command: []string{"--privileged", "-v", "/:/host"},
		env:     map[string]string{"ZED": "--privileged", "A_B": "x y"},
		lim:     ResolvedLimits{MemoryMB: 256, CPUsMilli: 1500, PIDs: 128, TmpfsMB: 64},
	}
	want := []string{
		"create", "--name", "mc-att_1",
		"--label", "io.minicloud.managed=1",
		"--label", "io.minicloud.job_id=job_1",
		"--label", "io.minicloud.attempt_id=att_1",
		"--label", "io.minicloud.worker_id=w1",
		"--label", "io.minicloud.timeout_seconds=60",
		"--network", "none",
		"--read-only",
		"--tmpfs", "/work:rw,nosuid,nodev,size=64m,mode=1777",
		"--workdir", "/work",
		"--tmpfs", "/tmp:rw,nosuid,nodev,size=8m",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--user", "65534:65534",
		"--memory", "256m",
		"--memory-swap", "256m",
		"--cpus", "1.500",
		"--pids-limit", "128",
		"--ulimit", "nofile=1024:1024",
		"--ulimit", "core=0",
		"--ipc", "private",
		"--cgroupns", "private",
		"--init",
		"--entrypoint", "",
		"--log-driver", "none",
		"--restart", "no",
		"--env", "A_B=x y",
		"--env", "ZED=--privileged",
		testImage,
		"--privileged", "-v", "/:/host",
	}
	if got := createArgs(s); !slices.Equal(got, want) {
		t.Fatalf("createArgs:\n got %q\nwant %q", got, want)
	}
	// --cpus edge values keep three decimals so Docker's exact parse gives cpus_milli x 1e6.
	for milli, w := range map[int]string{100: "0.100", 1000: "1.000", 64000: "64.000", 1001: "1.001"} {
		s.lim.CPUsMilli = milli
		a := createArgs(s)
		if i := slices.Index(a, "--cpus"); a[i+1] != w {
			t.Fatalf("cpus_milli %d: --cpus %q, want %q", milli, a[i+1], w)
		}
	}
}

// TestVerify_GoodPasses_EachMutationFails: the measured good shape passes; changing any one Section 6.3
// step 2 field, or removing it, is reported under that field's name.
func TestVerify_GoodPasses_EachMutationFails(t *testing.T) {
	lim := ResolvedLimits{MemoryMB: 256, CPUsMilli: 1000, PIDs: 256, TmpfsMB: 64}
	cmd := []string{"sh", "-c", "echo hello"}
	s := spec{command: cmd, lim: lim}
	// Round-trip through JSON so numbers are float64 as the runner decodes them.
	decode := func(m map[string]any) map[string]any {
		var arr []map[string]any
		raw, _ := json.Marshal([]any{m})
		if err := json.Unmarshal(raw, &arr); err != nil {
			t.Fatal(err)
		}
		return arr[0]
	}
	if bad := verifyMismatches(decode(goodInspect(lim, cmd)), s); len(bad) != 0 {
		t.Fatalf("good inspect reported %v", bad)
	}
	// [] is as empty as null.
	g := goodInspect(lim, cmd)
	g["HostConfig"].(map[string]any)["CapAdd"] = []any{}
	g["Config"].(map[string]any)["Entrypoint"] = []any{}
	g["HostConfig"].(map[string]any)["Devices"] = nil
	g["HostConfig"].(map[string]any)["Mounts"] = []any{}
	if bad := verifyMismatches(decode(g), s); len(bad) != 0 {
		t.Fatalf("[] or null as empty reported %v", bad)
	}
	// HostConfig.Mounts present as null passes too; absent passes (goodInspect, the real daemon's shape).
	g["HostConfig"].(map[string]any)["Mounts"] = nil
	if bad := verifyMismatches(decode(g), s); len(bad) != 0 {
		t.Fatalf("HostConfig.Mounts null reported %v", bad)
	}

	hc := func(k string, v any) func(map[string]any) {
		return func(m map[string]any) { m["HostConfig"].(map[string]any)[k] = v }
	}
	cf := func(k string, v any) func(map[string]any) {
		return func(m map[string]any) { m["Config"].(map[string]any)[k] = v }
	}
	del := func(sect, k string) func(map[string]any) {
		return func(m map[string]any) { delete(m[sect].(map[string]any), k) }
	}
	cases := []struct {
		field  string
		mutate func(map[string]any)
	}{
		{"HostConfig.NetworkMode", hc("NetworkMode", "bridge")},
		{"HostConfig.NetworkMode", hc("NetworkMode", "host")},
		{"HostConfig.ReadonlyRootfs", hc("ReadonlyRootfs", false)},
		{"HostConfig.Privileged", hc("Privileged", true)},
		{"HostConfig.Privileged", del("HostConfig", "Privileged")},
		{"HostConfig.CapDrop", hc("CapDrop", nil)},
		{"HostConfig.CapDrop", hc("CapDrop", []any{"ALL", "NET_RAW"})},
		{"HostConfig.CapAdd", hc("CapAdd", []any{"SYS_ADMIN"})},
		{"HostConfig.CapAdd", del("HostConfig", "CapAdd")},
		{"HostConfig.SecurityOpt", hc("SecurityOpt", []any{"no-new-privileges", "seccomp=unconfined"})},
		{"HostConfig.SecurityOpt", hc("SecurityOpt", []any{"no-new-privileges", "apparmor=unconfined"})},
		{"HostConfig.SecurityOpt", hc("SecurityOpt", nil)},
		{"HostConfig.Memory", hc("Memory", 0)},
		{"HostConfig.MemorySwap", hc("MemorySwap", -1)},
		{"HostConfig.NanoCpus", hc("NanoCpus", 0)},
		{"HostConfig.PidsLimit", hc("PidsLimit", nil)},
		{"HostConfig.PidsLimit", hc("PidsLimit", 0)},
		{"HostConfig.Ulimits", hc("Ulimits", nil)},
		{"HostConfig.Ulimits", hc("Ulimits", []any{map[string]any{"Name": "nofile", "Hard": 1024, "Soft": 1024}})},
		{"HostConfig.Ulimits", hc("Ulimits", []any{map[string]any{"Name": "core", "Hard": 0, "Soft": 0}, map[string]any{"Name": "nofile", "Hard": 4096, "Soft": 1024}})},
		{"HostConfig.Ulimits", hc("Ulimits", []any{map[string]any{"Name": "core", "Hard": 0, "Soft": 0}, map[string]any{"Name": "core", "Hard": 0, "Soft": 0}})},
		{"HostConfig.Tmpfs", hc("Tmpfs", map[string]any{"/work": "rw,nosuid,nodev,size=64m,mode=1777"})},
		{"HostConfig.Tmpfs", hc("Tmpfs", map[string]any{"/work": "rw,nosuid,nodev,size=65m,mode=1777", "/tmp": "rw,nosuid,nodev,size=8m"})},
		{"HostConfig.Tmpfs", hc("Tmpfs", map[string]any{"/work": "rw,nosuid,nodev,size=64m,mode=1777", "/tmp": "rw,nosuid,nodev,size=8m", "/x": "rw"})},
		{"HostConfig.Binds", hc("Binds", []any{"/:/host"})},
		{"HostConfig.Mounts", hc("Mounts", []any{map[string]any{"Type": "bind"}})},
		{"HostConfig.VolumesFrom", hc("VolumesFrom", []any{"other"})},
		{"Mounts", func(m map[string]any) { m["Mounts"] = []any{map[string]any{"Type": "volume"}} }},
		{"Mounts", func(m map[string]any) { delete(m, "Mounts") }},
		{"HostConfig.Devices", hc("Devices", []any{map[string]any{"PathOnHost": "/dev/sda"}})},
		{"HostConfig.IpcMode", hc("IpcMode", "host")},
		{"HostConfig.PidMode", hc("PidMode", "host")},
		{"HostConfig.PidMode", del("HostConfig", "PidMode")},
		{"HostConfig.UTSMode", hc("UTSMode", "host")},
		{"HostConfig.UsernsMode", hc("UsernsMode", "host")},
		{"HostConfig.CgroupnsMode", hc("CgroupnsMode", "host")},
		{"HostConfig.Init", hc("Init", false)},
		{"HostConfig.Init", hc("Init", nil)},
		{"HostConfig.RestartPolicy.Name", hc("RestartPolicy", map[string]any{"Name": "always"})},
		{"HostConfig.LogConfig.Type", hc("LogConfig", map[string]any{"Type": "json-file"})},
		{"Config.User", cf("User", "")},
		{"Config.User", cf("User", "0:0")},
		{"Config.WorkingDir", cf("WorkingDir", "/")},
		{"Config.Cmd", cf("Cmd", []any{"sh", "-c"})},
		{"Config.Cmd", cf("Cmd", []any{"sh", "-c", "echo hello", "x"})},
		{"Config.Entrypoint", cf("Entrypoint", []any{"/entry"})},
		{"Config.Entrypoint", del("Config", "Entrypoint")},
	}
	for _, c := range cases {
		t.Run(c.field, func(t *testing.T) {
			m := goodInspect(lim, cmd)
			c.mutate(m)
			bad := verifyMismatches(decode(m), s)
			if !slices.Equal(bad, []string{c.field}) {
				t.Fatalf("mismatches %v, want [%s]", bad, c.field)
			}
		})
	}
}

// TestMapExit_Order is the Section 7.5 table in its order: OOM first whatever the exit code (P3),
// then a daemon failure, success, the docker-init exec failure for command[0] (PERMANENT, OD-35 A),
// every other non-zero exit (UNKNOWN, 126 and 127 included).
func TestMapExit_Order(t *testing.T) {
	const cmd0 = "/nonexistent"
	tini := "[FATAL tini (7)] exec /nonexistent failed: No such file or directory\n"
	st := func(status string, code any, oom any, errText any) map[string]any {
		s := map[string]any{}
		for k, v := range map[string]any{"Status": status, "ExitCode": code, "OOMKilled": oom, "Error": errText} {
			if v != nil {
				s[k] = v
			}
		}
		return map[string]any{"State": s}
	}
	cases := []struct {
		name      string
		state     map[string]any
		stderr    string
		wantNil   bool
		wantCode  int
		wantClass domain.ErrorClass
		wantPfx   string
	}{
		{"oom with exit 0 (P3)", st("exited", 0.0, true, ""), "", false, 137, domain.ClassPermanent, "oom_killed: "},
		{"oom with exit 137 (P11)", st("exited", 137.0, true, ""), "", false, 137, domain.ClassPermanent, "oom_killed: "},
		{"oom wins over daemon error", st("created", 1.0, true, "boom"), "", false, 137, domain.ClassPermanent, "oom_killed: "},
		{"oom wins over tini line", st("exited", 127.0, true, ""), tini, false, 137, domain.ClassPermanent, "oom_killed: "},
		{"not exited (P2 without --init)", st("created", 127.0, false, "OCI runtime create failed"), "", false, 1, domain.ClassUnknown, "daemon_error: "},
		{"exited with State.Error", st("exited", 0.0, false, "x"), "", false, 1, domain.ClassUnknown, "daemon_error: "},
		{"missing OOMKilled", st("exited", 0.0, nil, ""), "", false, 1, domain.ClassUnknown, "daemon_error: "},
		{"missing ExitCode", st("exited", nil, false, ""), "", false, 1, domain.ClassUnknown, "daemon_error: "},
		{"non-integer ExitCode", st("exited", 1.5, false, ""), "", false, 1, domain.ClassUnknown, "daemon_error: "},
		{"success", st("exited", 0.0, false, ""), "", true, 0, "", ""},
		{"127 with tini line", st("exited", 127.0, false, ""), tini, false, 127, domain.ClassPermanent, "exit 127: "},
		{"126 with tini line", st("exited", 126.0, false, ""), "[FATAL tini (12)] exec /nonexistent failed: Permission denied\n", false, 126, domain.ClassPermanent, "exit 126: "},
		{"127 tini line for another command", st("exited", 127.0, false, ""), "[FATAL tini (7)] exec /other failed: No such file\n", false, 127, domain.ClassUnknown, "exit 127: "},
		{"127 tini line for a prefix of command0", st("exited", 127.0, false, ""), "[FATAL tini (7)] exec /nonexist failed: x\n", false, 127, domain.ClassUnknown, "exit 127: "},
		{"127 from sh (P2)", st("exited", 127.0, false, ""), "sh: nonexistent: not found\n", false, 127, domain.ClassUnknown, "exit 127: "},
		{"126 own exit (P2)", st("exited", 126.0, false, ""), "", false, 126, domain.ClassUnknown, "exit 126: "},
		{"tini line with exit 1", st("exited", 1.0, false, ""), tini, false, 1, domain.ClassUnknown, "exit 1: "},
		{"exit 3", st("exited", 3.0, false, ""), "oops\n", false, 3, domain.ClassUnknown, "exit 3: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := mapExit(c.state, cmd0, "stdout", c.stderr)
			if out != "stdout" {
				t.Fatalf("output %q, want stdout kept", out)
			}
			if c.wantNil {
				if err != nil {
					t.Fatalf("err %v, want nil", err)
				}
				return
			}
			var ee *executor.ExitError
			if !errors.As(err, &ee) || ee.Code != c.wantCode || ee.Class != c.wantClass || !strings.HasPrefix(ee.Msg, c.wantPfx) {
				t.Fatalf("err %#v, want ExitError{%d %s %q...}", err, c.wantCode, c.wantClass, c.wantPfx)
			}
			if !strings.HasSuffix(ee.Msg, c.stderr) {
				t.Fatalf("msg %q does not end with the stderr tail", ee.Msg)
			}
		})
	}
}

// runCtx is the context ExecuteAndReport gives the task.
func runCtx(mb int64) context.Context {
	return executor.WithAttempt(executor.WithMemoryMB(context.Background(), mb),
		executor.AttemptInfo{JobID: "job_1", AttemptID: "att_1", TimeoutSeconds: 60})
}

const samplePayload = `{"image":"` + testImage + `","command":["sh","-c","echo hi"],"env":{"GREETING":"hello"},"limits":{"cpus_milli":500,"pids":64,"tmpfs_mb":16}}`

var sampleLim = ResolvedLimits{MemoryMB: 64, CPUsMilli: 500, PIDs: 64, TmpfsMB: 16}
var sampleCmd = []string{"sh", "-c", "echo hi"}

// happy is a scenario whose run exits with code; override keys to change one step.
func happy(t *testing.T, code int, startResp resp) map[string][]resp {
	return map[string][]resp{
		"inspect": {{Stdout: inspectJSON(t, goodInspect(sampleLim, sampleCmd))}, {Stdout: stateJSON(t, "exited", code, false, "")}},
		"start":   {startResp},
	}
}

// TestExecute_HappyPath: the call sequence of Section 7.2, the explicit CLI environment and --config
// of Section 6.4, and the output as stdout.
func TestExecute_HappyPath(t *testing.T) {
	f := newFake(t, happy(t, 0, resp{Stdout: "hi\n", Stderr: "warn\n"}))
	task := &Task{Config: f.cfg}
	out, err := task.Execute(runCtx(64), []byte(samplePayload))
	if err != nil || out != "hi\n" {
		t.Fatalf("Execute = %q, %v; want \"hi\\n\", nil", out, err)
	}
	want := []string{"image inspect", "rm", "create", "inspect", "start", "inspect", "rm"}
	if got := f.keys(); !slices.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	calls := f.calls()
	for _, c := range calls {
		if c.Config != f.cfg.ConfigDir {
			t.Fatalf("call %q used --config %q, want %q", c.Args, c.Config, f.cfg.ConfigDir)
		}
		if env := slices.Sorted(slices.Values(c.Env)); !slices.Equal(env, []string{"DOCKER_HOST=" + f.cfg.DockerHost, "PATH=/usr/bin:/bin"}) {
			t.Fatalf("call %q env %q, want only PATH and DOCKER_HOST", c.Args, env)
		}
	}
	if a := calls[1].Args; !slices.Equal(a, []string{"rm", "-f", "mc-att_1"}) {
		t.Fatalf("leftover removal %q", a)
	}
	if a := calls[4].Args; !slices.Equal(a, []string{"start", "--attach", "mc-att_1"}) {
		t.Fatalf("start %q", a)
	}
	if a := calls[0].Args; !slices.Equal(a, []string{"image", "inspect", "--format", "{{.Id}}", testImage}) {
		t.Fatalf("image inspect %q", a)
	}
	wantCreate := createArgs(spec{name: "mc-att_1",
		labels: [][2]string{{LabelManaged, "1"}, {LabelJobID, "job_1"}, {LabelAttemptID, "att_1"}, {LabelWorkerID, "w_test"}, {LabelTimeoutSeconds, "60"}},
		image:  testImage, command: sampleCmd, env: map[string]string{"GREETING": "hello"}, lim: sampleLim})
	if !slices.Equal(calls[2].Args, wantCreate) {
		t.Fatalf("create %q\nwant %q", calls[2].Args, wantCreate)
	}
}

// TestExecute_WorkerEnvNotInherited: a secret in the worker's environment never reaches the CLI.
func TestExecute_WorkerEnvNotInherited(t *testing.T) {
	t.Setenv("MINICLOUD_TEST_DATABASE_URL", "postgres://secret@x/y")
	t.Setenv("DOCKER_CONFIG", "/home/owner/.docker")
	if os.Getenv("MINICLOUD_TEST_DATABASE_URL") == "" {
		t.Fatal("positive control: marker not set")
	}
	f := newFake(t, happy(t, 0, resp{}))
	if _, err := (&Task{Config: f.cfg}).Execute(runCtx(64), []byte(samplePayload)); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls() {
		for _, e := range c.Env {
			if strings.Contains(e, "secret") || strings.HasPrefix(e, "DOCKER_CONFIG=") || strings.HasPrefix(e, "MINICLOUD_") {
				t.Fatalf("worker environment leaked into the CLI: %q", e)
			}
		}
	}
}

// TestExecute_ThroughRegistry: exit code and class reach Registry.Execute (Section 7.7).
func TestExecute_ThroughRegistry(t *testing.T) {
	cases := []struct {
		name      string
		exit      int
		stderr    string
		wantCode  int
		wantClass domain.ErrorClass
	}{
		{"exit 3", 3, "bad\n", 3, domain.ClassUnknown},
		{"command missing", 127, "[FATAL tini (7)] exec sh failed: No such file or directory\n", 127, domain.ClassPermanent},
		{"success", 0, "", 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, happy(t, c.exit, resp{Stdout: "o", Stderr: c.stderr}))
			reg := executor.NewRegistry()
			reg.Register(&Task{Config: f.cfg})
			out, code, err := reg.Execute(runCtx(64), TaskName, []byte(samplePayload), time.Minute)
			if code != c.wantCode || executor.Classify(err) != c.wantClass || out != "o" {
				t.Fatalf("out %q code %d class %q err %v, want %d %q", out, code, executor.Classify(err), err, c.wantCode, c.wantClass)
			}
		})
	}
}

// TestExecute_OOMWithExitZero: OOMKilled with exit code 0 is 137 PERMANENT end to end (P3, OD-34 A).
func TestExecute_OOMWithExitZero(t *testing.T) {
	sc := happy(t, 0, resp{})
	sc["inspect"][1] = resp{Stdout: stateJSON(t, "exited", 0, true, "")}
	f := newFake(t, sc)
	reg := executor.NewRegistry()
	reg.Register(&Task{Config: f.cfg})
	_, code, err := reg.Execute(runCtx(64), TaskName, []byte(samplePayload), time.Minute)
	if code != 137 || executor.Classify(err) != domain.ClassPermanent {
		t.Fatalf("code %d class %q err %v, want 137 PERMANENT", code, executor.Classify(err), err)
	}
}

func isDecline(err error) bool {
	var d *executor.DeclineError
	return errors.As(err, &d) && d.Reason == domain.DeclineContainerUnavailable
}

// TestExecute_Declines: every failure before docker start declines container_unavailable and never
// starts; a verification mismatch removes the container and marks the capability broken, so the next
// job declines without any docker call; a create failure does not.
func TestExecute_Declines(t *testing.T) {
	t.Run("image missing", func(t *testing.T) {
		f := newFake(t, map[string][]resp{"image inspect": {{Exit: 1, Stderr: "No such image"}}})
		_, err := (&Task{Config: f.cfg}).Execute(runCtx(64), []byte(samplePayload))
		if !isDecline(err) || !slices.Equal(f.keys(), []string{"image inspect"}) {
			t.Fatalf("err %v calls %v, want decline after image inspect only", err, f.keys())
		}
	})
	t.Run("create fails", func(t *testing.T) {
		f := newFake(t, map[string][]resp{"create": {{Exit: 125, Stderr: "Minimum memory limit allowed is 6MB"}, {}},
			"inspect": {{Stdout: inspectJSON(t, goodInspect(sampleLim, sampleCmd))}, {Stdout: stateJSON(t, "exited", 0, false, "")}}})
		task := &Task{Config: f.cfg}
		_, err := task.Execute(runCtx(64), []byte(samplePayload))
		if !isDecline(err) || !slices.Equal(f.keys(), []string{"image inspect", "rm", "create", "rm"}) {
			t.Fatalf("err %v calls %v", err, f.keys())
		}
		if _, err := task.Execute(runCtx(64), []byte(samplePayload)); err != nil {
			t.Fatalf("a create failure must not mark the capability broken: %v", err)
		}
	})
	t.Run("verify mismatch", func(t *testing.T) {
		bad := goodInspect(sampleLim, sampleCmd)
		bad["HostConfig"].(map[string]any)["NetworkMode"] = "bridge"
		f := newFake(t, map[string][]resp{"inspect": {{Stdout: inspectJSON(t, bad)}}})
		task := &Task{Config: f.cfg}
		_, err := task.Execute(runCtx(64), []byte(samplePayload))
		if !isDecline(err) || !slices.Equal(f.keys(), []string{"image inspect", "rm", "create", "inspect", "rm"}) {
			t.Fatalf("err %v calls %v, want decline, container removed, never started", err, f.keys())
		}
		f.script(happy(t, 0, resp{}))
		n := len(f.calls())
		if _, err := task.Execute(runCtx(64), []byte(samplePayload)); !isDecline(err) || len(f.calls()) != n {
			t.Fatalf("after a mismatch: err %v, %d new docker calls; want decline and none", err, len(f.calls())-n)
		}
	})
	t.Run("inspect output not JSON", func(t *testing.T) {
		f := newFake(t, map[string][]resp{"inspect": {{Stdout: "garbage"}}})
		task := &Task{Config: f.cfg}
		if _, err := task.Execute(runCtx(64), []byte(samplePayload)); !isDecline(err) || !task.broken.Load() {
			t.Fatalf("err %v broken %v, want decline and broken", err, task.broken.Load())
		}
	})
	t.Run("inspect two objects", func(t *testing.T) {
		g := goodInspect(sampleLim, sampleCmd)
		raw, _ := json.Marshal([]any{g, g})
		f := newFake(t, map[string][]resp{"inspect": {{Stdout: string(raw)}}})
		if _, err := (&Task{Config: f.cfg}).Execute(runCtx(64), []byte(samplePayload)); !isDecline(err) {
			t.Fatalf("err %v, want decline", err)
		}
	})
	t.Run("duplicate member in inspect", func(t *testing.T) {
		good := inspectJSON(t, goodInspect(sampleLim, sampleCmd))
		dup := strings.Replace(good, `"NetworkMode":"none"`, `"NetworkMode":"none","NetworkMode":"host"`, 1)
		if dup == good {
			t.Fatal("fixture did not change")
		}
		f := newFake(t, map[string][]resp{"inspect": {{Stdout: dup}}})
		if _, err := (&Task{Config: f.cfg}).Execute(runCtx(64), []byte(samplePayload)); !isDecline(err) {
			t.Fatalf("err %v, want decline on a duplicate member", err)
		}
	})
	t.Run("inspect call fails", func(t *testing.T) {
		f := newFake(t, map[string][]resp{"inspect": {{Exit: 1}}})
		task := &Task{Config: f.cfg}
		if _, err := task.Execute(runCtx(64), []byte(samplePayload)); !isDecline(err) || task.broken.Load() {
			t.Fatalf("err %v broken %v, want decline, not broken (daemon unreachable)", err, task.broken.Load())
		}
	})
	for name, mut := range map[string]func(*Config){
		"relative docker path": func(c *Config) { c.DockerPath = "docker" },
		"no DOCKER_HOST":       func(c *Config) { c.DockerHost = "" },
		"relative config dir":  func(c *Config) { c.ConfigDir = "cfg" },
		"missing config dir":   func(c *Config) { c.ConfigDir = filepath.Join(c.ConfigDir, "absent") },
		"config dir is a file": func(c *Config) { c.ConfigDir = c.DockerPath },
		"config dir not empty": func(c *Config) {
			if err := os.WriteFile(filepath.Join(c.ConfigDir, "config.json"), []byte("{}"), 0o600); err != nil {
				panic(err)
			}
		},
		"no worker ID": func(c *Config) { c.WorkerID = "" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, happy(t, 0, resp{}))
			cfg := f.cfg
			mut(&cfg)
			if _, err := (&Task{Config: cfg}).Execute(runCtx(64), []byte(samplePayload)); !isDecline(err) || len(f.calls()) != 0 {
				t.Fatalf("err %v calls %v, want decline and no docker call", err, f.keys())
			}
		})
	}
}

// TestExecute_PermanentBeforeDocker: invalid jobs are PERMANENT and no docker call is made.
func TestExecute_PermanentBeforeDocker(t *testing.T) {
	cases := []struct {
		name    string
		ctx     context.Context
		payload string
	}{
		{"no memory_mb", executor.WithAttempt(context.Background(), executor.AttemptInfo{JobID: "j", AttemptID: "a"}), samplePayload},
		{"no attempt", executor.WithMemoryMB(context.Background(), 64), samplePayload},
		{"bad attempt id", executor.WithAttempt(executor.WithMemoryMB(context.Background(), 64), executor.AttemptInfo{JobID: "j", AttemptID: "a b"}), samplePayload},
		{"tmpfs over memory", runCtx(24), samplePayload},
		{"image not allowed", runCtx(64), strings.Replace(samplePayload, "a7dbc319", "b7dbc319", 1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, happy(t, 0, resp{}))
			_, err := (&Task{Config: f.cfg}).Execute(c.ctx, []byte(c.payload))
			if executor.Classify(err) != domain.ClassPermanent || len(f.calls()) != 0 {
				t.Fatalf("err %v class %q calls %v, want PERMANENT and no docker call", err, executor.Classify(err), f.keys())
			}
		})
	}
}

// TestExecute_OutputCaps: a flood is cut to 64 KiB with the marker, stderr keeps its last 8 KiB and
// the error text stays within 10 KiB (Section 7.3).
func TestExecute_OutputCaps(t *testing.T) {
	f := newFake(t, happy(t, 3, resp{StdoutBytes: 300 << 10, StderrBytes: 100 << 10, Stderr: "THE-END"}))
	reg := executor.NewRegistry()
	reg.Register(&Task{Config: f.cfg})
	out, code, err := reg.Execute(runCtx(64), TaskName, []byte(samplePayload), time.Minute)
	if len(out) > executor.MaxOutputSizeBytes || !strings.HasSuffix(out, executor.TruncationMarker) {
		t.Fatalf("output %d bytes, marker %v", len(out), strings.HasSuffix(out, executor.TruncationMarker))
	}
	var ee *executor.ExitError
	if code != 3 || !errors.As(err, &ee) || len(ee.Msg) > executor.MaxErrorSizeBytes ||
		!strings.HasPrefix(ee.Msg, "exit 3: ") || !strings.HasSuffix(ee.Msg, "THE-END") {
		t.Fatalf("code %d err len %d prefix/suffix wrong: %.40q...", code, len(err.Error()), err.Error())
	}
	if n := strings.Count(ee.Msg, "e"); n > StderrTailBytes {
		t.Fatalf("stderr tail kept %d bytes, want at most %d", n, StderrTailBytes)
	}
}

// TestExecute_TimeoutRemovesContainer: a run past the deadline is the existing timeout (TRANSIENT)
// and the stop path (Section 7.4) stops and removes the container with a fresh context.
func TestExecute_TimeoutRemovesContainer(t *testing.T) {
	f := newFake(t, happy(t, 0, resp{SleepMS: 10_000}))
	reg := executor.NewRegistry()
	reg.Register(&Task{Config: f.cfg})
	start := time.Now()
	_, code, err := reg.Execute(runCtx(64), TaskName, []byte(samplePayload), time.Second)
	if !errors.Is(err, domain.ErrTaskTimeout) || code != 1 || executor.Classify(err) != domain.ClassTransient {
		t.Fatalf("code %d err %v, want timeout", code, err)
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Fatalf("Execute took %v; the killed CLI held it", d)
	}
	// V3-1c: the Section 7.4 stop path replaces V3-1b's interim rm -f.
	if got := f.keys(); !slices.Equal(got, []string{"image inspect", "rm", "create", "inspect", "start", "stop", "rm"}) {
		t.Fatalf("calls %v, want the stop path (stop, rm -f) after the timeout", got)
	}
}

// TestExecute_InspectAfterRunFails: once started, a failed inspect is a result (UNKNOWN), never a decline.
func TestExecute_InspectAfterRunFails(t *testing.T) {
	sc := happy(t, 0, resp{})
	sc["inspect"][1] = resp{Exit: 1}
	f := newFake(t, sc)
	_, err := (&Task{Config: f.cfg}).Execute(runCtx(64), []byte(samplePayload))
	var ee *executor.ExitError
	if isDecline(err) || !errors.As(err, &ee) || ee.Code != 1 || ee.Class != domain.ClassUnknown {
		t.Fatalf("err %v, want ExitError 1 UNKNOWN", err)
	}
}

// TestExecute_CancelBeforeStartIsNotDecline: a context that ends before start returns its error.
func TestExecute_CancelBeforeStartIsNotDecline(t *testing.T) {
	f := newFake(t, map[string][]resp{"image inspect": {{SleepMS: 10_000}}})
	ctx, cancel := context.WithCancel(runCtx(64))
	time.AfterFunc(200*time.Millisecond, cancel)
	_, err := (&Task{Config: f.cfg}).Execute(ctx, []byte(samplePayload))
	if isDecline(err) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
}

func TestDeclineErrorText(t *testing.T) {
	e := &executor.DeclineError{Reason: domain.DeclineContainerUnavailable}
	if got := e.Error(); got != fmt.Sprintf("declined: %s", "container_unavailable") {
		t.Fatalf("Error() = %q", got)
	}
}
