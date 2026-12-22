package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// API client scopes (ADR-0025 Section 7.1). ScopeAdmin implies every other scope.
const (
	ScopeJobsSubmit      = "jobs:submit"
	ScopeJobsRead        = "jobs:read"
	ScopeJobsCancel      = "jobs:cancel"
	ScopeJobsReadAll     = "jobs:read_all"
	ScopeJobsCancelAll   = "jobs:cancel_all"
	ScopeClusterRead     = "cluster:read"
	ScopeContainerSubmit = "container:submit" // granted only explicitly; not checked before V3-2g
	ScopeAuditRead       = "audit:read"
	ScopeMetricsRead     = "metrics:read" // GET /metrics only (ADR-0028 Section 5.3, AM-2)
	ScopeAdmin           = "admin"
)

// AllScopes is every scope a client may hold, in the order of ADR-0025 Section 7.1.
var AllScopes = []string{ScopeJobsSubmit, ScopeJobsRead, ScopeJobsCancel, ScopeJobsReadAll,
	ScopeJobsCancelAll, ScopeClusterRead, ScopeContainerSubmit, ScopeAuditRead, ScopeMetricsRead, ScopeAdmin}

// DefaultClientScopes is what a client gets when it is created without scopes (Section 7.1).
var DefaultClientScopes = []string{ScopeJobsSubmit, ScopeJobsRead, ScopeJobsCancel}

// Token expiry (ADR-0025 OD-42 A): 90 days by default, at most 1 year.
const (
	DefaultTokenExpiry = 90 * 24 * time.Hour
	MaxTokenExpiry     = 8760 * time.Hour
)

// APITokenPrefix marks a raw API token, so scanners and the log redactor can recognise one.
const APITokenPrefix = "mct_"

var (
	ErrClientNotFound = errors.New("client not found")
	ErrClientExists   = errors.New("client name already exists")
	ErrClientDisabled = errors.New("client is disabled")
	ErrTokenNotFound  = errors.New("token not found")
	ErrAdminExists    = errors.New("an enabled admin client already exists")

	// Authentication failures. All four are answered with the same 401; the cause is for the log only.
	ErrTokenUnknown          = errors.New("token unknown")
	ErrTokenExpired          = errors.New("token expired")
	ErrTokenRevoked          = errors.New("token revoked")
	ErrTokenClientDisabled   = errors.New("token client disabled")
	errTokenCollision        = errors.New("token id or digest already stored")
	errTokenExpiryOutOfRange = fmt.Errorf("expiry must be positive and at most %v", MaxTokenExpiry)
)

// APIClient is a named API client; it owns jobs, holds scopes and has zero or more tokens.
type APIClient struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
}

