package container

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// Tests of the ADR-0024 Section 8.1 self-check and the Section 4.4 advertisement against the fake
// docker program. Info shapes: the measured rootful daemon lists apparmor, seccomp and cgroupns
// (Section 1.2); a rootless daemon adds name=rootless.

var canaryLim = ResolvedLimits{MemoryMB: MinMemoryMB, CPUsMilli: DefaultCPUsMilli, PIDs: DefaultPIDs, TmpfsMB: DefaultTmpfsMB}

const canaryStderr = "[FATAL tini (7)] exec /minicloud-canary-does-not-exist failed: No such file or directory\n"

func infoJSON(t *testing.T, mut func(map[string]any)) string {
	m := map[string]any{
		"CgroupVersion":   "2",
		"SecurityOptions": []any{"name=seccomp,profile=builtin", "name=rootless", "name=cgroupns"},
		"MemoryLimit":     true, "PidsLimit": true, "CpuCfsQuota": true,
	}
	if mut != nil {
		mut(m)
	}
	raw, _ := json.Marshal(m)
	return string(raw)
}

func passingSelfCheck(t *testing.T) map[string][]resp {
	return map[string][]resp{
		"version": {{Stdout: `{"Version":"29.10.1","ApiVersion":"1.57","MinAPIVersion":"1.40"}`}},
		"info":    {{Stdout: infoJSON(t, nil)}},
		"inspect": {{Stdout: inspectJSON(t, goodInspect(canaryLim, []string{CanaryCommand}))}, {Stdout: stateJSON(t, "exited", 127, false, "")}},
		"start":   {{Stderr: canaryStderr, Exit: 127}},
	}
}

func TestSelfCheck_Passes(t *testing.T) {
	f := newFake(t, passingSelfCheck(t))
	task := &Task{Config: f.cfg}
	if err := task.SelfCheck(context.Background(), true); err != nil {
		t.Fatalf("SelfCheck: %v", err)
	}
	want := []string{"version", "info", "image inspect", "ps", "create", "inspect", "start", "inspect", "rm"}
	if got := f.keys(); !slices.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	if a := f.calls()[3].Args; !slices.Equal(a, []string{"ps", "--all", "--no-trunc", "--quiet", "--filter", "label=io.minicloud.managed=1", "--filter", "label=io.minicloud.worker_id=w_test"}) {
		t.Fatalf("startup reaper listing %q (Section 8.1 item 8)", a)
	}
	create := f.calls()[4].Args
	if !strings.HasPrefix(create[2], "mc-canary-") || len(create[2]) != len("mc-canary-")+16 {
		t.Fatalf("canary name %q", create[2])
	}
	labels := []string{}
	for i, a := range create {
		if a == "--label" {
			labels = append(labels, create[i+1])
		}
	}
	if !slices.Equal(labels, []string{"io.minicloud.managed=1", "io.minicloud.worker_id=w_test"}) {
		t.Fatalf("canary labels %v, want managed and worker_id only", labels)
	}
	if !slices.Equal(create[len(create)-2:], []string{testImage, CanaryCommand}) {
		t.Fatalf("canary image and command %q", create[len(create)-2:])
	}
}

