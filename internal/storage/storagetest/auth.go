package storagetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// AuthRepo is a repository with both the job and the auth methods (ADR-0025 slice V3-2b).
type AuthRepo interface {
	storage.Repository
	storage.AuthRepository
}

func newClient(t *testing.T, repo AuthRepo, name string, scopes ...string) *storage.APIClient {
	t.Helper()
	c := &storage.APIClient{ID: "cl_" + name, Name: name, Scopes: scopes}
	if err := repo.CreateClient(context.Background(), c); err != nil {
		t.Fatalf("CreateClient %s: %v", name, err)
	}
	return c
}

// newToken stores a token for client name and returns the raw token and the stored view.
func newToken(t *testing.T, repo AuthRepo, name string, expiry time.Duration) (string, *storage.APIToken) {
	t.Helper()
	raw, hash, err := storage.NewAPIToken()
	if err != nil {
		t.Fatal(err)
	}
	id, _ := storage.NewAuthID("tok")
	tok := &storage.APIToken{ID: id, Hash: hash}
	if err := repo.CreateToken(context.Background(), name, tok, expiry); err != nil {
		t.Fatalf("CreateToken for %s: %v", name, err)
	}
	return raw, tok
}

func authenticate(repo AuthRepo, raw string) (*storage.Principal, error) {
	return repo.AuthenticateToken(context.Background(), storage.HashAPIToken(raw))
}

