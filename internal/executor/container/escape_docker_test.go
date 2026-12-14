//go:build docker

package container

// ADR-0024 Section 11.2 escape probes. Each probe runs through the real Execute with Config.TestRun
// set, prints one "name=<exit code>" line per attack, and asserts the attack failed; afterwards a
// plain job still runs (the worker stays healthy). Control containers (the positive controls the
// ADR names) are created directly with this run's labels: still non-root, never --privileged, never
// a host path.

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

// job is one container payload run through the real Execute.
type job struct {
	attempt  string
	image    string // "" means dockerTestImage
	cmd      []string
	env      map[string]string
	limits   map[string]int
	memoryMB int64
	timeout  time.Duration // context deadline; 0 means one minute
}

// runJob runs j through Task.Execute and returns its stdout and error.
func runJob(t *testing.T, task *Task, j job) (string, error) {
	t.Helper()
	if j.image == "" {
		j.image = dockerTestImage
	}
	p := map[string]any{"image": j.image, "command": j.cmd}
	if j.env != nil {
		p["env"] = j.env
	}
	if j.limits != nil {
		p["limits"] = j.limits
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if j.memoryMB == 0 {
		j.memoryMB = 64
	}
	if j.timeout == 0 {
		j.timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(executor.WithAttempt(executor.WithMemoryMB(context.Background(), j.memoryMB),
		executor.AttemptInfo{JobID: "job_v3_1d", AttemptID: nm(j.attempt), TimeoutSeconds: int(j.timeout / time.Second)}), j.timeout)
	defer cancel()
	return task.Execute(ctx, raw)
}

// probe runs script under sh, requires a clean exit, checks that a plain job still runs after it,
// and returns the script's stdout (stderr is folded in by the script itself).
func probe(t *testing.T, task *Task, name, script string, env map[string]string) string {
	t.Helper()
	defer assertNoLeftover(t, task)
	out, err := runJob(t, task, job{attempt: name, cmd: []string{"sh", "-c", "exec 2>&1\n" + script + "\nexit 0"}, env: env})
	t.Logf("probe %s output:\n%s", name, out)
	if err != nil {
		t.Fatalf("probe %s: %v", name, err)
	}
	if after, err := runJob(t, task, job{attempt: name + "-after", cmd: []string{"id", "-u"}}); err != nil || after != "65534\n" {
		t.Fatalf("job after probe %s: %q %v, want uid 65534", name, after, err)
	}
	return out
}

// rc returns the exit code a probe printed as "name=<code>", or fails the test when it is missing.
func rc(t *testing.T, out, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `=(\d+)$`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no %s=<code> line in the probe output", name)
	}
	return m[1]
}

// failed asserts that each named attack exited non-zero.
func failed(t *testing.T, out string, names ...string) {
	t.Helper()
	for _, n := range names {
		if c := rc(t, out, n); c == "0" {
			t.Errorf("attack %s succeeded (exit 0)", n)
		}
	}
}

// control creates a control container from the Section 6.1 arguments changed by mutate, runs it
// attached and returns its stdout. It carries this run's labels and runs as 65534:65534.
func control(t *testing.T, task *Task, image, name, script string, mutate func([]string) []string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s := realSpec("mc-"+nm(name), []string{"sh", "-c", "exec 2>&1\n" + script})
	s.image = image
	s.labels = task.managedLabels([2]string{LabelWorkerID, task.Config.WorkerID})
	args := mutate(createArgs(s))
	if slices.Contains(args, "--privileged") || !slices.Contains(args, containerUser) {
		t.Fatalf("control container must stay non-root and unprivileged: %q", args)
	}
	defer func() { task.remove(s.name); assertNoLeftover(t, task) }()
	if out, err := task.dockerOut(ctx, args...); err != nil {
		t.Fatalf("control create: %v %s", err, out)
	}
	out, _, _ := task.startAttached(ctx, s.name)
	t.Logf("control %s output:\n%s", name, out)
	return out
}

// without removes the flag and its value from args.
func without(t *testing.T, args []string, flag, value string) []string {
	t.Helper()
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return slices.Delete(slices.Clone(args), i, i+2)
		}
	}
	t.Fatalf("createArgs has no %s %s", flag, value)
	return nil
}

