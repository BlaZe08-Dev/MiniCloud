package integration_test

// V3-5a: scripts/backup-db.sh (ADR-0028 Sections 3.2 to 3.7, 20.1 Zorin side). Every test but
// TestBackupScript_RealDumpOwnTestDatabase runs the script against a fake docker on PATH and temporary
// directories standing in for the local backup directory and the drop-box mounts; no database needed.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/jackc/pgx/v5"
)

const backupScript = "../../scripts/backup-db.sh"

// fakeDocker answers the two calls the script makes: the one psql session (counts, the end line, then
// the archive pg_dump writes on the same snapshot) and pg_restore --list. FAKE_DUMP_EXIT and
// FAKE_LIST_EXIT make pg_dump or pg_restore --list fail; FAKE_NO_END ends the stream before the end line; every call is logged to $FAKE_DOCKER_LOG.
const fakeDocker = `#!/bin/sh
echo "$*" >> "$FAKE_DOCKER_LOG"
case "$*" in
*psql*) cat >/dev/null; printf 'schema_version|17\njobs|2\njobs_state_QUEUED|2\n'; [ -n "$FAKE_NO_END" ] && exit 0
	printf -- '--minicloud-counts-end--\nPGDMP-fake-archive'; exit "${FAKE_DUMP_EXIT:-0}" ;;
*pg_restore*) cat >/dev/null; exit "${FAKE_LIST_EXIT:-0}" ;;
*) exit 99 ;;
esac
`

var dumpName = regexp.MustCompile(`^minicloud-\d{8}T\d{6}Z-schema\d+\.dump$`)

type backupEnv struct {
	t         *testing.T
	dir       string // MINICLOUD_BACKUP_DIR
	dockerLog string
	extra     []string
}

func newBackupEnv(t *testing.T) *backupEnv {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fakeDocker), 0o700); err != nil {
		t.Fatal(err)
	}
	return &backupEnv{t: t, dir: filepath.Join(root, "backups"), dockerLog: filepath.Join(root, "docker.log"),
		extra: []string{"PATH=" + bin + ":/usr/bin:/bin"}}
}

func (e *backupEnv) run(mode string, env ...string) (int, string) {
	e.t.Helper()
	cmd := exec.Command("bash", backupScript, mode)
	cmd.Env = append([]string{"HOME=" + e.t.TempDir(), "MINICLOUD_BACKUP_DIR=" + e.dir, "FAKE_DOCKER_LOG=" + e.dockerLog}, e.extra...)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		e.t.Fatal(err)
	}
	return code, string(out)
}

// dumps lists the final dump names in dir.
func dumps(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		if dumpName.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// seedDump writes a local dump with a correct .sha256, dated age ago (the date is in the name).
func seedDump(t *testing.T, dir string, age time.Duration, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "minicloud-" + time.Now().UTC().Add(-age).Format("20060102T150405Z") + "-schema17.dump"
	write(t, filepath.Join(dir, name), content)
	write(t, filepath.Join(dir, name+".sha256"), sha([]byte(content))+"  "+name+"\n")
	return name
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// dropBox makes a drop-box root with the marker file.
func dropBox(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	write(t, filepath.Join(d, ".minicloud-backup-target"), "")
	return d
}

func sentLine(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name+".sha256"))
	if err != nil {
		t.Fatal(err)
	}
	return name + " " + strings.Fields(string(b))[0] + " 2026-01-01T00:00:00Z\n"
}

func TestBackupScript_NameGuard(t *testing.T) {
	for _, db := range []string{"postgres", "minicloud_test", "minicloud_claude_test2", "minicloud_Claude_test",
		"MINICLOUD", "minicloud;rm -rf x", "minicloud\nminicloud", "minicloud_claude_test\n", "", "minicloud_x_y_test"} {
		e := newBackupEnv(t)
		code, out := e.run("dump", "MINICLOUD_BACKUP_DB="+db)
		if db == "" { // empty means the default, minicloud
			if code != 0 {
				t.Fatalf("default name: exit %d %q", code, out)
			}
			continue
		}
		if code != 2 || !strings.Contains(out, "refused database name") || exists(e.dockerLog) {
			t.Fatalf("db %q: exit %d %q, docker called %v; want exit 2, refusal, no docker call", db, code, out, exists(e.dockerLog))
		}
	}
	for _, db := range []string{"minicloud", "minicloud_claude_test", "minicloud_gemini2_test"} {
		e := newBackupEnv(t)
		if code, out := e.run("dump", "MINICLOUD_BACKUP_DB="+db); code != 0 || len(dumps(t, e.dir)) != 1 {
			t.Fatalf("db %q: exit %d %q, want 0 and one dump", db, code, out)
		}
	}
}

