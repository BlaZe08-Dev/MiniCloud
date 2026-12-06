package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestAudit_BENCHFIX2_Attack7_Names verifies resultBase for s1..s5 (unaffected by -real) and s6 (s6 vs s6-real).
func TestAudit_BENCHFIX2_Attack7_Names(t *testing.T) {
	commit := "0123456789abcdef"
	date := "20261206"
	for _, sc := range []string{"s1", "s2", "s3", "s4", "s5"} {
		want := sc + "-20261206-0123456"
		if got := resultBase(sc, date, commit, false); got != want {
			t.Errorf("resultBase(%q, real=false) = %q, want %q", sc, got, want)
		}
		if got := resultBase(sc, date, commit, true); got != want {
			t.Errorf("resultBase(%q, real=true) = %q, want %q (-real must not change %s)", sc, got, want, sc)
		}
	}
	if got := resultBase("s6", date, commit, false); got != "s6-20261206-0123456" {
		t.Errorf("resultBase(s6, real=false) = %q", got)
	}
	if got := resultBase("s6", date, commit, true); got != "s6-real-20261206-0123456" {
		t.Errorf("resultBase(s6, real=true) = %q", got)
	}
}

// TestAudit_BENCHFIX2_Attack8_CheckOutDirRelativeAndDotDot checks relative and .. paths into docs/benchmarks.
func TestAudit_BENCHFIX2_Attack8_CheckOutDirRelativeAndDotDot(t *testing.T) {
	// From cmd/mcbench, ../../docs/benchmarks is the real docs/benchmarks directory.
	for _, p := range []string{
		"../../docs/benchmarks",
		"../../docs/benchmarks/.",
		"../../docs/../docs/benchmarks",
		"../../docs/benchmarks/nonexistent-sub",
	} {
		if err := CheckOutDir(p, "dry run"); err == nil {
			t.Errorf("CheckOutDir(%q, dry run) = nil, want refusal", p)
		}
		if err := CheckOutDir(p, "real run"); err != nil {
			t.Errorf("CheckOutDir(%q, real run) = %v, want nil", p, err)
		}
	}
}

// TestAudit_BENCHFIX2_Attack6_DanglingSymlinkRefused verifies checkResultFree and run refuse a dangling symlink.
func TestAudit_BENCHFIX2_Attack6_DanglingSymlinkRefused(t *testing.T) {
	commit := cmdOut("git", "rev-parse", "HEAD")
	base := resultBase("s1", time.Now().UTC().Format("20060102"), commit, false)

	for _, ext := range []string{".json", ".md"} {
		out := t.TempDir()
		linkPath := filepath.Join(out, base+ext)
		if err := os.Symlink(filepath.Join(out, "does-not-exist"), linkPath); err != nil {
			t.Skipf("symlink not supported: %v", err)
		}
		if err := checkResultFree(out, base); err == nil || !strings.Contains(err.Error(), linkPath) {
			t.Fatalf("checkResultFree(%s) = %v, want refusal naming %s", ext, err, linkPath)
		}
		f := &fakeCluster{err: os.ErrInvalid}
		f.install(t)
		err := runWithin(t, runArgs("http://127.0.0.1:1", out, "-scenario", "s1"))
		if err == nil || !strings.Contains(err.Error(), linkPath) {
			t.Fatalf("run(%s dangling symlink) = %v, want refusal naming %s", ext, err, linkPath)
		}
		if f.called.Load() {
			t.Errorf("run(%s): cluster started despite dangling symlink", ext)
		}
	}
}

// TestAudit_BENCHFIX2_Attack10_SignalRightAfterStartup verifies ctx.Err() after startClusterFn returns.
func TestAudit_BENCHFIX2_Attack10_SignalRightAfterStartup(t *testing.T) {
	tmp, out := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)

	var stopped atomic.Bool
	orig := startClusterFn
	t.Cleanup(func() { startClusterFn = orig })
	startClusterFn = func(_ context.Context, _, _, _, _ string, _, _ int, _ string, _ []string, _ time.Duration, _ []string) (func(), <-chan struct{}, error) {
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		// Give signal.NotifyContext a moment to observe SIGINT before returning.
		time.Sleep(50 * time.Millisecond)
		return func() { stopped.Store(true) }, make(chan struct{}), nil
	}

	err := runWithin(t, runArgs("http://127.0.0.1:1", out, "-scenario", "s6", "-real", "-nodes", "1", "-node-interval", "2s"))
	if err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("err = %v, want interrupted", err)
	}
	if !stopped.Load() {
		t.Error("stop() was not called when signal arrived right after startup")
	}
	assertEmptyDir(t, tmp, "temporary directories")
	assertEmptyDir(t, out, "result")
}