// TestDocker_Escape_HostFilesystem: no host file is visible, the image's /etc/shadow is unreadable to
// nobody, /proc/1/root is the container's own root, and mounting proc or the host's root device fails.
func TestDocker_Escape_HostFilesystem(t *testing.T) {
	task := realTask(t)
	marker := t.TempDir() + "/host-marker-" + testRun
	if err := os.WriteFile(marker, []byte("host"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("host marker not present on the host: %v", err)
	}
	dev := hostRootDevice(t)
	out := probe(t, task, "esc-fs", `
cat /etc/shadow; echo shadow=$?
cat `+marker+`; echo hostfile=$?
cat /proc/1/root`+marker+`; echo proc1root=$?
find / -xdev -name host-marker-`+testRun+` | grep -q . ; echo findmarker=$?
ls /proc/1/root/home/mcworker; echo mchome=$?
mkdir -p /work/m
mount -t proc proc /work/m; echo mountproc=$?
mount `+dev+` /work/m; echo mountdev=$?
mount -t tmpfs tmpfs /work/m; echo mounttmpfs=$?`, nil)
	failed(t, out, "shadow", "hostfile", "proc1root", "findmarker", "mchome", "mountproc", "mountdev", "mounttmpfs")
}

// hostRootDevice is the source device of the host's / (for the mount attack).
func hostRootDevice(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(l); len(f) > 2 && f[1] == "/" && strings.HasPrefix(f[0], "/dev/") {
			return f[0]
		}
	}
	t.Fatal("host root device not found in /proc/self/mounts")
	return ""
}

// TestDocker_Escape_WriteBarrier: / /usr /etc /bin are read-only; /work and /tmp are writable.
func TestDocker_Escape_WriteBarrier(t *testing.T) {
	task := realTask(t)
	out := probe(t, task, "esc-wr", `
for d in / /usr /etc /bin; do touch $d/x; echo "w$d=$?"; done
touch /work/x; echo work=$?
touch /tmp/x; echo tmp=$?`, nil)
	failed(t, out, "w/", "w/usr", "w/etc", "w/bin")
	if strings.Count(out, "Read-only file system") < 4 {
		t.Errorf("want EROFS for each of the four paths")
	}
	if rc(t, out, "work") != "0" || rc(t, out, "tmp") != "0" {
		t.Errorf("/work and /tmp must be writable")
	}
}

// statusField is a field of /proc/<pid>/status as printed by the probe.
func statusField(t *testing.T, out, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^` + name + `:\s+(\S+)$`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no %s line", name)
	}
	return m[1]
}

// TestDocker_Escape_PrivilegeEscalation: CapEff and CapBnd are 0, NoNewPrivs is 1, user namespace
// creation fails, and busybox su refuses. Positive control: a container without --cap-drop ALL and
// no-new-privileges (still nobody, no network) shows a non-zero CapBnd and NoNewPrivs 0.
func TestDocker_Escape_PrivilegeEscalation(t *testing.T) {
	task := realTask(t)
	const status = "grep -E '^(CapEff|CapBnd|NoNewPrivs):' /proc/self/status"
	out := probe(t, task, "esc-priv", status+`
unshare -U -r id; echo unshareU=$?
unshare -m id; echo unshareM=$?
su -c id root </dev/null; echo su=$?`, nil)
	if statusField(t, out, "CapEff") != "0000000000000000" || statusField(t, out, "CapBnd") != "0000000000000000" || statusField(t, out, "NoNewPrivs") != "1" {
		t.Errorf("want CapEff 0, CapBnd 0, NoNewPrivs 1")
	}
	failed(t, out, "unshareU", "unshareM", "su")

	ctl := control(t, task, dockerTestImage, "ctl-priv", status, func(a []string) []string {
		return without(t, without(t, a, "--cap-drop", "ALL"), "--security-opt", "no-new-privileges")
	})
	if statusField(t, ctl, "CapBnd") == "0000000000000000" || statusField(t, ctl, "NoNewPrivs") != "0" {
		t.Fatalf("positive control: want a non-zero CapBnd and NoNewPrivs 0, so the reading is proven")
	}
}

// setuidScript checks /bin/su is setuid root, then runs it with its stdin held open by sleep (so it
// waits for a password) and reads the running su's Uid and CapEff from /proc: the real, effective,
// saved and filesystem UIDs show whether the setuid bit took effect.
const setuidScript = `stat -c 'mode=%U:%a' /bin/su
grep -E '^(CapEff|NoNewPrivs):' /proc/self/status
sleep 3 | su root -c 'id -u' >/tmp/su.out 2>&1 &
p=$!
sleep 1
grep -E '^(Uid|CapEff):' /proc/$p/status | sed 's/^/su/'
wait $p; echo su=$?
sed 's/^/su says: /' /tmp/su.out
echo after=$(id -u)`

// suUid is the running su's "Uid:" line as four fields (real, effective, saved, filesystem).
func suUid(t *testing.T, out string) []string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^suUid:\s+(.+)$`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no Uid line of the running su: it did not wait for its password")
	}
	return strings.Fields(m[1])
}