func TestBackupScript_FailedDumpLeavesNoFinalFile(t *testing.T) {
	for _, fault := range []string{"FAKE_DUMP_EXIT=1", "FAKE_NO_END=1"} {
		e := newBackupEnv(t)
		code, out := e.run("dump", fault)
		if code == 0 || !strings.Contains(out, "pg_dump failed") {
			t.Fatalf("%s: exit %d %q, want non-zero and pg_dump failed", fault, code, out)
		}
		ents, _ := os.ReadDir(e.dir)
		for _, en := range ents {
			if en.Name() != ".lock" {
				t.Fatalf("%s: file left after a failed dump: %s", fault, en.Name())
			}
		}
	}
}

func TestBackupScript_RestoreListCheck(t *testing.T) {
	e := newBackupEnv(t)
	code, out := e.run("dump", "FAKE_LIST_EXIT=1")
	if code == 0 || !strings.Contains(out, "pg_restore --list failed") || len(dumps(t, e.dir)) != 0 {
		t.Fatalf("exit %d %q dumps %v, want non-zero, the message and no dump", code, out, dumps(t, e.dir))
	}
	log, _ := os.ReadFile(e.dockerLog)
	if !strings.Contains(string(log), "exec -i minicloud-postgres pg_restore --list") {
		t.Fatalf("pg_restore --list not run in the container: %q", log)
	}
	// Passing check: the dump, its checksum and counts appear, and the checksum is right.
	code, out = e.run("dump")
	ds := dumps(t, e.dir)
	if code != 0 || len(ds) != 1 {
		t.Fatalf("exit %d %q dumps %v", code, out, ds)
	}
	b, _ := os.ReadFile(filepath.Join(e.dir, ds[0]))
	s, _ := os.ReadFile(filepath.Join(e.dir, ds[0]+".sha256"))
	if string(s) != sha(b)+"  "+ds[0]+"\n" || !exists(filepath.Join(e.dir, ds[0]+".counts")) {
		t.Fatalf("checksum file %q, want sha256sum format for %s; counts present %v", s, ds[0], exists(filepath.Join(e.dir, ds[0]+".counts")))
	}
	for _, path := range []string{
		filepath.Join(e.dir, ds[0]),
		filepath.Join(e.dir, ds[0]+".sha256"),
		filepath.Join(e.dir, ds[0]+".counts"),
	} {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v (err %v), want 0600", path, fi.Mode().Perm(), err)
		}
	}
}

func TestBackupScript_RetentionKeepsUnsent(t *testing.T) {
	e := newBackupEnv(t)
	oldSent := seedDump(t, e.dir, 8*24*time.Hour, "a")
	oldUnsent := seedDump(t, e.dir, 9*24*time.Hour, "b")
	oldOtherSum := seedDump(t, e.dir, 10*24*time.Hour, "c")
	newSent := seedDump(t, e.dir, 24*time.Hour, "d")
	write(t, filepath.Join(e.dir, "sent.list"), sentLine(t, e.dir, oldSent)+sentLine(t, e.dir, newSent)+
		oldOtherSum+" "+sha([]byte("not c"))+" 2026-01-01T00:00:00Z\n")
	if code, out := e.run("dump"); code != 0 {
		t.Fatalf("exit %d %q", code, out)
	}
	if exists(filepath.Join(e.dir, oldSent)) || exists(filepath.Join(e.dir, oldSent+".sha256")) {
		t.Fatalf("old sent dump %s not pruned", oldSent)
	}
	for _, n := range []string{oldUnsent, oldOtherSum, newSent} {
		if !exists(filepath.Join(e.dir, n)) {
			t.Fatalf("%s pruned; only an old dump whose name and checksum are in the sent list may go", n)
		}
	}
}

