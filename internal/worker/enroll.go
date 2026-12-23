package worker

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
)

// Node identity on the worker side (ADR-0025 Sections 4.4, 6.1 and 6.2, slice V3-2c).

// PendingStatusMaxBackoff caps the wait between GET /v1/enroll/status calls while the node is
// pending approval (Section 6.2 step 9) [Proposed; placeholder].
const PendingStatusMaxBackoff = 30 * time.Second

// pendingStatusBase is the first wait of that loop; a test seam.
var pendingStatusBase = 2 * time.Second

// ErrNodeRejected stops the worker: the coordinator answered 401 to its certificate.
var ErrNodeRejected = errors.New("the coordinator refused this node's certificate (rejected, revoked or expired); " +
	"enroll the node again: worker enroll --token-file <file>")

// NodeCredFiles returns the node certificate and key paths: MINICLOUD_NODE_CERT_FILE and
// MINICLOUD_NODE_KEY_FILE, else node.crt and node.key in the node state directory.
func NodeCredFiles(cfg *config.WorkerConfig) (certFile, keyFile string, err error) {
	certFile, keyFile = cfg.NodeCertFile, cfg.NodeKeyFile
	if certFile != "" && keyFile != "" {
		return certFile, keyFile, nil
	}
	dir, err := nodeStateDir(cfg)
	if err != nil {
		return "", "", err
	}
	if certFile == "" {
		certFile = filepath.Join(dir, "node.crt")
	}
	if keyFile == "" {
		keyFile = filepath.Join(dir, "node.key")
	}
	return certFile, keyFile, nil
}

func nodeStateDir(cfg *config.WorkerConfig) (string, error) {
	if cfg.NodeStateDir != "" {
		return cfg.NodeStateDir, nil
	}
	d, err := platform.DefaultStateDir()
	if err != nil {
		return "", fmt.Errorf("no node state directory can be resolved: %w", err)
	}
	return d, nil
}

// setupTLS builds the agent's transport (ADR-0025 Section 4.4): with an https coordinator URL, TLS 1.3
// against MINICLOUD_CA_FILE only, redirects refused, and the node certificate as the client
// certificate; with an http URL and no CA file nothing changes. It replaces the V3-2a process-wide
// http.DefaultTransport swap. The node's identity is the certificate's; with node reporting on, the
// stored node ID must be the same node.
func (a *Agent) setupTLS() error {
	rt, err := pki.ClientTransport(a.cfg.CoordinatorURL, a.cfg.CAFile)
	if err != nil || rt == nil {
		return err
	}
	certFile, keyFile, err := NodeCredFiles(a.cfg)
	if err != nil {
		return err
	}
	cert, err := loadNodePair(certFile, keyFile)
	if err != nil {
		return fmt.Errorf("node certificate: %w (enroll this node first: worker enroll --token-file <file>)", err)
	}
	id, ok := pki.NodeIDFromCert(cert.Leaf)
	if !ok {
		return fmt.Errorf("node certificate %s names no node", certFile)
	}
	if a.cfg.NodeReportingEnabled {
		dir, err := nodeStateDir(a.cfg)
		if err != nil {
			return err
		}
		if stored, err := platform.LoadOrCreateNodeID(dir); err != nil || stored != id {
			return fmt.Errorf("the node ID in %s is not the node of certificate %s (err %v)", dir, certFile, err)
		}
	}
	a.nodeCert.Store(cert)
	if rt, err = pki.NodeClientTransportFunc(a.cfg.CoordinatorURL, a.cfg.CAFile, a.nodeCert.Load); err != nil {
		return err
	}
	// RA-6: every URL tried goes through the gate, so nothing reaches any URL after a distrust.
	a.httpClient.Transport = pki.WrapAttempts(rt, func(b http.RoundTripper) http.RoundTripper {
		return distrustGate{rejectWatch{b, a}, a}
	})
	return nil
}

// rejectWatch ends the agent's run on the first 401: with mTLS a 401 means the coordinator no longer
// accepts this node's certificate, so retrying cannot succeed (orchestrator decision, V3-2c fix round 1).
type rejectWatch struct {
	base http.RoundTripper
	a    *Agent
}

func (w rejectWatch) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := w.base.RoundTrip(r)
	if err == nil && resp.StatusCode == http.StatusUnauthorized && w.a.stopRun != nil {
		w.a.rejected.Store(true)
		w.a.stopRun()
	}
	return resp, err
}