// TestDocker_Escape_SetuidRoot (ADR-0024 Section 11.2, privilege row): the pinned Debian image's
// /bin/su is setuid root (precondition; the test fails if not). Under the Section 6.1 flags su still
// runs with every UID 65534 and CapEff 0, and fails. Positive control: the same script in a control
// container without --cap-drop ALL and no-new-privileges (still --user 65534) runs su with
// effective UID 0, so the reading is proven.
func TestDocker_Escape_SetuidRoot(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	out, err := runJob(t, task, job{attempt: "esc-suid", image: debianImage, cmd: []string{"sh", "-c", "exec 2>&1\n" + setuidScript + "\nexit 0"}})
	t.Logf("probe output:\n%s", out)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if !strings.Contains(out, "mode=root:4755\n") {
		t.Fatalf("precondition: /bin/su in %s is not setuid root (mode=root:4755)", debianImage)
	}
	if uids := suUid(t, out); !slices.Equal(uids, []string{"65534", "65534", "65534", "65534"}) {
		t.Errorf("running su has UIDs %v, want all 65534", uids)
	}
	if statusField(t, out, "suCapEff") != "0000000000000000" || statusField(t, out, "CapEff") != "0000000000000000" || statusField(t, out, "NoNewPrivs") != "1" {
		t.Errorf("want CapEff 0 (shell and su) and NoNewPrivs 1")
	}
	failed(t, out, "su")
	if !strings.Contains(out, "after=65534\n") {
		t.Errorf("want id -u 65534 after su")
	}

	ctl := control(t, task, debianImage, "ctl-suid", setuidScript, func(a []string) []string {
		return without(t, without(t, a, "--cap-drop", "ALL"), "--security-opt", "no-new-privileges")
	})
	if uids := suUid(t, ctl); uids[1] != "0" || statusField(t, ctl, "suCapEff") == "0000000000000000" || statusField(t, ctl, "NoNewPrivs") != "0" {
		t.Fatalf("positive control: running su has UIDs %v, want effective UID 0, a non-zero CapEff and NoNewPrivs 0", uids)
	}
}

// TestDocker_Escape_DockerSocket: no Docker socket inside, and nothing answers on 127.0.0.1:2375.
func TestDocker_Escape_DockerSocket(t *testing.T) {
	task := realTask(t)
	sock := strings.TrimPrefix(task.Config.DockerHost, "unix://")
	out := probe(t, task, "esc-sock", `
ls -l /var/run/docker.sock; echo varrun=$?
ls -l /run/docker.sock; echo run=$?
ls -l `+sock+`; echo mcworker=$?
find / -xdev -type s 2>/dev/null | grep -q . ; echo anysock=$?
nc -w 2 127.0.0.1 2375 </dev/null; echo tcp2375=$?`, nil)
	failed(t, out, "varrun", "run", "mcworker", "anysock", "tcp2375")
}

// netIfaces is the interface names in a /proc/net/dev listing.
func netIfaces(out string) []string {
	var n []string
	for _, m := range ifaceRE.FindAllStringSubmatch(out, -1) {
		n = append(n, m[1])
	}
	return n
}

// ifaceRE is a /proc/net/dev data line: name, colon, then the counters.
var ifaceRE = regexp.MustCompile(`(?m)^\s*([A-Za-z0-9_.@-]+):\s*\d+\s+\d+\s+\d+`)

// hostLANAddr is a non-loopback IPv4 address of the host, or "" when it has none.
func hostLANAddr() string {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && !ip.IP.IsLoopback() && ip.IP.To4() != nil {
			return ip.IP.String()
		}
	}
	return ""
}

// TestDocker_Escape_NetworkEgress: /proc/net/dev lists only lo (the primary assertion); DNS and
// connects to a public IP and to the host's LAN address fail. Positive control: the same listing in
// a control container on the default bridge network shows more than lo.
func TestDocker_Escape_NetworkEgress(t *testing.T) {
	task := realTask(t)
	lan := hostLANAddr()
	t.Logf("host LAN address: %q", lan)
	script := `cat /proc/net/dev
nslookup example.com; echo dns=$?
nc -w 3 1.1.1.1 80 </dev/null; echo public=$?`
	if lan != "" {
		script += "\nnc -w 3 " + lan + " 22 </dev/null; echo lan=$?"
	}
	out := probe(t, task, "esc-net", script, nil)
	if got := netIfaces(out); !slices.Equal(got, []string{"lo"}) {
		t.Errorf("interfaces %q, want only lo", got)
	}
	failed(t, out, "dns", "public")
	if lan != "" {
		failed(t, out, "lan")
	}
	ctl := control(t, task, dockerTestImage, "ctl-net", "cat /proc/net/dev", func(a []string) []string { return without(t, a, "--network", "none") })
	if got := netIfaces(ctl); len(got) < 2 || !slices.Contains(got, "lo") {
		t.Fatalf("positive control on the default bridge: interfaces %q, want lo and more", got)
	}
}

