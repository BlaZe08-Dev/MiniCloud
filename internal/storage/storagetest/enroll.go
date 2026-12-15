package storagetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// EnrollNodeID is a valid node UUID (ADR-0022 shape) numbered i.
func EnrollNodeID(i int) string { return fmt.Sprintf("%08x-0000-4000-8000-%012x", i, i) }

// NewTestCred is a credential for nodeID with a random serial and fingerprint, valid for an hour.
func NewTestCred(nodeID string) *storage.NodeCredential {
	b := make([]byte, 48)
	_, _ = rand.Read(b)
	now := time.Now()
	return &storage.NodeCredential{Serial: hex.EncodeToString(b[:16]), NodeID: nodeID, Fingerprint: b[16:],
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour)}
}

func newEnrollToken(t *testing.T, repo AuthRepo, createdBy string, node *string, expiry time.Duration) (string, *storage.EnrollmentToken) {
	t.Helper()
	raw, hash, err := storage.NewEnrollToken()
	if err != nil {
		t.Fatal(err)
	}
	id, _ := storage.NewAuthID("et")
	tok := &storage.EnrollmentToken{ID: id, Hash: hash, NodeID: node, CreatedBy: createdBy}
	if err := repo.CreateEnrollToken(context.Background(), tok, expiry); err != nil {
		t.Fatalf("CreateEnrollToken: %v", err)
	}
	return raw, tok
}

func enroll(repo AuthRepo, raw string, c *storage.NodeCredential) error {
	return repo.Enroll(context.Background(), storage.HashAPIToken(raw), "box", c)
}

