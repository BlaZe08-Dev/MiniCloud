package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// Enrollment tokens and node credentials (ADR-0025 Sections 6.1 to 6.5 and 10, migration 000014).

// EnrollTokenPrefix marks a raw enrollment token, so scanners and the log redactor recognise one.
const EnrollTokenPrefix = "mce_"

// Enrollment token expiry: 1 hour by default (Section 6.2) [Proposed; placeholder]. The ADR sets no
// maximum; V3-2c caps it at 24 hours because the token is meant to be used minutes after it is made.
const (
	DefaultEnrollTokenExpiry = time.Hour
	MaxEnrollTokenExpiry     = 24 * time.Hour
)

// Node credential states (node_credentials.state). NodeStateRevoked is only derived (a credential
// with revoked_at set, or a node with no live credential), never stored.
const (
	NodeStatePending  = "pending"
	NodeStateApproved = "approved"
	NodeStateRevoked  = "revoked"
)

var (
	ErrEnrollTokenNotFound = errors.New("enrollment token not found")
	// ErrEnrollTokenInvalid covers unknown, used, revoked, expired and bound-to-another-node tokens:
	// one 401, cause not told to the caller (Section 6.2 step 4, A5).
	ErrEnrollTokenInvalid = errors.New("enrollment token unknown, used, revoked, expired or bound to another node")
	// ErrNodeAlreadyEnrolled: an unbound token for a node that has a live (unrevoked, unexpired)
	// credential, pending ones included (Section 6.3, A6).
	ErrNodeAlreadyEnrolled = errors.New("node already has a live credential; re-key needs an enrollment token bound to it")
	// ErrNodeNotPending: no live pending credential of that node has the fingerprint (Section 6.2 step 7).
	ErrNodeNotPending = errors.New("no pending credential of this node has that fingerprint")
	// ErrCredentialNotApproved: renewal from a credential that is pending, revoked or expired.
	ErrCredentialNotApproved = errors.New("credential is not approved")

	// Node certificate failures; both are answered with the same 401 as a bad token.
	ErrCredentialUnknown = errors.New("certificate unknown")
	ErrCredentialRevoked = errors.New("certificate revoked")

	errEnrollExpiryOutOfRange = fmt.Errorf("enrollment token expiry must be positive and at most %v", MaxEnrollTokenExpiry)
)

// Fingerprint is the SHA-256 of a DER certificate; it is shown and accepted as "sha256:<hex>".
type Fingerprint []byte

func (f Fingerprint) String() string { return "sha256:" + hex.EncodeToString(f) }

func (f Fingerprint) MarshalText() ([]byte, error) { return []byte(f.String()), nil }

// ParseFingerprint reads "sha256:<64 hex>".
func ParseFingerprint(s string) (Fingerprint, error) {
	h, ok := strings.CutPrefix(s, "sha256:")
	b, err := hex.DecodeString(h)
	if !ok || err != nil || len(b) != sha256.Size {
		return nil, errors.New("fingerprint must be sha256: followed by 64 hex characters")
	}
	return b, nil
}