// RunAuthConformance runs every V3-2b storage case against one repository kind. Each case builds
// its own repository; each failure case has a positive control on the same repository.
func RunAuthConformance(t *testing.T, factory func(t *testing.T) AuthRepo) {
	ctx := context.Background()

	t.Run("ClientsCreateListDuplicate", func(t *testing.T) {
		repo := factory(t)
		newClient(t, repo, "zeta", storage.ScopeJobsRead)
		a := newClient(t, repo, "alpha", storage.ScopeJobsSubmit, storage.ScopeClusterRead)
		if a.CreatedAt.IsZero() {
			t.Fatal("CreatedAt not filled")
		}
		dup := &storage.APIClient{ID: "cl_other", Name: "alpha", Scopes: []string{}}
		if err := repo.CreateClient(ctx, dup); !errors.Is(err, storage.ErrClientExists) {
			t.Fatalf("duplicate name: err = %v, want ErrClientExists", err)
		}
		cs, err := repo.ListClients(ctx)
		if err != nil || len(cs) != 2 || cs[0].Name != "alpha" || cs[1].Name != "zeta" {
			t.Fatalf("ListClients = %v, %v; want alpha, zeta", cs, err)
		}
		if !slices.Equal(cs[0].Scopes, []string{storage.ScopeJobsSubmit, storage.ScopeClusterRead}) || cs[0].DisabledAt != nil {
			t.Fatalf("alpha = %+v", cs[0])
		}
	})

	t.Run("TokenAuthenticatesWithClientScopes", func(t *testing.T) {
		repo := factory(t)
		c := newClient(t, repo, "ci", storage.ScopeJobsSubmit, storage.ScopeJobsRead)
		raw, tok := newToken(t, repo, "ci", time.Hour)
		if tok.ClientID != c.ID || tok.ExpiresAt.Sub(tok.CreatedAt) != time.Hour {
			t.Fatalf("stored token = %+v", tok)
		}
		p, err := authenticate(repo, raw)
		if err != nil || p.ClientID != c.ID || p.TokenID != tok.ID || !slices.Equal(p.Scopes, c.Scopes) {
			t.Fatalf("AuthenticateToken = %+v, %v", p, err)
		}
		other, _, _ := storage.NewAPIToken()
		if _, err := authenticate(repo, other); !errors.Is(err, storage.ErrTokenUnknown) {
			t.Fatalf("unknown token: err = %v, want ErrTokenUnknown", err)
		}
	})

	t.Run("CreateTokenRefusals", func(t *testing.T) {
		repo := factory(t)
		newClient(t, repo, "ci")
		for _, d := range []time.Duration{0, -time.Second, storage.MaxTokenExpiry + time.Nanosecond} {
			_, hash, _ := storage.NewAPIToken()
			if err := repo.CreateToken(ctx, "ci", &storage.APIToken{ID: "tok_x", Hash: hash}, d); err == nil {
				t.Fatalf("expiry %v accepted", d)
			}
		}
		_, hash, _ := storage.NewAPIToken()
		if err := repo.CreateToken(ctx, "nobody", &storage.APIToken{ID: "tok_y", Hash: hash}, time.Hour); !errors.Is(err, storage.ErrClientNotFound) {
			t.Fatalf("unknown client: err = %v", err)
		}
		newToken(t, repo, "ci", storage.MaxTokenExpiry) // positive control: exactly 1 year
		if ts, _ := repo.ListTokens(ctx); len(ts) != 1 {
			t.Fatalf("%d tokens stored, want 1 (refusals must store nothing)", len(ts))
		}
	})

	t.Run("ExpiredRevokedDisabledRefused", func(t *testing.T) {
		repo := factory(t)
		c := newClient(t, repo, "ci", storage.ScopeJobsRead)
		live, _ := newToken(t, repo, "ci", time.Hour)
		short, _ := newToken(t, repo, "ci", time.Microsecond)
		revoked, rtok := newToken(t, repo, "ci", time.Hour)
		time.Sleep(20 * time.Millisecond)
		if _, err := authenticate(repo, short); !errors.Is(err, storage.ErrTokenExpired) {
			t.Fatalf("expired: err = %v", err)
		}
		r1, err := repo.RevokeToken(ctx, rtok.ID)
		if err != nil || r1.RevokedAt == nil {
			t.Fatalf("RevokeToken = %+v, %v", r1, err)
		}
		r2, _ := repo.RevokeToken(ctx, rtok.ID)
		if !r2.RevokedAt.Equal(*r1.RevokedAt) {
			t.Fatalf("second revoke moved revoked_at %v -> %v", r1.RevokedAt, r2.RevokedAt)
		}
		if _, err := authenticate(repo, revoked); !errors.Is(err, storage.ErrTokenRevoked) {
			t.Fatalf("revoked: err = %v", err)
		}
		if _, err := repo.RevokeToken(ctx, "tok_missing"); !errors.Is(err, storage.ErrTokenNotFound) {
			t.Fatalf("revoke unknown: err = %v", err)
		}
		if _, err := authenticate(repo, live); err != nil { // positive control before the client is disabled
			t.Fatalf("live token refused: %v", err)
		}
		d1, err := repo.DisableClient(ctx, c.ID)
		if err != nil || d1.DisabledAt == nil {
			t.Fatalf("DisableClient = %+v, %v", d1, err)
		}
		if d2, _ := repo.DisableClient(ctx, c.ID); !d2.DisabledAt.Equal(*d1.DisabledAt) {
			t.Fatal("second disable moved disabled_at")
		}
		if _, err := authenticate(repo, live); !errors.Is(err, storage.ErrTokenClientDisabled) {
			t.Fatalf("disabled client: err = %v", err)
		}
		_, hash, _ := storage.NewAPIToken()
		if err := repo.CreateToken(ctx, "ci", &storage.APIToken{ID: "tok_z", Hash: hash}, time.Hour); !errors.Is(err, storage.ErrClientDisabled) {
			t.Fatalf("token for disabled client: err = %v", err)
		}
		if _, err := repo.DisableClient(ctx, "cl_missing"); !errors.Is(err, storage.ErrClientNotFound) {
			t.Fatalf("disable unknown: err = %v", err)
		}
	})

	t.Run("ListTokensNeverHoldsDigest", func(t *testing.T) {
		repo := factory(t)
		newClient(t, repo, "ci")
		_, a := newToken(t, repo, "ci", time.Hour)
		_, b := newToken(t, repo, "ci", time.Hour)
		ts, err := repo.ListTokens(ctx)
		if err != nil || len(ts) != 2 {
			t.Fatalf("ListTokens = %v, %v", ts, err)
		}
		for _, tk := range ts {
			if tk.Hash != nil {
				t.Fatalf("ListTokens returned a digest for %s", tk.ID)
			}
			if tk.ID != a.ID && tk.ID != b.ID {
				t.Fatalf("unexpected token %s", tk.ID)
			}
		}
	})

	t.Run("RotationKeepsClient", func(t *testing.T) {
		repo := factory(t)
		c := newClient(t, repo, "ci", storage.ScopeJobsRead)
		oldRaw, oldTok := newToken(t, repo, "ci", time.Hour)
		newRaw, _ := newToken(t, repo, "ci", time.Hour)
		if _, err := repo.RevokeToken(ctx, oldTok.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := authenticate(repo, oldRaw); !errors.Is(err, storage.ErrTokenRevoked) {
			t.Fatalf("old token: err = %v", err)
		}
		if p, err := authenticate(repo, newRaw); err != nil || p.ClientID != c.ID {
			t.Fatalf("new token = %+v, %v", p, err)
		}
	})

	t.Run("BootstrapAdminOnce", func(t *testing.T) {
		repo := factory(t)
		raw, hash, _ := storage.NewAPIToken()
		admin := &storage.APIClient{ID: "cl_admin", Name: "admin"}
		if err := repo.BootstrapAdmin(ctx, admin, &storage.APIToken{ID: "tok_a", Hash: hash}, time.Hour); err != nil {
			t.Fatalf("first bootstrap: %v", err)
		}
		if p, err := authenticate(repo, raw); err != nil || !slices.Equal(p.Scopes, []string{storage.ScopeAdmin}) {
			t.Fatalf("bootstrap token = %+v, %v", p, err)
		}
		_, hash2, _ := storage.NewAPIToken()
		if err := repo.BootstrapAdmin(ctx, &storage.APIClient{ID: "cl_admin2", Name: "admin2"}, &storage.APIToken{ID: "tok_b", Hash: hash2}, time.Hour); !errors.Is(err, storage.ErrAdminExists) {
			t.Fatalf("second bootstrap: err = %v, want ErrAdminExists", err)
		}
		if cs, _ := repo.ListClients(ctx); len(cs) != 1 {
			t.Fatalf("%d clients after a refused bootstrap, want 1", len(cs))
		}
		// Recovery: with the admin disabled, a bootstrap under a new name works.
		if _, err := repo.DisableClient(ctx, admin.ID); err != nil {
			t.Fatal(err)
		}
		if err := repo.BootstrapAdmin(ctx, &storage.APIClient{ID: "cl_admin2", Name: "admin2"}, &storage.APIToken{ID: "tok_b", Hash: hash2}, time.Hour); err != nil {
			t.Fatalf("bootstrap after disabling the admin: %v", err)
		}
	})

	t.Run("BootstrapAdminConcurrentCreatesOne", func(t *testing.T) {
		repo := factory(t)
		const n = 8
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, hash, _ := storage.NewAPIToken()
				errs[i] = repo.BootstrapAdmin(ctx, &storage.APIClient{ID: fmt.Sprintf("cl_%d", i), Name: fmt.Sprintf("admin%d", i)},
					&storage.APIToken{ID: fmt.Sprintf("tok_%d", i), Hash: hash}, time.Hour)
			}()
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case !errors.Is(err, storage.ErrAdminExists):
				t.Fatalf("unexpected error: %v", err)
			}
		}
		if cs, _ := repo.ListClients(ctx); ok != 1 || len(cs) != 1 {
			t.Fatalf("%d bootstraps succeeded, %d clients; want exactly 1 and 1", ok, len(cs))
		}
	})

	t.Run("JobOwnerRoundTrip", func(t *testing.T) {
		repo := factory(t)
		c := newClient(t, repo, "ci")
		submit := func(id string, owner *string) error {
			return repo.SubmitJob(ctx, &domain.Job{ID: id, TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued,
				MaxAttempts: 1, TimeoutSeconds: 30, OwnerClientID: owner})
		}
		if err := submit("job_owned", &c.ID); err != nil {
			t.Fatal(err)
		}
		if err := submit("job_unowned", nil); err != nil {
			t.Fatal(err)
		}
		missing := "cl_missing"
		if err := submit("job_bad_owner", &missing); err == nil {
			t.Fatal("job with an unknown owner accepted")
		}
		if j, err := repo.GetJob(ctx, "job_owned"); err != nil || j.OwnerClientID == nil || *j.OwnerClientID != c.ID {
			t.Fatalf("owned job = %+v, %v", j, err)
		}
		if j, err := repo.GetJob(ctx, "job_unowned"); err != nil || j.OwnerClientID != nil {
			t.Fatalf("unowned job owner = %v, %v", j.OwnerClientID, err)
		}
		if _, err := repo.GetJob(ctx, "job_bad_owner"); !errors.Is(err, domain.ErrJobNotFound) {
			t.Fatalf("refused job was stored: %v", err)
		}
	})
}
