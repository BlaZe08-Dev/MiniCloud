package api

import (
	"context"
	"crypto/x509"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Node enrollment, approval and the node-identity bindings (ADR-0025 Sections 6.2 to 6.5, slice V3-2c).

// clientCert returns the verified client certificate of a TLS request, nil without one. With
// VerifyClientCertIfGiven a presented certificate that does not chain to the MiniCloud CA, or is
// expired, has already failed the handshake.
func clientCert(r *http.Request) *x509.Certificate {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
		return nil
	}
	return r.TLS.VerifiedChains[0][0]
}

// authenticateNode maps a verified certificate to a node principal (Section 6.4): the URI SAN names the
// node, the serial and fingerprint must be a stored, unrevoked credential of that same node.
func (s *Server) authenticateNode(r *http.Request, leaf *x509.Certificate) (*storage.Principal, error) {
	nodeID, ok := pki.NodeIDFromCert(leaf)
	if !ok || domain.ValidateNodeID(nodeID) != nil {
		return nil, authFailure("certificate names no node")
	}
	ctx, cancel := context.WithTimeout(r.Context(), RequestTimeout)
	defer cancel()
	cred, err := s.auth.AuthenticateNodeCert(ctx, pki.CertSerial(leaf), pki.CertFingerprint(leaf))
	switch {
	case errors.Is(err, storage.ErrCredentialUnknown), errors.Is(err, storage.ErrCredentialRevoked):
		return nil, authFailure(err.Error())
	case err != nil:
		return nil, err
	case cred.NodeID != nodeID:
		return nil, authFailure("certificate node does not match its credential")
	}
	return &storage.Principal{NodeID: nodeID, Serial: cred.Serial, NodeState: cred.State}, nil
}

// unauthenticated writes the one fixed 401 of Section 5.3 and logs the cause class (never a credential).
// It closes the connection so unauthenticated callers cannot hold LimitListener slots.
func unauthenticated(w http.ResponseWriter, r *http.Request, cause, route string) {
	// shortcut: one log line per failure; V3-2f samples them (ADR-0025 Section 9.1).
	slog.Warn("authentication failed", "cause", cause, "route", route, "remote", r.RemoteAddr)
	w.Header().Set("Connection", "close")
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "authentication required")
}

// auditHook is where slice V3-2f writes an audit_events row in the same transaction as the change
// (ADR-0025 Section 9.1). Until then it is one log line. Never pass a token, key or CSR.
func auditHook(ctx context.Context, event string, attrs ...any) {
	actor := ""
	if p := principalFrom(ctx); p != nil {
		actor = p.ClientID + p.NodeID
	}
	slog.Info("audit event (V3-2f moves it to audit_events)", append([]any{"event", event, "actor", actor}, attrs...)...)
}

// nodePrincipal is the authenticated node of the request, nil for a client or with auth off.
func nodePrincipal(ctx context.Context) *storage.Principal {
	if p := principalFrom(ctx); p != nil && p.NodeID != "" {
		return p
	}
	return nil
}

// callerIsNode answers 403 unless nodeID is the certificate's node (SEC-070). True with no node principal.
func callerIsNode(w http.ResponseWriter, r *http.Request, nodeID string) bool {
	if p := nodePrincipal(r.Context()); p != nil && p.NodeID != nodeID {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "the node ID is not the node of the client certificate")
		return false
	}
	return true
}

// workerBound answers 403 WORKER_MISMATCH unless workerID is bound to the certificate's node (Section
// 6.5). An unknown worker passes: the handler gives today's answer, and there is nothing to act as.
// True with no node principal.
func (h *Handler) workerBound(w http.ResponseWriter, r *http.Request, workerID string) bool {
	p := nodePrincipal(r.Context())
	if p == nil {
		return true
	}
	wk, err := h.auth.GetWorker(r.Context(), workerID)
	switch {
	case errors.Is(err, domain.ErrWorkerNotFound):
		return true
	case err != nil:
		h.writeErr(w, err)
		return false
	case wk.NodeID == nil || *wk.NodeID != p.NodeID:
		writeError(w, http.StatusForbidden, "WORKER_MISMATCH", "the worker is not bound to the node of the client certificate")
		return false
	}
	return true
}

