//go:build docker

package container

// V3-1d2 measurements (report only; they assert only that the measurement happened): /dev/shm
// against the memory limit (ADR-0024 Section 6.1, V3-1d1 open item) and the per-attempt overhead
// outside the container (Section 4.3).

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

// TestDocker_Measure_DevShm writes 48 MiB to /dev/shm under --memory 32m (the real flag set,
// through Execute) and records the mount options, memory.current, and how the write ends.
func TestDocker_Measure_DevShm(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	out, err := runJob(t, task, job{attempt: "meas-shm", memoryMB: 32, cmd: []string{"sh", "-c", `exec 2>&1
grep ' /dev/shm ' /proc/mounts | sed 's/^/mount: /'
echo max=$(cat /sys/fs/cgroup/memory.max) before=$(cat /sys/fs/cgroup/memory.current)
dd if=/dev/zero of=/dev/shm/f bs=1M count=48; echo dd=$?
echo size=$(wc -c < /dev/shm/f) after=$(cat /sys/fs/cgroup/memory.current)
echo events: $(cat /sys/fs/cgroup/memory.events)
exit 0`}})
	var ee *executor.ExitError
	if errors.As(err, &ee) {
		t.Logf("Execute: exit %d class %s msg %q", ee.Code, ee.Class, ee.Msg)
	} else {
		t.Logf("Execute: err %v", err)
	}
	t.Logf("output:\n%s", out)
	if !strings.Contains(out, "mount: ") {
		t.Fatal("no /dev/shm mount line: the measurement did not run")
	}
}

// cliRun is one docker CLI call: wall time and the CLI process's peak RSS (getrusage ru_maxrss, KiB).
func cliRun(t *testing.T, task *Task, args ...string) (time.Duration, int64, string) {
	t.Helper()
	cmd := exec.Command(task.Config.DockerPath, append([]string{"--config", task.Config.ConfigDir}, args...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "DOCKER_HOST=" + task.Config.DockerHost}
	start := time.Now()
	out, err := cmd.CombinedOutput()
	d := time.Since(start)
	if err != nil {
		t.Fatalf("docker %s: %v %s", args[0], err, out)
	}
	return d, cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss, string(out)
}

// shimStatus returns the VmHWM/VmRSS lines of the containerd shim whose command line names id.
func shimStatus(id string) (string, error) {
	cmdlines, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	var seen []string
	for _, p := range cmdlines {
		raw, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(raw), "containerd-shim") {
			continue
		}
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		seen = append(seen, strings.Join(args, " "))
		if !slices.Contains(args, id) {
			continue
		}
		st, err := os.ReadFile(filepath.Join(filepath.Dir(p), "status"))
		if err != nil {
			return "", err
		}
		var keep []string
		for _, l := range strings.Split(string(st), "\n") {
			if strings.HasPrefix(l, "VmHWM:") || strings.HasPrefix(l, "VmRSS:") || strings.HasPrefix(l, "RssAnon:") {
				keep = append(keep, strings.Join(strings.Fields(l), " "))
			}
		}
		return filepath.Base(filepath.Dir(p)) + ": " + strings.Join(keep, ", "), nil
	}
	return "", fmt.Errorf("no containerd shim names %s; shims seen: %q", id, seen)
}

// TestDocker_Measure_Overhead: per attempt, the peak RSS of each docker CLI process (create,
// inspect, start --attach, rm -f) and of the containerd shim, and the wall time of
// create + inspect + start + rm over 20 runs (min, median, max). Rootless, this machine only.
func TestDocker_Measure_Overhead(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)

	// The shim: one run of sleep 2, sampled mid-run.
	s := realSpec("mc-"+nm("ovh-shim"), []string{"sleep", "2"})
	task.remove(s.name)
	defer task.remove(s.name)
	cliRun(t, task, createArgs(s)...)
	_, _, id := cliRun(t, task, "inspect", "--format", "{{.Id}}", s.name)
	done := make(chan int64, 1)
	go func() {
		cmd := exec.Command(task.Config.DockerPath, "--config", task.Config.ConfigDir, "start", "--attach", s.name)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "DOCKER_HOST=" + task.Config.DockerHost}
		_ = cmd.Run()
		done <- cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss
	}()
	time.Sleep(1500 * time.Millisecond)
	shim, err := shimStatus(strings.TrimSpace(id))
	startRSS := <-done
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("containerd shim at 1.5 s of sleep 2: pid %s; docker start --attach peak RSS %d kB", shim, startRSS)
	task.remove(s.name)

	// 20 runs of true.
	const runs = 20
	var walls []time.Duration
	peak := map[string]int64{}
	for i := range runs {
		s := realSpec("mc-"+nm(fmt.Sprintf("ovh-%d", i)), []string{"true"})
		var wall time.Duration
		for _, args := range [][]string{createArgs(s), {"inspect", s.name}, {"start", "--attach", s.name}, {"rm", "-f", s.name}} {
			d, rss, _ := cliRun(t, task, args...)
			wall += d
			peak[args[0]] = max(peak[args[0]], rss)
		}
		walls = append(walls, wall)
	}
	slices.Sort(walls)
	t.Logf("create+inspect+start+rm over %d runs: min %v, median %v, max %v", runs, walls[0], (walls[runs/2-1]+walls[runs/2])/2, walls[runs-1])
	t.Logf("docker CLI peak RSS over the runs (kB): create %d, inspect %d, start --attach %d, rm -f %d",
		peak["create"], peak["inspect"], peak["start"], peak["rm"])
}

