package worker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

// The worker-side kill switch (ADR-0028 Section 21, slice V3-5j).

const (
	// DistrustMarkerFile in the node state directory stops the worker (Section 21.2 step 2).
	DistrustMarkerFile = "DISTRUSTED"
	// DistrustedCAsFile lists the DER SHA-256 of every distrusted CA certificate; it only grows.
	DistrustedCAsFile = "distrusted-cas"
	// ExitDistrusted is the worker's exit status when distrusted (EX_CONFIG); the unit template's
	// RestartPreventExitStatus=78 keeps systemd from restarting it.
	ExitDistrusted = 78
	// MaxDistrustReasonBytes bounds --reason, which is stored one line per certificate.
	MaxDistrustReasonBytes = 200
)

// markerCheckInterval is how often a running agent stats the marker (Section 21.2) [placeholder].
var markerCheckInterval = time.Second

// distrustStep is a test seam called after each write or removal of Distrust; an error stops it
// there, as a crash would.
var distrustStep = func(step string) error { return nil }

// distrustFault is a test seam called before each write or removal of Distrust ("list", "marker",
// "empty-marker", "remove <file>"); an error makes that one operation fail, as a full disk would.
var distrustFault = func(op string) error { return nil }

// errDistrustedSend is what the agent's transport returns for every request once distrusted.
var errDistrustedSend = errors.New("worker distrusted: nothing more is sent to the coordinator")

// ErrDistrusted matches every *DistrustedError with errors.Is.
var ErrDistrusted = errors.New("worker distrusted")

// DistrustedError stops the worker with ExitDistrusted. Time and Reason come from the marker or the
// matching distrusted-cas line.
type DistrustedError struct{ Time, Reason string }

func (e *DistrustedError) Error() string {
	return fmt.Sprintf("worker distrusted: %s %s; re-enroll with a new CA (worker enroll)", e.Time, e.Reason)
}

func (e *DistrustedError) Is(target error) bool { return target == ErrDistrusted }

// CAFingerprints returns the hex SHA-256 of the DER bytes of every certificate in pemData, in file
// order. Text between blocks, line breaks and non-certificate blocks do not change the result.
func CAFingerprints(pemData []byte) []string {
	var fps []string
	for {
		var b *pem.Block
		b, pemData = pem.Decode(pemData)
		if b == nil {
			return fps
		}
		if b.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(c.Raw)
		fps = append(fps, hex.EncodeToString(sum[:]))
	}
}

// distrustLine is one line of distrusted-cas or the marker: "<fingerprint> <UTC time> <reason>".
type distrustLine struct{ fp, time, reason string }

func parseDistrustLines(data []byte) []distrustLine {
	var out []distrustLine
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), " ", 3)
		if len(f) < 2 {
			continue
		}
		l := distrustLine{fp: f[0], time: f[1]}
		if len(f) == 3 {
			l.reason = f[2]
		}
		out = append(out, l)
	}
	return out
}

