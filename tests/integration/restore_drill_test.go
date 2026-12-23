package integration_test

// V3-5b: scripts/restore-drill.sh (ADR-0028 Section 4). Every test but TestRestoreDrill_RealOwnTestDatabase
// runs the script against a fake docker on PATH that keeps the "container" as a state file; no database
// and no Docker needed. Every run must end with exactly one PASS or FAIL line, and leave nothing behind.

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/jackc/pgx/v5"
)

const drillScript = "../../scripts/restore-drill.sh"

// fakeDrillDocker: "run" creates $FAKE_STATE/container, "rm" removes it, "ps" reports it. pg_restore
// fails unless the dump ends in END (a truncated archive), and sleeps first when FAKE_RESTORE_SLEEP is set.
const fakeDrillDocker = `#!/bin/sh
echo "$*" >> "$FAKE_DOCKER_LOG"
case "$1" in
ps) [ -f "$FAKE_STATE/container" ] && echo 0123abcd; exit 0 ;;
run) [ -n "$FAKE_RUN_EXIT" ] && exit "$FAKE_RUN_EXIT"; : > "$FAKE_STATE/container"; echo 0123abcd; exit 0 ;;
rm) rm -f "$FAKE_STATE/container"; exit 0 ;;
exec) ;;
*) exit 99 ;;
esac
case "$*" in
*pg_isready*) exit "${FAKE_READY_EXIT:-0}" ;;
*pg_restore*)
	if [ -n "$FAKE_RESTORE_SLEEP" ]; then : > "$FAKE_STATE/restoring"; sleep "$FAKE_RESTORE_SLEEP"; fi
	tail -c 3 | grep -q END || { echo "pg_restore: error: could not read from input file: end of file" >&2; exit 1; } ;;
*pg_database*) echo minicloud_claude_test ;;
*jobs_state_*) cat "$FAKE_COUNTS" ;;
*NOT\ EXISTS*) echo 0 ;;
*schema_migrations*) echo "$FAKE_SCHEMA" ;;
*) exit 98 ;;
esac
`

const drillCounts = "schema_version|%d\njobs|2\nattempts|0\nresults|0\njob_events|2\napi_clients|0\napi_tokens|0\nnodes|0\nnode_credentials|0\naudit_events|0\njobs_state_QUEUED|2\n"

// latestMigration returns the highest migration version in this checkout and the number of files.
func latestMigration(t *testing.T) (int, int) {
	t.Helper()
	files, err := filepath.Glob("../../internal/storage/postgres/migrations/[0-9]*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("migrations: %v %v", files, err)
	}
	sort.Strings(files)
	v, err := strconv.Atoi(strings.SplitN(filepath.Base(files[len(files)-1]), "_", 2)[0])
	if err != nil {
		t.Fatal(err)
	}
	return v, len(files)
}

type drillEnv struct {
	t                                *testing.T
	root, state, drillDir, dockerLog string
	dump                             string // path of the seeded dump
	env                              []string
}

func newDrillEnv(t *testing.T) *drillEnv {
	t.Helper()
	root := t.TempDir()
	e := &drillEnv{t: t, root: root, state: filepath.Join(root, "state"), drillDir: filepath.Join(root, "drill"),
		dockerLog: filepath.Join(root, "docker.log")}
	for _, d := range []string{"bin", "state", "src"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(root, "bin", "docker"), fakeDrillDocker)
	if err := os.Chmod(filepath.Join(root, "bin", "docker"), 0o700); err != nil {
		t.Fatal(err)
	}
	v, n := latestMigration(t)
	e.dump = filepath.Join(root, "src", fmt.Sprintf("minicloud-20261222T010203Z-schema%d.dump", v))
	e.setDump("PGDMP-fake-archive-END")
	counts := filepath.Join(root, "counts")
	write(t, counts, fmt.Sprintf(drillCounts, v))
	write(t, e.dump+".counts", fmt.Sprintf(drillCounts, v))
	e.env = []string{"PATH=" + filepath.Join(root, "bin") + ":/usr/bin:/bin", "HOME=" + root,
		"MINICLOUD_DRILL_DIR=" + e.drillDir, "FAKE_DOCKER_LOG=" + e.dockerLog, "FAKE_STATE=" + e.state,
		"FAKE_COUNTS=" + counts, fmt.Sprintf("FAKE_SCHEMA=%d|%d", v, n)}
	return e
}