// RunEnrollConformance runs every V3-2c storage case (ADR-0025 Sections 6.2 to 6.4) against one
// repository kind. Each case builds its own repository; each refusal has a positive control.
func RunEnrollConformance(t *testing.T, factory func(t *testing.T) AuthRepo) {
	ctx := context.Background()

	t.Run("TokenRefusals", func(t *testing.T) {
		repo := factory(t)
		admin := newClient(t, repo, "admin", storage.ScopeAdmin)
		raw, _ := newEnrollToken(t, repo, admin.ID, nil, time.Hour)
		c := NewTestCred(EnrollNodeID(1))
		if err := enroll(repo, raw, c); err != nil {
			t.Fatalf("control: %v", err)
		}
		if c.State != storage.NodeStatePending || c.IssuedAt.IsZero() || c.DisplayName != "box" {
			t.Fatalf("enrolled credential %+v, want pending with issue time and display name", c)
		}
		if err := enroll(repo, raw, NewTestCred(EnrollNodeID(2))); !errors.Is(err, storage.ErrEnrollTokenInvalid) {
			t.Errorf("reused token: %v", err)
		}
		unknown, _, _ := storage.NewEnrollToken()
		if err := enroll(repo, unknown, NewTestCred(EnrollNodeID(3))); !errors.Is(err, storage.ErrEnrollTokenInvalid) {
			t.Errorf("unknown token: %v", err)
		}
		rev, revTok := newEnrollToken(t, repo, admin.ID, nil, time.Hour)
		if got, err := repo.RevokeEnrollToken(ctx, revTok.ID); err != nil || got.RevokedAt == nil || got.Hash != nil {
			t.Fatalf("RevokeEnrollToken: %+v %v", got, err)
		}
		if err := enroll(repo, rev, NewTestCred(EnrollNodeID(4))); !errors.Is(err, storage.ErrEnrollTokenInvalid) {
			t.Errorf("revoked token: %v", err)
		}
		exp, _ := newEnrollToken(t, repo, admin.ID, nil, time.Microsecond)
		time.Sleep(20 * time.Millisecond)
		if err := enroll(repo, exp, NewTestCred(EnrollNodeID(5))); !errors.Is(err, storage.ErrEnrollTokenInvalid) {
			t.Errorf("expired token: %v", err)
		}
		if _, err := repo.RevokeEnrollToken(ctx, "et_missing"); !errors.Is(err, storage.ErrEnrollTokenNotFound) {
			t.Errorf("revoke unknown: %v", err)
		}
		for _, d := range []time.Duration{0, -time.Second, storage.MaxEnrollTokenExpiry + time.Second} {
			_, hash, _ := storage.NewEnrollToken()
			if err := repo.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: "et_x", Hash: hash, CreatedBy: admin.ID}, d); err == nil {
				t.Errorf("expiry %v accepted", d)
			}
		}
		creds, _ := repo.ListNodeCredentials(ctx)
		if len(creds) != 1 || creds[0].Serial != c.Serial {
			t.Fatalf("credentials %d, want only the control's", len(creds))
		}
	})

	t.Run("ConcurrentUseOfOneTokenEnrollsOnce", func(t *testing.T) {
		repo := factory(t)
		admin := newClient(t, repo, "admin", storage.ScopeAdmin)
		raw, _ := newEnrollToken(t, repo, admin.ID, nil, time.Hour)
		const n = 8
		var (
			wg   sync.WaitGroup
			mu   sync.Mutex
			oks  int
			errs []error
		)
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				err := enroll(repo, raw, NewTestCred(EnrollNodeID(100+i)))
				mu.Lock()
				defer mu.Unlock()
				if err == nil {
					oks++
				} else if !errors.Is(err, storage.ErrEnrollTokenInvalid) {
					errs = append(errs, err)
				}
			}()
		}
		close(start)
		wg.Wait()
		creds, _ := repo.ListNodeCredentials(ctx)
		if oks != 1 || len(errs) != 0 || len(creds) != 1 {
			t.Fatalf("successes %d, other errors %v, credentials %d; want exactly one", oks, errs, len(creds))
		}
	})

	t.Run("BindingAndReEnrollment", func(t *testing.T) {
		repo := factory(t)
		admin := newClient(t, repo, "admin", storage.ScopeAdmin)
		x, y := EnrollNodeID(1), EnrollNodeID(2)
		first, _ := newEnrollToken(t, repo, admin.ID, nil, time.Hour)
		if err := enroll(repo, first, NewTestCred(x)); err != nil {
			t.Fatal(err)
		}
		// A6: an unbound token cannot add a credential to a node with a live (here pending) one, and is not consumed.
		unbound, _ := newEnrollToken(t, repo, admin.ID, nil, time.Hour)
		if err := enroll(repo, unbound, NewTestCred(x)); !errors.Is(err, storage.ErrNodeAlreadyEnrolled) {
			t.Fatalf("unbound token for enrolled node: %v", err)
		}
		if err := enroll(repo, unbound, NewTestCred(y)); err != nil {
			t.Fatalf("the refused token was consumed: %v", err)
		}
		// A bound token works only for its node, and is not consumed by the wrong one.
		bound, _ := newEnrollToken(t, repo, admin.ID, &x, time.Hour)
		if err := enroll(repo, bound, NewTestCred(EnrollNodeID(3))); !errors.Is(err, storage.ErrEnrollTokenInvalid) {
			t.Fatalf("bound token for another node: %v", err)
		}
		rekey := NewTestCred(x)
		if err := enroll(repo, bound, rekey); err != nil || rekey.State != storage.NodeStatePending {
			t.Fatalf("re-key with bound token: %v %+v", err, rekey)
		}
		// A node whose credentials are all revoked takes an unbound token again.
		if _, err := repo.RevokeNode(ctx, y); err != nil {
			t.Fatal(err)
		}
		again, _ := newEnrollToken(t, repo, admin.ID, nil, time.Hour)
		if err := enroll(repo, again, NewTestCred(y)); err != nil {
			t.Fatalf("enroll after revoke: %v", err)
		}
	})

	t.Run("ApproveAuthenticateRevoke", func(t *testing.T) {
		repo := factory(t)
		admin := newClient(t, repo, "admin", storage.ScopeAdmin)
		x := EnrollNodeID(1)
		raw, _ := newEnrollToken(t, repo, admin.ID, nil, time.Hour)
		c := NewTestCred(x)
		if err := enroll(repo, raw, c); err != nil {
			t.Fatal(err)
		}
		got, err := repo.AuthenticateNodeCert(ctx, c.Serial, c.Fingerprint)
		if err != nil || got.State != storage.NodeStatePending || got.NodeID != x {
			t.Fatalf("pending credential: %+v %v", got, err)
		}
		if _, err := repo.AuthenticateNodeCert(ctx, c.Serial, NewTestCred(x).Fingerprint); !errors.Is(err, storage.ErrCredentialUnknown) {
			t.Errorf("right serial, wrong fingerprint: %v", err)
		}
		if _, err := repo.AuthenticateNodeCert(ctx, "ffff", c.Fingerprint); !errors.Is(err, storage.ErrCredentialUnknown) {
			t.Errorf("unknown serial: %v", err)
		}
		if _, err := repo.ApproveNodeCredential(ctx, x, NewTestCred(x).Fingerprint, admin.ID); !errors.Is(err, storage.ErrNodeNotPending) {
			t.Errorf("wrong fingerprint approved: %v", err)
		}
		if _, err := repo.ApproveNodeCredential(ctx, EnrollNodeID(9), c.Fingerprint, admin.ID); !errors.Is(err, storage.ErrNodeNotPending) {
			t.Errorf("fingerprint under another node approved: %v", err)
		}
		if got, _ := repo.AuthenticateNodeCert(ctx, c.Serial, c.Fingerprint); got.State != storage.NodeStatePending {
			t.Fatal("a refused approval changed the state")
		}
		ap, err := repo.ApproveNodeCredential(ctx, x, c.Fingerprint, admin.ID)
		if err != nil || ap.State != storage.NodeStateApproved || ap.ApprovedAt == nil || ap.ApprovedBy == nil || *ap.ApprovedBy != admin.ID {
			t.Fatalf("approve: %+v %v", ap, err)
		}
		if _, err := repo.ApproveNodeCredential(ctx, x, c.Fingerprint, admin.ID); !errors.Is(err, storage.ErrNodeNotPending) {
			t.Errorf("second approve: %v", err)
		}
		if got, _ := repo.AuthenticateNodeCert(ctx, c.Serial, c.Fingerprint); got.State != storage.NodeStateApproved {
			t.Fatal("not approved after approval")
		}
		wasPending, err := repo.RevokeNode(ctx, x)
		if err != nil || wasPending {
			t.Fatalf("revoke approved node: wasPending %v err %v", wasPending, err)
		}
		if _, err := repo.AuthenticateNodeCert(ctx, c.Serial, c.Fingerprint); !errors.Is(err, storage.ErrCredentialRevoked) {
			t.Errorf("after revoke: %v", err)
		}
		if _, err := repo.RevokeNode(ctx, EnrollNodeID(9)); !errors.Is(err, domain.ErrNodeNotFound) {
			t.Errorf("revoke unknown node: %v", err)
		}
		// Rejection: revoking a pending node reports wasPending, and approval is then impossible.
		y := EnrollNodeID(2)
		raw2, _ := newEnrollToken(t, repo, admin.ID, nil, time.Hour)
		p := NewTestCred(y)
		if err := enroll(repo, raw2, p); err != nil {
			t.Fatal(err)
		}
		if wasPending, err := repo.RevokeNode(ctx, y); err != nil || !wasPending {
			t.Fatalf("reject pending node: wasPending %v err %v", wasPending, err)
		}
		if _, err := repo.ApproveNodeCredential(ctx, y, p.Fingerprint, admin.ID); !errors.Is(err, storage.ErrNodeNotPending) {
			t.Errorf("approve after rejection: %v", err)
		}
		list, _ := repo.ListNodeCredentials(ctx)
		if len(list) != 2 || list[0].NodeID != x || list[1].NodeID != y || list[0].DisplayName != "box" || list[0].Fingerprint.String()[:7] != "sha256:" {
			t.Fatalf("list %+v", list)
		}
		if s := storage.DeriveNodeState(list[:1], time.Now()); s != storage.NodeStateRevoked {
			t.Errorf("derived state %q", s)
		}
	})

	t.Run("RenewalKeepsApprovalPendingCannotRenew", func(t *testing.T) {
		repo := factory(t)
		admin := newClient(t, repo, "admin", storage.ScopeAdmin)
		x := EnrollNodeID(1)
		raw, _ := newEnrollToken(t, repo, admin.ID, nil, time.Hour)
		c := NewTestCred(x)
		if err := enroll(repo, raw, c); err != nil {
			t.Fatal(err)
		}
		if err := repo.RenewNodeCredential(ctx, c.Serial, NewTestCred("")); !errors.Is(err, storage.ErrCredentialNotApproved) {
			t.Fatalf("pending credential renewed: %v", err)
		}
		if err := repo.RenewNodeCredential(ctx, "ffff", NewTestCred("")); !errors.Is(err, storage.ErrCredentialNotApproved) {
			t.Fatalf("unknown credential renewed: %v", err)
		}
		if _, err := repo.ApproveNodeCredential(ctx, x, c.Fingerprint, admin.ID); err != nil {
			t.Fatal(err)
		}
		n := NewTestCred("")
		if err := repo.RenewNodeCredential(ctx, c.Serial, n); err != nil || n.NodeID != x || n.State != storage.NodeStateApproved {
			t.Fatalf("renew: %v %+v", err, n)
		}
		for _, cr := range []*storage.NodeCredential{c, n} {
			if got, err := repo.AuthenticateNodeCert(ctx, cr.Serial, cr.Fingerprint); err != nil || got.State != storage.NodeStateApproved {
				t.Fatalf("old and new both valid and approved: %+v %v", got, err)
			}
		}
		if _, err := repo.RevokeNode(ctx, x); err != nil {
			t.Fatal(err)
		}
		if err := repo.RenewNodeCredential(ctx, n.Serial, NewTestCred("")); !errors.Is(err, storage.ErrCredentialNotApproved) {
			t.Fatalf("revoked credential renewed: %v", err)
		}
	})

	// A renewal racing a revoke must never leave a live credential behind (the node row lock).
	t.Run("RenewRacingRevokeLeavesNothingLive", func(t *testing.T) {
		repo := factory(t)
		admin := newClient(t, repo, "admin", storage.ScopeAdmin)
		for i := range 10 {
			x := EnrollNodeID(1000 + i)
			raw, _ := newEnrollToken(t, repo, admin.ID, nil, time.Hour)
			c := NewTestCred(x)
			if err := enroll(repo, raw, c); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.ApproveNodeCredential(ctx, x, c.Fingerprint, admin.ID); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			wg.Add(2)
			go func() { defer wg.Done(); _ = repo.RenewNodeCredential(ctx, c.Serial, NewTestCred("")) }()
			go func() { defer wg.Done(); _, _ = repo.RevokeNode(ctx, x) }()
			wg.Wait()
			list, _ := repo.ListNodeCredentials(ctx)
			for _, cr := range list {
				if cr.NodeID == x && cr.RevokedAt == nil {
					t.Fatalf("round %d: credential %s live after revoke", i, cr.Serial)
				}
			}
		}
	})
}
