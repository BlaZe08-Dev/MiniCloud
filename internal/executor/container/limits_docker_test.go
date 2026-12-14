//go:build docker

package container

// ADR-0024 Section 11.3 limit tests, each through the real Execute with Config.TestRun set.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

// containersDir is the containers part of the mcworker daemon's data directory (ADR-0024 Section 1.3
// P7 under mcworker), where a container's log file and state live. An image pull writes only outside
// it (image/, overlay2/), so a pull during the run cannot change it (F-V3-1d1-audit-1).
const containersDir = "/home/mcworker/.local/share/docker/containers"

// selfStatusKB is a "VmRSS"-style field of the test process's /proc/self/status, in KiB.
func selfStatusKB(t *testing.T, name string) int64 {
	t.Helper()
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(l, name+":"); ok {
			n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatalf("no %s in /proc/self/status", name)
	return 0
}

// dirBytes is du -sb of dir.
func dirBytes(t *testing.T, dir string) int64 {
	t.Helper()
	out, err := exec.Command("du", "-sb", dir).Output()
	f := strings.Fields(string(out))
	if err != nil || len(f) == 0 {
		t.Fatalf("du -sb %s: %v %q", dir, err, out)
	}
	n, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// wantExit asserts err is an ExitError with code, class and message prefix.
func wantExit(t *testing.T, err error, code int, class domain.ErrorClass, prefix string) {
	t.Helper()
	var ee *executor.ExitError
	if !errors.As(err, &ee) || ee.Code != code || ee.Class != class || !strings.HasPrefix(ee.Msg, prefix) {
		t.Fatalf("err %v, want exit %d %s %q...", err, code, class, prefix)
	}
}

// TestDocker_Limit_OOMBomb: allocating past memory_mb is OOMKilled and maps to 137 PERMANENT
// (OD-34 A); the test process's RSS is unaffected and the next job runs.
func TestDocker_Limit_OOMBomb(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	rss := selfStatusKB(t, "VmRSS")
	_, err := runJob(t, task, job{attempt: "lim-oom", memoryMB: 64,
		cmd: []string{"sh", "-c", `x=$(head -c 200000000 /dev/zero | tr '\0' a); echo survived`}})
	t.Logf("err %v; test VmRSS before %d kB after %d kB", err, rss, selfStatusKB(t, "VmRSS"))
	wantExit(t, err, 137, domain.ClassPermanent, "oom_killed: ")
	if out, err := runJob(t, task, job{attempt: "lim-oom-after", cmd: []string{"echo", "ok"}}); err != nil || out != "ok\n" {
		t.Fatalf("job after the OOM: %q %v", out, err)
	}
}

// containerHostUID is the host UID of container UID 65534 under mcworker's user namespace: the
// first subordinate UID maps container UID 1 (container root is mcworker itself).
func containerHostUID(t *testing.T) int {
	t.Helper()
	raw, err := os.ReadFile("/etc/subuid")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(raw), "\n") {
		if f := strings.Split(l, ":"); len(f) == 3 && f[0] == "mcworker" {
			start, err := strconv.Atoi(f[1])
			if err != nil {
				t.Fatal(err)
			}
			return start + 65534 - 1
		}
	}
	t.Fatal("no mcworker line in /etc/subuid")
	return 0
}

// countUID counts host processes whose real UID is uid.
func countUID(uid int) int {
	want := strconv.Itoa(uid)
	stats, _ := filepath.Glob("/proc/[0-9]*/status")
	n := 0
	for _, p := range stats {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(raw), "\n") {
			if v, ok := strings.CutPrefix(l, "Uid:"); ok {
				if f := strings.Fields(v); len(f) > 0 && f[0] == want {
					n++
				}
				break
			}
		}
	}
	return n
}