// EnrollmentToken is the stored view of an enrollment token; it never holds the raw token and the
// digest is never marshalled.
type EnrollmentToken struct {
	ID         string     `json:"id"`
	NodeID     *string    `json:"node_id,omitempty"` // bound token (re-key, Section 6.3)
	CreatedBy  string     `json:"created_by"`
	Hash       []byte     `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	UsedAt     *time.Time `json:"used_at,omitempty"`
	UsedByNode *string    `json:"used_by_node,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// NodeCredential is one node certificate the coordinator issued (node_credentials row).
type NodeCredential struct {
	Serial      string      `json:"serial"`
	NodeID      string      `json:"node_id"`
	DisplayName string      `json:"display_name"` // the node's display name (read only)
	Fingerprint Fingerprint `json:"fingerprint_sha256"`
	State       string      `json:"state"`
	ApprovedAt  *time.Time  `json:"approved_at,omitempty"`
	ApprovedBy  *string     `json:"approved_by,omitempty"`
	NotBefore   time.Time   `json:"not_before"`
	NotAfter    time.Time   `json:"not_after"`
	IssuedAt    time.Time   `json:"issued_at"`
	RevokedAt   *time.Time  `json:"revoked_at,omitempty"`
}

// NodeAuthRepository stores enrollment tokens and node credentials. Time is the repository clock.
// "Live" means revoked_at unset and not_after after now.
type NodeAuthRepository interface {
	// CreateEnrollToken stores tok (ID, Hash, NodeID, CreatedBy set by the caller) expiring expiry
	// after now (CheckEnrollExpiry); CreatedAt and ExpiresAt are filled.
	CreateEnrollToken(ctx context.Context, tok *EnrollmentToken, expiry time.Duration) error
	// RevokeEnrollToken sets revoked_at once. Unknown: ErrEnrollTokenNotFound.
	RevokeEnrollToken(ctx context.Context, id string) (*EnrollmentToken, error)
	// Enroll, in one transaction: marks the token used only if it is unused, unrevoked, unexpired and
	// unbound or bound to cred.NodeID (else ErrEnrollTokenInvalid; concurrent uses of one token: exactly
	// one succeeds); refuses an unbound token for a node with a live credential (ErrNodeAlreadyEnrolled,
	// the token stays unused); inserts the nodes row if absent (displayName, no hardware); inserts cred
	// as pending. cred carries Serial, NodeID, Fingerprint, NotBefore, NotAfter; State and IssuedAt are filled.
	Enroll(ctx context.Context, tokenHash []byte, displayName string, cred *NodeCredential) error
	// RenewNodeCredential inserts cred as approved for the node of oldSerial, which must be live and
	// approved (else ErrCredentialNotApproved). cred.NodeID is set from the old credential.
	RenewNodeCredential(ctx context.Context, oldSerial string, cred *NodeCredential) error
	// AuthenticateNodeCert returns the credential with this serial and fingerprint. Unknown:
	// ErrCredentialUnknown; revoked_at set: ErrCredentialRevoked. Expiry is the TLS handshake's check.
	AuthenticateNodeCert(ctx context.Context, serial string, fingerprint []byte) (*NodeCredential, error)
	// ListNodeCredentials returns every credential with its node's display name, ordered by node then
	// issue time. Never nil.
	ListNodeCredentials(ctx context.Context) ([]*NodeCredential, error)
	// ApproveNodeCredential sets the live pending credential of nodeID with this fingerprint to
	// approved (once; no path back). None: ErrNodeNotPending.
	ApproveNodeCredential(ctx context.Context, nodeID string, fingerprint []byte, approvedBy string) (*NodeCredential, error)
	// RevokeNode sets revoked_at on every credential of nodeID (rejection when pending). wasPending
	// reports that the node had a live pending and no live approved credential. A node without any
	// credential: domain.ErrNodeNotFound.
	RevokeNode(ctx context.Context, nodeID string) (wasPending bool, err error)
	// SetWorkerDraining (ADR-0026 Section 7.2): drain sets the worker DRAINING from any status; undrain
	// sets a DRAINING worker HEALTHY. The change and its worker.drained or worker.undrained audit row
	// commit together; a worker already in the target state is unchanged and gets no audit row (the
	// call is idempotent). Unknown worker: domain.ErrWorkerNotFound.
	SetWorkerDraining(ctx context.Context, workerID string, drain bool) error
	// GetWorker is Repository.GetWorker: the API reads a worker's node binding with it (Section 6.5).
	GetWorker(ctx context.Context, id string) (*domain.Worker, error)
}

// NewEnrollToken returns a raw enrollment token (mce_ plus 43 base64url characters of 32 random
// bytes) and its SHA-256 digest, the only form that is stored.
func NewEnrollToken() (raw string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	raw = EnrollTokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	return raw, HashAPIToken(raw), nil
}

// WellFormedEnrollToken reports whether raw has the exact shape NewEnrollToken produces.
func WellFormedEnrollToken(raw string) bool {
	body, ok := strings.CutPrefix(raw, EnrollTokenPrefix)
	return ok && WellFormedAPIToken(APITokenPrefix+body)
}

// CheckEnrollExpiry refuses an expiry that is not positive or above MaxEnrollTokenExpiry.
func CheckEnrollExpiry(d time.Duration) error {
	if d <= 0 || d > MaxEnrollTokenExpiry {
		return errEnrollExpiryOutOfRange
	}
	return nil
}

// DeriveNodeState is the node state mc admin node list shows (ADR-0025 Section 10): approved if any
// live credential is approved, else pending if any live credential is pending, else revoked.
func DeriveNodeState(creds []*NodeCredential, now time.Time) string {
	state := NodeStateRevoked
	for _, c := range creds {
		if c.RevokedAt != nil || !c.NotAfter.After(now) {
			continue
		}
		if c.State == NodeStateApproved {
			return NodeStateApproved
		}
		state = NodeStatePending
	}
	return state
}
