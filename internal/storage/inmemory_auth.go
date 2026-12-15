package storage

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"time"
)

var _ AuthRepository = (*InMemoryRepository)(nil)

func cloneClient(c *APIClient) *APIClient {
	cp := *c
	cp.Scopes = slices.Clone(c.Scopes)
	return &cp
}

func cloneToken(t *APIToken) *APIToken {
	cp := *t
	cp.Hash = nil
	return &cp
}

func (r *InMemoryRepository) clientByNameLocked(name string) *APIClient {
	for _, c := range r.clients {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (r *InMemoryRepository) createClientLocked(c *APIClient) error {
	if c.Scopes == nil {
		c.Scopes = []string{} // scopes is NOT NULL; no scopes is an empty set
	}
	if r.clientByNameLocked(c.Name) != nil || r.clients[c.ID] != nil {
		return ErrClientExists
	}
	c.CreatedAt = r.clock.Now()
	r.clients[c.ID] = cloneClient(c)
	return nil
}

func (r *InMemoryRepository) createTokenLocked(c *APIClient, tok *APIToken, expiry time.Duration) error {
	if err := CheckTokenExpiry(expiry); err != nil {
		return err
	}
	for _, t := range r.tokens {
		if t.ID == tok.ID || bytes.Equal(t.Hash, tok.Hash) {
			return errTokenCollision // 96- or 256-bit random values; never expected (UNIQUE in PostgreSQL)
		}
	}
	now := r.clock.Now()
	tok.ClientID, tok.CreatedAt, tok.ExpiresAt, tok.RevokedAt = c.ID, now, now.Add(expiry), nil
	cp := *tok
	cp.Hash = slices.Clone(tok.Hash)
	r.tokens[tok.ID] = &cp
	return nil
}

func (r *InMemoryRepository) CreateClient(ctx context.Context, c *APIClient) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.createClientLocked(c); err != nil {
		return err
	}
	r.auditLocked(NewAuditEvent(ctx, AuditClientCreated, c.ID, map[string]any{"name": c.Name, "scopes": strings.Join(c.Scopes, " ")}))
	return nil
}

func (r *InMemoryRepository) ListClients(ctx context.Context) ([]*APIClient, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*APIClient, 0, len(r.clients))
	for _, c := range r.clients {
		out = append(out, cloneClient(c))
	}
	slices.SortFunc(out, func(a, b *APIClient) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (r *InMemoryRepository) DisableClient(ctx context.Context, id string) (*APIClient, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.clients[id]
	if c == nil {
		return nil, ErrClientNotFound
	}
	if c.DisabledAt == nil {
		now := r.clock.Now()
		c.DisabledAt = &now
		r.auditLocked(NewAuditEvent(ctx, AuditClientDisabled, c.ID, nil))
	}
	return cloneClient(c), nil
}

func (r *InMemoryRepository) CreateToken(ctx context.Context, clientName string, tok *APIToken, expiry time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.clientByNameLocked(clientName)
	if c == nil {
		return ErrClientNotFound
	}
	if c.DisabledAt != nil {
		return ErrClientDisabled
	}
	if err := r.createTokenLocked(c, tok, expiry); err != nil {
		return err
	}
	r.auditLocked(NewAuditEvent(ctx, AuditTokenCreated, tok.ID, map[string]any{"client_id": c.ID}))
	return nil
}

func (r *InMemoryRepository) ListTokens(ctx context.Context) ([]*APIToken, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*APIToken, 0, len(r.tokens))
	for _, t := range r.tokens {
		out = append(out, cloneToken(t))
	}
	slices.SortFunc(out, func(a, b *APIToken) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (r *InMemoryRepository) RevokeToken(ctx context.Context, id string) (*APIToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.tokens[id]
	if t == nil {
		return nil, ErrTokenNotFound
	}
	if t.RevokedAt == nil {
		now := r.clock.Now()
		t.RevokedAt = &now
		r.auditLocked(NewAuditEvent(ctx, AuditTokenRevoked, t.ID, map[string]any{"client_id": t.ClientID}))
	}
	return cloneToken(t), nil
}

func (r *InMemoryRepository) AuthenticateToken(ctx context.Context, hash []byte) (*Principal, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, t := range r.tokens {
		if !bytes.Equal(t.Hash, hash) {
			continue
		}
		c := r.clients[t.ClientID]
		switch {
		case t.RevokedAt != nil:
			return nil, ErrTokenRevoked
		case !t.ExpiresAt.After(r.clock.Now()):
			return nil, ErrTokenExpired
		case c.DisabledAt != nil:
			return nil, ErrTokenClientDisabled
		}
		return &Principal{TokenID: t.ID, ClientID: c.ID, Scopes: slices.Clone(c.Scopes)}, nil
	}
	return nil, ErrTokenUnknown
}

func (r *InMemoryRepository) BootstrapAdmin(ctx context.Context, c *APIClient, tok *APIToken, expiry time.Duration) error {
	if err := CheckTokenExpiry(expiry); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.clients {
		if e.DisabledAt == nil && slices.Contains(e.Scopes, ScopeAdmin) {
			return ErrAdminExists
		}
	}
	c.Scopes = []string{ScopeAdmin}
	if err := r.createClientLocked(c); err != nil {
		return err
	}
	if err := r.createTokenLocked(c, tok, expiry); err != nil {
		return err
	}
	r.auditLocked(BootstrapAudit(c, tok))
	return nil
}