func TestBackupScript_CopyNeverReadsIncoming(t *testing.T) {
	e := newBackupEnv(t)
	box := dropBox(t)
	a := seedDump(t, e.dir, 2*time.Hour, "a")
	b := seedDump(t, e.dir, time.Hour, "b")
	write(t, filepath.Join(e.dir, "sent.list"), sentLine(t, e.dir, a))
	// The mover already took a (drop box empty of it); a stale b of another content sits in the drop box.
	write(t, filepath.Join(box, b), "leftover")
	code, out := e.run("copy", "MINICLOUD_BACKUP_COPY_DIRS="+box)
	if code != 0 {
		t.Fatalf("exit %d %q", code, out)
	}
	if exists(filepath.Join(box, a)) {
		t.Fatalf("%s is in the sent list but was sent again", a)
	}
	got, _ := os.ReadFile(filepath.Join(box, b))
	if string(got) != "b" || !exists(filepath.Join(box, b+".sha256")) {
		t.Fatalf("%s not sent over the leftover: %q", b, got)
	}
	list, _ := os.ReadFile(filepath.Join(e.dir, "sent.list"))
	if !strings.Contains(string(list), b+" "+sha([]byte("b"))+" ") {
		t.Fatalf("sent list lacks %s: %q", b, list)
	}
}

func TestBackupScript_ChecksumOnlyAfterReadBack(t *testing.T) {
	e := newBackupEnv(t)
	box := dropBox(t)
	n := seedDump(t, e.dir, time.Hour, "a")
	write(t, filepath.Join(e.dir, "sent.list"), "")
	// A local checksum that the read-back cannot match: the drop box must end with neither file.
	write(t, filepath.Join(e.dir, n+".sha256"), sha([]byte("other"))+"  "+n+"\n")
	code, out := e.run("copy", "MINICLOUD_BACKUP_COPY_DIRS="+box)
	if code == 0 || !strings.Contains(out, "read-back of "+n+" does not match") {
		t.Fatalf("exit %d %q, want non-zero and the read-back message", code, out)
	}
	for _, f := range []string{n, n + ".sha256", n + ".sha256.tmp"} {
		if exists(filepath.Join(box, f)) {
			t.Fatalf("%s in the drop box after a failed read-back", f)
		}
	}
	if list, _ := os.ReadFile(filepath.Join(e.dir, "sent.list")); len(list) != 0 {
		t.Fatalf("sent list written after a failed read-back: %q", list)
	}
}

func TestBackupScript_MissingSentListSendsOnlyNewest(t *testing.T) {
	e := newBackupEnv(t)
	box := dropBox(t)
	old1 := seedDump(t, e.dir, 3*time.Hour, "a")
	old2 := seedDump(t, e.dir, 2*time.Hour, "b")
	newest := seedDump(t, e.dir, time.Hour, "c")
	code, out := e.run("copy", "MINICLOUD_BACKUP_COPY_DIRS="+box)
	if code == 0 || !strings.Contains(out, "sent list missing; older dumps not resent") {
		t.Fatalf("exit %d %q, want non-zero and the warning", code, out)
	}
	if got := dumps(t, box); len(got) != 1 || got[0] != newest {
		t.Fatalf("drop box %v, want only %s (not %s, %s)", got, newest, old1, old2)
	}
	list, _ := os.ReadFile(filepath.Join(e.dir, "sent.list"))
	if strings.Count(string(list), "\n") != 1 || !strings.HasPrefix(string(list), newest+" ") {
		t.Fatalf("new sent list %q, want one line for %s", list, newest)
	}
	held, _ := os.ReadFile(filepath.Join(e.dir, "held.list"))
	if string(held) != old1+"\n"+old2+"\n" {
		t.Fatalf("held list %q, want the two older dumps", held)
	}
	// Next run: the list exists, so nothing more is sent and the exit is 0 (non-zero only once).
	if code, out := e.run("copy", "MINICLOUD_BACKUP_COPY_DIRS="+box); code != 0 || len(dumps(t, box)) != 1 {
		t.Fatalf("second run exit %d %q drop box %v", code, out, dumps(t, box))
	}
	// F-V3-5a-2: if sent.list is lost again, held.list must not accumulate duplicate lines.
	_ = os.Remove(filepath.Join(e.dir, "sent.list"))
	if code, out := e.run("copy", "MINICLOUD_BACKUP_COPY_DIRS="+box); code == 0 {
		t.Fatalf("third run with missing sent.list exit %d %q, want non-zero", code, out)
	}
	held, _ = os.ReadFile(filepath.Join(e.dir, "held.list"))
	if string(held) != old1+"\n"+old2+"\n" {
		t.Fatalf("held list after second missing sent.list %q, want no duplicates", held)
	}
}

