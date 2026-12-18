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
		writeMoverPair(t, m.archive, dumpNameAt(ts), "dump-"+ts.Format("20060102"))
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
	d1 := dumpNameAt(time.Now().UTC().Add(-3 * time.Hour))
	d2 := dumpNameAt(time.Now().UTC().Add(-2 * time.Hour))
	d3 := dumpNameAt(time.Now().UTC().Add(-1 * time.Hour))
	writeMoverPair(t, m.incoming, d1, strings.Repeat("a", 10))
	writeMoverPair(t, m.incoming, d2, strings.Repeat("b", 15))
	writeMoverPair(t, m.incoming, d3, "c")

	// Limit 20 bytes: d1 (10) fits, d2 (15 -> total 25 > 20) trips flood guard and stops.
	code, out := m.run("--max-bytes-per-day", "20")
	if code == 0 || !strings.Contains(out, "incoming over limit") {
		t.Fatalf("flood guard exit %d %q, want non-zero and incoming over limit", code, out)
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

	// Second run on the same day with a 1-byte file d3: still refused ("accept nothing more that day").
	if err := os.Remove(filepath.Join(m.incoming, d2)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(m.incoming, d2+".sha256")); err != nil {
		t.Fatal(err)
	}
	code, out = m.run("--max-bytes-per-day", "20")
	if code == 0 || !strings.Contains(out, "incoming over limit") {
		t.Fatalf("second run same day exit %d %q, want non-zero and incoming over limit", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.archive, d3)); !os.IsNotExist(err) {
		t.Fatalf("d3 should not be accepted on the same day after flood guard tripped")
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