// enrollStatus calls GET /v1/enroll/status and returns the HTTP status and the state.
func (a *Agent) enrollStatus(ctx context.Context) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.coordBase()+"/v1/enroll/status", nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	var out struct {
		State string `json:"state"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out)
	return resp.StatusCode, out.State, nil
}

// waitApproved is Section 6.2 step 9: with mTLS, ask GET /v1/enroll/status before anything else. While
// pending, log the certificate fingerprint once (the owner compares it with mc admin node approve) and
// ask again with backoff, never registering or polling. approved: return nil. 401: ErrNodeRejected.
// Any other answer or a transport error: retry. ctx ending returns ctx.Err().
func (a *Agent) waitApproved(ctx context.Context) error {
	cert := a.nodeCert.Load()
	if cert == nil {
		return nil
	}
	fp := "sha256:" + hex.EncodeToString(pki.CertFingerprint(cert.Leaf))
	logged := false
	for failures := 1; ; failures++ {
		status, state, err := a.enrollStatus(ctx)
		switch {
		case err == nil && status == http.StatusOK && state == "approved":
			return nil
		case err == nil && status == http.StatusUnauthorized:
			return ErrNodeRejected
		case err == nil && status == http.StatusOK && state == "pending":
			if !logged {
				slog.Warn("node pending approval; certificate fingerprint " + fp)
				logged = true
			}
		default:
			slog.Warn("enrollment status check failed; retrying", "status", status, "err", err)
			a.logIfCertExpired()
		}
		a.pollSleep(ctx, ComputeBackoffWithJitter(failures, pendingStatusBase, PendingStatusMaxBackoff))
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// renewAt is when two thirds of the certificate's lifetime has passed (ADR-0025 Section 4.5).
func renewAt(leaf *x509.Certificate) time.Time {
	return leaf.NotBefore.Add(leaf.NotAfter.Sub(leaf.NotBefore) * 2 / 3)
}

// renewRetryMax caps every wait of certRenewLoop and is also its floor after a success (ADR-0027
// Section 5.3). One hour: a timer does not advance while the machine sleeps, so a worker that slept past
// the renewal point renews within an hour of being awake, small against the 30 days left at that point;
// and a worker whose clock runs far ahead sends at most one successful renewal an hour.
const renewRetryMax = time.Hour

// certRenewLoop renews the node certificate when two thirds of its lifetime has passed (Section 4.5): a
// new key, POST /v1/enroll/renew with the current approved certificate, then the new key (0600) and
// certificate are written and used for new connections. The due time is checked against the wall clock
// after every wait, and no wait exceeds renewRetryMax. A failure is retried with backoff; the old
// certificate stays valid until it expires or is revoked.
func (a *Agent) certRenewLoop(ctx context.Context) {
	failures := 0
	for {
		wait := renewRetryMax // also the floor after a successful renewal
		if due := renewAt(a.nodeCert.Load().Leaf).Sub(a.now()); due > 0 {
			failures = 0
			wait = min(due, renewRetryMax)
		} else if err := a.renewNodeCert(ctx); err != nil {
			failures++
			wait = ComputeBackoffWithJitter(failures, time.Second, renewRetryMax)
			slog.Warn("node certificate renewal failed; retrying", "err", err)
			a.logIfCertExpired()
		} else {
			failures = 0
		}
		a.pollSleep(ctx, wait)
		if ctx.Err() != nil {
			return
		}
	}
}

// logIfCertExpired tells the owner what to do when a call failed and the node certificate has expired:
// the TLS handshake then refuses it, so no 401 ever stops the worker (ADR-0027 Section 2.4 G1). The
// worker keeps retrying because only the coordinator's clock decides expiry; this one may be wrong.
func (a *Agent) logIfCertExpired() {
	if notAfter := a.nodeCert.Load().Leaf.NotAfter; a.now().After(notAfter) {
		slog.Error("node certificate has expired by this machine's clock; if the clock is right, retrying cannot succeed: "+
			"stop the worker and enroll the node again: worker enroll --force --token-file <file>", "not_after", notAfter)
	}
}

func (a *Agent) renewNodeCert(ctx context.Context) error {
	certFile, keyFile, err := NodeCredFiles(a.cfg)
	if err != nil {
		return err
	}
	p := a.renewPending
	if p == nil {
		if p, err = a.requestRenewal(ctx); err != nil {
			return err
		}
	}
	werr := writeNodePair(certFile, keyFile, p.certPEM, p.keyPEM)
	// A distrust that ran while this renewal was in flight wrote its marker before deleting the old pair,
	// so checking after the write catches every interleaving: the pair just written is destroyed too.
	if a.distrustSeen() {
		a.renewPending = nil
		for _, f := range identityFiles(a.markerDir, certFile, keyFile) {
			_ = os.Remove(f)
		}
		return errors.New("worker distrusted during a certificate renewal; the renewed pair was destroyed")
	}
	if err := werr; err != nil {
		// The coordinator already approved this pair: the retry saves it instead of asking for another,
		// which would add an approved node_credentials row per retry (F-V3-4a-1).
		a.renewPending = p
		return err
	}
	a.renewPending = nil
	a.nodeCert.Store(&p.pair)
	slog.Info("node certificate renewed", "not_after", p.pair.Leaf.NotAfter, "fingerprint", "sha256:"+hex.EncodeToString(pki.CertFingerprint(p.pair.Leaf)))
	return nil
}

// signedPair is a renewed node certificate with its new key, signed but not yet saved.
type signedPair struct {
	certPEM, keyPEM []byte
	pair            tls.Certificate
}

// requestRenewal makes a new key and has the coordinator sign it (POST /v1/enroll/renew).
func (a *Agent) requestRenewal(ctx context.Context) (*signedPair, error) {
	nodeID, _ := pki.NodeIDFromCert(a.nodeCert.Load().Leaf)
	keyPEM, csrPEM, err := pki.NewNodeKey(nodeID)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{"csr": string(csrPEM)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.coordBase()+"/v1/enroll/renew", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("renewal refused: HTTP %d %s", resp.StatusCode, safeCode(errorCode(raw)))
	}
	var out struct {
		Certificate string `json:"certificate"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("renewal answer does not parse: %w", err)
	}
	pair, err := tls.X509KeyPair([]byte(out.Certificate), keyPEM)
	if err != nil || pair.Leaf == nil {
		return nil, errors.New("the renewed certificate is not for the new key")
	}
	if id, ok := pki.NodeIDFromCert(pair.Leaf); !ok || id != nodeID {
		return nil, errors.New("the renewed certificate names another node")
	}
	return &signedPair{certPEM: []byte(out.Certificate), keyPEM: keyPEM, pair: pair}, nil
}

