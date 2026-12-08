package sectest

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const pdeathsigHelperEnv = "MINICLOUD_SECTEST_PDEATHSIG_HELPER"

// TestStartProc_ChildrenDieWhenTestProcessIsKilled re-runs this test binary as a helper that starts
// a real coordinator and worker through StartProc, SIGKILLs the helper (so no t.Cleanup runs), and
// requires both recorded PIDs to be gone. The helper calls StartProc from a goroutine that exits
// while locked to its OS thread, which makes the runtime retire that thread: with Pdeathsig set on
// the calling thread instead of a long-lived spawner thread, the children would die right there and
// the helper never reports them healthy.
func TestStartProc_ChildrenDieWhenTestProcessIsKilled(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Pdeathsig is Linux-only")
	}
	if os.Getenv(pdeathsigHelperEnv) != "" {
		pdeathsigHelper(t)
		return
	}
	bin := Binaries(t)
	pidFile := filepath.Join(t.TempDir(), "pids")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out SafeBuffer
	helper := exec.Command(self, "-test.run=^TestStartProc_ChildrenDieWhenTestProcessIsKilled$", "-test.v")
	helper.Env = append(os.Environ(), pdeathsigHelperEnv+"="+pidFile, "MINICLOUD_SECTEST_BIN="+bin)
	helper.Stdout, helper.Stderr = &out, &out
	if err := startOnSpawner(helper); err != nil {
		t.Fatal(err)
	}
	helperDone := make(chan struct{})
	go func() { _ = helper.Wait(); close(helperDone) }()
	t.Cleanup(func() { _ = helper.Process.Kill(); <-helperDone })

	var pids []int
	if !WaitFor(60*time.Second, func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil || !bytes.HasSuffix(b, []byte("\n")) {
			return false
		}
		for f := range strings.FieldsSeq(string(b)) {
			var pid int
			fmt.Sscan(f, &pid)
			pids = append(pids, pid)
		}
		return true
	}) {
		t.Fatalf("helper never reported its children:\n%s", out.String())
	}
	if len(pids) != 2 {
		t.Fatalf("want 2 child PIDs, got %v", pids)
	}
	starts := map[int]string{}
	for _, pid := range pids {
		st, ok := procStart(pid)
		if !ok {
			t.Fatalf("child %d not running before the kill:\n%s", pid, out.String())
		}
		starts[pid] = st
	}
	t.Logf("helper pid %d, children %v", helper.Process.Pid, pids)

	if err := helper.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	<-helperDone
	for _, pid := range pids {
		if !WaitFor(10*time.Second, func() bool { st, ok := procStart(pid); return !ok || st != starts[pid] }) {
			_ = syscall.Kill(pid, syscall.SIGKILL) // recorded PID, verified start time
			t.Errorf("child %d still running 10s after the test process was SIGKILLed", pid)
		}
	}
}

// procStart returns the start time of a live (non-zombie) pid from /proc/<pid>/stat, so a reused
// PID is not mistaken for the original child.
func procStart(pid int) (string, bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", false
	}
	// Fields after the ")" that closes comm: state is field 3, starttime is field 22.
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if len(f) < 20 || f[0] == "Z" || f[0] == "X" {
		return "", false
	}
	return f[19], true
}

func pdeathsigHelper(t *testing.T) {
	bin := os.Getenv("MINICLOUD_SECTEST_BIN")
	addr := FreePort(t)
	healthy := func() bool {
		resp, err := http.Get("http://" + addr + "/healthz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}
	procs := make(chan *Proc, 2)
	var spawn func()
	spawn = func() {
		runtime.LockOSThread() // exits locked: the runtime terminates this thread
		if syscall.Gettid() == syscall.Getpid() {
			// The main thread is never terminated; keep it parked here and retry on another thread.
			go spawn()
			select {}
		}
		c := StartProc(t, "coordinator", filepath.Join(bin, "coordinator"), []string{"MINICLOUD_HTTP_ADDR=" + addr})
		WaitFor(20*time.Second, healthy) // the worker exits if it cannot register
		w := StartProc(t, "worker", filepath.Join(bin, "worker"), WorkerEnv("pdeathsig-w1", "http://"+addr, 1))
		procs <- c
		procs <- w
	}
	go spawn()
	c, w := <-procs, <-procs
	// Give the retired thread time to go, then require both children alive and serving.
	time.Sleep(500 * time.Millisecond) // lets the locked thread exit before the liveness check
	if !WaitFor(20*time.Second, healthy) || !c.Alive() || !w.Alive() {
		t.Fatalf("children died early; coordinator:\n%s\nworker:\n%s", c.Out.String(), w.Out.String())
	}
	if err := os.WriteFile(os.Getenv(pdeathsigHelperEnv), fmt.Appendf(nil, "%d %d\n", c.PID, w.PID), 0o600); err != nil {
		t.Fatal(err)
	}
	select {} // wait for the parent's SIGKILL
}
