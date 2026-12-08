package review_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func wrapperScriptPath(t *testing.T) string {
	t.Helper()
	p := filepath.Join("..", "..", "scripts", "mcworker", "mc-test-as-mcworker")
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatalf("abs path: %v", err)
	}
	return abs
}

// runValidateArgs sources the wrapper script (guarded by BASH_SOURCE[0] == $0 so main does not
// run and no identity stub is needed) and invokes validate_args with the provided arguments.
func runValidateArgs(t *testing.T, args ...string) (int, string) {
	t.Helper()
	script := wrapperScriptPath(t)
	bashArgs := append([]string{
		"-c",
		`source "$1" && shift && validate_args "$@"`,
		"mcworker_wrapper_test",
		script,
	}, args...)
	cmd := exec.Command("bash", bashArgs...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		return exitErr.ExitCode(), string(out)
	}
	t.Fatalf("exec bash: %v", err)
	return -1, ""
}

func TestMcworkerWrapper_ValidateArgs(t *testing.T) {
	longValid := strings.Repeat("a", 256)
	tooLong := strings.Repeat("a", 257)

	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantErr  string
	}{
		{name: "no_args", args: nil, wantCode: 0},
		{name: "test_v", args: []string{"-test.v"}, wantCode: 0},
		{name: "test_failfast", args: []string{"-test.failfast"}, wantCode: 0},
		{name: "test_run_simple", args: []string{"-test.run=TestDocker_Escape"}, wantCode: 0},
		{name: "test_run_all_allowed_chars", args: []string{"-test.run=^Test(A|B)/sub_1.2*+?-$"}, wantCode: 0},
		{name: "test_run_max_256", args: []string{"-test.run=" + longValid}, wantCode: 0},
		{name: "test_count_min", args: []string{"-test.count=1"}, wantCode: 0},
		{name: "test_count_max", args: []string{"-test.count=1000"}, wantCode: 0},
		{name: "test_timeout_s", args: []string{"-test.timeout=30s"}, wantCode: 0},
		{name: "test_timeout_compound", args: []string{"-test.timeout=30m500ms"}, wantCode: 0},
		{name: "test_timeout_decimal", args: []string{"-test.timeout=1.5s"}, wantCode: 0},
		{name: "test_timeout_60m", args: []string{"-test.timeout=60m"}, wantCode: 0},
		{name: "test_timeout_1h", args: []string{"-test.timeout=1h"}, wantCode: 0},
		{
			name:     "all_allowed_combined",
			args:     []string{"-test.v", "-test.failfast", "-test.count=5", "-test.timeout=2m", "-test.run=TestContainer"},
			wantCode: 0,
		},

		// Rejected cases (exit 2) — every case asserts its specific error message.
		{name: "reject_test_v_test2json", args: []string{"-test.v=test2json"}, wantCode: 2, wantErr: "error: disallowed argument: -test.v=test2json"},
		{name: "reject_test_v_true", args: []string{"-test.v=true"}, wantCode: 2, wantErr: "error: disallowed argument: -test.v=true"},
		{name: "reject_coverprofile", args: []string{"-test.coverprofile=x"}, wantCode: 2, wantErr: "error: disallowed argument: -test.coverprofile=x"},
		{name: "reject_semicolon_rm", args: []string{";rm"}, wantCode: 2, wantErr: "error: disallowed argument: ;rm"},
		{name: "reject_subshell", args: []string{"$(id)"}, wantCode: 2, wantErr: "error: disallowed argument: $(id)"},
		{name: "reject_backticks", args: []string{"`id`"}, wantCode: 2, wantErr: "error: disallowed argument: `id`"},
		{name: "reject_run_semicolon", args: []string{"-test.run=a;rm"}, wantCode: 2, wantErr: "error: -test.run regex contains disallowed characters"},
		{name: "reject_run_subshell", args: []string{"-test.run=$(id)"}, wantCode: 2, wantErr: "error: -test.run regex contains disallowed characters"},
		{name: "reject_run_backticks", args: []string{"-test.run=`id`"}, wantCode: 2, wantErr: "error: -test.run regex contains disallowed characters"},
		{name: "reject_run_space", args: []string{"-test.run=a b"}, wantCode: 2, wantErr: "error: -test.run regex contains disallowed characters"},
		{name: "reject_run_newline", args: []string{"-test.run=a\nb"}, wantCode: 2, wantErr: "error: -test.run regex contains disallowed characters"},
		{name: "reject_run_backslash", args: []string{`-test.run=a\b`}, wantCode: 2, wantErr: "error: -test.run regex contains disallowed characters"},
		{name: "reject_run_bracket", args: []string{"-test.run=a[b]"}, wantCode: 2, wantErr: "error: -test.run regex contains disallowed characters"},
		{name: "reject_run_brace", args: []string{"-test.run=a{2}"}, wantCode: 2, wantErr: "error: -test.run regex contains disallowed characters"},
		{name: "reject_run_empty", args: []string{"-test.run="}, wantCode: 2, wantErr: "error: -test.run= requires a non-empty regex"},
		{name: "reject_run_257_chars", args: []string{"-test.run=" + tooLong}, wantCode: 2, wantErr: "error: -test.run regex exceeds 256 characters"},
		{name: "reject_count_0", args: []string{"-test.count=0"}, wantCode: 2, wantErr: "error: -test.count must be an integer between 1 and 1000"},
		{name: "reject_count_1001", args: []string{"-test.count=1001"}, wantCode: 2, wantErr: "error: -test.count must be between 1 and 1000"},
		{name: "reject_count_leading_zero", args: []string{"-test.count=01"}, wantCode: 2, wantErr: "error: -test.count must be an integer between 1 and 1000"},
		{name: "reject_count_negative", args: []string{"-test.count=-1"}, wantCode: 2, wantErr: "error: -test.count must be an integer between 1 and 1000"},
		{name: "reject_count_alpha", args: []string{"-test.count=abc"}, wantCode: 2, wantErr: "error: -test.count must be an integer between 1 and 1000"},
		{name: "reject_timeout_negative", args: []string{"-test.timeout=-5s"}, wantCode: 2, wantErr: "error: -test.timeout must be a positive Go duration"},
		{name: "reject_timeout_alpha", args: []string{"-test.timeout=abc"}, wantCode: 2, wantErr: "error: -test.timeout must be a positive Go duration"},
		{name: "reject_timeout_empty", args: []string{"-test.timeout="}, wantCode: 2, wantErr: "error: -test.timeout must be a positive Go duration"},
		{name: "reject_timeout_zero_s", args: []string{"-test.timeout=0s"}, wantCode: 2, wantErr: "error: -test.timeout must be greater than 0"},
		{name: "reject_timeout_zero_ns", args: []string{"-test.timeout=0.0ns"}, wantCode: 2, wantErr: "error: -test.timeout must be greater than 0"},
		{name: "reject_timeout_sub_ns", args: []string{"-test.timeout=0.0000000001ns"}, wantCode: 2, wantErr: "error: -test.timeout must be greater than 0"},
		{name: "reject_timeout_zero_compound", args: []string{"-test.timeout=0m0s"}, wantCode: 2, wantErr: "error: -test.timeout must be greater than 0"},
		{name: "reject_timeout_60m1s", args: []string{"-test.timeout=60m1s"}, wantCode: 2, wantErr: "error: -test.timeout must not exceed 60m"},
		{name: "reject_timeout_61m", args: []string{"-test.timeout=61m"}, wantCode: 2, wantErr: "error: -test.timeout must not exceed 60m"},
		{name: "reject_timeout_2h", args: []string{"-test.timeout=2h"}, wantCode: 2, wantErr: "error: -test.timeout must not exceed 60m"},
		{name: "reject_timeout_huge", args: []string{"-test.timeout=99999999999h"}, wantCode: 2, wantErr: "error: -test.timeout must not exceed 60m"},
		{name: "reject_unknown_flag", args: []string{"-test.bench=."}, wantCode: 2, wantErr: "error: disallowed argument: -test.bench=."},
		{name: "reject_short_v", args: []string{"-v"}, wantCode: 2, wantErr: "error: disallowed argument: -v"},
		{name: "reject_double_dash", args: []string{"--"}, wantCode: 2, wantErr: "error: disallowed argument: --"},
		{name: "reject_positional", args: []string{"/bin/sh"}, wantCode: 2, wantErr: "error: disallowed argument: /bin/sh"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, out := runValidateArgs(t, tc.args...)
			if code != tc.wantCode {
				t.Errorf("validate_args(%v) = exit %d, want %d; output: %s", tc.args, code, tc.wantCode, out)
			}
			if tc.wantErr != "" {
				if !strings.Contains(out, tc.wantErr) {
					t.Errorf("validate_args(%v) output = %q, want substring %q", tc.args, out, tc.wantErr)
				}
			} else if out != "" {
				t.Errorf("validate_args(%v) unexpected output: %q", tc.args, out)
			}
		})
	}
}