// TestDocker_Limit_ForkBomb: a fork bomb under pids 32 (the loop keeps forking sleepers and ignores
// every fork failure, so it never ends by itself) never has more than 32 processes on the host
// (sampled every 20 ms), and the timeout's stop path removes it within the stop budget.
func TestDocker_Limit_ForkBomb(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	const pids = 32
	uid := containerHostUID(t)
	base := countUID(uid)
	var peak atomic.Int64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if n := int64(countUID(uid)); n > peak.Load() {
				peak.Store(n)
			}
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	const timeout = 4 * time.Second
	start := time.Now()
	_, err := runJob(t, task, job{attempt: "lim-fork", limits: map[string]int{"pids": pids}, timeout: timeout,
		cmd: []string{"sh", "-c", `while :; do (sleep 300 &) 2>/dev/null; done`}})
	d := time.Since(start)
	close(stop)
	<-done
	t.Logf("err %v after %v; host processes of uid %d: %d before, peak %d during", err, d, uid, base, peak.Load())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v, want the timeout", err)
	}
	if d > timeout+DefaultStopBudget {
		t.Fatalf("took %v, past timeout + stop budget", d)
	}
	// At least half the limit proves the sampler saw the bomb; more than the limit is the failure.
	if p := peak.Load() - int64(base); p < pids/2 || p > pids {
		t.Fatalf("peak %d host processes (base %d), want %d..%d more", peak.Load(), base, pids/2, pids)
	}
	if exists(task, "mc-"+nm("lim-fork")) {
		t.Fatal("fork bomb container still exists")
	}
}

// TestDocker_Limit_CPUSpin: one spinner per host CPU under cpus_milli 500 gets 0.5 CPU. The script
// reads the container cgroup's cpu.stat usage_usec and /proc/uptime 1 s after the spinners start
// and again 5 s later. The CFS quota is 50 ms per 100 ms period, so over 5 s the usage can exceed
// 0.5 CPU by at most one period's quota at each edge (0.02 CPU) plus /proc/uptime's 10 ms
// resolution; it can fall below 0.5 only if the host is busy. [0.40, 0.60] keeps both errors out
// and still fails at a single uncapped core (1.0) or all cores.
func TestDocker_Limit_CPUSpin(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	n := runtime.NumCPU()
	out, err := runJob(t, task, job{attempt: "lim-cpu", limits: map[string]int{"cpus_milli": 500, "pids": 64},
		cmd: []string{"sh", "-c", fmt.Sprintf(`n=0; while [ $n -lt %d ]; do (while :; do :; done) & n=$((n+1)); done
sleep 1
a=$(grep usage_usec /sys/fs/cgroup/cpu.stat | cut -d' ' -f2); u1=$(cut -d' ' -f1 /proc/uptime)
sleep 5
b=$(grep usage_usec /sys/fs/cgroup/cpu.stat | cut -d' ' -f2); u2=$(cut -d' ' -f1 /proc/uptime)
echo "$a $b $u1 $u2 $(grep nr_throttled /sys/fs/cgroup/cpu.stat)"`, n)}})
	if err != nil {
		t.Fatalf("cpu job: %q %v", out, err)
	}
	var a, b int64
	var u1, u2 float64
	var thr string
	var thrN int64
	if _, err := fmt.Sscanf(out, "%d %d %g %g %s %d", &a, &b, &u1, &u2, &thr, &thrN); err != nil {
		t.Fatalf("parse %q: %v", out, err)
	}
	cpus := float64(b-a) / 1e6 / (u2 - u1)
	t.Logf("%d spinners: usage %d us over %.2f s = %.3f CPU; nr_throttled %d", n, b-a, u2-u1, cpus, thrN)
	if cpus < 0.40 || cpus > 0.60 || thrN == 0 {
		t.Fatalf("%.3f CPU (throttled %d), want 0.40..0.60 and throttled", cpus, thrN)
	}
}

// TestDocker_Limit_DiskFill: writing /work until error stops with ENOSPC at tmpfs_mb, and the
// containers part of the mcworker Docker data directory does not grow (the workspace is memory, not disk).
func TestDocker_Limit_DiskFill(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	const tmpfsMB = 64
	before := dirBytes(t, containersDir)
	out, err := runJob(t, task, job{attempt: "lim-disk", memoryMB: 128, limits: map[string]int{"tmpfs_mb": tmpfsMB},
		cmd: []string{"sh", "-c", `dd if=/dev/zero of=/work/f bs=1M 2>&1; echo rc=$?; echo size=$(wc -c < /work/f)`}})
	after := dirBytes(t, containersDir)
	t.Logf("output %q err %v; %s: %d bytes before, %d after (diff %d)", out, err, containersDir, before, after, after-before)
	if err != nil || !strings.Contains(out, "No space left on device") || !strings.Contains(out, "rc=1\n") ||
		!strings.Contains(out, fmt.Sprintf("size=%d\n", tmpfsMB<<20)) {
		t.Fatalf("want ENOSPC at exactly %d MiB", tmpfsMB)
	}
	// 1 MiB: far below the 64 MiB written, above the daemon's own small bookkeeping changes.
	if d := after - before; d > 1<<20 || d < -(1<<20) {
		t.Fatalf("Docker containers directory changed by %d bytes, want within 1 MiB", d)
	}
}