// setDump writes the dump and a matching .sha256.
func (e *drillEnv) setDump(content string) {
	write(e.t, e.dump, content)
	write(e.t, e.dump+".sha256", sha([]byte(content))+"  "+filepath.Base(e.dump)+"\n")
}

func (e *drillEnv) command(ctx context.Context, args []string, env ...string) (*exec.Cmd, string) {
	cmd := exec.CommandContext(ctx, "bash", append([]string{drillScript}, args...)...)
	cmd.Env = append(append([]string{}, e.env...), env...)
	out := filepath.Join(e.root, "out.log")
	f, err := os.Create(out)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { f.Close() })
	cmd.Stdout, cmd.Stderr = f, f // a file, not a pipe: a leftover child cannot hold the test open
	return cmd, out
}

func exitCode(t *testing.T, err error) int {
	t.Helper()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return 0
}

// run runs the drill on the seeded dump (or args when given) with a 30 s limit.
func (e *drillEnv) run(args []string, env ...string) (int, string) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if args == nil {
		args = []string{e.dump}
	}
	cmd, outPath := e.command(ctx, args, env...)
	code := exitCode(e.t, cmd.Run())
	if ctx.Err() != nil {
		e.t.Fatalf("drill did not finish within 30 s")
	}
	out, _ := os.ReadFile(outPath)
	return code, string(out)
}

func (e *drillEnv) dockerCalls() string { b, _ := os.ReadFile(e.dockerLog); return string(b) }

var resultLine = regexp.MustCompile(`(?m)^(PASS|FAIL) restore drill: .*$`)

// assertFailedClean checks one FAIL line containing reason, a non-zero exit, no container and an empty
// drill directory.
func (e *drillEnv) assertFailedClean(code int, out, reason string) {
	e.t.Helper()
	lines := resultLine.FindAllString(out, -1)
	if code == 0 || len(lines) != 1 || !strings.HasPrefix(lines[0], "FAIL ") || !strings.Contains(lines[0], reason) {
		e.t.Fatalf("want exit != 0 and one FAIL line with %q; exit %d, output:\n%s", reason, code, out)
	}
	e.assertClean()
}

func (e *drillEnv) assertClean() {
	e.t.Helper()
	if exists(filepath.Join(e.state, "container")) {
		e.t.Fatalf("container left behind; docker calls:\n%s", e.dockerCalls())
	}
	ents, err := os.ReadDir(e.drillDir)
	if err != nil && !os.IsNotExist(err) {
		e.t.Fatal(err)
	}
	if len(ents) != 0 {
		e.t.Fatalf("drill directory not empty: %v", ents)
	}
}

func TestRestoreDrill_PassesAndCleansUp(t *testing.T) {
	e := newDrillEnv(t)
	code, out := e.run(nil)
	lines := resultLine.FindAllString(out, -1)
	if code != 0 || len(lines) != 1 || !strings.HasPrefix(lines[0], "PASS ") || !strings.Contains(lines[0], "total ") {
		t.Fatalf("want one PASS line with timings; exit %d:\n%s", code, out)
	}
	e.assertClean()
	calls := e.dockerCalls()
	run := regexp.MustCompile(`(?m)^run .*$`).FindString(calls)
	for _, want := range []string{"--rm ", "--name minicloud-restore-drill ", "--env-file ", "--tmpfs /var/lib/postgresql/data ", "postgres:16-alpine"} {
		if !strings.Contains(run, want) {
			t.Fatalf("docker run lacks %q: %s", want, run)
		}
	}
	if strings.Contains(run, " -p ") || strings.Contains(calls, "PASSWORD") || strings.Contains(calls, "postgres://") {
		t.Fatalf("no published port without --serve, and no password on any docker command line:\n%s", calls)
	}
	if !strings.Contains(calls, "rm -f -v minicloud-restore-drill\n") {
		t.Fatalf("container not removed:\n%s", calls)
	}
}