// ValidateDistrustReason refuses a reason that would break the one-line-per-certificate format.
func ValidateDistrustReason(r string) error {
	if len(r) > MaxDistrustReasonBytes || !utf8.ValidString(r) || strings.IndexFunc(r, unicode.IsControl) >= 0 {
		return fmt.Errorf("--reason must be at most %d bytes of printable UTF-8 on one line", MaxDistrustReasonBytes)
	}
	return nil
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// identityFiles are the node key and certificate in dir plus any override paths, each with its
// half-finished renewal file (enroll.go writeNodePair), key files first.
func identityFiles(dir string, overrides ...string) []string {
	keys := []string{filepath.Join(dir, "node.key")}
	certs := []string{filepath.Join(dir, "node.crt")}
	for _, o := range overrides {
		if o != "" {
			certs = append(certs, o) // the order of removal does not matter for an override
		}
	}
	var out []string
	for _, p := range append(keys, certs...) {
		out = append(out, p, p+pendingSuffix)
	}
	return out
}

// Distrust is `worker distrust` (ADR-0028 Section 21.2 steps 0 to 4); every step is safe to repeat.
// overrides are MINICLOUD_NODE_CERT_FILE and MINICLOUD_NODE_KEY_FILE when set: they are part of the
// node identity too. It writes nothing when it refuses (step 0). In an emergency it does as much as it
// can: a failed write or removal is recorded, every later step still runs, failed writes are retried
// once after the removals, and the returned error names every step that still failed.
func Distrust(stateDir, caFile, reason string, overrides []string, now time.Time, out io.Writer) error {
	if reason == "" {
		reason = "no reason given"
	}
	if err := ValidateDistrustReason(reason); err != nil {
		return err
	}
	fmt.Fprintf(out, "state directory: %s\nCA file: %s\n", stateDir, caFile)
	marker := filepath.Join(stateDir, DistrustMarkerFile)
	listPath := filepath.Join(stateDir, DistrustedCAsFile)
	files := identityFiles(stateDir, overrides...)
	// Step 0: a directory with no identity, no marker and no list is the wrong one. Only distrust
	// writes distrusted-cas, so it also marks the right directory after a run that could not write
	// the marker but did remove the identity.
	found := exists(marker) || exists(listPath)
	for _, f := range files {
		found = found || exists(f)
	}
	if !found {
		return fmt.Errorf("no node identity in %s; pass the service's --state-dir", stateDir)
	}
	if caFile == "" {
		return errors.New("no CA file: pass --ca-file or set MINICLOUD_CA_FILE")
	}
	raw, err := os.ReadFile(caFile)
	if err != nil {
		return fmt.Errorf("CA file: %w", err)
	}
	fps := CAFingerprints(raw)
	if len(fps) == 0 {
		return fmt.Errorf("CA file %s holds no parsable certificate", caFile)
	}
	stamp := now.UTC().Format(time.RFC3339)
	var lines bytes.Buffer
	for _, fp := range fps {
		lines.WriteString(fp + " " + stamp + " " + reason + "\n")
	}

	// Step 1: append each fingerprint not yet listed.
	writeList := func() error {
		old, err := os.ReadFile(listPath)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		listed := map[string]bool{}
		for _, l := range parseDistrustLines(old) {
			listed[l.fp] = true
		}
		var add bytes.Buffer
		if len(old) > 0 && old[len(old)-1] != '\n' {
			add.WriteByte('\n') // end a line an earlier failed append left half written
		}
		for _, fp := range fps {
			if !listed[fp] {
				listed[fp] = true
				add.WriteString(fp + " " + stamp + " " + reason + "\n")
			}
		}
		if add.Len() == 0 {
			return nil
		}
		if err := distrustFault("list"); err != nil {
			return err
		}
		return appendSync(listPath, add.Bytes())
	}
	// Step 2: the marker; an earlier full one is kept, so a second run changes nothing. If the full
	// marker cannot be written, an empty one still stops the worker (markerError fails closed).
	writeMarker := func() error {
		if info, err := os.Lstat(marker); err == nil && (info.Size() > 0 || !info.Mode().IsRegular()) {
			return nil
		}
		err := distrustFault("marker")
		if err == nil {
			err = pki.WriteFile(marker, lines.Bytes(), 0o600, true)
		}
		if err != nil && !exists(marker) {
			if eerr := distrustFault("empty-marker"); eerr == nil {
				pki.WriteFile(marker, nil, 0o600, true) // best effort; err already reports the step
			}
		}
		return err
	}
	failed := map[string]error{}
	if err := writeList(); err != nil {
		failed["recording the distrusted CA in "+listPath] = err
	}
	if err := distrustStep("list-written"); err != nil {
		return err
	}
	if err := writeMarker(); err != nil {
		failed["writing "+marker] = err
	}
	if err := distrustStep("marker-written"); err != nil {
		return err
	}
	// Step 3: destroy the node identity. node.crt goes last: it is public, so when no marker and no
	// list could be written it is kept as the sign of the right directory for the next run (step 0).
	cert := filepath.Join(stateDir, "node.crt")
	remove := func(f string) error {
		if err := distrustFault("remove " + filepath.Base(f)); err != nil {
			failed["removing "+f] = err
		} else if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed["removing "+f] = err
		}
		return distrustStep("removed " + filepath.Base(f))
	}
	for _, f := range files {
		if f != cert {
			if err := remove(f); err != nil {
				return err
			}
		}
	}
	// The removals freed a little space: retry the failed writes once.
	for step, retry := range map[string]func() error{"recording the distrusted CA in " + listPath: writeList, "writing " + marker: writeMarker} {
		if failed[step] != nil {
			if err := retry(); err != nil {
				failed[step] = err
			} else {
				delete(failed, step)
			}
		}
	}
	if exists(marker) || exists(listPath) {
		if err := remove(cert); err != nil {
			return err
		}
	} else if exists(cert) {
		failed["removing "+cert] = errors.New("kept (public, useless without node.key) so the next run finds this directory")
	}
	if len(failed) > 0 {
		var msg []string
		for step, err := range failed {
			msg = append(msg, "  "+step+": "+err.Error())
		}
		slices.Sort(msg)
		return fmt.Errorf("%d step(s) failed:\n%s\nThe worker may still be running. Now: stop the service (systemctl stop <worker-unit>), "+
			"free disk space, then run this same command again", len(msg), strings.Join(msg, "\n"))
	}
	// Step 4.
	fmt.Fprintf(out, "distrusted %d CA certificate(s), wrote %s, deleted the node key and certificate.\n"+
		"The worker exits with status 78 within about a second and will not start again.\n"+
		"Undo: install the NEW ca.crt, create an enrollment token on the rebuilt coordinator, then run\n"+
		"  worker enroll --token-file <file>\n"+
		"There is no undistrust: this CA stays refused (ADR-0028 Section 21.4).\n", len(fps), marker)
	return nil
}

