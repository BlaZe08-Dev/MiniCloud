package storage

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

func cloneEnrollToken(t *EnrollmentToken) *EnrollmentToken {
	cp := *t
	cp.Hash = nil
	return &cp
}

func (r *InMemoryRepository) cloneCredLocked(c *NodeCredential) *NodeCredential {
	cp := *c
	cp.Fingerprint = slices.Clone(c.Fingerprint)
	if n := r.nodes[c.NodeID]; n != nil {
		cp.DisplayName = n.displayName
	}
	return &cp
}

func (r *InMemoryRepository) liveLocked(c *NodeCredential, now time.Time) bool {
	return c.RevokedAt == nil && c.NotAfter.After(now)
}

func (r *InMemoryRepository) CreateEnrollToken(ctx context.Context, tok *EnrollmentToken, expiry time.Duration) error {
	if err := CheckEnrollExpiry(expiry); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.enrollTokens {
		if t.ID == tok.ID || bytes.Equal(t.Hash, tok.Hash) {
			return errTokenCollision
		}
	}
	now := r.clock.Now()
	tok.CreatedAt, tok.ExpiresAt, tok.UsedAt, tok.UsedByNode, tok.RevokedAt = now, now.Add(expiry), nil, nil, nil
	cp := *tok
	cp.Hash = slices.Clone(tok.Hash)
	r.enrollTokens[tok.ID] = &cp
	r.auditLocked(NewAuditEvent(ctx, AuditEnrollTokenCreated, tok.ID, EnrollTokenDetails(tok)))
	return nil
}

func (r *InMemoryRepository) RevokeEnrollToken(ctx context.Context, id string) (*EnrollmentToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.enrollTokens[id]
	if t == nil {
		return nil, ErrEnrollTokenNotFound
	}
	if t.RevokedAt == nil {
		now := r.clock.Now()
		t.RevokedAt = &now
		r.auditLocked(NewAuditEvent(ctx, AuditEnrollTokenRevoked, t.ID, nil))
	}
	return cloneEnrollToken(t), nil
}

func (r *InMemoryRepository) Enroll(ctx context.Context, tokenHash []byte, displayName string, cred *NodeCredential) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	var tok *EnrollmentToken
	for _, t := range r.enrollTokens {
		if bytes.Equal(t.Hash, tokenHash) {
			tok = t
		}
	}
	if tok == nil || tok.UsedAt != nil || tok.RevokedAt != nil || !tok.ExpiresAt.After(now) ||
		(tok.NodeID != nil && *tok.NodeID != cred.NodeID) {
		return ErrEnrollTokenInvalid
	}
	if tok.NodeID == nil {
		for _, c := range r.nodeCreds {
			if c.NodeID == cred.NodeID && r.liveLocked(c, now) {
				return ErrNodeAlreadyEnrolled
			}
		}
	}
	if _, dup := r.nodeCreds[cred.Serial]; dup {
		return errTokenCollision // 128-bit random serial; never expected (PRIMARY KEY in PostgreSQL)
	}
	if r.nodes[cred.NodeID] == nil {
		if r.nodeMaxCount > 0 && len(r.nodes) >= r.nodeMaxCount {
			return domain.ErrNodeLimitReached
		}
		r.nodes[cred.NodeID] = &inMemoryNode{id: cred.NodeID, displayName: displayName, createdAt: now, lastSeenAt: now,
			interval: domain.DefaultTelemetryInterval}
	}
	tok.UsedAt, tok.UsedByNode = &now, &cred.NodeID
	cred.State, cred.IssuedAt, cred.ApprovedAt, cred.ApprovedBy, cred.RevokedAt = NodeStatePending, now, nil, nil, nil
	r.nodeCreds[cred.Serial] = r.cloneCredLocked(cred)
	cred.DisplayName = r.nodes[cred.NodeID].displayName
	r.auditLocked(EnrollAudit(tok.ID, cred))
	return nil
}

func (r *InMemoryRepository) RenewNodeCredential(ctx context.Context, oldSerial string, cred *NodeCredential) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	old := r.nodeCreds[oldSerial]
	if old == nil || old.State != NodeStateApproved || !r.liveLocked(old, now) {
		return ErrCredentialNotApproved
	}
	if _, dup := r.nodeCreds[cred.Serial]; dup {
		return errTokenCollision
	}
	cred.NodeID, cred.State, cred.IssuedAt, cred.ApprovedAt, cred.ApprovedBy, cred.RevokedAt = old.NodeID, NodeStateApproved, now, &now, nil, nil
	r.nodeCreds[cred.Serial] = r.cloneCredLocked(cred)
	r.auditLocked(NewAuditEvent(ctx, AuditNodeRenewed, cred.NodeID, CredDetails(cred, "old_serial", oldSerial)))
	return nil
}

func (r *InMemoryRepository) AuthenticateNodeCert(ctx context.Context, serial string, fingerprint []byte) (*NodeCredential, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c := r.nodeCreds[serial]
	switch {
	case c == nil || !bytes.Equal(c.Fingerprint, fingerprint) || r.nodes[c.NodeID] == nil:
		return nil, ErrCredentialUnknown
	case c.RevokedAt != nil:
		return nil, ErrCredentialRevoked
	}
	return r.cloneCredLocked(c), nil
}

func (r *InMemoryRepository) ListNodeCredentials(ctx context.Context) ([]*NodeCredential, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*NodeCredential, 0, len(r.nodeCreds))
	for _, c := range r.nodeCreds {
		out = append(out, r.cloneCredLocked(c))
	}
	slices.SortFunc(out, func(a, b *NodeCredential) int {
		if c := strings.Compare(a.NodeID, b.NodeID); c != 0 {
			return c
		}
		if c := a.IssuedAt.Compare(b.IssuedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Serial, b.Serial)
	})
	return out, nil
}

func (r *InMemoryRepository) ApproveNodeCredential(ctx context.Context, nodeID string, fingerprint []byte, approvedBy string) (*NodeCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	for _, c := range r.nodeCreds {
		if c.NodeID == nodeID && bytes.Equal(c.Fingerprint, fingerprint) && c.State == NodeStatePending && r.liveLocked(c, now) {
			c.State, c.ApprovedAt, c.ApprovedBy = NodeStateApproved, &now, &approvedBy
			r.auditLocked(NewAuditEvent(ctx, AuditNodeApproved, nodeID, CredDetails(c)))
			return r.cloneCredLocked(c), nil
		}
	}
	return nil, ErrNodeNotPending
}

func (r *InMemoryRepository) RevokeNode(ctx context.Context, nodeID string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	var creds []*NodeCredential
	for _, c := range r.nodeCreds {
		if c.NodeID == nodeID {
			creds = append(creds, c)
		}
	}
	if len(creds) == 0 {
		return false, domain.ErrNodeNotFound
	}
	wasPending := DeriveNodeState(creds, now) == NodeStatePending
	revoked := 0
	for _, c := range creds {
		if c.RevokedAt == nil {
			c.RevokedAt = &now
			revoked++
		}
	}
	if revoked > 0 {
		r.auditLocked(NewAuditEvent(ctx, AuditNodeRevoked, nodeID, RevokeNodeDetails(wasPending, revoked)))
	}
	return wasPending, nil
}