func TestRestoreDrill_BadChecksumStops(t *testing.T) {
	e := newDrillEnv(t)
	write(t, e.dump+".sha256", strings.Repeat("0", 64)+"  "+filepath.Base(e.dump)+"\n")
	code, out := e.run(nil)
	e.assertFailedClean(code, out, "checksum mismatch")
	if strings.Contains(e.dockerCalls(), "run ") {
		t.Fatalf("container started despite a bad checksum:\n%s", e.dockerCalls())
	}
}

func TestRestoreDrill_CountMismatchFails(t *testing.T) {
	v, _ := latestMigration(t)
	e := newDrillEnv(t)
	write(t, e.dump+".counts", strings.Replace(fmt.Sprintf(drillCounts, v), "jobs|2", "jobs|3", 1))
	code, out := e.run(nil)
	e.assertFailedClean(code, out, "row counts differ")
	if !strings.Contains(out, "count < jobs|3") || !strings.Contains(out, "count > jobs|2") {
		t.Fatalf("the differing count is not shown:\n%s", out)
	}
}

// TestRestoreDrill_NoCounts (B1, V3-5b-fix1): a dump from the archive host has only .dump and .sha256.
// Without --no-counts the drill refuses and names the flag; with it, every other check runs, the counts
// are printed and the PASS line says they were not compared, even when a stale .counts disagrees.
func TestRestoreDrill_NoCounts(t *testing.T) {
	e := newDrillEnv(t)
	if err := os.Remove(e.dump + ".counts"); err != nil {
		t.Fatal(err)
	}
	code, out := e.run(nil)
	e.assertFailedClean(code, out, "run again with --no-counts")
	if e.dockerCalls() != "" {
		t.Fatalf("docker called before the .counts guard:\n%s", e.dockerCalls())
	}
	for _, args := range [][]string{{"--no-counts", e.dump}, {"--no-counts", "--no-counts", e.dump}} {
		code, out = e.run(args)
		lines := resultLine.FindAllString(out, -1)
		if code != 0 || len(lines) != 1 || !strings.HasPrefix(lines[0], "PASS restore drill: COUNTS NOT COMPARED (--no-counts); ") ||
			!strings.Contains(out, "restored counts: schema_version|") {
			t.Fatalf("%q: want one PASS line saying counts were not compared, and the counts; exit %d:\n%s", args, code, out)
		}
		e.assertClean()
	}
	v, _ := latestMigration(t)
	write(t, e.dump+".counts", strings.Replace(fmt.Sprintf(drillCounts, v), "jobs|2", "jobs|3", 1))
	if code, out = e.run([]string{"--no-counts", e.dump}); code != 0 {
		t.Fatalf("--no-counts still compared a stale .counts: exit %d\n%s", code, out)
	}
	// the other checks still run: a wrong schema fails with --no-counts too
	code, out = e.run([]string{"--no-counts", e.dump}, "FAKE_SCHEMA=1|1")
	e.assertFailedClean(code, out, "schema version|migrations is 1|1")
	code, out = e.run([]string{"--bogus", e.dump})
	e.assertFailedClean(code, out, "usage: restore-drill.sh [--serve] [--no-counts]")
}

func TestRestoreDrill_WrongSchemaVersionFails(t *testing.T) {
	v, n := latestMigration(t)
	for _, schema := range []string{fmt.Sprintf("%d|%d", v-1, n-1), fmt.Sprintf("%d|%d", v, n-1), fmt.Sprintf("%d|%d", v+1, n+1)} {
		e := newDrillEnv(t)
		code, out := e.run(nil, "FAKE_SCHEMA="+schema)
		e.assertFailedClean(code, out, "schema version|migrations is "+schema)
	}
}