type enrollRequest struct {
	Token       string `json:"token"`
	NodeID      string `json:"node_id"`
	DisplayName string `json:"display_name"`
	CSR         string `json:"csr"`
}

type enrollResponse struct {
	NodeID      string              `json:"node_id"`
	State       string              `json:"state"`
	Certificate string              `json:"certificate"`
	Fingerprint storage.Fingerprint `json:"fingerprint_sha256"`
	NotAfter    time.Time           `json:"not_after"`
}

func credOf(c *pki.NodeCert, nodeID string) *storage.NodeCredential {
	return &storage.NodeCredential{Serial: c.Serial, NodeID: nodeID, Fingerprint: c.Fingerprint, NotBefore: c.NotBefore, NotAfter: c.NotAfter}
}

// HandleEnroll serves POST /v1/enroll (Section 6.2): the enrollment token in the body is the
// credential. The CSR is checked before the token is touched, so a bad CSR never consumes it.
func (h *Handler) HandleEnroll(w http.ResponseWriter, r *http.Request) {
	var req enrollRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	if !storage.WellFormedEnrollToken(req.Token) {
		unauthenticated(w, r, "enrollment token malformed", "POST /v1/enroll")
		return
	}
	if domain.ValidateNodeID(req.NodeID) != nil || domain.ValidateDisplayName(req.DisplayName) != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid node_id or display_name")
		return
	}
	nc, err := h.issuer.IssueNode([]byte(req.CSR), req.NodeID, time.Now())
	if err != nil {
		h.writeCSRErr(w, err)
		return
	}
	cred := credOf(nc, req.NodeID)
	err = h.auth.Enroll(r.Context(), storage.HashAPIToken(req.Token), req.DisplayName, cred)
	switch {
	case errors.Is(err, storage.ErrEnrollTokenInvalid):
		unauthenticated(w, r, err.Error(), "POST /v1/enroll")
		return
	case err != nil:
		h.writeErr(w, err)
		return
	}
	auditHook(r.Context(), "node.enrolled", "node_id", req.NodeID, "fingerprint", cred.Fingerprint.String())
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, enrollResponse{req.NodeID, cred.State, string(nc.PEM), cred.Fingerprint, cred.NotAfter})
}

func (h *Handler) writeCSRErr(w http.ResponseWriter, err error) {
	if errors.Is(err, pki.ErrCSR) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}
	h.writeErr(w, err)
}

// HandleEnrollRenew serves POST /v1/enroll/renew (Section 4.5): an approved credential gets a new
// certificate for a new key; it is stored approved (the caller proved it holds an approved key).
func (h *Handler) HandleEnrollRenew(w http.ResponseWriter, r *http.Request) {
	p := nodePrincipal(r.Context())
	var req struct {
		CSR string `json:"csr"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	nc, err := h.issuer.IssueNode([]byte(req.CSR), p.NodeID, time.Now())
	if err != nil {
		h.writeCSRErr(w, err)
		return
	}
	cred := credOf(nc, p.NodeID)
	err = h.auth.RenewNodeCredential(r.Context(), p.Serial, cred)
	switch {
	case errors.Is(err, storage.ErrCredentialNotApproved): // revoked or expired since the middleware read
		unauthenticated(w, r, err.Error(), "POST /v1/enroll/renew")
		return
	case err != nil:
		h.writeErr(w, err)
		return
	}
	auditHook(r.Context(), "node.renewed", "node_id", p.NodeID, "fingerprint", cred.Fingerprint.String())
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, enrollResponse{p.NodeID, cred.State, string(nc.PEM), cred.Fingerprint, cred.NotAfter})
}

// HandleEnrollStatus serves GET /v1/enroll/status: the state of the presented credential only.
func (h *Handler) HandleEnrollStatus(w http.ResponseWriter, r *http.Request) {
	p := nodePrincipal(r.Context())
	writeJSON(w, http.StatusOK, map[string]string{"node_id": p.NodeID, "state": p.NodeState})
}

// Admin routes for enrollment and nodes (Section 5.4).

func (h *Handler) HandleCreateEnrollToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NodeID  *string `json:"node_id"`
		Expires string  `json:"expires"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	if req.NodeID != nil && domain.ValidateNodeID(*req.NodeID) != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid node_id")
		return
	}
	expiry := storage.DefaultEnrollTokenExpiry
	if req.Expires != "" {
		d, err := time.ParseDuration(req.Expires)
		if err != nil || storage.CheckEnrollExpiry(d) != nil {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "expires must be a Go duration above 0 and at most 24h")
			return
		}
		expiry = d
	}
	raw, hash, err := storage.NewEnrollToken()
	if err != nil {
		h.writeErr(w, err)
		return
	}
	id, err := storage.NewAuthID("et")
	if err != nil {
		h.writeErr(w, err)
		return
	}
	tok := &storage.EnrollmentToken{ID: id, Hash: hash, NodeID: req.NodeID, CreatedBy: principalFrom(r.Context()).ClientID}
	if err := h.auth.CreateEnrollToken(r.Context(), tok, expiry); err != nil {
		h.writeErr(w, err)
		return
	}
	auditHook(r.Context(), "enroll_token.created", "token_id", id)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, struct {
		storage.EnrollmentToken
		Token string `json:"token"`
	}{*tok, raw})
}

func (h *Handler) HandleRevokeEnrollToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !isValidIdentifier(id) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid enrollment token id")
		return
	}
	t, err := h.auth.RevokeEnrollToken(r.Context(), id)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	auditHook(r.Context(), "enroll_token.revoked", "token_id", id)
	writeJSON(w, http.StatusOK, t)
}

type nodeCredentialsView struct {
	NodeID      string                    `json:"node_id"`
	DisplayName string                    `json:"display_name"`
	State       string                    `json:"state"`
	Credentials []*storage.NodeCredential `json:"credentials"`
}

// HandleListNodeCredentials serves GET /v1/admin/nodes/credentials: every node that has a credential,
// with its derived state (storage.DeriveNodeState) and its credentials.
func (h *Handler) HandleListNodeCredentials(w http.ResponseWriter, r *http.Request) {
	creds, err := h.auth.ListNodeCredentials(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	out := []*nodeCredentialsView{}
	for _, c := range creds { // ordered by node
		if len(out) == 0 || out[len(out)-1].NodeID != c.NodeID {
			out = append(out, &nodeCredentialsView{NodeID: c.NodeID, DisplayName: c.DisplayName})
		}
		out[len(out)-1].Credentials = append(out[len(out)-1].Credentials, c)
	}
	now := time.Now()
	for _, n := range out {
		n.State = storage.DeriveNodeState(n.Credentials, now)
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": out})
}

// HandleApproveNode serves POST /v1/admin/nodes/{node_id}/approve (Section 6.2 step 7): only the
// pending credential with the fingerprint the admin was shown is approved.
func (h *Handler) HandleApproveNode(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("node_id")
	if domain.ValidateNodeID(nodeID) != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid node id")
		return
	}
	var req struct {
		Fingerprint string `json:"fingerprint_sha256"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	fp, err := storage.ParseFingerprint(req.Fingerprint)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}
	c, err := h.auth.ApproveNodeCredential(r.Context(), nodeID, fp, principalFrom(r.Context()).ClientID)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	auditHook(r.Context(), "node.approved", "node_id", nodeID, "fingerprint", c.Fingerprint.String())
	writeJSON(w, http.StatusOK, c)
}

// HandleRevokeNode serves POST /v1/admin/nodes/{node_id}/revoke: every credential of the node is
// revoked; on a pending node this is the rejection (Section 6.2 step 8).
func (h *Handler) HandleRevokeNode(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("node_id")
	if domain.ValidateNodeID(nodeID) != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid node id")
		return
	}
	wasPending, err := h.auth.RevokeNode(r.Context(), nodeID)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	auditHook(r.Context(), "node.revoked", "node_id", nodeID, "was_pending", wasPending)
	writeJSON(w, http.StatusOK, map[string]any{"node_id": nodeID, "state": storage.NodeStateRevoked, "was_pending": wasPending})
}
