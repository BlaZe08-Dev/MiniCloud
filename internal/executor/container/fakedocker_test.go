package container

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The fake docker program (no real daemon is used before V3-1r, ADR-0024 Section 12). The test
// binary itself is the fake: newFake symlinks it as <dir>/docker, and TestMain runs fakeDocker when
// the binary is started under that name. The runner gives the CLI only PATH and DOCKER_HOST, so the
// fake finds its scenario through DOCKER_HOST=fake://<dir>. It records every call (arguments and
// environment) in <dir>/calls.jsonl and answers from <dir>/scenario.json.

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "docker" {
		// syscall.Exit skips the race detector's one-second exit sleep; the fake cannot get GORACE
		// because the runner passes only PATH and DOCKER_HOST.
		syscall.Exit(fakeDocker())
	}
	os.Exit(runTests(m))
}

// runTests runs the tests; the docker-tag build replaces it to add its preflight and end check.
var runTests = (*testing.M).Run

// resp is one scripted answer. Responses of a key are used in order; the last one repeats.
type resp struct {
	Stdout      string `json:"stdout,omitempty"`
	Stderr      string `json:"stderr,omitempty"`
	Exit        int    `json:"exit,omitempty"`
	SleepMS     int    `json:"sleep_ms,omitempty"`
	StdoutBytes int    `json:"stdout_bytes,omitempty"` // extra 'o' bytes after Stdout
	StderrBytes int    `json:"stderr_bytes,omitempty"` // extra 'e' bytes before Stderr
}

type call struct {
	PID    int      `json:"pid"`
	Config string   `json:"config"`
	Args   []string `json:"args"`
	Env    []string `json:"env"`
}

// key is the scenario key of a call: the subcommand, or "image inspect".
func key(args []string) string {
	if len(args) == 0 {
		return ""
	}
	if args[0] == "image" && len(args) > 1 {
		return "image " + args[1]
	}
	return args[0]
}

func fakeDocker() int {
	dir := strings.TrimPrefix(os.Getenv("DOCKER_HOST"), "fake://")
	args := os.Args[1:]
	c := call{PID: os.Getpid(), Env: os.Environ()}
	if len(args) >= 2 && args[0] == "--config" {
		c.Config, args = args[1], args[2:]
	}
	c.Args = args
	line, _ := json.Marshal(c)
	f, err := os.OpenFile(filepath.Join(dir, "calls.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake docker:", err)
		return 99
	}
	_, _ = f.Write(append(line, '\n'))
	_ = f.Close()

	raw, _ := os.ReadFile(filepath.Join(dir, "scenario.json"))
	var sc map[string][]resp
	_ = json.Unmarshal(raw, &sc)
	k := key(args)
	list := sc[k]
	if len(list) == 0 {
		return 0
	}
	cnt := filepath.Join(dir, "count."+strings.ReplaceAll(k, " ", "_"))
	n := 0
	if b, err := os.ReadFile(cnt); err == nil {
		n, _ = strconv.Atoi(string(b))
	}
	_ = os.WriteFile(cnt, []byte(strconv.Itoa(n+1)), 0o600)
	r := list[min(n, len(list)-1)]
	if r.StderrBytes > 0 {
		_, _ = os.Stderr.WriteString(strings.Repeat("e", r.StderrBytes))
	}
	_, _ = os.Stderr.WriteString(r.Stderr)
	_, _ = os.Stdout.WriteString(r.Stdout)
	if r.StdoutBytes > 0 {
		_, _ = os.Stdout.WriteString(strings.Repeat("o", r.StdoutBytes))
	}
	if r.SleepMS > 0 {
		time.Sleep(time.Duration(r.SleepMS) * time.Millisecond)
	}
	return r.Exit
}

type fake struct {
	t   *testing.T
	dir string
	cfg Config
}

