package integration_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lexists(t *testing.T, p string) bool {
	t.Helper()
	_, err := os.Lstat(p)
	return err == nil
}

// F1 (audit): one oversized, early-sorting dump must not block every later real dump forever.
func TestBackupMoverAudit_OversizedEarlyFileDoesNotBlockLaterDumps(t *testing.T) {
	m := newMoverEnv(t)
	huge := "minicloud-20000101T000000Z-schema1.dump"
	writeMoverPair(t, m.incoming, huge, strings.Repeat("h", 100))
	real := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	writeMoverPair(t, m.incoming, real, "real")
	m.run("--max-bytes-per-day", "50")
	if !lexists(t, filepath.Join(m.archive, real)) {
		t.Fatalf("real dump not archived: head-of-line blocked by oversized %s", huge)
	}
}

// F2 (audit): future-dated junk with valid checksums must not evict real old dumps.
func TestBackupMoverAudit_FutureDatedJunkDoesNotEvictRealDumps(t *testing.T) {
	m := newMoverEnv(t)
	old := dumpNameAt(time.Now().UTC().Add(-30 * 24 * time.Hour))
	writeMoverPair(t, m.archive, old, "real-old")
	for i := 0; i < 3; i++ {
		writeMoverPair(t, m.incoming, dumpNameAt(time.Now().UTC().Add(time.Duration(10+i)*365*24*time.Hour)), "junk"+string(rune('a'+i)))
	}
	m.run("--keep-days", "7", "--keep-weekly", "0", "--keep-min", "3")
	if !lexists(t, filepath.Join(m.archive, old)) {
		t.Fatalf("real old dump evicted by future-dated junk filling keep-min")
	}
}

// F3 (audit): crash between the two mv calls leaves the dump archived and the .sha256 in incoming.
func TestBackupMoverAudit_CrashMidMoveKeepsChecksumWithDump(t *testing.T) {
	m := newMoverEnv(t)
	n := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	writeMoverPair(t, m.archive, n, "body")
	if err := os.Rename(filepath.Join(m.archive, n+".sha256"), filepath.Join(m.incoming, n+".sha256")); err != nil {
		t.Fatal(err)
	}
	m.run()
	if !lexists(t, filepath.Join(m.archive, n+".sha256")) {
		t.Fatalf("archive has %s without its .sha256 (checksum quarantined: %v)", n, lexists(t, filepath.Join(m.quarantine, n+".sha256")))
	}
}

// F4 (audit): a symlink in incoming/ must not end up in archive/.
func TestBackupMoverAudit_SymlinkNotArchived(t *testing.T) {
	m := newMoverEnv(t)
	target := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(target, []byte("body"), 0o600); err != nil {
		t.Fatal(err)
	}
	n := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	if err := os.Symlink(target, filepath.Join(m.incoming, n)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.incoming, n+".sha256"), []byte(moverSha([]byte("body"))+"  "+n+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	m.run()
	if fi, err := os.Lstat(filepath.Join(m.archive, n)); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("symlink archived as %s", n)
	}
}

// Odd names (spaces, newline) are never archived and never abort the run.
func TestBackupMoverAudit_OddNamesQuarantined(t *testing.T) {
	m := newMoverEnv(t)
	for _, n := range []string{"minicloud-20260101T000000Z-schema1 .dump", "x\ny.dump"} {
		writeMoverPair(t, m.incoming, n, "z")
	}
	good := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	writeMoverPair(t, m.incoming, good, "g")
	m.run()
	ents, _ := os.ReadDir(m.archive)
	for _, e := range ents {
		if strings.ContainsAny(e.Name(), " \n") {
			t.Fatalf("odd name archived: %q", e.Name())
		}
	}
	if !lexists(t, filepath.Join(m.archive, good)) {
		t.Fatal("good dump not archived after odd names")
	}
}

// Retention across an ISO year boundary (2020-W53 / 2021-W01) and an archive smaller than keep-min.
func TestBackupMoverAudit_RetentionYearBoundaryAndSmallArchive(t *testing.T) {
	m := newMoverEnv(t)
	w1 := time.Date(2020, 12, 29, 10, 0, 0, 0, time.UTC) // 2020-W53
	w2 := time.Date(2021, 1, 4, 10, 0, 0, 0, time.UTC)   // 2021-W01
	w0 := time.Date(2020, 12, 21, 10, 0, 0, 0, time.UTC) // 2020-W52
	for _, ts := range []time.Time{w0, w1, w2} {
		n := dumpNameAt(ts)
		writeMoverPair(t, m.archive, n, "d")
		_ = os.Chtimes(filepath.Join(m.archive, n), ts, ts)
		_ = os.Chtimes(filepath.Join(m.archive, n+".sha256"), ts, ts)
	}
	// keep-days 0 so all are "old"; keep-weekly 2 keeps newest two ISO weeks: 2021-W01 and 2020-W53.
	m.run("--keep-days", "1", "--keep-weekly", "2", "--keep-min", "0")
	if !lexists(t, filepath.Join(m.archive, dumpNameAt(w2))) || !lexists(t, filepath.Join(m.archive, dumpNameAt(w1))) || lexists(t, filepath.Join(m.archive, dumpNameAt(w0))) {
		t.Fatal("ISO year boundary weekly selection wrong")
	}
	// Fewer dumps than keep-min: nothing deleted.
	m2 := newMoverEnv(t)
	writeMoverPair(t, m2.archive, dumpNameAt(w0), "d")
	m2.run("--keep-days", "1", "--keep-weekly", "0", "--keep-min", "28")
	if !lexists(t, filepath.Join(m2.archive, dumpNameAt(w0))) {
		t.Fatal("dump deleted though archive smaller than keep-min")
	}
}

// Daily counter from a previous UTC day resets.
func TestBackupMoverAudit_FloodStateResetsNextUTCDay(t *testing.T) {
	m := newMoverEnv(t)
	yesterday := time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02")
	if err := os.WriteFile(filepath.Join(m.archive, ".daily-bytes"), []byte(yesterday+" 999 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	writeMoverPair(t, m.incoming, n, "ok")
	m.run("--max-bytes-per-day", "10")
	if !lexists(t, filepath.Join(m.archive, n)) {
		t.Fatal("stale daily state not reset")
	}
}

// A dump exactly at the daily limit is accepted (mutant A6 `-gt` to `-ge` survived the builder's tests).
func TestBackupMoverAudit_FloodGuardAcceptsExactlyTheLimit(t *testing.T) {
	m := newMoverEnv(t)
	n := dumpNameAt(time.Now().UTC().Add(-time.Hour))
	writeMoverPair(t, m.incoming, n, strings.Repeat("e", 10))
	if code, out := m.run("--max-bytes-per-day", "10"); code != 0 || !lexists(t, filepath.Join(m.archive, n)) {
		t.Fatalf("exact-limit dump refused: exit %d %q", code, out)
	}
}
