package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

type principalKey struct{}

// principalFrom returns the authenticated API client, or nil with MINICLOUD_AUTH_MODE=off (and on
// an open route).
func principalFrom(ctx context.Context) *storage.Principal {
	p, _ := ctx.Value(principalKey{}).(*storage.Principal)
	return p
}

// authMiddleware is ADR-0025 Section 5.3. An open route passes untouched. Any other request,
// including one for an unknown route, needs a credential: a verified client certificate (a node,
// V3-2c) or else a bearer token (a client). Every failure is the same 401 (the cause goes to the log,
// never to the caller). A pending node may call only the routes marked pendingOK; anything else is
// 403 NODE_PENDING_APPROVAL. Then a node needs a node route and a client a scope of the route: 403
// FORBIDDEN otherwise. The credential read has its own deadline: a timeout or outage answers 503,
// never lets the request through.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := s.mux.Handler(r)
		a, known := s.access[pattern]
		if known && a.open {
			next.ServeHTTP(w, r)
			return
		}
		var (
			p     *storage.Principal
			cause error
		)
		leaf := clientCert(r)
		if leaf != nil {
			p, cause = s.authenticateNode(r, leaf)
		} else {
			p, cause = s.authenticate(r)
		}
		switch {
		case cause == nil:
		case errors.As(cause, new(authFailure)):
			if leaf == nil && strings.Contains(pattern, " /v1/workers/") {
				s.handler.noNodeCert(r, pattern)
			}
			kind := authKindToken
			if leaf != nil {
				kind = authKindCert
			}
			s.handler.unauthenticated(w, r, kind, cause.Error(), pattern)
			return
		default:
			status, code, msg := mapDomainErrorToHTTP(cause)
			writeError(w, status, code, msg)
			return
		}
		if p.NodeID != "" && p.NodeState != storage.NodeStateApproved && !(known && a.pendingOK) {
			writeError(w, http.StatusForbidden, "NODE_PENDING_APPROVAL", "the node is waiting for owner approval")
			return
		}
		if known && !(p.NodeID != "" && a.node) && !slices.ContainsFunc(a.anyOf, p.Has) {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "the credential may not call this route")
			return
		}
		actor := storage.Actor{Kind: storage.ActorClient, ID: p.ClientID}
		if p.NodeID != "" {
			actor = storage.Actor{Kind: storage.ActorNode, ID: p.NodeID}
		}
		ctx := storage.WithActor(context.WithValue(r.Context(), principalKey{}, p), actor) // audit and job_events actor
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// authFailure is a refused credential; its text is the cause class, logged and never sent.
type authFailure string

func (a authFailure) Error() string { return string(a) }

// causeMissing is the cause of a request with neither a bearer token nor a client certificate.
const causeMissing = "missing"

// authenticate returns the principal, an authFailure naming the cause, or a storage error. The Authorization header is never logged or echoed.
func (s *Server) authenticate(r *http.Request) (*storage.Principal, error) {
	vals := r.Header.Values("Authorization")
	if len(vals) == 0 {
		return nil, authFailure(causeMissing)
	}
	raw, ok := strings.CutPrefix(vals[0], "Bearer ")
	if len(vals) != 1 || !ok || !storage.WellFormedAPIToken(raw) {
		return nil, authFailure("malformed")
	}
	ctx, cancel := context.WithTimeout(r.Context(), RequestTimeout)
	defer cancel()
	p, err := s.auth.AuthenticateToken(ctx, storage.HashAPIToken(raw))
	for _, c := range []error{storage.ErrTokenUnknown, storage.ErrTokenExpired, storage.ErrTokenRevoked, storage.ErrTokenClientDisabled} {
		if errors.Is(err, c) {
			return nil, authFailure(c.Error())
		}
	}
	return p, err
}