// TestSelfCheck_Failures: each Section 8.1 item fails the check on its own; none can be skipped.
func TestSelfCheck_Failures(t *testing.T) {
	cases := []struct {
		name    string
		node    bool
		cfg     func(*Config)
		mut     func(map[string][]resp)
		wantErr string
	}{
		{name: "node reporting off", node: false, wantErr: "node reporting"},
		{name: "no worker id", node: true, cfg: func(c *Config) { c.WorkerID = "" }, wantErr: "worker ID"},
		{name: "docker binary missing", node: true, cfg: func(c *Config) { c.DockerPath += "-missing" }, wantErr: "docker binary"},
		{name: "daemon unreachable", node: true, mut: func(s map[string][]resp) { s["version"] = []resp{{Exit: 1}} }, wantErr: "docker version"},
		{name: "api 1.39", node: true, mut: func(s map[string][]resp) { s["version"] = []resp{{Stdout: `{"ApiVersion":"1.39"}`}} }, wantErr: "API version"},
		{name: "api unreadable", node: true, mut: func(s map[string][]resp) { s["version"] = []resp{{Stdout: `{"ApiVersion":"x"}`}} }, wantErr: "API version"},
		{name: "cgroup v1", node: true, mut: func(s map[string][]resp) {
			s["info"] = []resp{{Stdout: infoJSON(t, func(m map[string]any) { m["CgroupVersion"] = "1" })}}
		}, wantErr: "cgroup version"},
		{name: "memory controller missing", node: true, mut: func(s map[string][]resp) {
			s["info"] = []resp{{Stdout: infoJSON(t, func(m map[string]any) { m["MemoryLimit"] = false })}}
		}, wantErr: "controller"},
		{name: "pids controller missing", node: true, mut: func(s map[string][]resp) {
			s["info"] = []resp{{Stdout: infoJSON(t, func(m map[string]any) { delete(m, "PidsLimit") })}}
		}, wantErr: "controller"},
		{name: "no seccomp", node: true, mut: func(s map[string][]resp) {
			s["info"] = []resp{{Stdout: infoJSON(t, func(m map[string]any) { m["SecurityOptions"] = []any{"name=rootless"} })}}
		}, wantErr: "seccomp"},
		{name: "rootful daemon (measured shape)", node: true, mut: func(s map[string][]resp) {
			s["info"] = []resp{{Stdout: infoJSON(t, func(m map[string]any) {
				m["SecurityOptions"] = []any{"name=apparmor", "name=seccomp,profile=builtin", "name=cgroupns"}
			})}}
		}, wantErr: "not rootless"},
		{name: "rootless only as a substring", node: true, mut: func(s map[string][]resp) {
			s["info"] = []resp{{Stdout: infoJSON(t, func(m map[string]any) {
				m["SecurityOptions"] = []any{"name=seccomp,profile=builtin", "name=notrootless", "profile=rootless"}
			})}}
		}, wantErr: "not rootless"},
		{name: "no allowlisted image present", node: true, mut: func(s map[string][]resp) { s["image inspect"] = []resp{{Exit: 1}} }, wantErr: "no allowlisted image"},
		{name: "startup reaper fails", node: true, mut: func(s map[string][]resp) { s["ps"] = []resp{{Exit: 1}} }, wantErr: "startup reaper"},
		{name: "canary verify mismatch", node: true, mut: func(s map[string][]resp) {
			bad := goodInspect(canaryLim, []string{CanaryCommand})
			bad["HostConfig"].(map[string]any)["Privileged"] = true
			s["inspect"] = []resp{{Stdout: inspectJSON(t, bad)}}
		}, wantErr: "HostConfig.Privileged"},
		{name: "canary exits 0", node: true, mut: func(s map[string][]resp) {
			s["inspect"][1] = resp{Stdout: stateJSON(t, "exited", 0, false, "")}
		}, wantErr: "want exit 127"},
		{name: "canary 127 without tini line", node: true, mut: func(s map[string][]resp) {
			s["start"] = []resp{{Stderr: "sh: not found\n", Exit: 127}}
		}, wantErr: "want exit 127"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sc := passingSelfCheck(t)
			if c.mut != nil {
				c.mut(sc)
			}
			f := newFake(t, sc)
			cfg := f.cfg
			if c.cfg != nil {
				c.cfg(&cfg)
			}
			task := &Task{Config: cfg}
			err := task.SelfCheck(context.Background(), c.node)
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("SelfCheck err %v, want containing %q", err, c.wantErr)
			}
			if got := AdvertisedTasks(context.Background(), task, []string{"echo"}, c.node); !slices.Equal(got, []string{"echo"}) {
				t.Fatalf("advertised %v after a failed self-check", got)
			}
			// A created canary is always removed.
			if k := f.keys(); slices.Contains(k, "create") && k[len(k)-1] != "rm" {
				t.Fatalf("canary not removed: calls %v", k)
			}
		})
	}
}

func TestAdvertisedTasks(t *testing.T) {
	f := newFake(t, passingSelfCheck(t))
	base := []string{"echo", "sleep", "sha256_loop"}
	got := AdvertisedTasks(context.Background(), &Task{Config: f.cfg}, base, true)
	if !slices.Equal(got, []string{"echo", "sleep", "sha256_loop", "container"}) {
		t.Fatalf("advertised %v", got)
	}
	if !slices.Equal(base, []string{"echo", "sleep", "sha256_loop"}) {
		t.Fatalf("base changed: %v", base)
	}
}

// TestRecheck_SkipsStartupReaper (ADR-0026 Section 8a.2): the refresh check runs items 1 to 7 and never
// the startup reaper (no "ps" listing), which would remove a running attempt's container.
func TestRecheck_SkipsStartupReaper(t *testing.T) {
	f := newFake(t, passingSelfCheck(t))
	if err := (&Task{Config: f.cfg}).Recheck(context.Background(), true); err != nil {
		t.Fatalf("Recheck: %v", err)
	}
	want := []string{"version", "info", "image inspect", "create", "inspect", "start", "inspect", "rm"}
	if got := f.keys(); !slices.Equal(got, want) {
		t.Fatalf("calls %v, want %v (no startup reaper)", got, want)
	}
}