func TestMcworkerWrapper_BashSyntax(t *testing.T) {
	cmd := exec.Command("bash", "-n", wrapperScriptPath(t))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bash -n failed: %v\n%s", err, out)
	}
}

func TestMcworkerWrapper_SourceHardening(t *testing.T) {
	data, err := os.ReadFile(wrapperScriptPath(t))
	if err != nil {
		t.Fatalf("read wrapper script: %v", err)
	}
	src := string(data)

	required := []struct {
		desc   string
		substr string
	}{
		{"shebang", "#!/bin/bash -p"},
		{"strict mode", "set -euo pipefail"},
		{"umask", "umask 077"},
		{"pinned PATH", `PATH="/usr/bin:/bin"`},
		{"pinned LC_ALL", `LC_ALL="C"`},
		{"identity check command", "id -un"},
		{"target user", `TARGET_USER="mcworker"`},
		{"256 MiB size cap", "MAX_BIN_BYTES=268435456"},
		{"private temp dir", "mktemp -d"},
		{"temp dir permissions", "chmod 700"},
		{"cleanup trap", "trap "},
		{"pdeathsig", "setpriv --pdeathsig KILL"},
		{"clean environment", "env -i"},
		{"source guard", `BASH_SOURCE[0]`},
	}
	for _, r := range required {
		if !strings.Contains(src, r.substr) {
			t.Errorf("wrapper script missing %s (%q)", r.desc, r.substr)
		}
	}

	forbidden := []string{
		"MC_WRAPPER_TEST_SELF",
		"eval ",
	}
	for _, f := range forbidden {
		if strings.Contains(src, f) {
			t.Errorf("wrapper script must not contain %q", f)
		}
	}
}