// renewStep is a test seam called after each step of writeNodePair; an error stops it there, as a
// crash would.
var renewStep = func(step string) error { return nil }

// pendingSuffix names the files of a pair that is written but not yet installed.
const pendingSuffix = ".new"

// writeNodePair replaces the node key and certificate without ever leaving only a mismatched pair
// (F-V3-2c-audit-1): the new pair is written to <file>.new, checked to be a matching pair, then
// installed by renaming the key and then the certificate. At every point some complete matching pair
// exists on disk, and loadNodePair finds it.
func writeNodePair(certFile, keyFile string, certPEM, keyPEM []byte) error {
	certNew, keyNew := certFile+pendingSuffix, keyFile+pendingSuffix
	if err := pki.WriteFile(keyNew, keyPEM, 0o600, true); err != nil {
		return fmt.Errorf("writing the new node key: %w", err)
	}
	if err := renewStep("key-written"); err != nil {
		return err
	}
	if err := pki.WriteFile(certNew, certPEM, 0o644, true); err != nil {
		return fmt.Errorf("writing the new node certificate: %w", err)
	}
	if err := renewStep("cert-written"); err != nil {
		return err
	}
	if _, err := pki.LoadNodeCert(certNew, keyNew); err != nil {
		return fmt.Errorf("the new node key and certificate do not load as a pair: %w", err)
	}
	return installPair(certFile, keyFile, certNew, keyNew)
}