func TestRestoreDrill_RefusesForeignContainer(t *testing.T) {
	for _, c := range []string{"minicloud-postgres", "postgres", "minicloud-restore-drillx", "minicloud-restore-drill-",
		"minicloud-restore-drill-X", "minicloud-restore-drill;rm", "minicloud-restore-drill\nminicloud-postgres",
		"x-minicloud-restore-drill", "minicloud-postgres-restore-drill"} {
		e := newDrillEnv(t)
		code, out := e.run(nil, "MINICLOUD_DRILL_CONTAINER="+c)
		e.assertFailedClean(code, out, "refused container name")
		if e.dockerCalls() != "" {
			t.Fatalf("%q: docker called before the name guard:\n%s", c, e.dockerCalls())
		}
	}
	// the live container renamed to the drill name by the compose settings
	e := newDrillEnv(t)
	code, out := e.run(nil, "MINICLOUD_PG_CONTAINER=minicloud-restore-drill")
	e.assertFailedClean(code, out, "it is the live database container")
	// an existing container of the drill name is refused and not removed
	e = newDrillEnv(t)
	write(t, filepath.Join(e.state, "container"), "")
	code, out = e.run(nil)
	if code == 0 || !strings.Contains(out, "FAIL restore drill: a container named minicloud-restore-drill already exists") {
		t.Fatalf("existing container: exit %d\n%s", code, out)
	}
	if calls := e.dockerCalls(); strings.Contains(calls, "rm ") || strings.Contains(calls, "run ") || !exists(filepath.Join(e.state, "container")) {
		t.Fatalf("an existing container was touched:\n%s", calls)
	}
}

// Lesson from V3-5a2: no single failure may leave the drill half-done and silent.
func TestRestoreDrill_FailuresLeaveNothingBehind(t *testing.T) {
	cases := []struct {
		name, reason string
		setup        func(e *drillEnv) []string
	}{
		{"truncated dump with matching checksum", "pg_restore failed", func(e *drillEnv) []string {
			e.setDump("PGDMP-fake-archive-E")
			return nil
		}},
		{"missing .counts", ".counts next to the dump", func(e *drillEnv) []string {
			os.Remove(e.dump + ".counts")
			return nil
		}},
		{"container never ready", "not ready after 2s", func(e *drillEnv) []string {
			return []string{"FAKE_READY_EXIT=1", "MINICLOUD_DRILL_READY_SECONDS=2"}
		}},
		{"container does not start", "could not start container", func(e *drillEnv) []string {
			return []string{"FAKE_RUN_EXIT=125"}
		}},
		{"missing .sha256", ".sha256 next to the dump", func(e *drillEnv) []string {
			os.Remove(e.dump + ".sha256")
			return nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newDrillEnv(t)
			env := tc.setup(e)
			code, out := e.run(nil, env...)
			e.assertFailedClean(code, out, tc.reason)
		})
	}
	t.Run("port already in use", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		port := l.Addr().(*net.TCPAddr).Port
		e := newDrillEnv(t)
		code, out := e.run([]string{"--serve", e.dump}, fmt.Sprintf("MINICLOUD_DRILL_PG_PORT=%d", port))
		e.assertFailedClean(code, out, fmt.Sprintf("port 127.0.0.1:%d is already in use", port))
		if strings.Contains(e.dockerCalls(), "run ") {
			t.Fatalf("container started on a busy port:\n%s", e.dockerCalls())
		}
	})
}

