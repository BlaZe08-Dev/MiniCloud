package integration_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestBackupScript_Audit_FailureCasesLeaveNoFinalFile(t *testing.T) {
	cases := []struct {
		name      string
		dockerSh  string
		ulimitCmd string
	}{
		{
			name: "pg_dump_fails_to_start",
			dockerSh: `#!/bin/sh
case "$*" in
*psql*)
  printf 'schema_version|17\n'
  printf -- '--minicloud-counts-end--\n'
  exit 3
  ;;
*) exit 1 ;;
esac`,
		},
		{
			name: "pg_dump_dies_halfway",
			dockerSh: `#!/bin/sh
case "$*" in
*psql*)
  printf 'schema_version|17\n'
  printf -- '--minicloud-counts-end--\n'
  printf 'PGDMP_PARTIAL'
  exit 3
  ;;
*) exit 1 ;;
esac`,
		},
		{
			name: "psql_killed_after_counts",
			dockerSh: `#!/bin/sh
case "$*" in
*psql*)
  printf 'schema_version|17\n'
  exit 137
  ;;
*) exit 1 ;;
esac`,
		},
		{
			name: "target_disk_full_ulimit",
			dockerSh: `#!/bin/sh
case "$*" in
*psql*)
  printf 'schema_version|17\n'
  printf -- '--minicloud-counts-end--\n'
  dd if=/dev/zero bs=4096 count=64 2>/dev/null
  ;;
*) exit 0 ;;
esac`,
			ulimitCmd: "ulimit -f 1; ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			binDir := filepath.Join(root, "bin")
			outDir := filepath.Join(root, "backups")
			if err := os.MkdirAll(binDir, 0o700); err != nil {
				t.Fatal(err)
			}
			dockerPath := filepath.Join(binDir, "docker")
			write(t, dockerPath, tc.dockerSh)
			if err := os.Chmod(dockerPath, 0o700); err != nil {
				t.Fatal(err)
			}

			absScript, err := filepath.Abs(backupScript)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", tc.ulimitCmd+fmt.Sprintf("%q dump", absScript))
			cmd.Env = []string{
				"PATH=" + binDir + ":/usr/bin:/bin",
				"HOME=" + root,
				"MINICLOUD_BACKUP_DB=minicloud_gemini_test",
				"MINICLOUD_BACKUP_DIR=" + outDir,
			}
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("expected non-zero exit, got 0; out=%s", out)
			}
			entries, _ := os.ReadDir(outDir)
			for _, ent := range entries {
				if strings.HasPrefix(ent.Name(), "minicloud-") {
					t.Fatalf("final file left behind after %s: %s", tc.name, ent.Name())
				}
			}
		})
	}
}

func TestRestoreDrill_Audit_NoCountsStillChecksEverythingElse(t *testing.T) {
	t.Run("wrong_checksum_fails", func(t *testing.T) {
		e := newDrillEnv(t)
		os.Remove(e.dump + ".counts")
		write(t, e.dump+".sha256", strings.Repeat("0", 64)+"  "+filepath.Base(e.dump)+"\n")
		code, out := e.run([]string{"--no-counts", e.dump})
		e.assertFailedClean(code, out, "checksum mismatch")
	})

	t.Run("wrong_schema_fails", func(t *testing.T) {
		e := newDrillEnv(t)
		os.Remove(e.dump + ".counts")
		code, out := e.run([]string{"--no-counts", e.dump}, "FAKE_SCHEMA=1|1")
		e.assertFailedClean(code, out, "schema version|migrations is")
	})

	t.Run("missing_job_history_fails", func(t *testing.T) {
		e := newDrillEnv(t)
		os.Remove(e.dump + ".counts")
		dockerPath := filepath.Join(e.root, "bin", "docker")
		b, err := os.ReadFile(dockerPath)
		if err != nil {
			t.Fatal(err)
		}
		patched := strings.Replace(string(b), "*NOT\\ EXISTS*) echo 0 ;;", "*NOT\\ EXISTS*) echo 3 ;;", 1)
		write(t, dockerPath, patched)
		code, out := e.run([]string{"--no-counts", e.dump})
		e.assertFailedClean(code, out, "3 jobs have no job_events")
	})
}

func TestRestoreDrill_Audit_SIGTERMAndCtrlCAtSteps(t *testing.T) {
	t.Run("sigterm_during_ready_wait", func(t *testing.T) {
		e := newDrillEnv(t)
		cmd := exec.Command(drillScript, e.dump)
		cmd.Env = append(append([]string{}, e.env...), "FAKE_READY_EXIT=1")
		var buf strings.Builder
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(e.state, "container")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		err := cmd.Wait()
		if err == nil || cmd.ProcessState.ExitCode() != 143 {
			t.Fatalf("exit=%d err=%v out=%s", cmd.ProcessState.ExitCode(), err, buf.String())
		}
		e.assertFailedClean(cmd.ProcessState.ExitCode(), buf.String(), "terminated")
	})

	t.Run("sigterm_during_pg_restore", func(t *testing.T) {
		e := newDrillEnv(t)
		cmd := exec.Command(drillScript, e.dump)
		cmd.Env = append(append([]string{}, e.env...), "FAKE_RESTORE_SLEEP=20")
		var buf strings.Builder
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(e.state, "restoring")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		err := cmd.Wait()
		if err == nil || cmd.ProcessState.ExitCode() != 143 {
			t.Fatalf("exit=%d err=%v out=%s", cmd.ProcessState.ExitCode(), err, buf.String())
		}
		e.assertFailedClean(cmd.ProcessState.ExitCode(), buf.String(), "terminated")
	})
}
