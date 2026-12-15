package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

const adminUsage = `usage:
  coordinator admin bootstrap [--name admin] [--expires 2160h]
      creates the first admin client (scope admin) and its token in the database at MINICLOUD_DATABASE_URL
      and prints the token once to stdout. Refused while an enabled admin client exists.
      Lost admin token: with no other admin token left, disable the admin client directly in the database
      (UPDATE api_clients SET disabled_at = now() WHERE name = '<name>'), then bootstrap again with a new --name.`

// bootstrapSchemaVersion is the migration that creates api_clients and api_tokens.
const bootstrapSchemaVersion = 13

// runAdmin runs `coordinator admin ...` (ADR-0025 Section 5.2) and returns the exit code.
func runAdmin(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "bootstrap" {
		fmt.Fprintln(stderr, adminUsage)
		return 2
	}
	fs := flag.NewFlagSet("admin bootstrap", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "admin", "name of the admin client")
	expires := fs.Duration("expires", storage.DefaultTokenExpiry, "token lifetime, at most 8760h")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %q\n%s\n", fs.Args(), adminUsage)
		return 2
	}
	url := os.Getenv("MINICLOUD_DATABASE_URL")
	if url == "" {
		fmt.Fprintln(stderr, "admin bootstrap: MINICLOUD_DATABASE_URL is required")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		fmt.Fprintln(stderr, "admin bootstrap: database configuration refused") // the URL may hold a password
		return 1
	}
	defer pool.Close()
	if v, err := postgres.CurrentSchemaVersion(ctx, pool); err != nil || v < bootstrapSchemaVersion {
		fmt.Fprintf(stderr, "admin bootstrap: the database schema must be at version %d or later (run migrate first)\n", bootstrapSchemaVersion)
		return 1
	}
	if err := bootstrapAdmin(ctx, postgres.NewRepository(pool), *name, *expires, stdout); err != nil {
		fmt.Fprintln(stderr, "admin bootstrap:", err)
		return 1
	}
	return 0
}

// bootstrapAdmin creates the admin client and token in store and writes only the raw token line to
// stdout; the token is not kept anywhere else.
func bootstrapAdmin(ctx context.Context, store storage.AuthRepository, name string, expiry time.Duration, stdout io.Writer) error {
	if !api.ValidIdentifier(name) { // F-V3-2b-audit-2: the name must be one mc admin token create can name
		return errors.New("--name must be 1 to 128 characters of A-Z, a-z, 0-9, _ and -")
	}
	if err := storage.CheckTokenExpiry(expiry); err != nil {
		return err
	}
	raw, hash, err := storage.NewAPIToken()
	if err != nil {
		return err
	}
	cid, err := storage.NewAuthID("cl")
	if err != nil {
		return err
	}
	tid, err := storage.NewAuthID("tok")
	if err != nil {
		return err
	}
	tok := &storage.APIToken{ID: tid, Hash: hash}
	if err := store.BootstrapAdmin(ctx, &storage.APIClient{ID: cid, Name: name}, tok, expiry); err != nil {
		if errors.Is(err, storage.ErrAdminExists) {
			return fmt.Errorf("%w; refusing (see 'coordinator admin' usage for a lost token)", err)
		}
		return err
	}
	_, err = fmt.Fprintln(stdout, raw)
	return err
}
