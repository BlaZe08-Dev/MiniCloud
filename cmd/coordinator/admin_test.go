package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestAdminBootstrap: the first bootstrap prints exactly one line, a token that authenticates with
// scope admin; a second bootstrap is refused with ErrAdminExists and prints nothing; an expiry above
// one year is refused before anything is written (OD-42 A).
func TestAdminBootstrap(t *testing.T) {
	ctx := context.Background()
	repo := storage.NewInMemoryRepository()
	var out bytes.Buffer
	if err := bootstrapAdmin(ctx, repo, "admin", storage.MaxTokenExpiry+time.Second, &out); err == nil || out.Len() != 0 {
		t.Fatalf("expiry above 1 year: err %v, stdout %q", err, out.String())
	}
	if cs, _ := repo.ListClients(ctx); len(cs) != 0 {
		t.Fatalf("refused bootstrap wrote %d clients", len(cs))
	}
	if err := bootstrapAdmin(ctx, repo, "admin", storage.DefaultTokenExpiry, &out); err != nil {
		t.Fatal(err)
	}
	raw := strings.TrimSuffix(out.String(), "\n")
	if strings.Count(out.String(), "\n") != 1 || !storage.WellFormedAPIToken(raw) {
		t.Fatalf("stdout %q, want one token line", out.String())
	}
	p, err := repo.AuthenticateToken(ctx, storage.HashAPIToken(raw))
	if err != nil || !p.Has(storage.ScopeAdmin) {
		t.Fatalf("bootstrap token: %+v %v", p, err)
	}
	out.Reset()
	if err := bootstrapAdmin(ctx, repo, "admin2", storage.DefaultTokenExpiry, &out); !errors.Is(err, storage.ErrAdminExists) || out.Len() != 0 {
		t.Fatalf("second bootstrap: err %v, stdout %q", err, out.String())
	}
}

// TestRunAdmin_Refusals: no database URL, an unknown subcommand and extra arguments are refused
// without touching a database.
func TestRunAdmin_Refusals(t *testing.T) {
	t.Setenv("MINICLOUD_DATABASE_URL", "")
	for _, args := range [][]string{nil, {"nope"}, {"bootstrap", "extra"}, {"bootstrap"}} {
		var out, errb bytes.Buffer
		if code := runAdmin(args, &out, &errb); code == 0 || out.Len() != 0 {
			t.Errorf("%v: code %d stdout %q", args, code, out.String())
		}
	}
}

// TestAdminBootstrap_NameRule (F-V3-2b-audit-2): a name outside the API identifier rule is refused
// before anything is written; a name at the 128-byte limit is accepted (control).
func TestAdminBootstrap_NameRule(t *testing.T) {
	ctx := context.Background()
	repo := storage.NewInMemoryRepository()
	for _, name := range []string{"", "has space", "a/b", "ünï", strings.Repeat("a", 129), "a\nb"} {
		var out bytes.Buffer
		if err := bootstrapAdmin(ctx, repo, name, storage.DefaultTokenExpiry, &out); err == nil || out.Len() != 0 {
			t.Errorf("name %q: err %v, stdout %q", name, err, out.String())
		}
	}
	if cs, _ := repo.ListClients(ctx); len(cs) != 0 {
		t.Fatalf("refused names wrote %d clients", len(cs))
	}
	var out bytes.Buffer
	if err := bootstrapAdmin(ctx, repo, strings.Repeat("a", 128), storage.DefaultTokenExpiry, &out); err != nil {
		t.Fatalf("control: %v", err)
	}
}