// APIToken is the stored view of a bearer token. It never holds the raw token, and the digest is
// never marshalled.
type APIToken struct {
	ID        string     `json:"id"`
	ClientID  string     `json:"client_id"`
	Hash      []byte     `json:"-"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

// Principal is an authenticated caller: an API client (TokenID, ClientID, Scopes) or, with
// NodeID set, a node presenting its certificate (Serial, NodeState; no scopes, so Has is false).
type Principal struct {
	TokenID  string
	ClientID string
	Scopes   []string

	NodeID    string
	Serial    string
	NodeState string // NodeStatePending or NodeStateApproved
}

// Has reports whether p holds scope; admin holds every scope.
func (p *Principal) Has(scope string) bool {
	return slices.Contains(p.Scopes, ScopeAdmin) || slices.Contains(p.Scopes, scope)
}

// AuthRepository stores API clients and tokens (ADR-0025 Sections 5.2 and 10, migration 000013).
// Time is the repository clock: database time in PostgreSQL, the injected Clock in memory.
type AuthRepository interface {
	NodeAuthRepository
	// CreateClient inserts c (ID, Name, Scopes set by the caller) and fills CreatedAt. A taken name
	// returns ErrClientExists.
	CreateClient(ctx context.Context, c *APIClient) error
	// ListClients returns every client ordered by name; never nil.
	ListClients(ctx context.Context) ([]*APIClient, error)
	// DisableClient sets disabled_at once (a second call keeps the first time) and returns the client.
	// Every token of a disabled client stops authenticating. Unknown: ErrClientNotFound.
	DisableClient(ctx context.Context, id string) (*APIClient, error)
	// CreateToken stores a token for the client named clientName, expiring expiry after the
	// repository clock. tok carries ID and Hash; ClientID, CreatedAt and ExpiresAt are filled.
	// Unknown client: ErrClientNotFound; disabled: ErrClientDisabled.
	CreateToken(ctx context.Context, clientName string, tok *APIToken, expiry time.Duration) error
	// ListTokens returns every token ordered by creation, newest last; Hash is never filled. Never nil.
	ListTokens(ctx context.Context) ([]*APIToken, error)
	// RevokeToken sets revoked_at once. Unknown: ErrTokenNotFound.
	RevokeToken(ctx context.Context, id string) (*APIToken, error)
	// AuthenticateToken looks up the digest of a raw token and returns its principal. Failures:
	// ErrTokenUnknown, ErrTokenExpired (expires_at not after now), ErrTokenRevoked,
	// ErrTokenClientDisabled; any other error is a storage failure.
	AuthenticateToken(ctx context.Context, hash []byte) (*Principal, error)
	// BootstrapAdmin creates client c (scopes [admin]) and its first token in one transaction, refused
	// with ErrAdminExists while any enabled client holds admin. Concurrent calls create at most one.
	BootstrapAdmin(ctx context.Context, c *APIClient, tok *APIToken, expiry time.Duration) error
	// ListAuditEvents returns at most limit audit events, newest first; since > 0 keeps only events
	// not older than since before now. Never nil.
	ListAuditEvents(ctx context.Context, since time.Duration, limit int) ([]*AuditEvent, error)
	// ListAuditEventsAfter returns at most limit audit events with id > afterID, oldest first;
	// since > 0 keeps only events not older than since before now. Never nil.
	ListAuditEventsAfter(ctx context.Context, afterID int64, since time.Duration, limit int) ([]*AuditEvent, error)
}

// NewAPIToken returns a raw token (mct_ plus 43 base64url characters of 32 random bytes) and its
// SHA-256 digest, the only form that is stored (ADR-0025 Section 5.2).
func NewAPIToken() (raw string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	raw = APITokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	return raw, HashAPIToken(raw), nil
}

// HashAPIToken is the SHA-256 digest of a raw token.
func HashAPIToken(raw string) []byte {
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

// WellFormedAPIToken reports whether raw has the exact shape NewAPIToken produces.
func WellFormedAPIToken(raw string) bool {
	body, ok := strings.CutPrefix(raw, APITokenPrefix)
	if !ok || len(body) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(body)
	return err == nil && len(b) == 32
}

// NewAuthID returns a random identifier with prefix (cl for clients, tok for tokens).
func NewAuthID(prefix string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b), nil
}

// NormalizeScopes checks every scope is known and returns them de-duplicated in AllScopes order.
func NormalizeScopes(scopes []string) ([]string, error) {
	out := make([]string, 0, len(scopes))
	for _, s := range AllScopes {
		if slices.Contains(scopes, s) {
			out = append(out, s)
		}
	}
	for _, s := range scopes {
		if !slices.Contains(AllScopes, s) {
			return nil, fmt.Errorf("unknown scope; known scopes are %s", strings.Join(AllScopes, ", "))
		}
	}
	return out, nil
}

// CheckTokenExpiry refuses an expiry that is not positive or above MaxTokenExpiry (OD-42 A).
func CheckTokenExpiry(d time.Duration) error {
	if d <= 0 || d > MaxTokenExpiry {
		return errTokenExpiryOutOfRange
	}
	return nil
}
