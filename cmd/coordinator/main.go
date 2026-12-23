package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/logsafe"
	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

// newMemoryRepository builds the in-memory repository with the configured attempt lease.
func newMemoryRepository(cfg *config.CoordinatorConfig) *storage.InMemoryRepository {
	r := storage.NewInMemoryRepository(storage.WithLeaseDuration(cfg.LeaseDuration))
	r.SetNodeMaxCount(cfg.NodeMaxCount)
	return r
}

// assignmentSettings maps the validated configuration to the coordinator's assignment settings
// (ADR-0017 Section 5.5). It copies values only; coordinator.AssignmentSettings.Validate applies
// the rules.
func assignmentSettings(cfg *config.CoordinatorConfig) coordinator.AssignmentSettings {
	return coordinator.AssignmentSettings{
		AcceptWindow: cfg.AssignmentAcceptWindow,
		Interval:     cfg.AssignmentInterval,
		MaxLapses:    cfg.AssignmentMaxLapses,
		FallbackAge:  cfg.AssignmentFallbackAge,
		BatchLimit:   cfg.AssignmentBatchLimit,
		MinYield:     cfg.AssignmentMinYield,
	}
}

// configureService applies the lease, grace, default max_attempts, assignment settings and dispatch
// policy to the coordinator service. The lease duration given to the repository and to the service
// (poll metadata) must be the same value. It fails when the default max_attempts is outside the
// range a job can hold, when SetAssignmentSettings rejects the assignment settings, or when
// SetDispatchPolicy rejects the policy (P4-08c review F-R3); main exits on that error. The
// settings are applied before the policy, because round_robin is refused with invalid settings.
// On success it logs the effective policy and the settings in one line (no secrets).
func configureService(svc *coordinator.Service, cfg *config.CoordinatorConfig) error {
	svc.SetLeaseDuration(cfg.LeaseDuration)
	svc.SetGracePeriods(cfg.StartupGracePeriod, cfg.OutageGraceWindow)
	if err := svc.SetDefaultMaxAttempts(cfg.DefaultMaxAttempts); err != nil {
		return err
	}
	settings := assignmentSettings(cfg)
	if err := svc.SetAssignmentSettings(settings); err != nil {
		return fmt.Errorf("assignment settings: %w", err)
	}
	if err := svc.SetDispatchPolicy(cfg.DispatchPolicy); err != nil {
		return fmt.Errorf("dispatch policy: %w", err)
	}
	if err := svc.SetNodeSettings(cfg.NodeHardwareMaxChanges, cfg.NodeHardwareChangeWindow, cfg.NodeMaxCount); err != nil {
		return fmt.Errorf("node settings: %w", err)
	}
	if err := svc.SetNodeTelemetryInterval(cfg.NodeTelemetryInterval); err != nil {
		return fmt.Errorf("node settings: %w", err)
	}
	if err := applyPlacementConfig(svc, cfg); err != nil {
		return fmt.Errorf("placement settings: %w", err)
	}
	svc.SetAuditRetention(cfg.AuditRetention)
	slog.Info("audit event retention", "retention", cfg.AuditRetention.String(), "keep_forever", cfg.AuditRetention == 0)
	if cfg.ClientMaxOpenJobs > 0 && cfg.GlobalMaxOpenJobs > 0 {
		if err := svc.SetOpenJobLimits(cfg.ClientMaxOpenJobs, cfg.GlobalMaxOpenJobs); err != nil {
			return fmt.Errorf("open job limits: %w", err)
		}
	}
	slog.Info("dispatch policy configured",
		"policy", svc.DispatchPolicy(),
		"assignment_accept_window", settings.AcceptWindow.String(),
		"assignment_interval", settings.Interval.String(),
		"assignment_max_lapses", settings.MaxLapses,
		"assignment_fallback_age", settings.FallbackAge.String(),
		"assignment_batch_limit", settings.BatchLimit,
		"assignment_min_yield", settings.MinYield.String(),
	)
	return nil
}

