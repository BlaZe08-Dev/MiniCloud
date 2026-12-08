package review_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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

		// Rejected cases (exit 2).
		{name: "reject_test_v_test2json", args: []string{"-test.v=test2json"}, wantCode: 2},
		{name: "reject_test_v_true", args: []string{"-test.v=true"}, wantCode: 2},
		{name: "reject_coverprofile", args: []string{"-test.coverprofile=x"}, wantCode: 2},
		{name: "reject_semicolon_rm", args: []string{";rm"}, wantCode: 2},
		{name: "reject_subshell", args: []string{"$(id)"}, wantCode: 2},
		{name: "reject_backticks", args: []string{"`id`"}, wantCode: 2},
		{name: "reject_run_semicolon", args: []string{"-test.run=a;rm"}, wantCode: 2},
		{name: "reject_run_subshell", args: []string{"-test.run=$(id)"}, wantCode: 2},
		{name: "reject_run_backticks", args: []string{"-test.run=`id`"}, wantCode: 2},
		{name: "reject_run_space", args: []string{"-test.run=a b"}, wantCode: 2},
		{name: "reject_run_newline", args: []string{"-test.run=a\nb"}, wantCode: 2},
		{name: "reject_run_empty", args: []string{"-test.run="}, wantCode: 2},
		{name: "reject_run_257_chars", args: []string{"-test.run=" + tooLong}, wantCode: 2},
		{name: "reject_count_0", args: []string{"-test.count=0"}, wantCode: 2},
		{name: "reject_count_1001", args: []string{"-test.count=1001"}, wantCode: 2},
		{name: "reject_count_leading_zero", args: []string{"-test.count=01"}, wantCode: 2},
		{name: "reject_count_negative", args: []string{"-test.count=-1"}, wantCode: 2},
		{name: "reject_count_alpha", args: []string{"-test.count=abc"}, wantCode: 2},
		{name: "reject_timeout_negative", args: []string{"-test.timeout=-5s"}, wantCode: 2},
		{name: "reject_timeout_alpha", args: []string{"-test.timeout=abc"}, wantCode: 2},
		{name: "reject_timeout_empty", args: []string{"-test.timeout="}, wantCode: 2},
		{name: "reject_timeout_zero_s", args: []string{"-test.timeout=0s"}, wantCode: 2},
		{name: "reject_timeout_zero_ns", args: []string{"-test.timeout=0.0ns"}, wantCode: 2},
		{name: "reject_timeout_sub_ns", args: []string{"-test.timeout=0.0000000001ns"}, wantCode: 2},
		{name: "reject_timeout_zero_compound", args: []string{"-test.timeout=0m0s"}, wantCode: 2},
		{name: "reject_timeout_60m1s", args: []string{"-test.timeout=60m1s"}, wantCode: 2},
		{name: "reject_timeout_61m", args: []string{"-test.timeout=61m"}, wantCode: 2},
		{name: "reject_timeout_2h", args: []string{"-test.timeout=2h"}, wantCode: 2},
		{name: "reject_timeout_huge", args: []string{"-test.timeout=99999999999h"}, wantCode: 2},
		{name: "reject_unknown_flag", args: []string{"-test.bench=."}, wantCode: 2},
		{name: "reject_short_v", args: []string{"-v"}, wantCode: 2},
		{name: "reject_double_dash", args: []string{"--"}, wantCode: 2},
		{name: "reject_positional", args: []string{"/bin/sh"}, wantCode: 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, out := runValidateArgs(t, tc.args...)
			if code != tc.wantCode {
				t.Errorf("validate_args(%v) = exit %d, want %d; output: %s", tc.args, code, tc.wantCode, out)
			}
		})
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