func appendSync(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// markerError reads the marker in stateDir: nil when there is none. A marker that exists but cannot
// be read still stops the worker (fail closed).
func markerError(stateDir string) *DistrustedError {
	p := filepath.Join(stateDir, DistrustMarkerFile)
	if !exists(p) {
		return nil
	}
	data, _ := os.ReadFile(p)
	if ls := parseDistrustLines(data); len(ls) > 0 {
		return &DistrustedError{Time: ls[0].time, Reason: ls[0].reason}
	}
	return &DistrustedError{Time: "unknown", Reason: "(marker " + p + " unreadable)"}
}

// distrustedCA returns the distrusted-cas line of the first certificate in caFile that is listed, or
// nil. A list that exists but cannot be read counts as distrusting (fail closed); a CA file that
// cannot be read has no certificate to match (the TLS setup then fails on its own).
func distrustedCA(stateDir, caFile string) *DistrustedError {
	list, err := os.ReadFile(filepath.Join(stateDir, DistrustedCAsFile))
	if errors.Is(err, fs.ErrNotExist) || caFile == "" {
		return nil
	}
	if err != nil {
		return &DistrustedError{Time: "unknown", Reason: "(" + DistrustedCAsFile + " unreadable)"}
	}
	raw, err := os.ReadFile(caFile)
	if err != nil {
		return nil
	}
	byFP := map[string]distrustLine{}
	for _, l := range parseDistrustLines(list) {
		if _, dup := byFP[l.fp]; !dup {
			byFP[l.fp] = l
		}
	}
	for _, fp := range CAFingerprints(raw) {
		if l, ok := byFP[fp]; ok {
			return &DistrustedError{Time: l.time, Reason: l.reason}
		}
	}
	return nil
}

// CheckDistrusted is the startup check (Section 21.2): a marker in stateDir, or any certificate of
// caFile on distrusted-cas, returns a *DistrustedError. It makes no network call.
func CheckDistrusted(stateDir, caFile string) error {
	if e := markerError(stateDir); e != nil {
		return e
	}
	if e := distrustedCA(stateDir, caFile); e != nil {
		return e
	}
	return nil
}

// distrustSeen reports whether the agent is distrusted, statting the marker if it does not know yet.
// The first sighting records the error and stops Run; from then on nothing more is sent.
func (a *Agent) distrustSeen() bool {
	if a.distrusted.Load() != nil {
		return true
	}
	if a.markerDir == "" {
		return false
	}
	e := markerError(a.markerDir)
	if e == nil {
		return false
	}
	if a.distrusted.CompareAndSwap(nil, e) {
		slog.Error(e.Error())
		if a.stopRun != nil {
			a.stopRun()
		}
	}
	return true
}

// watchMarker stats the marker every markerCheckInterval until it appears or ctx ends. It uses the
// real clock, not a.clock: it is a plain file check, not a lease timer, and an extra a.clock timer
// would change what the fake-clock tests of Run count.
func (a *Agent) watchMarker(ctx context.Context) {
	t := time.NewTicker(markerCheckInterval)
	defer t.Stop()
	for !a.distrustSeen() {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// distrustGate refuses every request once the worker is distrusted. It stats the marker before each
// request as well as once a second, so nothing leaves after the marker appears.
type distrustGate struct {
	base http.RoundTripper
	a    *Agent
}

func (g distrustGate) RoundTrip(r *http.Request) (*http.Response, error) {
	if g.a.distrustSeen() {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, errDistrustedSend
	}
	return g.base.RoundTrip(r)
}

// CloseIdleConnections keeps http.Client.CloseIdleConnections working through the gate.
func (g distrustGate) CloseIdleConnections() {
	if c, ok := g.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}
