package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

const enrollUsage = `usage:
  worker enroll --token-file <file> [--display-name <name>] [--force]
      enrolls this node (ADR-0025 Section 6.2): makes the node key here (0600, it never leaves this machine),
      sends a CSR and the one-time enrollment token from <file> (0600) to MINICLOUD_COORDINATOR_URL (https,
      checked against MINICLOUD_CA_FILE), writes the certificate, and prints the certificate fingerprint.
      The node stays pending until the owner runs: mc admin node approve <node_id>
      --force replaces an existing node key and certificate (re-key with a token bound to this node).`

// runEnroll runs `worker enroll` and returns the exit code. The token is never printed.
func runEnroll(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("worker enroll", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tokenFile := fs.String("token-file", "", "file holding the enrollment token (mode 0600)")
	host, _ := os.Hostname()
	if domain.ValidateDisplayName(host) != nil {
		host = ""
	}
	name := fs.String("display-name", host, "name the owner sees when approving (at most 64 bytes)")
	force := fs.Bool("force", false, "replace an existing node key and certificate")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *tokenFile == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, enrollUsage)
		return 2
	}
	if err := domain.ValidateDisplayName(*name); err != nil {
		fmt.Fprintln(stderr, "worker enroll: --display-name:", err)
		return 2
	}
	cfg, err := config.LoadWorkerConfig()
	if err != nil {
		fmt.Fprintln(stderr, "worker enroll:", err)
		return 1
	}
	raw, err := pki.ReadKeyFile(*tokenFile)
	if err != nil {
		fmt.Fprintln(stderr, "worker enroll: token file:", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id, fp, err := worker.Enroll(ctx, cfg, strings.TrimSpace(string(raw)), *name, *force)
	if err != nil {
		fmt.Fprintln(stderr, "worker enroll:", err)
		return 1
	}
	fmt.Fprintf(stdout, "enrolled node %s (pending until approved: mc admin node approve %s)\ncertificate fingerprint %s\n", id, id, fp)
	return 0
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "enroll" {
		os.Exit(runEnroll(os.Args[2:], os.Stdout, os.Stderr))
	}

	// 1. Structured logging setup
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	// 2. Load and validate configuration
	cfg, err := config.LoadWorkerConfig()
	if err != nil {
		slog.Error("worker configuration validation failed", "err", err)
		os.Exit(1)
	}

	if cfg.WorkerID == "" {
		if cfg.ContainerEnabled {
			// The container task labels and reaps by a stable worker ID (ADR-0024 Sections 7.6 and 8.1
			// item 1); the generated hostname_pid fallback changes at every start.
			slog.Warn("container task disabled: MINICLOUD_WORKER_ID is not set (ADR-0024 Section 8.1 item 1)")
			cfg.ContainerEnabled = false
		}
		hostname, _ := os.Hostname()
		cfg.WorkerID = fmt.Sprintf("worker_%s_%d", hostname, os.Getpid())
	}

	slog.Info("starting MiniCloud worker process...", "worker_id", cfg.WorkerID)

	// 3. Initialize allowlisted task registry
	registry := executor.NewRegistry()

	// 4. Create and run worker agent with signal cancellation
	agent := worker.NewAgent(cfg, registry)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	go func() {
		sig := <-sigCh
		slog.Info("received termination signal, stopping worker agent", "signal", sig.String())
		cancel()
	}()

	if err := agent.Run(ctx); err != nil {
		slog.Error("worker agent terminated with error", "err", err)
		os.Exit(1)
	}

	slog.Info("worker process exited cleanly")
}