// applyPlacementConfig hands the placement settings of cfg to the service: memory reserve, decline
// cool-down, unplaceable time limit and the decline cap. One function, so a test catches a missing line.
func applyPlacementConfig(svc *coordinator.Service, cfg *config.CoordinatorConfig) error {
	svc.SetPlacementSettings(cfg.ResourceMemory, cfg.PlacementDeclineCooldown, cfg.PlacementUnplaceableTimeout)
	return svc.SetMaxDeclines(cfg.PlacementMaxDeclines)
}

// startBackground starts the worker reaper and the lease sweeper, each exactly once, and under the
// round_robin policy the assignment loop (ADR-0017 Section 2.1); under fifo_pull the loop does not
// run (Section 5.2). It returns a stop function that cancels the loops and returns only after all
// of them have exited. stop is safe to call more than once. The sweeper is built before any loop
// starts, so the first assignment pass already takes its grace state from it (implementation
// note 16).
func startBackground(ctx context.Context, svc *coordinator.Service, cfg *config.CoordinatorConfig) (stop func()) {
	bgCtx, cancel := context.WithCancel(ctx)
	sweeper := svc.NewLeaseSweeper(cfg.SweeperInterval)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		svc.StartReaper(bgCtx, cfg.ReaperInterval)
	}()
	go func() {
		defer wg.Done()
		sweeper.Run(bgCtx)
	}()
	if svc.DispatchPolicy() == domain.DispatchPolicyRoundRobin {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc.StartAssignmentLoop(bgCtx)
		}()
	}
	return func() {
		cancel()
		wg.Wait()
	}
}

// serverTLS returns nil with MINICLOUD_AUTH_MODE=off, and with on the listener's tls.Config after
// every file check of pki.ServerTLSConfig (ADR-0025 Sections 4.1 and 4.2).
func serverTLS(cfg *config.CoordinatorConfig) (*tls.Config, error) {
	if cfg.AuthMode != config.AuthModeOn {
		return nil, nil
	}
	return pki.ServerTLSConfig(cfg.TLSCertFile, cfg.TLSKeyFile, cfg.TLSClientCAFile, cfg.CAKeyFile, time.Now())
}

// connLimits maps the validated configuration to the connection limits (ADR-0028 Section 18.4).
func connLimits(cfg *config.CoordinatorConfig) api.ConnLimits {
	return api.ConnLimits{
		MaxConns:              cfg.MaxConns,
		MaxConnsPerAddress:    cfg.MaxConnsPerAddress,
		AuthFailuresBeforeBan: cfg.AuthFailuresBeforeBan,
		AuthFailureWindow:     cfg.AuthFailureWindow,
		AuthBanDuration:       cfg.AuthBanDuration,
		Exempt:                cfg.LimitExemptAddresses,
		IPv6Prefix:            cfg.LimitIPv6Prefix,
		TableMax:              cfg.LimitTableMax,
	}
}

