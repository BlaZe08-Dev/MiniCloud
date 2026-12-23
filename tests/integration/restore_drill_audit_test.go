package integration_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/jackc/pgx/v5"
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

func TestRestoreDrill_Audit_CountsOrderUnderParallelPlan(t *testing.T) {
	rawURL := os.Getenv("MINICLOUD_TEST_DATABASE_URL")
	if rawURL == "" {
		t.Skip("skipping database test: MINICLOUD_TEST_DATABASE_URL is unset")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	db := strings.TrimPrefix(u.Path, "/")
	if !strings.HasSuffix(db, "_test") || db == "minicloud_test" {
		t.Skipf("refusing non-agent test database %q", db)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())

	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_class c JOIN pg_namespace s ON s.oid = c.relnamespace WHERE s.nspname = 'public'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("public schema of %s holds %d relations; refusing to touch it", db, n)
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		c, err := pgx.Connect(cctx, rawURL)
		if err != nil {
			t.Errorf("cleanup connect: %v", err)
			return
		}
		defer c.Close(cctx)
		if _, err := c.Exec(cctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public; ALTER SCHEMA public OWNER TO pg_database_owner; GRANT USAGE ON SCHEMA public TO PUBLIC`); err != nil {
			t.Errorf("cleanup: public schema of %s left migrated: %v", db, err)
		}
	})

	if _, err := conn.Exec(ctx, "SET search_path TO public"); err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.NewMigrator().Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO jobs (id, task_type, payload, state) SELECT 'v3-5b-par-' || g, 'echo', '\x7b7d', 'QUEUED' FROM generate_series(1, 60000) g`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `ANALYZE jobs`); err != nil {
		t.Fatal(err)
	}

	sqlBytes, err := os.ReadFile("../../scripts/backup-counts.sql")
	if err != nil {
		t.Fatal(err)
	}
	sqlText := strings.TrimSpace(string(sqlBytes))

	if _, err := conn.Exec(ctx, `SET parallel_setup_cost = 0; SET parallel_tuple_cost = 0; SET min_parallel_table_scan_size = 0; SET max_parallel_workers_per_gather = 2`); err != nil {
		t.Fatal(err)
	}

	// Verify PostgreSQL actually uses a parallel plan on this session.
	rows, err := conn.Query(ctx, "EXPLAIN "+sqlText)
	if err != nil {
		t.Fatal(err)
	}
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line)
		plan.WriteByte('\n')
	}
	rows.Close()
	if !strings.Contains(plan.String(), "Parallel") && !strings.Contains(plan.String(), "Gather") {
		t.Fatalf("expected parallel plan, got:\n%s", plan.String())
	}

	var got []string
	rows, err = conn.Query(ctx, sqlText)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		got = append(got, line)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	want := slices.Clone(got)
	slices.Sort(want) // Go string < is bytewise (C locale) order.
	if !slices.Equal(got, want) {
		t.Fatalf("backup-counts.sql not in C-sorted order:\ngot:  %v\nwant: %v", got, want)
	}
	if len(got) == 0 || !strings.HasPrefix(got[0], "api_clients|") || !strings.HasPrefix(got[len(got)-1], "schema_version|") {
		t.Fatalf("unexpected C-sorted boundaries: %v", got)
	}
}

func TestRestoreDrill_Audit_OldUnsortedCountsFileAccepted(t *testing.T) {
	t.Run("unsorted_matching_counts_passes", func(t *testing.T) {
		e := newDrillEnv(t)
		raw, err := os.ReadFile(e.dump + ".counts")
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		// Reverse the lines to simulate an old, differently ordered .counts file.
		slices.Reverse(lines)
		write(t, e.dump+".counts", strings.Join(lines, "\n")+"\n")

		code, out := e.run([]string{e.dump})
		if code != 0 || !strings.Contains(out, "PASS restore drill:") {
			t.Fatalf("expected PASS with unsorted .counts, got exit %d:\n%s", code, out)
		}
	})

	t.Run("unsorted_mismatched_counts_fails", func(t *testing.T) {
		e := newDrillEnv(t)
		raw, err := os.ReadFile(e.dump + ".counts")
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		slices.Reverse(lines)
		shuffled := strings.Replace(strings.Join(lines, "\n")+"\n", "jobs|2\n", "jobs|99\n", 1)
		write(t, e.dump+".counts", shuffled)

		code, out := e.run([]string{e.dump})
		e.assertFailedClean(code, out, "row counts differ")
	})
}

func newCrossFSMoverEnv(t *testing.T) *moverEnv {
	t.Helper()
	m := newMoverEnv(t)
	if shmDir, err := os.MkdirTemp("/dev/shm", "mc-mover-in-*"); err == nil {
		t.Cleanup(func() { _ = os.RemoveAll(shmDir) })
		m.incoming = shmDir
	}
	return m
}