// TestRestoreDrill_CtrlCDuringRestore sends SIGINT to the script alone (harder than a terminal's Ctrl-C,
// which also signals docker) while pg_restore runs: the drill must stop at once, not after the step.
func TestRestoreDrill_CtrlCDuringRestore(t *testing.T) {
	e := newDrillEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd, outPath := e.command(ctx, []string{e.dump}, "FAKE_RESTORE_SLEEP=20")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; !exists(filepath.Join(e.state, "restoring")); i++ {
		if i > 200 {
			cmd.Process.Kill()
			t.Fatal("pg_restore never started")
		}
		time.Sleep(50 * time.Millisecond)
	}
	start := time.Now()
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	code := exitCode(t, cmd.Wait())
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("drill took %v to stop after SIGINT", took)
	}
	out, _ := os.ReadFile(outPath)
	if code != 130 {
		t.Fatalf("exit %d, want 130:\n%s", code, out)
	}
	e.assertFailedClean(code, string(out), "interrupted")
}

// TestRestoreDrill_RealOwnTestDatabase dumps this worktree's own test database with backup-db.sh and runs
// the real drill with the real docker (never the owner's minicloud): a pass, then forced failures (count
// mismatch, truncated dump with a matching checksum), each leaving no container, volume or file.
func TestRestoreDrill_RealOwnTestDatabase(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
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
	t.Cleanup(func() {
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
	if _, err := conn.Exec(ctx, `INSERT INTO jobs (id, task_type, payload, state) VALUES ('v3-5b-drill-job', 'echo', '\\x7b7d', 'QUEUED');
		INSERT INTO job_events (job_id, event_type, to_state) VALUES ('v3-5b-drill-job', 'job_submitted', 'QUEUED')`); err != nil {
		t.Fatal(err)
	}

	backups := filepath.Join(t.TempDir(), "backups")
	cmd := exec.Command("bash", backupScript, "dump")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "MINICLOUD_BACKUP_DIR=" + backups, "MINICLOUD_BACKUP_DB=" + db}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("backup-db.sh dump: %v\n%s", err, out)
	}
	ds := dumps(t, backups)
	if len(ds) != 1 {
		t.Fatalf("dumps %v", ds)
	}
	dump := filepath.Join(backups, ds[0])
	orig, _ := os.ReadFile(dump)
	counts, _ := os.ReadFile(dump + ".counts")

	const name = "minicloud-restore-drill-gotest"
	volumes := func() string {
		out, err := exec.Command("docker", "volume", "ls", "-q").Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	before := volumes()
	drillDir := t.TempDir()
	drill := func() (int, string) {
		c := exec.CommandContext(ctx, "bash", drillScript, dump)
		c.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "MINICLOUD_DRILL_DIR=" + drillDir, "MINICLOUD_DRILL_CONTAINER=" + name}
		out, err := c.CombinedOutput()
		code := exitCode(t, err)
		ps, _ := exec.Command("docker", "ps", "-a", "-q", "--filter", "name=^"+name+"$").Output()
		ents, _ := os.ReadDir(drillDir)
		if len(ps) != 0 || len(ents) != 0 || volumes() != before {
			t.Fatalf("left behind: container %q, drill files %v, volumes changed %v\n%s", ps, ents, volumes() != before, out)
		}
		return code, string(out)
	}

	code, out := drill()
	if code != 0 || !regexp.MustCompile(`(?m)^PASS restore drill: .* into `+db+`, schema \d+; .*total `).MatchString(out) {
		t.Fatalf("real drill: exit %d\n%s", code, out)
	}
	t.Logf("real drill:\n%s", out)

	write(t, dump+".counts", strings.Replace(string(counts), "\njobs|1\n", "\njobs|2\n", 1))
	code, out = drill()
	if code == 0 || !strings.Contains(out, "FAIL restore drill: row counts differ") {
		t.Fatalf("count mismatch: exit %d\n%s", code, out)
	}
	write(t, dump+".counts", string(counts))

	cut := orig[:len(orig)*2/3]
	if err := os.WriteFile(dump, cut, 0o600); err != nil {
		t.Fatal(err)
	}
	write(t, dump+".sha256", sha(cut)+"  "+ds[0]+"\n")
	code, out = drill()
	if code == 0 || !strings.Contains(out, "FAIL restore drill: pg_restore failed") {
		t.Fatalf("truncated dump: exit %d\n%s", code, out)
	}
}