func newFake(t *testing.T, sc map[string][]resp) *fake {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(dir, "docker")); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(dir, "cfg")
	if err := os.Mkdir(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := &fake{t: t, dir: dir, cfg: Config{
		AllowedImages: []string{testImage},
		DockerPath:    filepath.Join(dir, "docker"),
		DockerHost:    "fake://" + dir,
		ConfigDir:     cfgDir,
		WorkerID:      "w_test",
	}}
	f.script(sc)
	return f
}

func (f *fake) script(sc map[string][]resp) {
	f.t.Helper()
	raw, _ := json.Marshal(sc)
	if err := os.WriteFile(filepath.Join(f.dir, "scenario.json"), raw, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fake) calls() []call {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.dir, "calls.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	var out []call
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var c call
		if err := json.Unmarshal([]byte(l), &c); err != nil {
			f.t.Fatalf("calls.jsonl: %v", err)
		}
		out = append(out, c)
	}
	return out
}

// keys is the scenario key of every call, in order.
func (f *fake) keys() []string {
	var out []string
	for _, c := range f.calls() {
		out = append(out, key(c.Args))
	}
	return out
}

const testImage = "docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"

// goodInspect is the docker inspect object of a correctly created container, in the shape measured
// in ADR-0024 Section 1.3 P5 (reports/claude/V3-1-ADR.md, "HostConfig.CapAdd": null and so on).
// HostConfig.Mounts is absent, as the real daemon omits it when empty (measured 2026-12-14).
func goodInspect(lim ResolvedLimits, cmd []string) map[string]any {
	mem := lim.MemoryMB * 1048576
	c := make([]any, len(cmd))
	for i, s := range cmd {
		c[i] = s
	}
	return map[string]any{
		"Id":              "063b848ffdc7",
		"Created":         "2026-12-08T18:06:39.554411246Z",
		"AppArmorProfile": "",
		"Mounts":          []any{},
		"State":           map[string]any{"Status": "created", "ExitCode": 0, "OOMKilled": false, "Error": "", "StartedAt": "0001-01-01T00:00:00Z"},
		"Config": map[string]any{
			"User": "65534:65534", "WorkingDir": "/work", "Entrypoint": nil, "Cmd": c,
			"Labels": map[string]any{"io.minicloud.managed": "1"},
		},
		"HostConfig": map[string]any{
			"NetworkMode": "none", "ReadonlyRootfs": true, "Privileged": false,
			"CapDrop": []any{"ALL"}, "CapAdd": nil, "SecurityOpt": []any{"no-new-privileges"},
			"Memory": mem, "MemorySwap": mem, "NanoCpus": int64(lim.CPUsMilli) * 1000000, "PidsLimit": lim.PIDs,
			"Binds": nil, "VolumesFrom": nil, "Devices": []any{},
			"Tmpfs": map[string]any{
				"/tmp":  "rw,nosuid,nodev,size=8m",
				"/work": fmt.Sprintf("rw,nosuid,nodev,size=%dm,mode=1777", lim.TmpfsMB),
			},
			"IpcMode": "private", "PidMode": "", "UTSMode": "", "UsernsMode": "", "CgroupnsMode": "private",
			"Init": true,
			"Ulimits": []any{
				map[string]any{"Name": "core", "Hard": 0, "Soft": 0},
				map[string]any{"Name": "nofile", "Hard": 1024, "Soft": 1024},
			},
			"RestartPolicy":   map[string]any{"Name": "no", "MaximumRetryCount": 0},
			"LogConfig":       map[string]any{"Type": "none", "Config": map[string]any{}},
			"AppArmorProfile": nil,
		},
	}
}

func inspectJSON(t *testing.T, obj map[string]any) string {
	t.Helper()
	raw, err := json.Marshal([]any{obj})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// stateJSON is the docker inspect object after a run.
func stateJSON(t *testing.T, status string, exit int, oom bool, errText string) string {
	return inspectJSON(t, map[string]any{
		"AppArmorProfile": "",
		"State":           map[string]any{"Status": status, "ExitCode": exit, "OOMKilled": oom, "Error": errText},
	})
}