func TestBackupMover_Audit_CrossFSCrashAndRepair(t *testing.T) {
	t.Run("normal_cross_fs_move_leaves_no_temp_and_0600", func(t *testing.T) {
		m := newCrossFSMoverEnv(t)
		name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
		writeMoverPair(t, m.incoming, name, "cross-fs-good-dump")

		code, out := m.run()
		if code != 0 || !strings.Contains(out, "archived: "+name) {
			t.Fatalf("exit %d %q, want 0 and archived", code, out)
		}
		fi, err := os.Stat(filepath.Join(m.archive, name))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("archive dump stat err=%v mode=%v, want 0600", err, fi.Mode().Perm())
		}
		got, _ := os.ReadFile(filepath.Join(m.archive, name))
		if string(got) != "cross-fs-good-dump" {
			t.Fatalf("archive dump = %q, want cross-fs-good-dump", got)
		}
		if _, err := os.Stat(filepath.Join(m.incoming, name)); !os.IsNotExist(err) {
			t.Fatalf("incoming dump still exists")
		}
		matches, _ := filepath.Glob(filepath.Join(m.archive, ".tmp-move.*"))
		if len(matches) != 0 {
			t.Fatalf("temp files left behind: %v", matches)
		}
	})

	t.Run("stale_temp_file_removed_on_next_run", func(t *testing.T) {
		m := newCrossFSMoverEnv(t)
		stale := filepath.Join(m.archive, ".tmp-move.stale99")
		if err := os.WriteFile(stale, []byte("half-written"), 0o600); err != nil {
			t.Fatal(err)
		}
		name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
		writeMoverPair(t, m.incoming, name, "fresh-dump")

		code, out := m.run()
		if code != 0 || !strings.Contains(out, "removed stale temp file: .tmp-move.stale99") || !strings.Contains(out, "archived: "+name) {
			t.Fatalf("exit %d %q, want 0 + stale temp removed + archived", code, out)
		}
		if _, err := os.Stat(stale); !os.IsNotExist(err) {
			t.Fatalf("stale temp file still present")
		}
	})

	t.Run("half_written_archive_repaired_without_second_send", func(t *testing.T) {
		m := newCrossFSMoverEnv(t)
		name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
		goodBody := "complete-good-dump-body"
		sum := moverSha([]byte(goodBody))
		// Half-written dump in archive next to the good .sha256; good dump still in incoming.
		if err := os.WriteFile(filepath.Join(m.archive, name), []byte("complete-"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(m.archive, name+".sha256"), []byte(sum+"  "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(m.incoming, name), []byte(goodBody), 0o640); err != nil {
			t.Fatal(err)
		}

		code, out := m.run()
		if code != 0 || !strings.Contains(out, "alert: archived "+name+" does not match its .sha256 (quarantined)") || !strings.Contains(out, "repaired: moved "+name+" to archive") {
			t.Fatalf("exit %d %q, want 0 + alert + repaired", code, out)
		}
		got, err := os.ReadFile(filepath.Join(m.archive, name))
		if err != nil || string(got) != goodBody {
			t.Fatalf("archive dump = %q (err %v), want %q", got, err, goodBody)
		}
		qBytes, err := os.ReadFile(filepath.Join(m.quarantine, name))
		if err != nil || string(qBytes) != "complete-" {
			t.Fatalf("quarantine dump = %q (err %v), want half-written 'complete-'", qBytes, err)
		}
		if _, err := os.Stat(filepath.Join(m.incoming, name)); !os.IsNotExist(err) {
			t.Fatalf("incoming dump still present after repair")
		}
	})

	t.Run("half_written_archive_repaired_with_second_send", func(t *testing.T) {
		m := newCrossFSMoverEnv(t)
		name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
		goodBody := "complete-good-dump-body-v2"
		sum := moverSha([]byte(goodBody))
		if err := os.WriteFile(filepath.Join(m.archive, name), []byte("half-"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(m.archive, name+".sha256"), []byte(sum+"  "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		writeMoverPair(t, m.incoming, name, goodBody)

		code, out := m.run()
		if code != 0 || !strings.Contains(out, "alert: archived "+name+" does not match its .sha256 (quarantined)") || !strings.Contains(out, "archived: "+name) {
			t.Fatalf("exit %d %q, want 0 + alert + archived", code, out)
		}
		got, err := os.ReadFile(filepath.Join(m.archive, name))
		if err != nil || string(got) != goodBody {
			t.Fatalf("archive dump = %q (err %v), want %q", got, err, goodBody)
		}
		qBytes, err := os.ReadFile(filepath.Join(m.quarantine, name))
		if err != nil || string(qBytes) != "half-" {
			t.Fatalf("quarantine dump = %q (err %v), want half-written 'half-'", qBytes, err)
		}
		if _, err := os.Stat(filepath.Join(m.incoming, name)); !os.IsNotExist(err) {
			t.Fatalf("incoming dump still present")
		}
	})

	t.Run("valid_archive_dump_never_replaced", func(t *testing.T) {
		m := newCrossFSMoverEnv(t)
		name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
		writeMoverPair(t, m.archive, name, "valid-archive-body")

		// Orphan dump in incoming with different contents must NOT replace valid archive.
		if err := os.WriteFile(filepath.Join(m.incoming, name), []byte("different-body"), 0o640); err != nil {
			t.Fatal(err)
		}
		code, out := m.run()
		if code != 0 {
			t.Fatalf("orphan check exit %d %q, want 0", code, out)
		}
		got, _ := os.ReadFile(filepath.Join(m.archive, name))
		if string(got) != "valid-archive-body" {
			t.Fatalf("valid archive was replaced: %q", got)
		}

		// Re-sending a different pair must refuse and quarantine incoming without touching archive.
		writeMoverPair(t, m.incoming, name, "attacker-body")
		code, out = m.run()
		if code == 0 || !strings.Contains(out, "duplicate name refused: "+name) {
			t.Fatalf("pair check exit %d %q, want non-zero + duplicate refused", code, out)
		}
		got, _ = os.ReadFile(filepath.Join(m.archive, name))
		if string(got) != "valid-archive-body" {
			t.Fatalf("valid archive was replaced by pair: %q", got)
		}
	})
}

func fileInode(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("unexpected Stat_t type %T", fi.Sys())
	}
	return st.Ino
}

func TestBackupMover_Audit_SameFSRealCopyAndOpenFD(t *testing.T) {
	t.Run("archive_different_inode_0600_and_open_fd_cannot_modify", func(t *testing.T) {
		m := newMoverEnv(t) // incoming and archive on the same filesystem
		name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
		body := "immutable-archived-body"
		writeMoverPair(t, m.incoming, name, body)

		inDump := filepath.Join(m.incoming, name)
		inSha := filepath.Join(m.incoming, name+".sha256")
		inDumpIno := fileInode(t, inDump)
		inShaIno := fileInode(t, inSha)

		// Keep the incoming dump open for writing during and after the move.
		f, err := os.OpenFile(inDump, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()

		code, out := m.run()
		if code != 0 || !strings.Contains(out, "archived: "+name) {
			t.Fatalf("exit %d %q, want 0 and archived", code, out)
		}

		arcDump := filepath.Join(m.archive, name)
		arcSha := filepath.Join(m.archive, name+".sha256")
		if gotIno := fileInode(t, arcDump); gotIno == inDumpIno {
			t.Fatalf("archive dump shares inode %d with incoming (mv instead of real copy)", gotIno)
		}
		if gotIno := fileInode(t, arcSha); gotIno == inShaIno {
			t.Fatalf("archive .sha256 shares inode %d with incoming (mv instead of real copy)", gotIno)
		}
		for _, p := range []string{arcDump, arcSha} {
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if fi.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode %v, want 0600", p, fi.Mode().Perm())
			}
			if st := fi.Sys().(*syscall.Stat_t); int(st.Uid) != os.Getuid() {
				t.Fatalf("%s uid %d, want %d", p, st.Uid, os.Getuid())
			}
		}

		// Writing to the still-open incoming FD must not modify the archived copy.
		if _, err := f.WriteString("TAMPERED"); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()

		got, err := os.ReadFile(arcDump)
		if err != nil || string(got) != body {
			t.Fatalf("archive dump modified via open FD! got %q (err %v), want %q", got, err, body)
		}
	})

	t.Run("quarantine_different_inode_0600_and_open_fd_cannot_modify", func(t *testing.T) {
		m := newMoverEnv(t)
		name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
		inDump := filepath.Join(m.incoming, name)
		if err := os.WriteFile(inDump, []byte("bad-body"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(inDump+".sha256", []byte(strings.Repeat("0", 64)+"  "+name+"\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		inIno := fileInode(t, inDump)

		f, err := os.OpenFile(inDump, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()

		code, out := m.run()
		if code == 0 || !strings.Contains(out, "quarantined: "+name) {
			t.Fatalf("exit %d %q, want non-zero + quarantined", code, out)
		}
		qDump := filepath.Join(m.quarantine, name)
		if gotIno := fileInode(t, qDump); gotIno == inIno {
			t.Fatalf("quarantine dump shares inode %d with incoming", gotIno)
		}
		fi, err := os.Stat(qDump)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("quarantine dump stat err=%v mode=%v, want 0600", err, fi.Mode().Perm())
		}
		if _, err := f.WriteString("TAMPERED"); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		got, _ := os.ReadFile(qDump)
		if string(got) != "bad-body" {
			t.Fatalf("quarantine dump modified via open FD: %q", got)
		}
	})
}

func TestBackupMover_Audit_FailedChmodOrTouchFails(t *testing.T) {
	for _, tool := range []string{"chmod", "touch"} {
		t.Run("failed_"+tool, func(t *testing.T) {
			m := newMoverEnv(t)
			name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
			writeMoverPair(t, m.incoming, name, "meta-fail-body")

			binDir := t.TempDir()
			realBin, err := exec.LookPath(tool)
			if err != nil {
				t.Fatal(err)
			}
			wrap := "#!/usr/bin/env bash\n" +
				"for a in \"$@\"; do\n" +
				"  case \"$a\" in\n" +
				"    *" + filepath.Join(m.archive, name) + "*) exit 1 ;;\n" +
				"  esac\n" +
				"done\n" +
				"exec " + realBin + " \"$@\"\n"
			if err := os.WriteFile(filepath.Join(binDir, tool), []byte(wrap), 0o755); err != nil {
				t.Fatal(err)
			}

			code, out := m.runWithPath(binDir)
			if code == 0 || !strings.Contains(out, "alert: "+tool) {
				t.Fatalf("expected non-zero and alert for failed %s, got exit %d %q", tool, code, out)
			}
		})
	}
}

func TestBackupMover_Audit_TwoUsersInContainer(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not available")
	}
	if err := exec.Command("docker", "image", "inspect", "postgres:16.4-bookworm").Run(); err != nil {
		t.Skip("postgres:16.4-bookworm image not cached")
	}
	absMover, err := filepath.Abs(moverScript)
	if err != nil {
		t.Fatal(err)
	}
	name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	oldName := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))

	script := fmt.Sprintf(`set -eu
groupadd -g 2000 movergrp
useradd -u 2001 -g movergrp -m mover
useradd -u 2002 -g movergrp -m sender
mkdir -p /srv/mc/incoming /srv/mc/archive /srv/mc/quarantine
chown sender:movergrp /srv/mc/incoming
chmod 2770 /srv/mc/incoming
chown mover:movergrp /srv/mc/archive /srv/mc/quarantine
chmod 0700 /srv/mc/archive /srv/mc/quarantine

# 1. Sender drops a dump+sha256 on the same filesystem.
su -s /bin/sh sender -c 'printf "real-two-user-body" > /srv/mc/incoming/%s && sha256sum /srv/mc/incoming/%s | sed "s|/srv/mc/incoming/||" > /srv/mc/incoming/%s.sha256 && chmod 0640 /srv/mc/incoming/%s*'

# 2. Mover (non-root) runs backup-mover.sh -> archived files must belong to mover (0600).
su -s /bin/sh mover -c 'bash /tmp/backup-mover.sh --incoming /srv/mc/incoming --archive /srv/mc/archive --quarantine /srv/mc/quarantine'
stat -c '%%U:%%G %%a' /srv/mc/archive/%s
stat -c '%%U:%%G %%a' /srv/mc/archive/%s.sha256

# 3. Plant an old-version dump owned by sender in archive/ -> mover logs one alert naming it and keeps it.
printf "old-version-body" > /srv/mc/archive/%s
chown sender:movergrp /srv/mc/archive/%s
chmod 0640 /srv/mc/archive/%s
set +e
OUT=$(su -s /bin/sh mover -c 'bash /tmp/backup-mover.sh --incoming /srv/mc/incoming --archive /srv/mc/archive --quarantine /srv/mc/quarantine' 2>&1)
RC=$?
set -e
printf 'RC=%%d\n%%s\n' "$RC" "$OUT"
test "$RC" -ne 0
test -f /srv/mc/archive/%s
`, name, name, name, name, name, name, oldName, oldName, oldName, oldName)

	cmd := exec.Command("docker", "run", "--rm",
		"-v", absMover+":/tmp/backup-mover.sh:ro",
		"postgres:16.4-bookworm", "bash", "-c", script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("two-user container test failed: %v\n%s", err, out)
	}
	s := string(out)
	if !strings.Contains(s, "mover:movergrp 600") {
		t.Fatalf("expected mover:movergrp 600 in output:\n%s", s)
	}
	if !strings.Contains(s, "alert: archived files not owned by uid 2001") || !strings.Contains(s, oldName) {
		t.Fatalf("expected ownership alert naming %s in output:\n%s", oldName, s)
	}
}