// listenAll binds every address in addrs before any listener serves, with limit (one
// api.ConnLimiter's Wrap, so all listeners share its counts) under TLS (ADR-0028 Section 18.2 RA-1).
// If any bind fails, all previously bound listeners are closed and the error names the failing address.
func listenAll(addrs []string, tlsCfg *tls.Config, limit func(net.Listener) net.Listener) ([]net.Listener, error) {
	lns := make([]net.Listener, 0, len(addrs))
	for _, addr := range addrs {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			for _, prev := range lns {
				_ = prev.Close()
			}
			return nil, fmt.Errorf("listen %s: %w", addr, err)
		}
		ln = limit(ln)
		if tlsCfg != nil {
			ln = tls.NewListener(ln, tlsCfg)
		}
		lns = append(lns, ln)
	}
	return lns, nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "ca" {
		os.Exit(runCA(os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "admin" {
		os.Exit(runAdmin(os.Args[2:], os.Stdout, os.Stderr))
	}

	// 1. Structured logging setup
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	slog.Info("starting MiniCloud coordinator...")

	// 2. Load and validate configuration
	cfg, err := config.LoadCoordinatorConfig()
	if err != nil {
		slog.Error("configuration validation failed", "err", err)
		os.Exit(1)
	}
	tlsCfg, err := serverTLS(cfg)
	if err != nil {
		slog.Error("TLS configuration refused", "err", err)
		os.Exit(1)
	}
	var issuer *pki.Issuer
	if tlsCfg != nil {
		// The same CA files ServerTLSConfig checked; the CA key signs node certificates (ADR-0025 Section 4.2).
		if issuer, err = pki.LoadIssuer(cfg.TLSClientCAFile, cfg.CAKeyFile, time.Now()); err != nil {
			slog.Error("node certificate issuer refused", "err", err)
			os.Exit(1)
		}
		slog.Info("MINICLOUD_AUTH_MODE=on: TLS 1.3 listener; client and admin routes need a bearer token; worker and node " +
			"routes need an approved node certificate (ADR-0025 V3-2c); only /healthz and /readyz are open; /metrics needs metrics:read")
	}

	// 3. Initialize storage and core components
	var (
		repo storage.Repository
		pool *pgxpool.Pool
	)

	sched := scheduler.NewRoundRobinScheduler()
	// task_type container only with auth on and the container setting true (ADR-0025 Section 7.4).
	containerJobs := cfg.AuthMode == config.AuthModeOn && cfg.ContainerJobsEnabled
	reg := coordinator.NewTaskRegistry(cfg.AuthMode == config.AuthModeOn, cfg.ContainerJobsEnabled, cfg.ContainerImages)
	slog.Info("container jobs decision", "container_jobs", containerJobs, "allowlisted_images", len(cfg.ContainerImages))
	var svc *coordinator.Service
	metricsReg := metrics.NewRegistry() // GET /metrics (ADR-0028 Section 5)

	if cfg.StorageDriver == "postgres" {
		bootCtx, bootCancel := context.WithTimeout(context.Background(), cfg.DBQueryTimeout)
		defer bootCancel()

		poolCfg, err := pgxpool.ParseConfig(cfg.DatabaseURL)
		if err != nil {
			slog.Error("failed to parse database configuration", logsafe.Err(err))
			os.Exit(1)
		}
		poolCfg.MaxConns = int32(cfg.DBMaxConns)
		poolCfg.MinConns = int32(cfg.DBMinConns)
		if cfg.DBQueryTimeout > 0 {
			if poolCfg.ConnConfig.RuntimeParams == nil {
				poolCfg.ConnConfig.RuntimeParams = make(map[string]string)
			}
			ms := strconv.Itoa(int(cfg.DBQueryTimeout.Milliseconds()))
			poolCfg.ConnConfig.RuntimeParams["statement_timeout"] = ms
			poolCfg.ConnConfig.RuntimeParams["lock_timeout"] = ms
		}

		pool, err = pgxpool.NewWithConfig(bootCtx, poolCfg)
		if err != nil {
			slog.Error("failed to connect to postgres pool", logsafe.Err(err))
			os.Exit(1)
		}

		if err := pool.Ping(bootCtx); err != nil {
			slog.Error("failed to ping postgres database", logsafe.Err(err))
			os.Exit(1)
		}

		// Enforce schema version check on boot
		mig := postgres.NewMigrator()
		requiredVer, err := mig.LatestEmbeddedVersion()
		if err != nil {
			slog.Error("failed to inspect embedded migrations", "err", err)
			os.Exit(1)
		}

		currentVer, err := postgres.CurrentSchemaVersion(bootCtx, pool)
		if err != nil {
			slog.Error("failed to query database schema version", logsafe.Err(err))
			os.Exit(1)
		}
		if currentVer < requiredVer {
			slog.Error("database schema is behind required version", "current", currentVer, "required", requiredVer)
			os.Exit(1)
		}

		slog.Info("connected to postgres storage", "schema_version", currentVer, "max_conns", cfg.DBMaxConns)
		repo = postgres.NewRepository(pool, postgres.WithLeaseDuration(cfg.LeaseDuration), postgres.WithNodeMaxCount(cfg.NodeMaxCount),
			postgres.WithQueryObserver(registerDBMetrics(metricsReg, pool)))
		svc = coordinator.NewPostgresService(repo, sched, reg, cfg.WorkerTimeout)
	} else {
		slog.Info("using in-memory storage driver")
		repo = newMemoryRepository(cfg)
		svc = coordinator.NewService(repo, sched, reg, cfg.WorkerTimeout)
	}

	svc.SetMetrics(metricsReg)
	if err := configureService(svc, cfg); err != nil {
		slog.Error("invalid coordinator configuration", "err", err)
		os.Exit(1)
	}
	// The local-only decision is taken once, from the configured address (ADR-0022 Section 4.4),
	// logged once with the boolean only, and never recomputed.
	slog.Info("node routes local-only decision", "local_only", cfg.NodeLocalOnly)
	limiter := api.NewConnLimiter(connLimits(cfg))
	opts := []api.Option{api.WithLocalOnly(cfg.NodeLocalOnly), api.WithMetrics(metricsReg), api.WithConnLimiter(limiter)}
	if tlsCfg != nil {
		opts = append(opts, api.WithAuth(repo.(storage.AuthRepository)), api.WithNodeIssuer(issuer),
			api.WithRateLimit(cfg.RateLimitRPS, cfg.RateLimitBurst))
	}
	server := api.NewServer(cfg.HTTPAddr, svc, opts...)

	// 4. Bind every configured address before serving any (ADR-0028 Section 18.2 RA-1).
	lns, err := listenAll(cfg.HTTPAddrs, tlsCfg, limiter.Wrap)
	if err != nil {
		slog.Error("failed to bind coordinator listener", "err", err)
		if pool != nil {
			pool.Close()
		}
		os.Exit(1)
	}

	// Start the worker reaper, the lease sweeper and, under round_robin, the assignment loop (once;
	// stopped on shutdown below).
	stopBackground := startBackground(context.Background(), svc, cfg)

	slog.Info("coordinator listening for requests", "addr", cfg.HTTPAddr, "addrs", cfg.HTTPAddrs)

	// 5. Serve until a shutdown signal or an unexpected listener failure.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	serveErr := serveUntilStopped(server, lns, sigCh, shutdownGrace)

	// Stop the background loops and wait for them before the pool closes under them.
	stopBackground()

	if pool != nil {
		pool.Close()
	}
	if serveErr != nil {
		os.Exit(1)
	}

	slog.Info("coordinator stopped cleanly")
}

// shutdownGrace bounds the graceful stop, after a signal and after a listener failure alike.
const shutdownGrace = 10 * time.Second

// stoppableServer is the part of api.Server that serveUntilStopped uses.
type stoppableServer interface {
	Serve(net.Listener) error
	Shutdown(context.Context) error
}

// serveUntilStopped serves every listener until a signal arrives or one listener fails, then shuts
// the server down. It returns the listener failure or the shutdown error (exit status 1).
func serveUntilStopped(server stoppableServer, lns []net.Listener, sig <-chan os.Signal, grace time.Duration) error {
	serveErr := make(chan error, len(lns))
	var serveWG sync.WaitGroup
	for _, ln := range lns {
		serveWG.Go(func() { serveErr <- server.Serve(ln) })
	}
	var failed error
	select {
	case s := <-sig:
		slog.Info("received termination signal, initiating graceful shutdown", "signal", s.String())
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server failed", "err", err)
			failed = err
		}
	}
	// The same limit on both paths (V3-5h1-audit F1): an open request must not keep a coordinator
	// with a broken listener running, or systemd never restarts it.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Error("error during server shutdown", "err", err)
		if failed == nil {
			failed = err
		}
	}
	serveWG.Wait()
	return failed
}