// installPair moves a matching pair to certFile and keyFile, key first, and removes leftover pending
// files. A crash between the two renames leaves the new key installed and the new certificate still
// pending, which loadNodePair pairs again.
func installPair(certFile, keyFile, certSrc, keySrc string) error {
	if keySrc != keyFile {
		if err := os.Rename(keySrc, keyFile); err != nil {
			return fmt.Errorf("installing the node key: %w", err)
		}
	}
	if err := renewStep("key-installed"); err != nil {
		return err
	}
	if certSrc != certFile {
		if err := os.Rename(certSrc, certFile); err != nil {
			return fmt.Errorf("installing the node certificate: %w", err)
		}
	}
	if err := renewStep("cert-installed"); err != nil {
		return err
	}
	for _, p := range []string{certFile + pendingSuffix, keyFile + pendingSuffix} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// loadNodePair loads the node certificate and key, recovering from a renewal that stopped part way:
// of the complete matching pairs on disk it takes the newest (both pending files, then a pending file
// with an installed one, then the installed pair), installs it, and removes stale pending files.
func loadNodePair(certFile, keyFile string) (*tls.Certificate, error) {
	certNew, keyNew := certFile+pendingSuffix, keyFile+pendingSuffix
	_, errC := os.Lstat(certNew)
	_, errK := os.Lstat(keyNew)
	if errors.Is(errC, fs.ErrNotExist) && errors.Is(errK, fs.ErrNotExist) {
		return pki.LoadNodeCert(certFile, keyFile) // the normal case
	}
	for _, c := range [][2]string{{certNew, keyNew}, {certFile, keyNew}, {certNew, keyFile}} {
		if _, err := pki.LoadNodeCert(c[0], c[1]); err == nil {
			slog.Warn("node key and certificate: finishing a renewal that stopped part way")
			if err := installPair(certFile, keyFile, c[0], c[1]); err != nil {
				return nil, err
			}
			return pki.LoadNodeCert(certFile, keyFile)
		}
	}
	cert, err := pki.LoadNodeCert(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	slog.Warn("node key and certificate: discarding an unfinished renewal")
	if err := installPair(certFile, keyFile, certFile, keyFile); err != nil {
		return nil, err
	}
	return cert, nil
}

// Enroll is `worker enroll` (Section 6.2 steps 3 to 5): it makes the node's key locally, sends only a
// CSR with the node ID and the enrollment token over server-authenticated TLS (an https URL and
// MINICLOUD_CA_FILE are required), and on success writes the key (0600) and the certificate (0644).
// Nothing is written when enrollment fails. Without force an existing key or certificate is never
// replaced. It returns the node ID and the certificate fingerprint; the token is never logged or
// returned in an error.
func Enroll(ctx context.Context, cfg *config.WorkerConfig, token, displayName string, force bool) (nodeID, fingerprint string, err error) {
	rt, err := pki.NodeClientTransport(cfg.CoordinatorURL, cfg.CAFile, nil)
	if err != nil {
		return "", "", err
	}
	if rt == nil {
		return "", "", errors.New("enrollment needs an https coordinator URL and MINICLOUD_CA_FILE")
	}
	dir, err := nodeStateDir(cfg)
	if err != nil {
		return "", "", err
	}
	if e := distrustedCA(dir, cfg.CAFile); e != nil {
		return "", "", fmt.Errorf("this CA was distrusted on %s; install the new CA first", e.Time)
	}
	if nodeID, err = platform.LoadOrCreateNodeID(dir); err != nil {
		return "", "", fmt.Errorf("node identity: %w", err)
	}
	certFile, keyFile, err := NodeCredFiles(cfg)
	if err != nil {
		return "", "", err
	}
	if !force {
		if err := refuseExisting(certFile, keyFile); err != nil {
			return "", "", err
		}
	}
	keyPEM, csrPEM, err := pki.NewNodeKey(nodeID)
	if err != nil {
		return "", "", err
	}
	body, _ := json.Marshal(map[string]string{"token": token, "node_id": nodeID, "display_name": displayName, "csr": string(csrPEM)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pki.FirstCoordinatorURL(cfg.CoordinatorURL)+"/v1/enroll", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Transport: rt, Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch resp.StatusCode {
	case http.StatusCreated:
	case http.StatusUnauthorized:
		return "", "", errors.New("enrollment token refused (unknown, used, revoked, expired or bound to another node)")
	default:
		return "", "", fmt.Errorf("enrollment refused: HTTP %d %s", resp.StatusCode, safeCode(errorCode(raw)))
	}
	var out struct {
		Certificate string `json:"certificate"`
		Fingerprint string `json:"fingerprint_sha256"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", "", fmt.Errorf("enrollment answer does not parse: %w", err)
	}
	pair, err := tls.X509KeyPair([]byte(out.Certificate), keyPEM)
	if err != nil {
		return "", "", errors.New("the coordinator's certificate is not for this node's key")
	}
	if pair.Leaf == nil {
		return "", "", errors.New("the coordinator's certificate does not parse")
	}
	if id, ok := pki.NodeIDFromCert(pair.Leaf); !ok || id != nodeID {
		return "", "", errors.New("the coordinator's certificate names another node")
	}
	if err := writeNodePair(certFile, keyFile, []byte(out.Certificate), keyPEM); err != nil {
		return "", "", err
	}
	// A distrust that landed during the enrollment wins: the marker stays and the new pair goes.
	if e := distrustedCA(dir, cfg.CAFile); e != nil {
		for _, f := range identityFiles(dir, certFile, keyFile) {
			os.Remove(f)
		}
		return "", "", fmt.Errorf("this CA was distrusted on %s; install the new CA first", e.Time)
	}
	// ADR-0028 Section 21.4: enrolled against a CA not on distrusted-cas, so the marker goes (the list stays).
	if err := os.Remove(filepath.Join(dir, DistrustMarkerFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", "", fmt.Errorf("enrolled, but %s could not be removed: %w", DistrustMarkerFile, err)
	}
	return nodeID, pki.Fingerprint([]byte(out.Certificate)), nil
}

func refuseExisting(paths ...string) error {
	for _, p := range paths {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s exists or cannot be checked; enrolling again replaces the node key (use --force with a token bound to this node)", p)
		}
	}
	return nil
}