// rollup returns the Rss, Pss and Anonymous lines (kB) of /proc/<pid>/smaps_rollup.
func rollup(pid int) (map[string]int64, error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", pid))
	if err != nil {
		return nil, err
	}
	m := map[string]int64{}
	for _, l := range strings.Split(string(raw), "\n") {
		f := strings.Fields(l)
		if len(f) == 3 && (f[0] == "Rss:" || f[0] == "Pss:" || f[0] == "Anonymous:") {
			var v int64
			if _, err := fmt.Sscan(f[1], &v); err != nil {
				return nil, err
			}
			m[strings.TrimSuffix(f[0], ":")] = v
		}
	}
	if len(m) != 3 {
		return nil, fmt.Errorf("pid %d: smaps_rollup lacks Rss/Pss/Anonymous: %q", pid, raw)
	}
	return m, nil
}

// shimPID is the pid of the containerd shim whose command line names id.
func shimPID(id string) (int, error) {
	cmdlines, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range cmdlines {
		raw, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(raw), "containerd-shim") {
			continue
		}
		if slices.Contains(strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00"), id) {
			var pid int
			_, err := fmt.Sscan(filepath.Base(filepath.Dir(p)), &pid)
			return pid, err
		}
	}
	return 0, fmt.Errorf("no containerd shim names %s", id)
}

// memAvailableKB is MemAvailable from /proc/meminfo.
func memAvailableKB(t *testing.T) int64 {
	t.Helper()
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(l); len(f) == 3 && f[0] == "MemAvailable:" {
			var v int64
			if _, err := fmt.Sscan(f[1], &v); err != nil {
				t.Fatal(err)
			}
			return v
		}
	}
	t.Fatal("no MemAvailable in /proc/meminfo")
	return 0
}

// TestDocker_Measure_ConcurrentOverhead (V3-1f): with 1, 2 and 4 concurrent sleep containers, each
// started as the runner does (docker start --attach, which lives for the whole run), the sum over
// the attached CLIs and the containerd shims of smaps_rollup Rss, Pss and Anonymous, and the drop
// of host MemAvailable from before the first create to all running. Report only: it asserts only
// that the measurement ran. Basis of ContainerOverheadMB.
func TestDocker_Measure_ConcurrentOverhead(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	type sums struct{ cliRss, cliPss, cliAnon, shimRss, shimPss, shimAnon, availDrop int64 }
	got := map[int]sums{}
	for _, n := range []int{1, 2, 4} {
		var names []string
		var clis []*exec.Cmd
		cleanup := func() {
			for _, name := range names {
				task.remove(name)
			}
			for _, c := range clis {
				_ = c.Wait()
			}
		}
		time.Sleep(2 * time.Second) // let the previous round's memory return
		before := memAvailableKB(t)
		for i := range n {
			s := realSpec("mc-"+nm(fmt.Sprintf("ovh-c%d-%d", n, i)), []string{"sleep", "60"})
			task.remove(s.name)
			names = append(names, s.name)
			cliRun(t, task, createArgs(s)...)
			cmd := exec.Command(task.Config.DockerPath, "--config", task.Config.ConfigDir, "start", "--attach", s.name)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "DOCKER_HOST=" + task.Config.DockerHost}
			if err := cmd.Start(); err != nil {
				cleanup()
				t.Fatal(err)
			}
			clis = append(clis, cmd)
		}
		var sm sums
		var ids []string
		for _, name := range names {
			_, _, id := cliRun(t, task, "inspect", "--format", "{{.Id}}", name)
			ids = append(ids, strings.TrimSpace(id))
		}
		// Every shim present means every container started.
		var shims []int
		deadline := time.Now().Add(20 * time.Second)
		for len(shims) < n {
			shims = shims[:0]
			for _, id := range ids {
				if pid, err := shimPID(id); err == nil {
					shims = append(shims, pid)
				}
			}
			if len(shims) < n && time.Now().After(deadline) {
				cleanup()
				t.Fatalf("n=%d: only %d shims after 20 s", n, len(shims))
			}
			time.Sleep(100 * time.Millisecond)
		}
		time.Sleep(time.Second) // settle
		sm.availDrop = before - memAvailableKB(t)
		for _, c := range clis {
			r, err := rollup(c.Process.Pid)
			if err != nil {
				cleanup()
				t.Fatal(err)
			}
			sm.cliRss += r["Rss"]
			sm.cliPss += r["Pss"]
			sm.cliAnon += r["Anonymous"]
		}
		for _, pid := range shims {
			r, err := rollup(pid)
			if err != nil {
				cleanup()
				t.Fatal(err)
			}
			sm.shimRss += r["Rss"]
			sm.shimPss += r["Pss"]
			sm.shimAnon += r["Anonymous"]
		}
		cleanup()
		got[n] = sm
		t.Logf("n=%d (kB): CLI Rss %d Pss %d Anonymous %d; shim Rss %d Pss %d Anonymous %d; CLI+shim Pss %d Anonymous %d; MemAvailable drop %d",
			n, sm.cliRss, sm.cliPss, sm.cliAnon, sm.shimRss, sm.shimPss, sm.shimAnon, sm.cliPss+sm.shimPss, sm.cliAnon+sm.shimAnon, sm.availDrop)
	}
	one, four := got[1], got[4]
	t.Logf("per extra container, (n=4 - n=1)/3 (kB): CLI+shim Pss %d, CLI+shim Anonymous %d, MemAvailable drop %d",
		(four.cliPss+four.shimPss-one.cliPss-one.shimPss)/3, (four.cliAnon+four.shimAnon-one.cliAnon-one.shimAnon)/3, (four.availDrop-one.availDrop)/3)
}