func TestBackupScript_MarkerlessDestinationSkipped(t *testing.T) {
	e := newBackupEnv(t)
	noMarker := t.TempDir() // an empty, writable mount point: what a failed mount looks like
	box := dropBox(t)
	n := seedDump(t, e.dir, time.Hour, "a")
	write(t, filepath.Join(e.dir, "sent.list"), "")
	if code, out := e.run("copy", "MINICLOUD_BACKUP_COPY_DIRS="+noMarker+" "+box); code != 0 {
		t.Fatalf("exit %d %q", code, out)
	}
	if ents, _ := os.ReadDir(noMarker); len(ents) != 0 {
		t.Fatalf("wrote into the destination without the marker: %v", ents)
	}
	if !exists(filepath.Join(box, n)) {
		t.Fatalf("%s not in the marked destination", n)
	}
}

func TestBackupScript_SecondDestinationUsed(t *testing.T) {
	e := newBackupEnv(t)
	first := dropBox(t)
	second := dropBox(t)
	n := seedDump(t, e.dir, time.Hour, "a")
	write(t, filepath.Join(e.dir, "sent.list"), "")
	// First destination unreachable (path gone, as an automount that timed out reports).
	if err := os.RemoveAll(first); err != nil {
		t.Fatal(err)
	}
	if code, out := e.run("copy", "MINICLOUD_BACKUP_COPY_DIRS="+first+" "+second); code != 0 || !exists(filepath.Join(second, n+".sha256")) {
		t.Fatalf("exit %d %q; %s not delivered to the second destination", code, out, n)
	}
}

func TestBackupScript_UnreachableDestinationKeepsLocalDump(t *testing.T) {
	e := newBackupEnv(t)
	gone := filepath.Join(t.TempDir(), "mint-lan") + " " + filepath.Join(t.TempDir(), "mint-ts")
	code, out := e.run("dump", "MINICLOUD_BACKUP_COPY_DIRS="+gone)
	ds := dumps(t, e.dir)
	if code != 0 || len(ds) != 1 {
		t.Fatalf("dump with no reachable destination: exit %d %q dumps %v, want 0 and one dump", code, out, ds)
	}
	before, _ := os.ReadFile(filepath.Join(e.dir, ds[0]))
	code, out = e.run("copy", "MINICLOUD_BACKUP_COPY_DIRS="+gone)
	if code == 0 || !strings.Contains(out, "offsite copy failed: no reachable destination") {
		t.Fatalf("copy: exit %d %q, want non-zero and the message", code, out)
	}
	after, _ := os.ReadFile(filepath.Join(e.dir, ds[0]))
	if !bytes.Equal(before, after) || !exists(filepath.Join(e.dir, ds[0]+".sha256")) {
		t.Fatal("local dump changed or lost after a failed copy")
	}
	// The dump unit must not run or wait for the copy: the copy is its own unit, started on success.
	unit, err := os.ReadFile("../../deployments/systemd/minicloud-backup.service")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unit), "\nOnSuccess=minicloud-backup-copy.service\n") ||
		!regexp.MustCompile(`\nExecStart=\S*backup-db\.sh dump\n`).Match(unit) || strings.Contains(string(unit), "backup-db.sh copy") {
		t.Fatalf("minicloud-backup.service must run only the dump and start the copy unit with OnSuccess=:\n%s", unit)
	}
}