// TestDocker_Limit_TmpfsOverMemory: a child holds 12 MiB, then a writer with a 16 MiB buffer fills
// /work (24 MiB, plus the 8 MiB /tmp makes 32 < 40); the total passes memory_mb 40, so the writer
// is OOM-killed (not ENOSPC), and the job maps to an OOM although the program exits 0.
func TestDocker_Limit_TmpfsOverMemory(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	out, err := runJob(t, task, job{attempt: "lim-tmpfsmem", memoryMB: 40, limits: map[string]int{"tmpfs_mb": 24},
		cmd: []string{"sh", "-c", `dd if=/dev/zero bs=12M count=1 2>/dev/null | sleep 30 &
sleep 1
dd if=/dev/zero of=/work/f bs=16M 2>&1; echo writer=$?
kill %1
exit 0`}})
	t.Logf("output %q err %v", out, err)
	wantExit(t, err, 137, domain.ClassPermanent, "oom_killed: ")
	if !strings.Contains(out, "writer=137\n") || strings.Contains(out, "No space left") {
		t.Fatalf("want the writer OOM-killed (137), not ENOSPC")
	}
}

// TestDocker_Limit_OutputFlood: 1 GiB on stdout and 1 GiB on stderr; the stored output is exactly
// 64 KiB ending with the marker, the test process's peak RSS stays small, and the containers part of
// the Docker data directory does not grow (--log-driver none: no host log file).
func TestDocker_Limit_OutputFlood(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	reg := executor.NewRegistry()
	reg.Register(task)
	rss, hwm, disk := selfStatusKB(t, "VmRSS"), selfStatusKB(t, "VmHWM"), dirBytes(t, containersDir)
	payload := realPayload("sh", "-c", `head -c 1073741824 /dev/zero | tr '\0' o; head -c 1073741824 /dev/zero | tr '\0' e >&2`)
	ctx := executor.WithAttempt(executor.WithMemoryMB(context.Background(), 64),
		executor.AttemptInfo{JobID: "job_v3_1d", AttemptID: nm("lim-flood"), TimeoutSeconds: 300})
	start := time.Now()
	out, code, err := reg.Execute(ctx, TaskName, payload, 5*time.Minute)
	rss2, hwm2, disk2 := selfStatusKB(t, "VmRSS"), selfStatusKB(t, "VmHWM"), dirBytes(t, containersDir)
	t.Logf("took %v: code %d err %v, output %d bytes; test VmRSS %d -> %d kB, VmHWM %d -> %d kB; Docker containers directory %d -> %d bytes",
		time.Since(start), code, err, len(out), rss, rss2, hwm, hwm2, disk, disk2)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v", code, err)
	}
	if len(out) != executor.MaxOutputSizeBytes || !strings.HasSuffix(out, executor.TruncationMarker) ||
		strings.Trim(strings.TrimSuffix(out, executor.TruncationMarker), "o") != "" {
		t.Fatalf("output %d bytes, want exactly %d of 'o' ending with the marker", len(out), executor.MaxOutputSizeBytes)
	}
	// 2 GiB passed through; 32 MiB is far above the 64 KiB + 8 KiB kept and far below any copy.
	if hwm2-hwm > 32<<10 {
		t.Fatalf("test process peak RSS grew by %d kB", hwm2-hwm)
	}
	if d := disk2 - disk; d > 1<<20 || d < -(1<<20) {
		t.Fatalf("Docker containers directory changed by %d bytes, want within 1 MiB", d)
	}
}

