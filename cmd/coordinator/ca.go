package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

const caUsage = `usage:
  coordinator ca init [--force]
      makes the MiniCloud CA: certificate to MINICLOUD_TLS_CLIENT_CA_FILE, key (0600) to MINICLOUD_CA_KEY_FILE.
      --force replaces an existing CA; only with the coordinator stopped (MINICLOUD_HTTP_ADDR must be free).
  coordinator ca issue-server --host <name or IP> [--host ...] [--force]
      signs a server certificate with the MiniCloud CA: certificate to MINICLOUD_TLS_CERT_FILE, key (0600)
      to MINICLOUD_TLS_KEY_FILE. --force replaces existing files.`

// hostList collects repeated --host flags.
type hostList []string

func (h *hostList) String() string     { return strings.Join(*h, ",") }
func (h *hostList) Set(v string) error { *h = append(*h, v); return nil }

// runCA runs `coordinator ca ...` (ADR-0025 Section 4.3) and returns the exit code. It reads the
// file paths from the same settings the coordinator reads, prints paths and the certificate
// fingerprint, and never prints a key.
func runCA(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, caUsage)
		return 2
	}
	fs := flag.NewFlagSet("ca "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	force := fs.Bool("force", false, "replace existing files")
	var hosts hostList
	if args[0] == "issue-server" {
		fs.Var(&hosts, "host", "server name or IP for the certificate SAN (repeatable)")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %q\n%s\n", fs.Args(), caUsage)
		return 2
	}
	var err error
	switch args[0] {
	case "init":
		err = caInit(*force, stdout)
	case "issue-server":
		err = caIssueServer(hosts, *force, stdout)
	default:
		fmt.Fprintf(stderr, "unknown ca command %q\n%s\n", args[0], caUsage)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "coordinator ca %s: %v\n", args[0], err)
		return 1
	}
	return 0
}

func requireEnv(keys ...string) ([]string, error) {
	vals := make([]string, len(keys))
	for i, k := range keys {
		if vals[i] = os.Getenv(k); vals[i] == "" {
			return nil, fmt.Errorf("%s must be set", k)
		}
	}
	return vals, nil
}

// refuseExisting fails if any path exists (or cannot be checked), so nothing is replaced without --force.
func refuseExisting(paths ...string) error {
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("%s already exists; use --force to replace it", p)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// coordinatorStopped is the --force guard of ADR-0025 Section 4.5 ("with the coordinator stopped"):
// it refuses while something listens on any address in MINICLOUD_HTTP_ADDR (ADR-0028 Section 18.2 RA-1).
// shortcut: it sees only a coordinator on these addresses; one started with another address is not detected.
func coordinatorStopped() error {
	raw := os.Getenv("MINICLOUD_HTTP_ADDR")
	if raw == "" {
		raw = "127.0.0.1:8080"
	}
	addrs, err := config.ParseHTTPAddrs(raw)
	if err != nil {
		return fmt.Errorf("cannot check that the coordinator is stopped: %w", err)
	}
	for _, addr := range addrs {
		if config.IsRandomPort(addr) {
			return fmt.Errorf("cannot check that the coordinator is stopped: MINICLOUD_HTTP_ADDR address %q has no fixed port", addr)
		}
		ln, err := net.Listen("tcp", addr)
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("MINICLOUD_HTTP_ADDR %s is in use; stop the coordinator before replacing the CA", addr)
		}
		if err != nil {
			return fmt.Errorf("cannot check that the coordinator is stopped on %s: %w", addr, err)
		}
		if err := ln.Close(); err != nil {
			return err
		}
	}
	return nil
}

func caInit(force bool, stdout io.Writer) error {
	v, err := requireEnv("MINICLOUD_TLS_CLIENT_CA_FILE", "MINICLOUD_CA_KEY_FILE")
	if err != nil {
		return err
	}
	certPath, keyPath := v[0], v[1]
	if force {
		err = coordinatorStopped()
	} else {
		err = refuseExisting(certPath, keyPath)
	}
	if err != nil {
		return err
	}
	certPEM, keyPEM, err := pki.NewCA(time.Now())
	if err != nil {
		return err
	}
	if err := pki.WriteFile(keyPath, keyPEM, 0o600, force); err != nil {
		return fmt.Errorf("writing CA key: %w", err)
	}
	if err := pki.WriteFile(certPath, certPEM, 0o644, force); err != nil {
		return fmt.Errorf("writing CA certificate: %w", err)
	}
	fmt.Fprintf(stdout, "MiniCloud CA created\n  certificate: %s\n  key:         %s (mode 0600, keep it on this machine)\n  fingerprint: %s\n",
		certPath, keyPath, pki.Fingerprint(certPEM))
	if force {
		fmt.Fprintln(stdout, "The old CA no longer verifies anything: re-issue the server certificate and re-enroll every node.")
	}
	return nil
}

func caIssueServer(hosts []string, force bool, stdout io.Writer) error {
	v, err := requireEnv("MINICLOUD_TLS_CLIENT_CA_FILE", "MINICLOUD_CA_KEY_FILE", "MINICLOUD_TLS_CERT_FILE", "MINICLOUD_TLS_KEY_FILE")
	if err != nil {
		return err
	}
	caPath, caKeyPath, certPath, keyPath := v[0], v[1], v[2], v[3]
	if len(hosts) == 0 {
		return errors.New("at least one --host is required")
	}
	if !force {
		if err := refuseExisting(certPath, keyPath); err != nil {
			return err
		}
	}
	caKeyPEM, err := pki.ReadKeyFile(caKeyPath)
	if err != nil {
		return err
	}
	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		return fmt.Errorf("CA certificate: %w", err)
	}
	certPEM, keyPEM, err := pki.IssueServer(caPEM, caKeyPEM, hosts, time.Now())
	if err != nil {
		return err
	}
	if err := pki.WriteFile(keyPath, keyPEM, 0o600, force); err != nil {
		return fmt.Errorf("writing server key: %w", err)
	}
	if err := pki.WriteFile(certPath, certPEM, 0o644, force); err != nil {
		return fmt.Errorf("writing server certificate: %w", err)
	}
	fmt.Fprintf(stdout, "server certificate issued for %s\n  certificate: %s\n  key:         %s (mode 0600)\n  fingerprint: %s\n",
		strings.Join(hosts, ", "), certPath, keyPath, pki.Fingerprint(certPEM))
	return nil
}