// TestBackupScript_RealDumpOwnTestDatabase runs the real script with the real docker against this
// worktree's own test database (never the owner's minicloud): pg_dump and pg_restore --list inside
// minicloud-postgres, checksum, counts and the schema version in the name. It migrates the empty
// public schema of the test database and drops it again afterwards; it refuses a non-empty public.
func TestBackupScript_RealDumpOwnTestDatabase(t *testing.T) {
	url := os.Getenv("MINICLOUD_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("skipping database test: MINICLOUD_TEST_DATABASE_URL is unset")
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	db := cfg.Database
	if !regexp.MustCompile(`^minicloud_[a-z0-9]+_test$`).MatchString(db) {
		t.Fatalf("SAFETY VIOLATION: %q is not a per-agent test database (minicloud_<agent>_test)", db)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, url)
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
	t.Cleanup(func() { // own connection: the deferred conn.Close runs before cleanups
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		c, err := pgx.Connect(cctx, url)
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
	var latest int
	if err := conn.QueryRow(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&latest); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO jobs (id, task_type, payload, state) VALUES ('v3-5a-backup-job', 'echo', '\\x7b7d', 'QUEUED')`); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(t.TempDir(), "backups")
	cmd := exec.Command("bash", backupScript, "dump")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "MINICLOUD_BACKUP_DIR=" + dir, "MINICLOUD_BACKUP_DB=" + db}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("backup-db.sh dump: %v\n%s", err, out)
	}
	ds := dumps(t, dir)
	if len(ds) != 1 || !strings.HasSuffix(ds[0], fmt.Sprintf("-schema%d.dump", latest)) {
		t.Fatalf("dumps %v, want one named for schema %d", ds, latest)
	}
	check := exec.Command("sha256sum", "-c", ds[0]+".sha256")
	check.Dir = dir
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("sha256sum -c: %v %s", err, out)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ds[0]))
	if !bytes.HasPrefix(b, []byte("PGDMP")) {
		t.Fatalf("not a custom-format archive: %.20q", b)
	}
	counts, _ := os.ReadFile(filepath.Join(dir, ds[0]+".counts"))
	if !strings.Contains(string(counts), fmt.Sprintf("schema_version|%d\n", latest)) || !strings.Contains(string(counts), "\njobs_state_QUEUED|1\n") {
		t.Fatalf("counts file %q", counts)
	}

	// B2 (V3-5b-fix1): counts and dump come from one snapshot. A writer adds a job and its event
	// without pause while five dumps run; each dump's .counts must match the rows in its archive. When
	// the counts were read in their own session before pg_dump started, every run here differed.
	wconn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer wconn.Close(context.Background())
	stop := make(chan struct{})
	written := make(chan int)
	go func() {
		i := 0
		for {
			select {
			case <-stop:
				written <- i
				return
			default:
			}
			id := fmt.Sprintf("v3-5b-busy-%d", i)
			if _, err := wconn.Exec(ctx, `WITH j AS (INSERT INTO jobs (id, task_type, payload, state) VALUES ($1, 'echo', '\x7b7d', 'QUEUED') RETURNING id)
				INSERT INTO job_events (job_id, event_type, to_state) SELECT id, 'job_submitted', 'QUEUED' FROM j`, id); err != nil {
				t.Errorf("writer: %v", err)
				written <- i
				return
			}
			i++
		}
	}()
	for run := range 5 {
		busy := filepath.Join(t.TempDir(), "backups")
		cmd := exec.Command("bash", backupScript, "dump")
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "MINICLOUD_BACKUP_DIR=" + busy, "MINICLOUD_BACKUP_DB=" + db}
		if out, err := cmd.CombinedOutput(); err != nil {
			close(stop)
			<-written
			t.Fatalf("run %d: backup-db.sh dump: %v\n%s", run, err, out)
		}
		d := dumps(t, busy)[0]
		counts, _ := os.ReadFile(filepath.Join(busy, d+".counts"))
		for _, table := range []string{"jobs", "job_events"} {
			want := fmt.Sprintf("\n%s|%d\n", table, archiveRows(t, filepath.Join(busy, d), table))
			if !strings.Contains(string(counts), want) {
				close(stop)
				<-written
				t.Fatalf("run %d: %s.counts does not match the archive (want %q):\n%s", run, d, strings.TrimSpace(want), counts)
			}
		}
	}
	close(stop)
	if n := <-written; n < 50 {
		t.Fatalf("the writer added only %d jobs during five dumps; the check above proves nothing", n)
	}
}

// archiveRows counts the data rows of public.<table> in a custom-format archive, read inside
// minicloud-postgres by pg_restore (no database connection).
func archiveRows(t *testing.T, dump, table string) int {
	t.Helper()
	f, err := os.Open(dump)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command("docker", "exec", "-i", "minicloud-postgres", "pg_restore", "--data-only", "--table="+table, "--file=-")
	cmd.Stdin = f
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("pg_restore of %s: %v", table, err)
	}
	n, in := 0, false
	for _, l := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(l, "COPY public."+table+" "):
			in = true
		case in && l == "\\.":
			in = false
		case in:
			n++
		}
	}
	return n
}
