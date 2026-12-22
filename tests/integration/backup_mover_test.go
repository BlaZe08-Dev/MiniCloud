package integration_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type moverEnv struct {
	t          *testing.T
	script     string
	incoming   string
	archive    string
	quarantine string
}

const moverScript = "../../scripts/backup-mover.sh"

func newMoverEnv(t *testing.T) *moverEnv {
	t.Helper()
	return &moverEnv{
		t:          t,
		script:     moverScript,
		incoming:   t.TempDir(),
		archive:    t.TempDir(),
		quarantine: t.TempDir(),
	}
}

func (m *moverEnv) run(extraArgs ...string) (int, string) {
	m.t.Helper()
	args := append([]string{
		m.script,
		"--incoming", m.incoming,
		"--archive", m.archive,
		"--quarantine", m.quarantine,
	}, extraArgs...)
	cmd := exec.Command("bash", args...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), string(out)
	}
	m.t.Fatalf("run %v: %v", args, err)
	return -1, ""
}

func moverSha(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func dumpNameAt(ts time.Time) string {
	return "minicloud-" + ts.UTC().Format("20060102T150405Z") + "-schema17.dump"
}

func writeMoverPair(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o640); err != nil {
		t.Fatal(err)
	}
	sum := moverSha([]byte(body))
	if err := os.WriteFile(filepath.Join(dir, name+".sha256"), []byte(sum+"  "+name+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
}

func TestBackupMover_NoActionBeforeFinalSha256(t *testing.T) {
	m := newMoverEnv(t)
	// Marker file and .sha256.tmp must be ignored; a fresh .dump without .sha256 must stay in incoming.
	if err := os.WriteFile(filepath.Join(m.incoming, ".minicloud-backup-target"), nil, 0o640); err != nil {
		t.Fatal(err)
	}
	name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	if err := os.WriteFile(filepath.Join(m.incoming, name), []byte("partial"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.incoming, name+".sha256.tmp"), []byte(moverSha([]byte("partial"))+"  "+name+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	code, out := m.run()
	if code != 0 {
		t.Fatalf("exit %d %q, want 0", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.incoming, name)); err != nil {
		t.Fatalf("fresh dump without final .sha256 was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.archive, name)); !os.IsNotExist(err) {
		t.Fatalf("dump without final .sha256 was archived")
	}
	if _, err := os.Stat(filepath.Join(m.incoming, ".minicloud-backup-target")); err != nil {
		t.Fatalf("marker file was removed: %v", err)
	}

	// An orphan .dump older than --orphan-hours is quarantined.
	oldOrphan := dumpNameAt(time.Now().UTC().Add(-48 * time.Hour))
	orphanPath := filepath.Join(m.incoming, oldOrphan)
	if err := os.WriteFile(orphanPath, []byte("orphan"), 0o640); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(orphanPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	code, out = m.run("--orphan-hours", "24")
	if code == 0 || !strings.Contains(out, "quarantined: "+oldOrphan) {
		t.Fatalf("orphan run exit %d %q, want non-zero and quarantined message", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.quarantine, oldOrphan)); err != nil {
		t.Fatalf("orphan not in quarantine: %v", err)
	}
}

func TestBackupMover_BadChecksumAndNameRefused(t *testing.T) {
	m := newMoverEnv(t)
	badSum := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))
	if err := os.WriteFile(filepath.Join(m.incoming, badSum), []byte("real-data"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.incoming, badSum+".sha256"), []byte(moverSha([]byte("other-data"))+"  "+badSum+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	badName := "evil-not-a-dump.dump"
	writeMoverPair(t, m.incoming, badName, "evil")

	code, out := m.run()
	if code == 0 {
		t.Fatalf("exit 0 %q, want non-zero on bad checksum/name", out)
	}
	for _, n := range []string{badSum, badName} {
		if _, err := os.Stat(filepath.Join(m.archive, n)); !os.IsNotExist(err) {
			t.Fatalf("%s reached archive", n)
		}
		if _, err := os.Stat(filepath.Join(m.quarantine, n)); err != nil {
			t.Fatalf("%s missing from quarantine: %v", n, err)
		}
		if _, err := os.Stat(filepath.Join(m.incoming, n)); !os.IsNotExist(err) {
			t.Fatalf("%s still in incoming", n)
		}
	}
}

func TestBackupMover_ArchiveMovesWith0600AndNeverOverwrites(t *testing.T) {
	m := newMoverEnv(t)
	name := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	writeMoverPair(t, m.incoming, name, "payload-v1")

	code, out := m.run()
	if code != 0 || !strings.Contains(out, "archived: "+name) {
		t.Fatalf("exit %d %q, want 0 and archived message", code, out)
	}
	for _, p := range []string{filepath.Join(m.archive, name), filepath.Join(m.archive, name+".sha256")} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("missing %s: %v", p, err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v, want 0600", p, fi.Mode().Perm())
		}
	}
	if _, err := os.Stat(filepath.Join(m.incoming, name)); !os.IsNotExist(err) {
		t.Fatalf("incoming copy not removed after archive")
	}
}

func TestBackupMover_DuplicateHandling(t *testing.T) {
	m := newMoverEnv(t)
	same := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))
	diff := dumpNameAt(time.Now().UTC().Add(-1 * time.Hour))
	writeMoverPair(t, m.archive, same, "same-body")
	writeMoverPair(t, m.archive, diff, "original-body")

	// Re-send same with identical checksum -> already archived, incoming removed.
	writeMoverPair(t, m.incoming, same, "same-body")
	code, out := m.run()
	if code != 0 || !strings.Contains(out, "already archived: "+same) {
		t.Fatalf("same-checksum duplicate exit %d %q, want 0 and already archived", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.incoming, same)); !os.IsNotExist(err) {
		t.Fatalf("incoming duplicate %s not removed", same)
	}
	got, _ := os.ReadFile(filepath.Join(m.archive, same))
	if string(got) != "same-body" {
		t.Fatalf("archived %s modified: %q", same, got)
	}

	// Re-send diff with different checksum -> archive untouched, incoming quarantined, alert logged.
	writeMoverPair(t, m.incoming, diff, "tampered-body")
	code, out = m.run()
	if code == 0 || !strings.Contains(out, "duplicate name refused: "+diff) {
		t.Fatalf("diff-checksum duplicate exit %d %q, want non-zero and duplicate name refused", code, out)
	}
	gotDiff, _ := os.ReadFile(filepath.Join(m.archive, diff))
	if string(gotDiff) != "original-body" {
		t.Fatalf("archived %s was overwritten: %q", diff, gotDiff)
	}
	qBytes, err := os.ReadFile(filepath.Join(m.quarantine, diff))
	if err != nil || string(qBytes) != "tampered-body" {
		t.Fatalf("quarantine %s = %q (err %v), want tampered-body", diff, qBytes, err)
	}
}

func TestBackupMover_RetentionKeepsNewestNAndWeekly(t *testing.T) {
	m := newMoverEnv(t)
	// Invalid retention values refuse to run.
	if code, _ := m.run("--keep-days", "0", "--keep-min", "0"); code == 0 {
		t.Fatalf("expected non-zero when --keep-days 0 and --keep-min 0")
	}
	if code, _ := m.run("--keep-days", "-1"); code == 0 {
		t.Fatalf("expected non-zero on negative --keep-days")
	}

	now := time.Now().UTC().Truncate(time.Second)
	// Recent (< 3 days): kept by --keep-days 3
	recent := dumpNameAt(now.Add(-24 * time.Hour))
	// Week -1 (10 days ago, two dumps in the same ISO week): oldest kept as weekly, newer kept only if in keep-min
	// Pick a fixed Monday/Wednesday in the past so both are in the same ISO week and older than 3 days.
	w1Mon := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)  // 2026-W45 Monday
	w1Wed := time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)  // 2026-W45 Wednesday
	w2Mon := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC) // 2026-W44 Monday
	w3Mon := time.Date(2026, 10, 19, 10, 0, 0, 0, time.UTC) // 2026-W43 Monday (outside keep-weekly 2)

	for _, ts := range []time.Time{
		now.Add(-24 * time.Hour),
		w1Wed,
		w1Mon,
		w2Mon,
		w3Mon,
	} {
		n := dumpNameAt(ts)
		writeMoverPair(t, m.archive, n, "dump-"+ts.Format("20060102"))
		_ = os.Chtimes(filepath.Join(m.archive, n), ts, ts)
		_ = os.Chtimes(filepath.Join(m.archive, n+".sha256"), ts, ts)
	}

	// With --keep-days 3 --keep-weekly 2 --keep-min 2:
	// - recent: kept (keep-days 3, and in newest 2)
	// - w1Wed: kept (in newest 2: recent, w1Wed)
	// - w1Mon: kept (oldest of 2026-W45, one of the last 2 weeks)
	// - w2Mon: kept (oldest of 2026-W44, one of the last 2 weeks)
	// - w3Mon: pruned (older than 3 days, not in newest 2, 3rd oldest week)
	code, out := m.run("--keep-days", "3", "--keep-weekly", "2", "--keep-min", "2")
	if code != 0 {
		t.Fatalf("retention exit %d %q", code, out)
	}
	for _, keepName := range []string{recent, dumpNameAt(w1Wed), dumpNameAt(w1Mon), dumpNameAt(w2Mon)} {
		if _, err := os.Stat(filepath.Join(m.archive, keepName)); err != nil {
			t.Fatalf("expected %s to be kept: %v", keepName, err)
		}
	}
	if _, err := os.Stat(filepath.Join(m.archive, dumpNameAt(w3Mon))); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be pruned", dumpNameAt(w3Mon))
	}

	// Never-newest-N test: even with --keep-days 0 --keep-weekly 0 --keep-min 2, the newest 2 old dumps stay.
	code, out = m.run("--keep-days", "0", "--keep-weekly", "0", "--keep-min", "2")
	if code != 0 {
		t.Fatalf("keep-min exit %d %q", code, out)
	}
	for _, keepName := range []string{recent, dumpNameAt(w1Wed)} {
		if _, err := os.Stat(filepath.Join(m.archive, keepName)); err != nil {
			t.Fatalf("keep-min failed to keep %s: %v", keepName, err)
		}
	}
	for _, gone := range []string{dumpNameAt(w1Mon), dumpNameAt(w2Mon)} {
		if _, err := os.Stat(filepath.Join(m.archive, gone)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be pruned with keep-min 2", gone)
		}
	}
}

