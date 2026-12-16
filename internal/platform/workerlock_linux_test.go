//go:build linux

package platform_test

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
)

func TestWorkerLock_ChildHelper(t *testing.T) {
	if os.Getenv("MC_TEST_WORKER_LOCK_HOLD") != "1" {
		return
	}
	dir := os.Getenv("MC_TEST_LOCK_DIR")
	id := os.Getenv("MC_TEST_LOCK_ID")
	lock, err := platform.AcquireWorkerLock(dir, id)
	if err != nil {
		fmt.Fprintf(os.Stderr, "child acquire failed: %v\n", err)
		os.Exit(2)
	}
	defer lock.Close()
	fmt.Println("LOCKED")
	// Wait until parent closes stdin, then exit without calling Close explicitly if killed,
	// or exit normally to verify kernel release on process exit.
	_, _ = io.ReadAll(os.Stdin)
}

func TestAcquireWorkerLock_Linux(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")

	lock1, err := platform.AcquireWorkerLock(dir, "w-one")
	if err != nil {
		t.Fatalf("first AcquireWorkerLock(w-one): %v", err)
	}
	t.Cleanup(func() { _ = lock1.Close() })

	wantPath := filepath.Join(dir, "worker-w-one.lock")
	if lock1.Path() != wantPath {
		t.Fatalf("Path() = %q, want %q", lock1.Path(), wantPath)
	}

	info, err := os.Stat(wantPath)
	if err != nil {
		t.Fatalf("Stat(%s): %v", wantPath, err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("lock file mode = %04o, want 0600", perm)
	}

	// Same ID twice fails and names worker ID and lock file.
	if _, err := platform.AcquireWorkerLock(dir, "w-one"); err == nil {
		t.Fatal("second AcquireWorkerLock(w-one) succeeded while held, want error")
	} else if !strings.Contains(err.Error(), "w-one") || !strings.Contains(err.Error(), wantPath) {
		t.Fatalf("second AcquireWorkerLock error = %q, want worker ID and lock file path", err.Error())
	}

	// Different ID succeeds.
	lock2, err := platform.AcquireWorkerLock(dir, "w-two")
	if err != nil {
		t.Fatalf("AcquireWorkerLock(w-two): %v", err)
	}
	_ = lock2.Close()

	// Released after holder closes its descriptor.
	if err := lock1.Close(); err != nil {
		t.Fatalf("lock1.Close(): %v", err)
	}
	lock1Again, err := platform.AcquireWorkerLock(dir, "w-one")
	if err != nil {
		t.Fatalf("AcquireWorkerLock(w-one) after Close: %v", err)
	}
	_ = lock1Again.Close()
}

func TestAcquireWorkerLock_Linux_ChildProcessExit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	cmd := exec.Command(exe, "-test.run=^TestWorkerLock_ChildHelper$")
	cmd.Env = append(os.Environ(),
		"MC_TEST_WORKER_LOCK_HOLD=1",
		"MC_TEST_LOCK_DIR="+dir,
		"MC_TEST_LOCK_ID=w-child",
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start: %v", err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	})

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "LOCKED" {
		t.Fatalf("child did not signal LOCKED: line=%q err=%v", line, err)
	}

	if _, err := platform.AcquireWorkerLock(dir, "w-child"); err == nil {
		t.Fatal("AcquireWorkerLock(w-child) succeeded while child holds lock")
	}

	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("child exited with error: %v", err)
	}

	lock, err := platform.AcquireWorkerLock(dir, "w-child")
	if err != nil {
		t.Fatalf("AcquireWorkerLock(w-child) after child exit: %v", err)
	}
	_ = lock.Close()
}