// ownerCheck returns domain.ErrJobNotFound when the caller may not see job (ADR-0025 Section 7.2,
// OD-46 A): a client without allScope sees only the jobs it owns, so another client's job and a job
// with no owner answer exactly like a missing one. With auth off there is no principal: no check.
func ownerCheck(ctx context.Context, job *domain.Job, allScope string) error {
	p := principalFrom(ctx)
	if p == nil || p.Has(allScope) {
		return nil
	}
	if job.OwnerClientID == nil || *job.OwnerClientID != p.ClientID {
		return domain.ErrJobNotFound
	}
	return nil
}

// checkJobOwner reads the job only when an ownership check applies, so off mode does no extra read.
func (h *Handler) checkJobOwner(ctx context.Context, jobID, allScope string) error {
	if p := principalFrom(ctx); p == nil || p.Has(allScope) {
		return nil
	}
	job, err := h.coord.GetJob(ctx, jobID)
	if err != nil {
		return err
	}
	return ownerCheck(ctx, job, allScope)
}

func ownerOf(ctx context.Context) *string {
	if p := principalFrom(ctx); p != nil {
		return &p.ClientID
	}
	return nil
}

// Admin routes (ADR-0025 Section 5.4). Raw tokens appear only in the create reply.

type createClientRequest struct {
	Name   string    `json:"name"`
	Scopes *[]string `json:"scopes"`
}

func (h *Handler) HandleCreateClient(w http.ResponseWriter, r *http.Request) {
	var req createClientRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	if !isValidIdentifier(req.Name) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid client name")
		return
	}
	scopes := storage.DefaultClientScopes
	if req.Scopes != nil {
		scopes = *req.Scopes
	}
	scopes, err := storage.NormalizeScopes(scopes)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}
	id, err := storage.NewAuthID("cl")
	if err != nil {
		h.writeErr(w, err)
		return
	}
	c := &storage.APIClient{ID: id, Name: req.Name, Scopes: scopes}
	if err := h.auth.CreateClient(r.Context(), c); err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (h *Handler) HandleListClients(w http.ResponseWriter, r *http.Request) {
	cs, err := h.auth.ListClients(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": cs})
}

func (h *Handler) HandleDisableClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !isValidIdentifier(id) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid client id")
		return
	}
	c, err := h.auth.DisableClient(r.Context(), id)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

type createTokenRequest struct {
	Client  string `json:"client"`
	Expires string `json:"expires"`
}

// createTokenResponse is the only response that carries a raw token.
type createTokenResponse struct {
	storage.APIToken
	Token string `json:"token"`
}

func (h *Handler) HandleCreateToken(w http.ResponseWriter, r *http.Request) {
	var req createTokenRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	if !isValidIdentifier(req.Client) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid client name")
		return
	}
	expiry := storage.DefaultTokenExpiry
	if req.Expires != "" {
		d, err := time.ParseDuration(req.Expires)
		if err != nil || storage.CheckTokenExpiry(d) != nil {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "expires must be a Go duration above 0 and at most 8760h (1 year)")
			return
		}
		expiry = d
	}
	raw, hash, err := storage.NewAPIToken()
	if err != nil {
		h.writeErr(w, err)
		return
	}
	id, err := storage.NewAuthID("tok")
	if err != nil {
		h.writeErr(w, err)
		return
	}
	tok := &storage.APIToken{ID: id, Hash: hash}
	if err := h.auth.CreateToken(r.Context(), req.Client, tok, expiry); err != nil {
		h.writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, createTokenResponse{APIToken: *tok, Token: raw})
}

func (h *Handler) HandleListTokens(w http.ResponseWriter, r *http.Request) {
	ts, err := h.auth.ListTokens(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": ts})
}

func (h *Handler) HandleRevokeToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !isValidIdentifier(id) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid token id")
		return
	}
	t, err := h.auth.RevokeToken(r.Context(), id)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (h *Handler) writeErr(w http.ResponseWriter, err error) {
	status, code, msg := mapDomainErrorToHTTP(err)
	writeError(w, status, code, msg)
}