func TestBackupMover_FloodGuardStopsAtLimit(t *testing.T) {
	m := newMoverEnv(t)
	d1 := dumpNameAt(time.Now().UTC().Add(-4 * time.Hour))
	d2 := dumpNameAt(time.Now().UTC().Add(-3 * time.Hour))
	d3 := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))
	dHuge := dumpNameAt(time.Now().UTC().Add(-1 * time.Hour))
	writeMoverPair(t, m.incoming, d1, strings.Repeat("a", 10))
	writeMoverPair(t, m.incoming, d2, strings.Repeat("b", 15))
	writeMoverPair(t, m.incoming, d3, "c")
	writeMoverPair(t, m.incoming, dHuge, strings.Repeat("z", 25))

	// Ensure arrival order d1, d2, d3, dHuge via mtime.
	base := time.Now().Add(-10 * time.Minute)
	for i, n := range []string{d1, d2, d3, dHuge} {
		ts := base.Add(time.Duration(i) * time.Minute)
		_ = os.Chtimes(filepath.Join(m.incoming, n+".sha256"), ts, ts)
	}

	// Limit 20 bytes:
	// - d1 (10) fits -> archived
	// - d2 (15 -> total 25 > 20, <= 20 limit) skipped, left in incoming for tomorrow
	// - d3 (1 -> total 11 <= 20) fits -> archived (F1: no head-of-line blocking)
	// - dHuge (25 > 20 whole daily limit) -> quarantined with alert
	code, out := m.run("--max-bytes-per-day", "20")
	if code == 0 || !strings.Contains(out, "incoming over limit") || !strings.Contains(out, "exceeds daily limit") {
		t.Fatalf("flood guard exit %d %q, want non-zero with over-limit and exceeds-daily-limit alerts", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.archive, d1)); err != nil {
		t.Fatalf("d1 should have been archived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.incoming, d2)); err != nil {
		t.Fatalf("d2 should have been left in incoming: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.archive, d2)); !os.IsNotExist(err) {
		t.Fatalf("d2 should not be in archive")
	}
	if _, err := os.Stat(filepath.Join(m.archive, d3)); err != nil {
		t.Fatalf("d3 should have been archived after d2 was skipped: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.quarantine, dHuge)); err != nil {
		t.Fatalf("dHuge should have been quarantined: %v", err)
	}

	// Second run on the same day: d2 (15) still does not fit (11+15 > 20), stays in incoming.
	code, out = m.run("--max-bytes-per-day", "20")
	if code == 0 || !strings.Contains(out, "incoming over limit") {
		t.Fatalf("second run same day exit %d %q, want non-zero and incoming over limit", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.incoming, d2)); err != nil {
		t.Fatalf("d2 should still be in incoming: %v", err)
	}
}

func TestBackupMover_NothingDeletedFromArchiveExceptByRetention(t *testing.T) {
	m := newMoverEnv(t)
	oldKept := dumpNameAt(time.Now().UTC().Add(-20 * 24 * time.Hour))
	writeMoverPair(t, m.archive, oldKept, "precious-archive")

	// Trigger bad checksum, duplicate-name collision, and flood guard in incoming/.
	bad := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))
	if err := os.WriteFile(filepath.Join(m.incoming, bad), []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.incoming, bad+".sha256"), []byte(moverSha([]byte("y"))+"  "+bad+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	writeMoverPair(t, m.incoming, oldKept, "overwrite-attempt")

	_, _ = m.run("--keep-days", "30", "--keep-min", "1", "--max-bytes-per-day", "5")
	got, err := os.ReadFile(filepath.Join(m.archive, oldKept))
	if err != nil || string(got) != "precious-archive" {
		t.Fatalf("archive %s altered or deleted: %q (err %v)", oldKept, got, err)
	}
}

func (m *moverEnv) runWithPath(binDir string, extraArgs ...string) (int, string) {
	m.t.Helper()
	args := append([]string{
		m.script,
		"--incoming", m.incoming,
		"--archive", m.archive,
		"--quarantine", m.quarantine,
	}, extraArgs...)
	cmd := exec.Command("bash", args...)
	cmd.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), string(out)
	}
	m.t.Fatalf("run %v: %v", args, err)
	return -1, ""
}