func TestMcworkerWrapper_RefusesNonMcworker(t *testing.T) {
	idOut, err := exec.Command("id", "-un").Output()
	if err != nil {
		t.Fatalf("id -un: %v", err)
	}
	if strings.TrimSpace(string(idOut)) == "mcworker" {
		t.Skip("running as mcworker; non-mcworker refusal check skipped")
	}

	cmd := exec.Command("bash", wrapperScriptPath(t), "-test.v")
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit when running as non-mcworker, got 0; output: %s", out)
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected ExitError, got %T: %v", err, err)
	}
	if exitErr.ExitCode() != 1 {
		t.Errorf("exit code = %d, want 1; output: %s", exitErr.ExitCode(), out)
	}
	if !strings.Contains(string(out), "must run as mcworker") {
		t.Errorf("expected refusal message in output, got: %s", out)
	}
}

// TestMcworkerWrapper_SignalsAndDefaultTimeout runs a temporary copy of the wrapper script as the
// current user (only TARGET_USER and mc_home are rewritten in the t.TempDir() copy; the installed
// root-owned script has no test-only override hook and cannot use this path) to verify:
//  1. SIGTERM, SIGINT, and SIGHUP kill the background test binary promptly, clean up the temp dir,
//     and return 143, 130, and 129 respectively.
//  2. When no -test.timeout= flag is given, -test.timeout=15m is appended and env -i strips caller
//     variables.
func TestMcworkerWrapper_SignalsAndDefaultTimeout(t *testing.T) {
	idOut, err := exec.Command("id", "-un").Output()
	if err != nil {
		t.Fatalf("id -un: %v", err)
	}
	currentUser := strings.TrimSpace(string(idOut))

	tmp := t.TempDir()
	mcHome := filepath.Join(tmp, "home")
	if err := os.Mkdir(mcHome, 0o700); err != nil {
		t.Fatalf("mkdir mcHome: %v", err)
	}

	rawScript, err := os.ReadFile(wrapperScriptPath(t))
	if err != nil {
		t.Fatalf("read wrapper script: %v", err)
	}
	scriptSrc := string(rawScript)
	const origTarget = `readonly TARGET_USER="mcworker"`
	const origHome = `mc_home="$(getent passwd "${TARGET_USER}" | cut -d: -f6)"`
	if !strings.Contains(scriptSrc, origTarget) || !strings.Contains(scriptSrc, origHome) {
		t.Fatalf("wrapper script missing expected TARGET_USER or mc_home lines")
	}
	scriptSrc = strings.Replace(scriptSrc, origTarget, fmt.Sprintf(`readonly TARGET_USER=%q`, currentUser), 1)
	scriptSrc = strings.Replace(scriptSrc, origHome, fmt.Sprintf(`mc_home=%q`, mcHome), 1)

	testScript := filepath.Join(tmp, "mc-test-as-self")
	if err := os.WriteFile(testScript, []byte(scriptSrc), 0o700); err != nil {
		t.Fatalf("write test script: %v", err)
	}

	probeDir := filepath.Join(tmp, "probe")
	if err := os.Mkdir(probeDir, 0o755); err != nil {
		t.Fatalf("mkdir probeDir: %v", err)
	}
	pidFile := filepath.Join(tmp, "child.pid")
	doneFile := filepath.Join(tmp, "child.done")
	envFile := filepath.Join(tmp, "env.txt")

	goMod := "module mcwrapperprobe\ngo 1.27\n"
	if err := os.WriteFile(filepath.Join(probeDir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	probeSrc := fmt.Sprintf(`package probe_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSleep(t *testing.T) {
	if err := os.WriteFile(%q, []byte(fmt.Sprintf("%%d\n", os.Getpid())), 0o644); err != nil {
		t.Fatalf("write pid: %%v", err)
	}
	time.Sleep(10 * time.Second)
	_ = os.WriteFile(%q, []byte("done\n"), 0o644)
}

func TestEnv(t *testing.T) {
	data := "ARGS=" + strings.Join(os.Args, " ") + "\n" + strings.Join(os.Environ(), "\n") + "\n"
	if err := os.WriteFile(%q, []byte(data), 0o644); err != nil {
		t.Fatalf("write env: %%v", err)
	}
}
`, pidFile, doneFile, envFile)
	if err := os.WriteFile(filepath.Join(probeDir, "probe_test.go"), []byte(probeSrc), 0o644); err != nil {
		t.Fatalf("write probe_test.go: %v", err)
	}

	probeBin := filepath.Join(tmp, "probe.test")
	buildCmd := exec.Command("go", "test", "-c", "-o", probeBin, ".")
	buildCmd.Dir = probeDir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go test -c: %v\n%s", err, out)
	}
	binBytes, err := os.ReadFile(probeBin)
	if err != nil {
		t.Fatalf("read probeBin: %v", err)
	}

	t.Run("DefaultTimeoutAndCleanEnv", func(t *testing.T) {
		_ = os.Remove(envFile)
		cmd := exec.Command("bash", testScript, "-test.run=^TestEnv$")
		cmd.Stdin = bytes.NewReader(binBytes)
		cmd.Env = append(os.Environ(), "MC_LEAK_MARKER=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("wrapper failed: %v\n%s", err, out)
		}
		envData, err := os.ReadFile(envFile)
		if err != nil {
			t.Fatalf("read envFile: %v", err)
		}
		envStr := string(envData)
		if !strings.Contains(envStr, "-test.timeout=15m") {
			t.Errorf("expected default -test.timeout=15m in args, got:\n%s", envStr)
		}
		if strings.Contains(envStr, "MC_LEAK_MARKER") {
			t.Errorf("caller env leaked into child:\n%s", envStr)
		}
		leftover, _ := filepath.Glob(filepath.Join(mcHome, "mc-test.*"))
		if len(leftover) != 0 {
			t.Errorf("leaked temp dirs: %v", leftover)
		}
	})

	sigCases := []struct {
		name     string
		sig      syscall.Signal
		wantCode int
	}{
		{name: "SIGTERM", sig: syscall.SIGTERM, wantCode: 143},
		{name: "SIGINT", sig: syscall.SIGINT, wantCode: 130},
		{name: "SIGHUP", sig: syscall.SIGHUP, wantCode: 129},
	}

	for _, sc := range sigCases {
		t.Run(sc.name, func(t *testing.T) {
			_ = os.Remove(pidFile)
			_ = os.Remove(doneFile)

			var cmd *exec.Cmd
			if sc.sig == syscall.SIGHUP {
				// Non-interactive shells cannot trap SIGHUP if the parent runner ignored it (SIG_IGN);
				// reset SIGHUP to SIG_DFL before execing bash so the test exercises the trap.
				cmd = exec.Command("python3", "-c",
					`import os, signal, sys; signal.signal(signal.SIGHUP, signal.SIG_DFL); os.execvp(sys.argv[1], sys.argv[1:])`,
					"bash", testScript, "-test.run=^TestSleep$")
			} else {
				cmd = exec.Command("bash", testScript, "-test.run=^TestSleep$")
			}
			cmd.Stdin = bytes.NewReader(binBytes)
			var outBuf bytes.Buffer
			cmd.Stdout = &outBuf
			cmd.Stderr = &outBuf
			if err := cmd.Start(); err != nil {
				t.Fatalf("start wrapper: %v", err)
			}

			var childPID int
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if data, err := os.ReadFile(pidFile); err == nil {
					if pid, convErr := strconv.Atoi(strings.TrimSpace(string(data))); convErr == nil && pid > 0 {
						childPID = pid
						break
					}
				}
				time.Sleep(10 * time.Millisecond)
			}
			if childPID == 0 {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				t.Fatalf("child pid file not written in time; output: %s", outBuf.String())
			}

			startSig := time.Now()
			if err := cmd.Process.Signal(sc.sig); err != nil {
				t.Fatalf("send %v: %v", sc.sig, err)
			}

			waitCh := make(chan error, 1)
			go func() { waitCh <- cmd.Wait() }()

			var waitErr error
			select {
			case waitErr = <-waitCh:
			case <-time.After(3 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatalf("wrapper did not exit within 3s after %v", sc.sig)
			}
			elapsed := time.Since(startSig)

			exitErr, ok := waitErr.(*exec.ExitError)
			if !ok {
				t.Fatalf("expected ExitError for %v, got %T (%v); output: %s", sc.sig, waitErr, waitErr, outBuf.String())
			}
			if exitErr.ExitCode() != sc.wantCode {
				t.Errorf("exit code = %d, want %d (elapsed %v); output: %s", exitErr.ExitCode(), sc.wantCode, elapsed, outBuf.String())
			}
			if _, err := os.Stat(doneFile); err == nil {
				t.Errorf("child completed sleep despite %v", sc.sig)
			}

			// Verify child process is dead.
			childDead := false
			for i := 0; i < 50; i++ {
				if err := syscall.Kill(childPID, 0); err == syscall.ESRCH {
					childDead = true
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if !childDead {
				_ = syscall.Kill(childPID, syscall.SIGKILL)
				t.Errorf("child PID %d still alive after wrapper exited on %v", childPID, sc.sig)
			}

			leftover, _ := filepath.Glob(filepath.Join(mcHome, "mc-test.*"))
			if len(leftover) != 0 {
				t.Errorf("leaked temp dirs after %v: %v", sc.sig, leftover)
			}
		})
	}
}