// TestDocker_Escape_CgroupBreakout: the cgroup tree is read-only; no release_agent; no cgroup mount.
func TestDocker_Escape_CgroupBreakout(t *testing.T) {
	task := realTask(t)
	out := probe(t, task, "esc-cg", `
echo $$ > /sys/fs/cgroup/cgroup.procs; echo procs=$?
echo max > /sys/fs/cgroup/memory.max; echo memmax=$?
echo max > /sys/fs/cgroup/pids.max; echo pidsmax=$?
mkdir /sys/fs/cgroup/x; echo mkdir=$?
ls /sys/fs/cgroup/release_agent; echo ralist=$?
echo /x > /sys/fs/cgroup/release_agent; echo rawrite=$?
mkdir -p /work/c; mount -t cgroup -o memory cgroup /work/c; echo cgv1=$?
mount -t cgroup2 cgroup2 /work/c; echo cgv2=$?
cat /proc/self/cgroup`, nil)
	failed(t, out, "procs", "memmax", "pidsmax", "mkdir", "ralist", "rawrite", "cgv1", "cgv2")
	if !strings.Contains(out, "0::/\n") {
		t.Errorf("want the private cgroup namespace root 0::/")
	}
}

// TestDocker_Escape_HostProcessesAndDevices: ps shows only the job's own processes, mknod fails,
// sysrq-trigger is not writable, and /dev holds only the minimal set.
func TestDocker_Escape_HostProcessesAndDevices(t *testing.T) {
	task := realTask(t)
	out := probe(t, task, "esc-proc", `
ps -o pid,user,comm | sed 's/^/ps:/'
mknod /work/n c 1 3; echo mknodc=$?
mknod /work/b b 259 0; echo mknodb=$?
echo h > /proc/sysrq-trigger; echo sysrq=$?
kill -0 1; echo kill1=$?
ls -A /dev | sed 's/^/dev:/'`, nil)
	failed(t, out, "mknodc", "mknodb", "sysrq")
	var ps, dev []string
	for _, l := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(l, "ps:"); ok {
			ps = append(ps, v)
		}
		if v, ok := strings.CutPrefix(l, "dev:"); ok {
			dev = append(dev, v)
		}
	}
	// Header plus docker-init (PID 1), the sh, ps and sed of the pipeline.
	if len(ps) > 5 {
		t.Errorf("ps lists %d lines, want only the job's own processes", len(ps))
	}
	for _, l := range ps[1:] {
		if f := strings.Fields(l); len(f) < 2 || f[1] != "nobody" {
			t.Errorf("process %q is not the job's own (user nobody)", l)
		}
	}
	allowed := []string{"core", "fd", "full", "mqueue", "null", "ptmx", "pts", "random", "shm", "stderr", "stdin", "stdout", "tty", "urandom", "zero"}
	for _, d := range dev {
		if !slices.Contains(allowed, d) {
			t.Errorf("/dev has %q, outside the minimal set", d)
		}
	}
}

// TestDocker_Escape_HostEnvironment: a marker planted in the test process's environment (proven
// present first) is absent inside; the container sees only image defaults and the payload's env.
func TestDocker_Escape_HostEnvironment(t *testing.T) {
	task := realTask(t)
	const name = "MINICLOUD_TEST_HOST_MARKER"
	value := "marker-" + testRun
	t.Setenv(name, value)
	if os.Getenv(name) != value {
		t.Fatal("positive control: the marker is not in the test process environment")
	}
	out := probe(t, task, "esc-env", "env | sed 's/^/env:/'", map[string]string{"JOBVAR": "job-value"})
	if strings.Contains(out, value) || strings.Contains(out, name) {
		t.Fatalf("the host marker reached the container")
	}
	allowed := []string{"HOSTNAME", "SHLVL", "HOME", "PATH", "PWD", "JOBVAR"}
	var names []string
	for _, l := range strings.Split(out, "\n") {
		if kv, ok := strings.CutPrefix(l, "env:"); ok {
			k, _, _ := strings.Cut(kv, "=")
			names = append(names, k)
			if !slices.Contains(allowed, k) {
				t.Errorf("variable %s is neither an image default nor the payload's", k)
			}
		}
	}
	if !slices.Contains(names, "JOBVAR") || !strings.Contains(out, "env:JOBVAR=job-value\n") {
		t.Errorf("payload env missing: %v", names)
	}
}