// F2: names dated > 1 day in the future are quarantined; retention uses archive/.index arrival time, not filename.
func TestBackupMover_FutureDatedRefusedAndArrivalRecordUsed(t *testing.T) {
	m := newMoverEnv(t)
	future := dumpNameAt(time.Now().UTC().Add(48 * time.Hour))
	writeMoverPair(t, m.incoming, future, "future-junk")

	// Old-named dump that arrives today must be treated as arriving today (kept by --keep-days 7),
	// while a dump that arrived 30 days ago (even with a newer-looking name within 1 day) is pruned.
	oldNameArrivesToday := dumpNameAt(time.Now().UTC().Add(-60 * 24 * time.Hour))
	writeMoverPair(t, m.incoming, oldNameArrivesToday, "arrived-today")

	arrivedLongAgo := dumpNameAt(time.Now().UTC().Add(-1 * time.Hour))
	writeMoverPair(t, m.archive, arrivedLongAgo, "arrived-30d-ago")
	longAgo := time.Now().UTC().Add(-30 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(m.archive, arrivedLongAgo), longAgo, longAgo)
	_ = os.Chtimes(filepath.Join(m.archive, arrivedLongAgo+".sha256"), longAgo, longAgo)

	code, out := m.run("--keep-days", "7", "--keep-weekly", "0", "--keep-min", "1")
	if code == 0 || !strings.Contains(out, "future-dated dump name refused") {
		t.Fatalf("expected non-zero and future-dated alert, got exit %d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.quarantine, future)); err != nil {
		t.Fatalf("future-dated dump not quarantined: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.archive, oldNameArrivesToday)); err != nil {
		t.Fatalf("dump that arrived today should be kept by arrival record: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.archive, arrivedLongAgo)); !os.IsNotExist(err) {
		t.Fatalf("dump that arrived 30d ago should have been pruned despite recent name")
	}
}

// F3: crash after moving .sha256 first (leaving .dump in incoming/) is repaired on next run.
func TestBackupMover_CrashMidMoveSha256First(t *testing.T) {
	m := newMoverEnv(t)
	n := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	writeMoverPair(t, m.incoming, n, "crash-body")
	if err := os.Rename(filepath.Join(m.incoming, n+".sha256"), filepath.Join(m.archive, n+".sha256")); err != nil {
		t.Fatal(err)
	}
	code, out := m.run()
	if code != 0 || !strings.Contains(out, "repaired: moved "+n+" to archive") {
		t.Fatalf("repair exit %d %q, want 0 and repaired message", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.archive, n)); err != nil {
		t.Fatalf("repaired dump missing from archive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.incoming, n)); !os.IsNotExist(err) {
		t.Fatalf("repaired dump still in incoming")
	}
}

// F5: post-move checksum mismatch quarantines the archived copy so a later valid send is accepted.
func TestBackupMover_PostMoveChecksumMismatchQuarantined(t *testing.T) {
	m := newMoverEnv(t)
	n := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	writeMoverPair(t, m.incoming, n, "good-bytes")

	// Wrap mv in PATH so moving the dump into archive corrupts its contents on the first run.
	binDir := t.TempDir()
	marker := filepath.Join(binDir, "corrupt-once")
	if err := os.WriteFile(marker, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	mvWrap := "#!/usr/bin/env bash\n" +
		"/usr/bin/mv \"$@\"\n" +
		"rc=$?\n" +
		"if [ -f " + marker + " ] && [[ \"${*}\" == *\"" + filepath.Join(m.archive, n) + "\"* ]] && [[ \"${*}\" != *\".sha256\"* ]]; then\n" +
		"  rm -f " + marker + "\n" +
		"  printf 'CORRUPT' > " + filepath.Join(m.archive, n) + "\n" +
		"fi\n" +
		"exit $rc\n"
	if err := os.WriteFile(filepath.Join(binDir, "mv"), []byte(mvWrap), 0o755); err != nil {
		t.Fatal(err)
	}

	code, out := m.runWithPath(binDir)
	if code == 0 || !strings.Contains(out, "archived checksum mismatch after move") {
		t.Fatalf("expected post-move mismatch alert, got exit %d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.archive, n)); !os.IsNotExist(err) {
		t.Fatalf("corrupt dump left in archive")
	}
	if _, err := os.Stat(filepath.Join(m.quarantine, n)); err != nil {
		t.Fatalf("corrupt dump not quarantined: %v", err)
	}

	// Subsequent valid send of the same name must now be accepted.
	writeMoverPair(t, m.incoming, n, "good-bytes")
	code, out = m.run()
	if code != 0 || !strings.Contains(out, "archived: "+n) {
		t.Fatalf("resend after quarantine failed: exit %d %q", code, out)
	}
}

// F6: quarantine age limit prunes old items with alert; size cap alerts without deleting younger items.
func TestBackupMover_QuarantineCapAndAgeLimit(t *testing.T) {
	m := newMoverEnv(t)
	youngQ := filepath.Join(m.quarantine, "young.dump")
	oldQ := filepath.Join(m.quarantine, "old.dump")
	if err := os.WriteFile(youngQ, []byte(strings.Repeat("y", 50)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldQ, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-35 * 24 * time.Hour)
	_ = os.Chtimes(oldQ, oldTime, oldTime)

	code, out := m.run("--quarantine-max-days", "30", "--quarantine-max-bytes", "20")
	if code == 0 || !strings.Contains(out, "quarantine age limit hit") || !strings.Contains(out, "quarantine over size cap") {
		t.Fatalf("expected age + size alerts, got exit %d %q", code, out)
	}
	if _, err := os.Stat(oldQ); !os.IsNotExist(err) {
		t.Fatalf("old quarantine item should have been pruned")
	}
	if _, err := os.Stat(youngQ); err != nil {
		t.Fatalf("young quarantine item must never be deleted even when over size cap: %v", err)
	}
}

// F7: lone .sha256 waits --orphan-hours before quarantine, same as lone .dump.
func TestBackupMover_LoneSha256WaitsOrphanHours(t *testing.T) {
	m := newMoverEnv(t)
	fresh := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	old := dumpNameAt(time.Now().UTC().Add(-48 * time.Hour))
	if err := os.WriteFile(filepath.Join(m.incoming, fresh+".sha256"), []byte(moverSha([]byte("a"))+"  "+fresh+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	oldShaPath := filepath.Join(m.incoming, old+".sha256")
	if err := os.WriteFile(oldShaPath, []byte(moverSha([]byte("b"))+"  "+old+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-25 * time.Hour)
	_ = os.Chtimes(oldShaPath, oldTime, oldTime)

	code, out := m.run("--orphan-hours", "24")
	if code == 0 || !strings.Contains(out, "quarantined: "+old+".sha256") {
		t.Fatalf("expected old lone sha256 quarantined, got exit %d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.incoming, fresh+".sha256")); err != nil {
		t.Fatalf("fresh lone sha256 should remain in incoming: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.quarantine, old+".sha256")); err != nil {
		t.Fatalf("old lone sha256 missing from quarantine: %v", err)
	}
}

// Catches surviving mutant `mv -n` -> `mv -f`: a file planted in archive/ after the duplicate check
// must not be overwritten by mv.
func TestBackupMover_NoOverwriteCatchesMvF(t *testing.T) {
	m := newMoverEnv(t)
	n := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	writeMoverPair(t, m.incoming, n, "attacker-overwrite")

	binDir := t.TempDir()
	planted := filepath.Join(m.archive, n)
	statWrap := "#!/usr/bin/env bash\n" +
		"if [ \"$1\" = \"-c\" ] && [ \"$2\" = \"%s\" ] && [ \"$4\" = \"" + filepath.Join(m.incoming, n) + "\" ]; then\n" +
		"  printf 'precious-archive' > " + planted + "\n" +
		"fi\n" +
		"exec /usr/bin/stat \"$@\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "stat"), []byte(statWrap), 0o755); err != nil {
		t.Fatal(err)
	}

	code, _ := m.runWithPath(binDir)
	if code == 0 {
		t.Fatalf("expected non-zero when archive file appeared before mv -n")
	}
	got, err := os.ReadFile(planted)
	if err != nil || string(got) != "precious-archive" {
		t.Fatalf("archive file overwritten! got %q (err %v), want precious-archive", got, err)
	}
}

// G1(a): impossible date matching the dump name pattern is quarantined and does not stop later dumps or retention.
func TestBackupMover_ImpossibleDateDoesNotBlockQueueOrRetention(t *testing.T) {
	m := newMoverEnv(t)
	oldArc := dumpNameAt(time.Now().UTC().Add(-20 * 24 * time.Hour))
	writeMoverPair(t, m.archive, oldArc, "old-archive")
	oldTime := time.Now().Add(-20 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(m.archive, oldArc), oldTime, oldTime)
	_ = os.Chtimes(filepath.Join(m.archive, oldArc+".sha256"), oldTime, oldTime)

	badDate := "minicloud-20261399T999999Z-schema17.dump"
	writeMoverPair(t, m.incoming, badDate, "impossible-date-body")
	good := dumpNameAt(time.Now().UTC().Add(-1 * time.Hour))
	writeMoverPair(t, m.incoming, good, "good-body")

	t1 := time.Now().Add(-10 * time.Minute)
	t2 := time.Now().Add(-5 * time.Minute)
	_ = os.Chtimes(filepath.Join(m.incoming, badDate+".sha256"), t1, t1)
	_ = os.Chtimes(filepath.Join(m.incoming, good+".sha256"), t2, t2)

	code, out := m.run("--keep-days", "7", "--keep-weekly", "0", "--keep-min", "1")
	if code == 0 {
		t.Fatalf("expected non-zero exit on impossible date, got 0 %q", out)
	}
	if _, err := os.Stat(filepath.Join(m.quarantine, badDate)); err != nil {
		t.Fatalf("impossible-date dump not quarantined: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.archive, good)); err != nil {
		t.Fatalf("good dump after impossible-date dump was not archived: %v\noutput:\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(m.archive, oldArc)); !os.IsNotExist(err) {
		t.Fatalf("retention did not run after impossible-date dump")
	}
}

// G1(b): unreadable dump (mode 000) is quarantined and does not stop later dumps or retention.
func TestBackupMover_UnreadableDumpDoesNotBlockQueueOrRetention(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("skipping unreadable-dump test: running as root")
	}
	m := newMoverEnv(t)
	oldArc := dumpNameAt(time.Now().UTC().Add(-20 * 24 * time.Hour))
	writeMoverPair(t, m.archive, oldArc, "old-archive")
	oldTime := time.Now().Add(-20 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(m.archive, oldArc), oldTime, oldTime)
	_ = os.Chtimes(filepath.Join(m.archive, oldArc+".sha256"), oldTime, oldTime)

	unreadable := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))
	writeMoverPair(t, m.incoming, unreadable, "secret-unreadable")
	if err := os.Chmod(filepath.Join(m.incoming, unreadable), 0o000); err != nil {
		t.Fatal(err)
	}
	good := dumpNameAt(time.Now().UTC().Add(-1 * time.Hour))
	writeMoverPair(t, m.incoming, good, "good-body")

	t1 := time.Now().Add(-10 * time.Minute)
	t2 := time.Now().Add(-5 * time.Minute)
	_ = os.Chtimes(filepath.Join(m.incoming, unreadable+".sha256"), t1, t1)
	_ = os.Chtimes(filepath.Join(m.incoming, good+".sha256"), t2, t2)

	code, out := m.run("--keep-days", "7", "--keep-weekly", "0", "--keep-min", "1")
	if code == 0 {
		t.Fatalf("expected non-zero exit on unreadable dump, got 0 %q", out)
	}
	if _, err := os.Stat(filepath.Join(m.quarantine, unreadable)); err != nil {
		t.Fatalf("unreadable dump not quarantined: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.archive, good)); err != nil {
		t.Fatalf("good dump after unreadable dump was not archived: %v\noutput:\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(m.archive, oldArc)); !os.IsNotExist(err) {
		t.Fatalf("retention did not run after unreadable dump")
	}
}

// G1(c): .sha256 already in archive/ without its dump when pair is re-sent.
func TestBackupMover_ArchiveSha256OnlyCollisionAndRepair(t *testing.T) {
	t.Run("matching_checksum_completes_pair", func(t *testing.T) {
		m := newMoverEnv(t)
		oldArc := dumpNameAt(time.Now().UTC().Add(-20 * 24 * time.Hour))
		writeMoverPair(t, m.archive, oldArc, "old-archive")
		oldTime := time.Now().Add(-20 * 24 * time.Hour)
		_ = os.Chtimes(filepath.Join(m.archive, oldArc), oldTime, oldTime)
		_ = os.Chtimes(filepath.Join(m.archive, oldArc+".sha256"), oldTime, oldTime)

		c := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))
		cBody := "crash-pair-body"
		if err := os.WriteFile(filepath.Join(m.archive, c+".sha256"), []byte(moverSha([]byte(cBody))+"  "+c+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		writeMoverPair(t, m.incoming, c, cBody)

		good := dumpNameAt(time.Now().UTC().Add(-1 * time.Hour))
		writeMoverPair(t, m.incoming, good, "good-body")

		t1 := time.Now().Add(-10 * time.Minute)
		t2 := time.Now().Add(-5 * time.Minute)
		_ = os.Chtimes(filepath.Join(m.incoming, c+".sha256"), t1, t1)
		_ = os.Chtimes(filepath.Join(m.incoming, good+".sha256"), t2, t2)

		code, out := m.run("--keep-days", "7", "--keep-weekly", "0", "--keep-min", "1")
		if code != 0 {
			t.Fatalf("expected exit 0 when archive sha256 matches incoming pair, got %d %q", code, out)
		}
		got, err := os.ReadFile(filepath.Join(m.archive, c))
		if err != nil || string(got) != cBody {
			t.Fatalf("repaired archive dump = %q (err %v), want %q", got, err, cBody)
		}
		if _, err := os.Stat(filepath.Join(m.incoming, c+".sha256")); !os.IsNotExist(err) {
			t.Fatalf("incoming %s.sha256 not cleaned up", c)
		}
		if _, err := os.Stat(filepath.Join(m.archive, good)); err != nil {
			t.Fatalf("good dump not archived: %v", err)
		}
		if _, err := os.Stat(filepath.Join(m.archive, oldArc)); !os.IsNotExist(err) {
			t.Fatalf("retention did not run")
		}
	})

	t.Run("different_checksum_quarantines_without_overwrite", func(t *testing.T) {
		m := newMoverEnv(t)
		c := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))
		origSha := moverSha([]byte("original-c-body")) + "  " + c + "\n"
		if err := os.WriteFile(filepath.Join(m.archive, c+".sha256"), []byte(origSha), 0o600); err != nil {
			t.Fatal(err)
		}
		writeMoverPair(t, m.incoming, c, "tampered-c-body")

		good := dumpNameAt(time.Now().UTC().Add(-1 * time.Hour))
		writeMoverPair(t, m.incoming, good, "good-body")

		t1 := time.Now().Add(-10 * time.Minute)
		t2 := time.Now().Add(-5 * time.Minute)
		_ = os.Chtimes(filepath.Join(m.incoming, c+".sha256"), t1, t1)
		_ = os.Chtimes(filepath.Join(m.incoming, good+".sha256"), t2, t2)

		code, out := m.run()
		if code == 0 {
			t.Fatalf("expected non-zero exit on archive sha256 mismatch, got 0 %q", out)
		}
		gotSha, err := os.ReadFile(filepath.Join(m.archive, c+".sha256"))
		if err != nil || string(gotSha) != origSha {
			t.Fatalf("archive sha256 was overwritten: %q (err %v)", gotSha, err)
		}
		if _, err := os.Stat(filepath.Join(m.archive, c)); !os.IsNotExist(err) {
			t.Fatalf("tampered dump reached archive")
		}
		if _, err := os.Stat(filepath.Join(m.quarantine, c)); err != nil {
			t.Fatalf("tampered dump not quarantined: %v", err)
		}
		if _, err := os.Stat(filepath.Join(m.quarantine, c+".sha256")); err != nil {
			t.Fatalf("tampered sha256 not quarantined: %v", err)
		}
		if _, err := os.Stat(filepath.Join(m.archive, good)); err != nil {
			t.Fatalf("good dump not archived after sha256 mismatch: %v", err)
		}
	})
}

// G1: a file vanishing between listing and checksum must not stop the run.
func TestBackupMover_VanishedFileMidRunDoesNotStopRun(t *testing.T) {
	m := newMoverEnv(t)
	vanish := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))
	writeMoverPair(t, m.incoming, vanish, "vanishing-body")
	good := dumpNameAt(time.Now().UTC().Add(-1 * time.Hour))
	writeMoverPair(t, m.incoming, good, "good-body")

	t1 := time.Now().Add(-10 * time.Minute)
	t2 := time.Now().Add(-5 * time.Minute)
	_ = os.Chtimes(filepath.Join(m.incoming, vanish+".sha256"), t1, t1)
	_ = os.Chtimes(filepath.Join(m.incoming, good+".sha256"), t2, t2)

	binDir := t.TempDir()
	shaWrap := "#!/usr/bin/env bash\n" +
		"for arg in \"$@\"; do\n" +
		"  if [ \"$arg\" = \"" + filepath.Join(m.incoming, vanish) + "\" ]; then\n" +
		"    rm -f -- \"" + filepath.Join(m.incoming, vanish) + "\"\n" +
		"  fi\n" +
		"done\n" +
		"exec /usr/bin/sha256sum \"$@\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "sha256sum"), []byte(shaWrap), 0o755); err != nil {
		t.Fatal(err)
	}

	code, out := m.runWithPath(binDir)
	if code == 0 {
		t.Fatalf("expected non-zero exit when file vanished mid-run, got 0 %q", out)
	}
	if _, err := os.Stat(filepath.Join(m.archive, good)); err != nil {
		t.Fatalf("good dump after vanished dump was not archived: %v\noutput:\n%s", err, out)
	}
}

// G2: quarantine age counts from the moment of quarantine, not the sender's mtime.
func TestBackupMover_QuarantineAgeCountsFromQuarantineTime(t *testing.T) {
	m := newMoverEnv(t)
	bad := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))
	if err := os.WriteFile(filepath.Join(m.incoming, bad), []byte("bad-data"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.incoming, bad+".sha256"), []byte(moverSha([]byte("other"))+"  "+bad+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	// Sender sets a 40-day-old mtime on both files.
	oldTime := time.Now().Add(-40 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(m.incoming, bad), oldTime, oldTime)
	_ = os.Chtimes(filepath.Join(m.incoming, bad+".sha256"), oldTime, oldTime)

	// Also place a symlink target outside quarantine to verify quarantine_file never touches through a symlink.
	target := filepath.Join(t.TempDir(), "outside-target")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(target, oldTime, oldTime)
	symName := dumpNameAt(time.Now().UTC().Add(-3 * time.Hour))
	if err := os.Symlink(target, filepath.Join(m.incoming, symName)); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(m.incoming, symName+".sha256"), []byte(moverSha([]byte("x"))+"  "+symName+"\n"), 0o640)

	code, out := m.run("--quarantine-max-days", "30")
	if code == 0 {
		t.Fatalf("expected non-zero exit, got 0 %q", out)
	}
	qDump := filepath.Join(m.quarantine, bad)
	fi, err := os.Stat(qDump)
	if err != nil {
		t.Fatalf("old-mtime bad file was deleted in the same run instead of staying in quarantine: %v", err)
	}
	if time.Since(fi.ModTime()) > 2*time.Minute {
		t.Fatalf("quarantined file mtime %v was not reset to now", fi.ModTime())
	}
	tfi, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(tfi.ModTime()) < 30*24*time.Hour {
		t.Fatalf("quarantine_file touched target through symlink! target mtime=%v", tfi.ModTime())
	}

	// Only after the quarantined item itself ages past 30 days is it pruned.
	_ = os.Chtimes(qDump, oldTime, oldTime)
	_ = os.Chtimes(filepath.Join(m.quarantine, bad+".sha256"), oldTime, oldTime)
	code, out = m.run("--quarantine-max-days", "30")
	if code != 0 {
		t.Fatalf("expected exit 0 on pruning aged quarantine item, got %d %q", code, out)
	}
	if _, err := os.Stat(qDump); !os.IsNotExist(err) {
		t.Fatalf("aged quarantine item should have been pruned")
	}
}