// TestDocker_Limit_OversizedRequest: every ADR-0024 Section 4.2 limit plus one (and minus one where
// there is a lower bound) is rejected as PERMANENT before any container exists.
func TestDocker_Limit_OversizedRequest(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	long := func(n int) string { return strings.Repeat("a", n) }
	args := func(n int) []string {
		s := make([]string, n)
		for i := range s {
			s[i] = "x"
		}
		return s
	}
	env := func(n int) map[string]string {
		m := map[string]string{}
		for i := range n {
			m[fmt.Sprintf("V%d", i)] = "x"
		}
		return m
	}
	cases := []struct {
		name string
		j    job
		raw  string // payload when the case is not expressible as a job
	}{
		{"image_256", job{}, `{"image":"` + long(256-len(SHA256DigestPrefix)-SHA256HexLen) + testImage[len(testImage)-len(SHA256DigestPrefix)-SHA256HexLen:] + `","command":["id"]}`},
		{"image_not_allowed", job{}, `{"image":"docker.io/library/alpine@sha256:` + strings.Repeat("0", 64) + `","command":["id"]}`},
		{"command_65", job{cmd: args(MaxCommandArgs + 1)}, ""},
		{"command_0", job{cmd: []string{}}, ""},
		{"command_elem_4097", job{cmd: []string{long(MaxCommandArgBytes + 1)}}, ""},
		{"env_33", job{env: env(MaxEnvEntries + 1)}, ""},
		{"env_name_65", job{env: map[string]string{"A" + long(MaxEnvNameBytes): "x"}}, ""},
		{"env_value_4097", job{env: map[string]string{"V": long(MaxEnvValueBytes + 1)}}, ""},
		{"cpus_milli_64001", job{limits: map[string]int{"cpus_milli": MaxCPUsMilli + 1}}, ""},
		{"cpus_milli_99", job{limits: map[string]int{"cpus_milli": MinCPUsMilli - 1}}, ""},
		{"pids_4097", job{limits: map[string]int{"pids": MaxPIDs + 1}}, ""},
		{"pids_15", job{limits: map[string]int{"pids": MinPIDs - 1}}, ""},
		{"tmpfs_mb_4097", job{memoryMB: 8192, limits: map[string]int{"tmpfs_mb": MaxTmpfsMB + 1}}, ""},
		{"tmpfs_mb_0", job{limits: map[string]int{"tmpfs_mb": MinTmpfsMB - 1}}, ""},
		{"memory_mb_31", job{memoryMB: MinMemoryMB - 1, limits: map[string]int{"tmpfs_mb": 1}}, ""},
		{"tmpfs_plus_8_eq_memory", job{memoryMB: 64, limits: map[string]int{"tmpfs_mb": 56}}, ""},
		{"unknown_field", job{}, `{"image":"` + testImage + `","command":["id"],"privileged":true}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			attempt := "over-" + strings.ReplaceAll(c.name, "_", "-")
			var err error
			if c.raw != "" {
				ctx := executor.WithAttempt(executor.WithMemoryMB(context.Background(), 64),
					executor.AttemptInfo{JobID: "job_v3_1d", AttemptID: nm(attempt), TimeoutSeconds: 60})
				_, err = task.Execute(ctx, []byte(c.raw))
			} else {
				j := c.j
				j.attempt = attempt
				if j.cmd == nil {
					j.cmd = []string{"id"}
				}
				_, err = runJob(t, task, j)
			}
			t.Logf("%v", err)
			if !errors.Is(err, domain.ErrInvalidRequest) || executor.Classify(err) != domain.ClassPermanent {
				t.Fatalf("err %v, want a PERMANENT invalid request", err)
			}
			if exists(task, "mc-"+nm(attempt)) {
				t.Fatal("a container was created")
			}
		})
	}
	// Positive control: a valid request at every upper bound that a container can hold is accepted.
	if out, err := runJob(t, task, job{attempt: "over-control", cmd: append([]string{"echo"}, args(MaxCommandArgs-1)...),
		env: env(MaxEnvEntries), limits: map[string]int{"cpus_milli": 1000, "pids": MaxPIDs, "tmpfs_mb": 55}}); err != nil || !strings.HasPrefix(out, "x x") {
		t.Fatalf("control at the bounds: %q %v", out, err)
	}
}
