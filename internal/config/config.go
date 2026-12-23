package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// ErrInvalidGraceConfiguration is returned when a grace setting is shorter than the attempt lease
// duration (ADR-0014): grace must outlast a lease or a surviving worker's lease can lapse inside
// the grace and be reaped the moment it ends.
var ErrInvalidGraceConfiguration = errors.New("invalid grace configuration")

// CoordinatorConfig defines startup configuration for the coordinator service.
type CoordinatorConfig struct {
	HTTPAddr           string
	HTTPAddrs          []string
	HeartbeatInterval  time.Duration
	WorkerTimeout      time.Duration
	ReaperInterval     time.Duration
	DefaultMaxAttempts int
	MaxJobRuntime      time.Duration
	LogLevel           string
	StorageDriver      string
	DatabaseURL        string
	DBMaxConns         int
	DBMinConns         int
	DBQueryTimeout     time.Duration

	// LeaseDuration is the attempt lease length (ADR-0014, default 30s).
	LeaseDuration time.Duration
	// SweeperInterval is the lease sweeper cadence (default 5s).
	SweeperInterval time.Duration
	// StartupGracePeriod suppresses lease reaping after coordinator start (default 30s).
	StartupGracePeriod time.Duration
	// OutageGraceWindow is the length of the reaping suppression, and of the cooldown that
	// follows it, after a database outage (default 30s).
	OutageGraceWindow time.Duration

	// DispatchPolicy selects round_robin (default, ADR-0017 Q1) or fifo_pull (ADR-0017 Section 5.2).
	DispatchPolicy string
	// Assignment settings (ADR-0017 Section 5.5). Validated in LoadCoordinatorConfig.
	AssignmentAcceptWindow time.Duration
	AssignmentInterval     time.Duration
	AssignmentMaxLapses    int
	AssignmentFallbackAge  time.Duration
	AssignmentBatchLimit   int
	AssignmentMinYield     time.Duration

	// NodeHardwareMaxChanges and NodeHardwareChangeWindow are MINICLOUD_NODE_HARDWARE_MAX_CHANGES
	// (default 3, 1..9) and MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW (default 60m, 1m..24h): at most that
	// many changed hardware versions per node in any rolling window (OD-23, owner decision 2026-11-30).
	// They replace MINICLOUD_NODE_HARDWARE_MIN_INTERVAL, which is now a startup error.
	NodeHardwareMaxChanges   int
	NodeHardwareChangeWindow time.Duration
	// NodeMaxCount is MINICLOUD_NODE_MAX_COUNT: the soft ceiling on registered nodes (audit A-04).
	// Default 10000, placeholder, not measured.
	NodeMaxCount int
	// NodeTelemetryInterval is MINICLOUD_NODE_TELEMETRY_INTERVAL (OD-23, owner decision 2026-11-30):
	// the interval the coordinator assigns to every node. Default 10s, bounds 1s..5m.
	NodeTelemetryInterval time.Duration
	// NodeLocalOnly is decided once from HTTPAddr (IsLocalOnlyAddr) and never recomputed.
	NodeLocalOnly bool

	// ResourceMemory is the MINICLOUD_RESOURCE_MEMORY_* reserve (ADR-0023 Section 5.1, ADR-0022
	// Section 7.7). No defaults: none set means not configured; some but not all set is a startup
	// error. The MINICLOUD_RESOURCE_CPU_* settings are not parsed (OV-15).
	ResourceMemory domain.MemoryHeadroom
	// PlacementDeclineCooldown, PlacementMaxDeclines and PlacementUnplaceableTimeout are
	// MINICLOUD_PLACEMENT_DECLINE_COOLDOWN, MINICLOUD_PLACEMENT_MAX_DECLINES and
	// MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT (ADR-0023 Sections 7.2 and 10). Timeout 0 waits forever.
	// An unset cool-down is max(60s, 2 x NodeTelemetryInterval).
	PlacementDeclineCooldown    time.Duration
	PlacementMaxDeclines        int
	PlacementUnplaceableTimeout time.Duration

	// AuthMode is MINICLOUD_AUTH_MODE (ADR-0025 Section 3.3): AuthModeOff (unset or empty) or AuthModeOn.
	AuthMode string
	// MINICLOUD_TLS_CERT_FILE, MINICLOUD_TLS_KEY_FILE, MINICLOUD_TLS_CLIENT_CA_FILE (the MiniCloud CA
	// certificate) and MINICLOUD_CA_KEY_FILE (ADR-0025 Section 4.2): required with AuthModeOn, ignored
	// with AuthModeOff. Only presence is checked here; cmd/coordinator reads and checks the files.
	TLSCertFile     string
	TLSKeyFile      string
	TLSClientCAFile string
	CAKeyFile       string

	// AuditRetention is MINICLOUD_AUDIT_RETENTION (ADR-0025 Section 9.2, OD-44 C): audit events older
	// than this are deleted by the lease sweeper. Unset or 0: kept forever (the default). Otherwise at
	// least MinAuditRetention; a negative or unparsable value refuses startup. Read in both auth modes.
	AuditRetention time.Duration
	// Rate, open-job and connection limits (ADR-0025 Section 8, V3-2e).
	// RateLimitRPS and RateLimitBurst bound per-client POST /v1/jobs under AuthModeOn.
	// ClientMaxOpenJobs bounds non-terminal jobs per client under AuthModeOn.
	// GlobalMaxOpenJobs bounds non-terminal jobs across all clients.
	// MaxConns bounds concurrent accepted TCP connections on the coordinator listener.
	RateLimitRPS      int
	RateLimitBurst    int
	ClientMaxOpenJobs int
	GlobalMaxOpenJobs int
	MaxConns          int
	// Per-address limits at accept (ADR-0028 Section 18.4, V3-5k). MaxConnsPerAddress and
	// AuthFailuresBeforeBan: 0 turns the limit off. LimitExemptAddresses are never limited, by these or by
	// MaxConns; loopback is always exempt. LimitTableMax must be larger than MaxConns.
	MaxConnsPerAddress    int
	AuthFailuresBeforeBan int
	AuthFailureWindow     time.Duration
	AuthBanDuration       time.Duration
	LimitExemptAddresses  []netip.Prefix
	LimitIPv6Prefix       int
	LimitTableMax         int

	// ContainerJobsEnabled is MINICLOUD_CONTAINER_JOBS_ENABLED (ADR-0025 Section 7.4, default false):
	// the coordinator registers task_type container only with it true and AuthModeOn; true with
	// AuthModeOff refuses startup. ContainerImages is MINICLOUD_CONTAINER_IMAGES, the comma-separated
	// digest allowlist checked at submit (ADR-0024 Section 5); required and validated only when enabled.
	ContainerJobsEnabled bool
	ContainerImages      []string
}

// MinAuditRetention is the smallest non-zero MINICLOUD_AUDIT_RETENTION (Section 9.2) [Proposed;
// placeholder 24h], so a typo such as 24m cannot delete fresh records.
const MinAuditRetention = 24 * time.Hour

// MINICLOUD_AUTH_MODE values (ADR-0025 Section 3.3).
const (
	AuthModeOff = "off"
	AuthModeOn  = "on"
)

// DefaultNodeMaxCount is a placeholder, not measured.
const DefaultNodeMaxCount = 10000

// Limit defaults (ADR-0025 Section 8, V3-2e), derived from mcbench s2 measurements on this host.
const (
	DefaultRateLimitRPS      = 200
	DefaultRateLimitBurst    = 400
	DefaultClientMaxOpenJobs = storage.DefaultClientMaxOpenJobs
	DefaultGlobalMaxOpenJobs = storage.DefaultGlobalMaxOpenJobs
	DefaultMaxConns          = 256
)

// Per-address limit defaults (ADR-0028 Section 18.4) [Proposed; placeholders, not measured].
const (
	DefaultMaxConnsPerAddress    = 64
	DefaultAuthFailuresBeforeBan = 20
	DefaultAuthFailureWindow     = time.Minute
	DefaultAuthBanDuration       = 5 * time.Minute
	DefaultLimitIPv6Prefix       = 64
	DefaultLimitTableMax         = 100000
)

// ParseHTTPAddrs splits a comma-separated MINICLOUD_HTTP_ADDR value, trims surrounding spaces,
// and rejects empty entries or duplicates (ADR-0028 Section 18.2 RA-1). It also rejects an empty port
// anywhere and port 0 in a list; port 0 alone stays valid for tests (V3-5h1-audit F6).
func ParseHTTPAddrs(raw string) ([]string, error) {
	if raw == "" {
		return nil, fmt.Errorf("MINICLOUD_HTTP_ADDR cannot be empty")
	}
	parts := strings.Split(raw, ",")
	addrs := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		a := strings.TrimSpace(p)
		if a == "" {
			return nil, fmt.Errorf("MINICLOUD_HTTP_ADDR contains an empty entry (got %q)", raw)
		}
		if seen[a] {
			return nil, fmt.Errorf("MINICLOUD_HTTP_ADDR contains duplicate address %q", a)
		}
		if IsRandomPort(a) && (len(parts) > 1 || strings.HasSuffix(a, ":")) {
			return nil, fmt.Errorf("MINICLOUD_HTTP_ADDR address %q needs a fixed port: an empty or zero port listens on a random one", a)
		}
		seen[a] = true
		addrs = append(addrs, a)
	}
	return addrs, nil
}

// IsRandomPort reports whether listening on addr picks a random port (an empty or zero port).
func IsRandomPort(addr string) bool {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	n, err := net.LookupPort("tcp", port)
	return err == nil && n == 0
}

// IsLocalOnlyAddrs reports whether every address in addrs satisfies IsLocalOnlyAddr.
func IsLocalOnlyAddrs(addrs []string) bool {
	if len(addrs) == 0 {
		return false
	}
	for _, a := range addrs {
		if !IsLocalOnlyAddr(a) {
			return false
		}
	}
	return true
}

// IsLocalOnlyAddr reports whether the host part of addr is a literal loopback IP address, as
// net.IP.IsLoopback decides (ADR-0022 Section 4.4). An empty host, 0.0.0.0, [::], any other IP,
// any host name (localhost included) and an unparsable address are not local-only.
func IsLocalOnlyAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// MaxWorkerSlots is the upper bound of MINICLOUD_WORKER_SLOTS (ADR-0019 Section 2.6). It equals
// coordinator.MaxWorkerSlots (SEC-015), which rejects a larger total_slots at registration; the
// worker checks it at startup so a typo fails with a message naming the variable. internal/config
// keeps its own copy of the coordinator limit (ADR-0017 implementation note 22); a test in
// internal/worker pins the two values equal.
const MaxWorkerSlots = 1024

// WorkerConfig defines startup configuration for the worker agent.
type WorkerConfig struct {
	WorkerID string
	// CoordinatorURL is one URL or an ordered, comma-separated list (ADR-0028 Section 18.2 RA-6,
	// pki.ParseCoordinatorURLs); requests are built on pki.FirstCoordinatorURL and the transport
	// sends each to the entry that last worked.
	CoordinatorURL    string
	TotalSlots        int
	HeartbeatInterval time.Duration
	LogLevel          string

	// Node reporting (ADR-0022 Section 4.5, V2-1d). Off unless NodeReportingEnabled is true; a state
	// directory alone is not consent. NodeStateDir is stored as given; it is checked only when
	// reporting is on. The telemetry interval is assigned by the coordinator (OD-23):
	// NodeTelemetryIntervalSet only records that MINICLOUD_NODE_TELEMETRY_INTERVAL (a coordinator key,
	// often in the same .env) is set, so the worker can log that it ignores it.
	NodeReportingEnabled     bool
	NodeStateDir             string
	NodeTelemetryIntervalSet bool

	// CAFile is MINICLOUD_CA_FILE (ADR-0025 Section 4.4): the CA the coordinator's certificate is
	// checked against. Required with an https coordinator URL, refused with any other (pki.ClientTransport).
	CAFile string
	// NodeCertFile and NodeKeyFile are MINICLOUD_NODE_CERT_FILE and MINICLOUD_NODE_KEY_FILE (ADR-0025
	// Section 4.2): the node's mTLS certificate and key, written by `worker enroll` and used with an
	// https coordinator URL. Empty: node.crt and node.key in the node state directory (internal/worker).
	NodeCertFile string
	NodeKeyFile  string

	// Container task settings (ADR-0025 Section 7.4; the Docker values V3-1 set in code). The worker
	// builds the container task only with ContainerEnabled, an https coordinator URL and a node
	// certificate (internal/worker), and advertises it only after the self-check (ADR-0024 Section
	// 8.1). The other fields are read and validated only when ContainerEnabled is true.
	// ContainerEnabled: MINICLOUD_WORKER_CONTAINER_ENABLED (default false).
	// DockerPath: MINICLOUD_WORKER_DOCKER_PATH, an absolute clean path (default /usr/bin/docker).
	// DockerHost: MINICLOUD_WORKER_DOCKER_HOST, required, unix:///<absolute socket path>.
	// ContainerImages: MINICLOUD_WORKER_CONTAINER_IMAGES, required comma-separated digest allowlist.
	// ContainerRecheckInterval: MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL, the capability refresh
	// period (ADR-0026 Section 8a.3), default 5 min, 30 s to 1 h.
	ContainerEnabled         bool
	DockerPath               string
	DockerHost               string
	ContainerImages          []string
	ContainerRecheckInterval time.Duration
}

// DefaultContainerRecheckInterval and its bounds (ADR-0026 Section 8a.3) [placeholders, not measured].
const (
	DefaultContainerRecheckInterval = 5 * time.Minute
	MinContainerRecheckInterval     = 30 * time.Second
	MaxContainerRecheckInterval     = time.Hour
)

// DefaultDockerPath is the default MINICLOUD_WORKER_DOCKER_PATH (the docker-ce apt package).
const DefaultDockerPath = "/usr/bin/docker"

// imageList reads a comma-separated digest allowlist from key: at least one entry, each one a valid
// image reference by digest (container.ValidateImageRef), no empty entry.
func imageList(key string) ([]string, error) {
	v := os.Getenv(key)
	if v == "" {
		return nil, fmt.Errorf("%s is required when container jobs are enabled (an empty allowlist rejects every image)", key)
	}
	list := strings.Split(v, ",")
	for _, img := range list {
		if err := container.ValidateImageRef(img); err != nil {
			return nil, fmt.Errorf("%s: entry %q: %v", key, img, err)
		}
	}
	return list, nil
}

// loadWorkerContainer reads and validates the container settings into cfg (only when enabled).
func loadWorkerContainer(cfg *WorkerConfig) error {
	enabled, err := getStrictBoolEnv("MINICLOUD_WORKER_CONTAINER_ENABLED")
	if err != nil || !enabled {
		return err
	}
	cfg.ContainerEnabled = true
	cfg.DockerPath = getEnv("MINICLOUD_WORKER_DOCKER_PATH", DefaultDockerPath)
	if !filepath.IsAbs(cfg.DockerPath) || filepath.Clean(cfg.DockerPath) != cfg.DockerPath {
		return fmt.Errorf("MINICLOUD_WORKER_DOCKER_PATH must be an absolute clean path (got %q); it is never looked up in PATH", cfg.DockerPath)
	}
	cfg.DockerHost = os.Getenv("MINICLOUD_WORKER_DOCKER_HOST")
	sock, ok := strings.CutPrefix(cfg.DockerHost, "unix://")
	if !ok || !filepath.IsAbs(sock) || filepath.Clean(sock) != sock {
		return fmt.Errorf("MINICLOUD_WORKER_DOCKER_HOST must be unix://<absolute socket path> of the rootless daemon (got %q)", cfg.DockerHost)
	}
	cfg.ContainerImages, err = imageList("MINICLOUD_WORKER_CONTAINER_IMAGES")
	if err != nil {
		return err
	}
	const key = "MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL"
	if cfg.ContainerRecheckInterval, err = getDurationEnv(key, DefaultContainerRecheckInterval); err != nil {
		return err
	}
	if cfg.ContainerRecheckInterval < MinContainerRecheckInterval || cfg.ContainerRecheckInterval > MaxContainerRecheckInterval {
		return fmt.Errorf("%s must be between 30s and 1h (got %v)", key, cfg.ContainerRecheckInterval)
	}
	return nil
}

// LoadCoordinatorConfig loads and validates configuration from environment variables.
func LoadCoordinatorConfig() (*CoordinatorConfig, error) {
	// Every variable is parsed strictly (SEC-062): the first parse or range error is kept and
	// returned before any cross-variable validation, so the message names the bad variable.
	var parseErr error
	keep := func(err error) {
		if err != nil && parseErr == nil {
			parseErr = err
		}
	}
	posDuration := func(key string, def time.Duration) time.Duration {
		v, err := getPositiveDurationEnv(key, def)
		keep(err)
		return v
	}
	plainDuration := func(key string, def time.Duration) time.Duration {
		v, err := getDurationEnv(key, def)
		keep(err)
		return v
	}
	posInt := func(key string, def int) int {
		v, err := getPositiveIntEnv(key, def)
		keep(err)
		return v
	}
	plainInt := func(key string, def int) int {
		v, err := getIntEnv(key, def)
		keep(err)
		return v
	}

	hbInterval := posDuration("MINICLOUD_HEARTBEAT_INTERVAL", 2*time.Second)
	workerTimeout := posDuration("MINICLOUD_WORKER_TIMEOUT", 10*time.Second)

	// Default reaper interval is at most half the worker timeout
	defaultReaperInterval := workerTimeout / 2
	if defaultReaperInterval <= 0 {
		defaultReaperInterval = 1 * time.Second
	}
	reaperInterval := posDuration("MINICLOUD_REAPER_INTERVAL", defaultReaperInterval)

	storageDriver := strings.ToLower(getEnv("MINICLOUD_STORAGE_DRIVER", "memory"))
	if storageDriver == "" {
		storageDriver = "memory"
	}
	dbURL := getEnv("MINICLOUD_DATABASE_URL", "")
	dbMaxConns := posInt("MINICLOUD_DB_MAX_CONNS", 20)
	dbMinConns := plainInt("MINICLOUD_DB_MIN_CONNS", 2)
	dbQueryTimeout := posDuration("MINICLOUD_DB_QUERY_TIMEOUT", 5*time.Second)

	// The assignment variables (ADR-0017 Section 5.5) are parsed strictly: a set value that does
	// not parse is a startup error, not the default (F-5a-8). The first parse error is kept and
	// returned before validateAssignment. The older variables use getIntEnv and getDurationEnv, strict since SEC-062.
	var assignParseErr error
	strictDuration := func(key string, def time.Duration) time.Duration {
		v, err := lookupDurationEnvStrict(key, def)
		if err != nil && assignParseErr == nil {
			assignParseErr = err
		}
		return v
	}
	strictInt := func(key string, def int) int {
		v, err := lookupIntEnvStrict(key, def)
		if err != nil && assignParseErr == nil {
			assignParseErr = err
		}
		return v
	}

	cfg := &CoordinatorConfig{
		HTTPAddr:           getEnv("MINICLOUD_HTTP_ADDR", "127.0.0.1:8080"),
		HeartbeatInterval:  hbInterval,
		WorkerTimeout:      workerTimeout,
		ReaperInterval:     reaperInterval,
		DefaultMaxAttempts: plainInt("MINICLOUD_DEFAULT_MAX_ATTEMPTS", 3),
		MaxJobRuntime:      posDuration("MINICLOUD_MAX_JOB_RUNTIME", 60*time.Second),
		LogLevel:           getEnv("MINICLOUD_LOG_LEVEL", "info"),
		StorageDriver:      storageDriver,
		DatabaseURL:        dbURL,
		DBMaxConns:         dbMaxConns,
		DBMinConns:         dbMinConns,
		DBQueryTimeout:     dbQueryTimeout,

		LeaseDuration:      posDuration("MINICLOUD_LEASE_DURATION", 30*time.Second),
		SweeperInterval:    posDuration("MINICLOUD_SWEEPER_INTERVAL", 5*time.Second),
		StartupGracePeriod: plainDuration("MINICLOUD_STARTUP_GRACE_PERIOD", 30*time.Second),
		OutageGraceWindow:  plainDuration("MINICLOUD_OUTAGE_GRACE_WINDOW", 30*time.Second),

		DispatchPolicy:         dispatchPolicyFromEnv(),
		AssignmentAcceptWindow: strictDuration("MINICLOUD_ASSIGNMENT_ACCEPT_WINDOW", 5*time.Second),
		AssignmentInterval:     strictDuration("MINICLOUD_ASSIGNMENT_INTERVAL", 1*time.Second),
		AssignmentMaxLapses:    strictInt("MINICLOUD_ASSIGNMENT_MAX_LAPSES", 3),
		AssignmentFallbackAge:  strictDuration("MINICLOUD_ASSIGNMENT_FALLBACK_AGE", 30*time.Second),
		AssignmentBatchLimit:   strictInt("MINICLOUD_ASSIGNMENT_BATCH_LIMIT", 50),
		AssignmentMinYield:     strictDuration("MINICLOUD_ASSIGNMENT_MIN_YIELD", 10*time.Millisecond),

		NodeHardwareMaxChanges:   plainInt("MINICLOUD_NODE_HARDWARE_MAX_CHANGES", domain.DefaultHardwareMaxChanges),
		NodeHardwareChangeWindow: plainDuration("MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW", domain.DefaultHardwareChangeWindow),
		NodeMaxCount:             posInt("MINICLOUD_NODE_MAX_COUNT", DefaultNodeMaxCount),
		NodeTelemetryInterval:    plainDuration("MINICLOUD_NODE_TELEMETRY_INTERVAL", domain.DefaultTelemetryInterval),

		PlacementDeclineCooldown:    plainDuration("MINICLOUD_PLACEMENT_DECLINE_COOLDOWN", domain.DefaultDeclineCooldown),
		PlacementMaxDeclines:        plainInt("MINICLOUD_PLACEMENT_MAX_DECLINES", domain.DefaultMaxDeclines),
		PlacementUnplaceableTimeout: plainDuration("MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT", domain.DefaultUnplaceableTimeout),

		AuthMode:        getEnv("MINICLOUD_AUTH_MODE", ""),
		TLSCertFile:     os.Getenv("MINICLOUD_TLS_CERT_FILE"),
		TLSKeyFile:      os.Getenv("MINICLOUD_TLS_KEY_FILE"),
		TLSClientCAFile: os.Getenv("MINICLOUD_TLS_CLIENT_CA_FILE"),
		CAKeyFile:       os.Getenv("MINICLOUD_CA_KEY_FILE"),

		RateLimitRPS:      posInt("MINICLOUD_RATE_LIMIT_RPS", DefaultRateLimitRPS),
		RateLimitBurst:    posInt("MINICLOUD_RATE_LIMIT_BURST", DefaultRateLimitBurst),
		ClientMaxOpenJobs: posInt("MINICLOUD_CLIENT_MAX_OPEN_JOBS", DefaultClientMaxOpenJobs),
		GlobalMaxOpenJobs: posInt("MINICLOUD_GLOBAL_MAX_OPEN_JOBS", DefaultGlobalMaxOpenJobs),
		MaxConns:          posInt("MINICLOUD_MAX_CONNS", DefaultMaxConns),

		MaxConnsPerAddress:    plainInt("MINICLOUD_MAX_CONNS_PER_ADDRESS", DefaultMaxConnsPerAddress),
		AuthFailuresBeforeBan: plainInt("MINICLOUD_AUTH_FAILURES_BEFORE_BAN", DefaultAuthFailuresBeforeBan),
		AuthFailureWindow:     plainDuration("MINICLOUD_AUTH_FAILURE_WINDOW", DefaultAuthFailureWindow),
		AuthBanDuration:       plainDuration("MINICLOUD_AUTH_BAN_DURATION", DefaultAuthBanDuration),
		LimitIPv6Prefix:       plainInt("MINICLOUD_LIMIT_IPV6_PREFIX", DefaultLimitIPv6Prefix),
		LimitTableMax:         plainInt("MINICLOUD_LIMIT_TABLE_MAX", DefaultLimitTableMax),
	}
	if cfg.AuthMode == "" {
		cfg.AuthMode = AuthModeOff
	}
	if os.Getenv("MINICLOUD_PLACEMENT_DECLINE_COOLDOWN") == "" {
		// Owner decision 2026-12-03 (V2-3a): an unset cool-down scales with the telemetry interval, so a
		// telemetry interval above 30 s, valid before V2-3a, still starts. An explicit value must meet the rule.
		cfg.PlacementDeclineCooldown = max(domain.DefaultDeclineCooldown, domain.DeclineCooldownTelemetryFactor*cfg.NodeTelemetryInterval)
	}
	cfg.AuditRetention = plainDuration("MINICLOUD_AUDIT_RETENTION", 0)
	ctrEnabled, ctrErr := getStrictBoolEnv("MINICLOUD_CONTAINER_JOBS_ENABLED")
	keep(ctrErr)
	cfg.ContainerJobsEnabled = ctrEnabled
	mem, memErr := loadResourceMemory()
	keep(memErr)
	cfg.ResourceMemory = mem
	exempt, exemptErr := parseExemptAddresses(os.Getenv("MINICLOUD_LIMIT_EXEMPT_ADDRESSES"))
	keep(exemptErr)
	cfg.LimitExemptAddresses = exempt
	addrs, addrErr := ParseHTTPAddrs(cfg.HTTPAddr)
	if addrErr == nil {
		cfg.HTTPAddrs = addrs
		cfg.HTTPAddr = strings.Join(addrs, ",")
	}
	cfg.NodeLocalOnly = IsLocalOnlyAddrs(cfg.HTTPAddrs)

	if parseErr != nil {
		return nil, parseErr
	}
	if addrErr != nil {
		return nil, addrErr
	}
	if err := validateAuthMode(cfg); err != nil {
		return nil, err
	}
	if cfg.ContainerJobsEnabled {
		if cfg.AuthMode != AuthModeOn {
			return nil, fmt.Errorf("MINICLOUD_CONTAINER_JOBS_ENABLED=true needs MINICLOUD_AUTH_MODE=on: container jobs are " +
				"never accepted in unauthenticated mode (ADR-0025 Section 7.4)")
		}
		imgs, err := imageList("MINICLOUD_CONTAINER_IMAGES")
		if err != nil {
			return nil, err
		}
		cfg.ContainerImages = imgs
	}
	if err := validateAddressLimits(cfg); err != nil {
		return nil, err
	}
	if r := cfg.AuditRetention; r != 0 && r < MinAuditRetention {
		return nil, fmt.Errorf("MINICLOUD_AUDIT_RETENTION must be 0 (keep forever) or at least %v (got %q)", MinAuditRetention, os.Getenv("MINICLOUD_AUDIT_RETENTION"))
	}
	if _, old := os.LookupEnv("MINICLOUD_NODE_HARDWARE_MIN_INTERVAL"); old {
		return nil, fmt.Errorf("MINICLOUD_NODE_HARDWARE_MIN_INTERVAL is no longer supported: the hardware limit is now " +
			"MINICLOUD_NODE_HARDWARE_MAX_CHANGES changes per MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW (default 3 per 60m); remove it")
	}
	if n := cfg.NodeHardwareMaxChanges; n < 1 || n > domain.MaxHardwareMaxChanges {
		return nil, fmt.Errorf("MINICLOUD_NODE_HARDWARE_MAX_CHANGES must be 1..%d (got %q)", domain.MaxHardwareMaxChanges, os.Getenv("MINICLOUD_NODE_HARDWARE_MAX_CHANGES"))
	}
	if d := cfg.NodeHardwareChangeWindow; d < domain.MinHardwareChangeWindow || d > domain.MaxHardwareChangeWindow {
		return nil, fmt.Errorf("MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW must be %v..%v (got %q)",
			domain.MinHardwareChangeWindow, domain.MaxHardwareChangeWindow, os.Getenv("MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW"))
	}
	if d := cfg.NodeTelemetryInterval; d < domain.MinTelemetryInterval || d > domain.MaxTelemetryInterval {
		return nil, fmt.Errorf("MINICLOUD_NODE_TELEMETRY_INTERVAL must be %v..%v (got %q)",
			domain.MinTelemetryInterval, domain.MaxTelemetryInterval, os.Getenv("MINICLOUD_NODE_TELEMETRY_INTERVAL"))
	}
	if err := validatePlacement(cfg); err != nil {
		return nil, err
	}
	if cfg.HeartbeatInterval <= 0 {
		return nil, fmt.Errorf("MINICLOUD_HEARTBEAT_INTERVAL must be positive")
	}
	if cfg.WorkerTimeout <= 0 {
		return nil, fmt.Errorf("MINICLOUD_WORKER_TIMEOUT must be positive")
	}
	if cfg.WorkerTimeout < 3*cfg.HeartbeatInterval {
		return nil, fmt.Errorf("MINICLOUD_WORKER_TIMEOUT (%v) must be at least 3x MINICLOUD_HEARTBEAT_INTERVAL (%v)", cfg.WorkerTimeout, cfg.HeartbeatInterval)
	}
	if cfg.ReaperInterval <= 0 {
		return nil, fmt.Errorf("MINICLOUD_REAPER_INTERVAL must be positive")
	}
	if cfg.ReaperInterval > cfg.WorkerTimeout {
		return nil, fmt.Errorf("MINICLOUD_REAPER_INTERVAL (%v) must not exceed MINICLOUD_WORKER_TIMEOUT (%v)", cfg.ReaperInterval, cfg.WorkerTimeout)
	}
	// The range is the one every job's max_attempts must lie in (chk_jobs_max_attempts).
	if cfg.DefaultMaxAttempts < 1 || cfg.DefaultMaxAttempts > 20 {
		return nil, fmt.Errorf("MINICLOUD_DEFAULT_MAX_ATTEMPTS must be between 1 and 20 (got %d)", cfg.DefaultMaxAttempts)
	}
	if cfg.MaxJobRuntime <= 0 {
		return nil, fmt.Errorf("MINICLOUD_MAX_JOB_RUNTIME must be positive")
	}
	if cfg.StorageDriver != "memory" && cfg.StorageDriver != "postgres" {
		return nil, fmt.Errorf("MINICLOUD_STORAGE_DRIVER must be either 'memory' or 'postgres' (got %q)", cfg.StorageDriver)
	}
	if cfg.StorageDriver == "postgres" && cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("MINICLOUD_DATABASE_URL cannot be empty when storage driver is 'postgres'")
	}
	if cfg.DBMaxConns <= 0 {
		return nil, fmt.Errorf("MINICLOUD_DB_MAX_CONNS must be positive")
	}
	if cfg.DBMinConns < 0 {
		return nil, fmt.Errorf("MINICLOUD_DB_MIN_CONNS cannot be negative")
	}
	if cfg.DBMinConns > cfg.DBMaxConns {
		return nil, fmt.Errorf("MINICLOUD_DB_MIN_CONNS (%d) must not exceed MINICLOUD_DB_MAX_CONNS (%d)", cfg.DBMinConns, cfg.DBMaxConns)
	}
	if cfg.DBQueryTimeout <= 0 {
		return nil, fmt.Errorf("MINICLOUD_DB_QUERY_TIMEOUT must be positive")
	}
	if cfg.LeaseDuration <= 0 {
		return nil, fmt.Errorf("MINICLOUD_LEASE_DURATION must be positive")
	}
	if cfg.SweeperInterval <= 0 {
		return nil, fmt.Errorf("MINICLOUD_SWEEPER_INTERVAL must be positive")
	}
	if cfg.StartupGracePeriod < cfg.LeaseDuration {
		return nil, fmt.Errorf("%w: MINICLOUD_STARTUP_GRACE_PERIOD (%v) must be at least MINICLOUD_LEASE_DURATION (%v)", ErrInvalidGraceConfiguration, cfg.StartupGracePeriod, cfg.LeaseDuration)
	}
	if cfg.OutageGraceWindow < cfg.LeaseDuration {
		return nil, fmt.Errorf("%w: MINICLOUD_OUTAGE_GRACE_WINDOW (%v) must be at least MINICLOUD_LEASE_DURATION (%v)", ErrInvalidGraceConfiguration, cfg.OutageGraceWindow, cfg.LeaseDuration)
	}

	if assignParseErr != nil {
		return nil, assignParseErr
	}
	if err := validateAssignment(cfg); err != nil {
		return nil, err
	}

	return cfg, nil
}

// parseExemptAddresses reads MINICLOUD_LIMIT_EXEMPT_ADDRESSES: comma-separated IP addresses and CIDR
// ranges. A range that could exempt something else than written is refused: host bits set, or an
// IPv4-mapped IPv6 range (connections are compared as IPv4).
func parseExemptAddresses(raw string) ([]netip.Prefix, error) {
	if raw == "" {
		return nil, nil
	}
	var out []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		s := strings.TrimSpace(part)
		if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
			a = a.Unmap()
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil || p.Addr().Is4In6() {
			return nil, fmt.Errorf("MINICLOUD_LIMIT_EXEMPT_ADDRESSES entry %q is not an IP address or CIDR range", s)
		}
		if p != p.Masked() {
			return nil, fmt.Errorf("MINICLOUD_LIMIT_EXEMPT_ADDRESSES entry %q has bits set after the prefix; use %s for the range or %s for one address", s, p.Masked(), p.Addr())
		}
		out = append(out, p)
	}
	return out, nil
}

// validateAddressLimits applies the ranges of ADR-0028 Section 18.4.
func validateAddressLimits(cfg *CoordinatorConfig) error {
	if n := cfg.MaxConnsPerAddress; n < 0 {
		return fmt.Errorf("MINICLOUD_MAX_CONNS_PER_ADDRESS must be 0 (off) or more (got %d)", n)
	}
	if n := cfg.AuthFailuresBeforeBan; n < 0 {
		return fmt.Errorf("MINICLOUD_AUTH_FAILURES_BEFORE_BAN must be 0 (off) or more (got %d)", n)
	}
	if d := cfg.AuthFailureWindow; d < time.Second {
		return fmt.Errorf("MINICLOUD_AUTH_FAILURE_WINDOW must be at least 1s (got %v)", d)
	}
	if d := cfg.AuthBanDuration; d < time.Second {
		return fmt.Errorf("MINICLOUD_AUTH_BAN_DURATION must be at least 1s (got %v)", d)
	}
	if n := cfg.LimitIPv6Prefix; n < 32 || n > 128 {
		return fmt.Errorf("MINICLOUD_LIMIT_IPV6_PREFIX must be 32..128 (got %d)", n)
	}
	if cfg.LimitTableMax <= cfg.MaxConns {
		return fmt.Errorf("MINICLOUD_LIMIT_TABLE_MAX (%d) must be larger than MINICLOUD_MAX_CONNS (%d)", cfg.LimitTableMax, cfg.MaxConns)
	}
	return nil
}

// validateAuthMode applies ADR-0025 Section 3.3. off: the address must be a literal loopback IP
// (OD-40 A; a host name, localhost included, is refused as in ADR-0022 Section 4.4, because it is not
// resolved at startup). on: the four TLS files are required, and the storage driver must be postgres
// (API tokens, enrollment tokens and node credentials live in the database, and `coordinator admin
// bootstrap` writes the first admin there). on accepts any address: since V3-2c every route except
// health checks a credential (bearer tokens for clients, node certificates for workers).
func validateAuthMode(cfg *CoordinatorConfig) error {
	switch cfg.AuthMode {
	case AuthModeOff:
		if !cfg.NodeLocalOnly {
			return fmt.Errorf("MINICLOUD_AUTH_MODE=off allows only a loopback IP address in MINICLOUD_HTTP_ADDR "+
				"(127.0.0.1 or [::1]; got %q). Bind to loopback, or use MINICLOUD_AUTH_MODE=on (ADR-0025 OD-40 A)", cfg.HTTPAddr)
		}
	case AuthModeOn:
		for _, f := range []struct{ key, val string }{
			{"MINICLOUD_TLS_CERT_FILE", cfg.TLSCertFile},
			{"MINICLOUD_TLS_KEY_FILE", cfg.TLSKeyFile},
			{"MINICLOUD_TLS_CLIENT_CA_FILE", cfg.TLSClientCAFile},
			{"MINICLOUD_CA_KEY_FILE", cfg.CAKeyFile},
		} {
			if f.val == "" {
				return fmt.Errorf("%s is required when MINICLOUD_AUTH_MODE=on", f.key)
			}
		}
		if cfg.StorageDriver != "postgres" {
			return fmt.Errorf("MINICLOUD_AUTH_MODE=on needs MINICLOUD_STORAGE_DRIVER=postgres (got %q): "+
				"tokens and node credentials are stored in the database", cfg.StorageDriver)
		}
	default:
		return fmt.Errorf("MINICLOUD_AUTH_MODE must be %q or %q (got %q)", AuthModeOff, AuthModeOn, cfg.AuthMode)
	}
	return nil
}

// validateAssignment checks the dispatch policy and the assignment variables (ADR-0017 Section 5.5),
// then the cross-variable rules of A1. Every rule is a startup error.
func validateAssignment(cfg *CoordinatorConfig) error {
	if cfg.DispatchPolicy != "fifo_pull" && cfg.DispatchPolicy != "round_robin" {
		return fmt.Errorf("MINICLOUD_DISPATCH_POLICY must be 'fifo_pull' or 'round_robin' (got %q)", cfg.DispatchPolicy)
	}
	if cfg.AssignmentAcceptWindow < 5*time.Second || cfg.AssignmentAcceptWindow > 30*time.Second {
		return fmt.Errorf("MINICLOUD_ASSIGNMENT_ACCEPT_WINDOW must be between 5s and 30s (got %v)", cfg.AssignmentAcceptWindow)
	}
	if cfg.AssignmentInterval < 100*time.Millisecond || cfg.AssignmentInterval > 10*time.Second {
		return fmt.Errorf("MINICLOUD_ASSIGNMENT_INTERVAL must be between 100ms and 10s (got %v)", cfg.AssignmentInterval)
	}
	if cfg.AssignmentMaxLapses < 1 || cfg.AssignmentMaxLapses > 10 {
		return fmt.Errorf("MINICLOUD_ASSIGNMENT_MAX_LAPSES must be between 1 and 10 (got %d)", cfg.AssignmentMaxLapses)
	}
	lapsePathMinimum := time.Duration(cfg.AssignmentMaxLapses) * (cfg.AssignmentAcceptWindow + cfg.AssignmentInterval)
	if cfg.AssignmentFallbackAge < lapsePathMinimum || cfg.AssignmentFallbackAge > 10*time.Minute {
		return fmt.Errorf("MINICLOUD_ASSIGNMENT_FALLBACK_AGE must be at least MAX_LAPSES x (ACCEPT_WINDOW + INTERVAL) (%v) and at most 10m (got %v)", lapsePathMinimum, cfg.AssignmentFallbackAge)
	}
	if cfg.AssignmentBatchLimit < 1 || cfg.AssignmentBatchLimit > 500 {
		return fmt.Errorf("MINICLOUD_ASSIGNMENT_BATCH_LIMIT must be between 1 and 500 (got %d)", cfg.AssignmentBatchLimit)
	}
	if cfg.AssignmentMinYield < time.Millisecond || cfg.AssignmentMinYield > time.Second {
		return fmt.Errorf("MINICLOUD_ASSIGNMENT_MIN_YIELD must be between 1ms and 1s (got %v)", cfg.AssignmentMinYield)
	}
	if cfg.AssignmentMinYield > cfg.AssignmentInterval {
		return fmt.Errorf("MINICLOUD_ASSIGNMENT_MIN_YIELD (%v) must not exceed MINICLOUD_ASSIGNMENT_INTERVAL (%v)", cfg.AssignmentMinYield, cfg.AssignmentInterval)
	}

	// A1: the timing cross-rules.
	if cfg.AssignmentInterval > cfg.AssignmentAcceptWindow {
		return fmt.Errorf("MINICLOUD_ASSIGNMENT_INTERVAL (%v) must not exceed MINICLOUD_ASSIGNMENT_ACCEPT_WINDOW (%v)", cfg.AssignmentInterval, cfg.AssignmentAcceptWindow)
	}
	if cfg.AssignmentFallbackAge <= 2*cfg.AssignmentInterval+cfg.AssignmentAcceptWindow {
		return fmt.Errorf("MINICLOUD_ASSIGNMENT_FALLBACK_AGE (%v) must be greater than 2 x MINICLOUD_ASSIGNMENT_INTERVAL plus MINICLOUD_ASSIGNMENT_ACCEPT_WINDOW (%v)", cfg.AssignmentFallbackAge, 2*cfg.AssignmentInterval+cfg.AssignmentAcceptWindow)
	}
	return nil
}

// Memory reserve keys (ADR-0022 Section 7.7), in the order a missing key is reported.
const (
	memStrategyKey   = "MINICLOUD_RESOURCE_MEMORY_STRATEGY"
	memMinReserveKey = "MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB"
	memPercentKey    = "MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT"
)

// loadResourceMemory reads the three memory reserve keys. An unset or empty key counts as not set
// (SEC-062). None set: not configured. All set and valid: configured. Some set: an error naming the
// first missing key.
func loadResourceMemory() (domain.MemoryHeadroom, error) {
	keys := []string{memStrategyKey, memMinReserveKey, memPercentKey}
	var missing []string
	for _, k := range keys {
		if os.Getenv(k) == "" {
			missing = append(missing, k)
		}
	}
	switch len(missing) {
	case len(keys):
		return domain.MemoryHeadroom{}, nil
	case 0:
	default:
		return domain.MemoryHeadroom{}, fmt.Errorf("%s must be set when any MINICLOUD_RESOURCE_MEMORY_* setting is set (missing: %s)",
			missing[0], strings.Join(missing, ", "))
	}
	if v := os.Getenv(memStrategyKey); v != domain.MemoryStrategyDynamic {
		return domain.MemoryHeadroom{}, fmt.Errorf("%s must be %q (got %q)", memStrategyKey, domain.MemoryStrategyDynamic, v)
	}
	minMB, err := parseInt64InRange(memMinReserveKey, 0, domain.MaxMemoryMinFreeReserveMB)
	if err != nil {
		return domain.MemoryHeadroom{}, err
	}
	pct, err := parseInt64InRange(memPercentKey, 0, domain.MaxMemoryReservePercent)
	if err != nil {
		return domain.MemoryHeadroom{}, err
	}
	return domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: minMB, ReservePercent: pct}, nil
}

// parseInt64InRange parses a set key as a base-10 integer in lo..hi; the error names key and value.
func parseInt64InRange(key string, lo, hi int64) (int64, error) {
	v := os.Getenv(key)
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("%s must be an integer %d..%d (got %q)", key, lo, hi, v)
	}
	return n, nil
}

// validatePlacement checks the ADR-0023 Section 10 ranges. The cool-down must also cover two
// telemetry intervals, so the coordinator sees a new sample before it offers the node the job again.
func validatePlacement(cfg *CoordinatorConfig) error {
	if d := cfg.PlacementDeclineCooldown; d < domain.MinDeclineCooldown || d > domain.MaxDeclineCooldown {
		return fmt.Errorf("MINICLOUD_PLACEMENT_DECLINE_COOLDOWN must be %v..%v (got %v)", domain.MinDeclineCooldown, domain.MaxDeclineCooldown, d)
	}
	if minCool := domain.DeclineCooldownTelemetryFactor * cfg.NodeTelemetryInterval; cfg.PlacementDeclineCooldown < minCool {
		return fmt.Errorf("MINICLOUD_PLACEMENT_DECLINE_COOLDOWN (%v) must be at least %d x MINICLOUD_NODE_TELEMETRY_INTERVAL (%v)",
			cfg.PlacementDeclineCooldown, domain.DeclineCooldownTelemetryFactor, minCool)
	}
	if n := cfg.PlacementMaxDeclines; n < domain.MinMaxDeclines || n > domain.MaxMaxDeclines {
		return fmt.Errorf("MINICLOUD_PLACEMENT_MAX_DECLINES must be %d..%d (got %d)", domain.MinMaxDeclines, domain.MaxMaxDeclines, n)
	}
	if d := cfg.PlacementUnplaceableTimeout; d != 0 && (d < domain.MinUnplaceableTimeout || d > domain.MaxUnplaceableTimeout) {
		return fmt.Errorf("MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT must be 0 or %v..%v (got %v)", domain.MinUnplaceableTimeout, domain.MaxUnplaceableTimeout, d)
	}
	return nil
}

// LoadWorkerConfig loads and validates worker configuration from environment variables.
func LoadWorkerConfig() (*WorkerConfig, error) {
	slots, err := getPositiveIntEnv("MINICLOUD_WORKER_SLOTS", 4)
	if err != nil {
		return nil, err
	}
	heartbeat, err := getPositiveDurationEnv("MINICLOUD_HEARTBEAT_INTERVAL", 2*time.Second)
	if err != nil {
		return nil, err
	}
	reporting, err := getStrictBoolEnv("MINICLOUD_NODE_REPORTING_ENABLED")
	if err != nil {
		return nil, err
	}
	cfg := &WorkerConfig{
		NodeReportingEnabled: reporting,
		NodeStateDir:         getEnv("MINICLOUD_NODE_STATE_DIR", ""),
		// Never parsed by the worker and never an error here.
		NodeTelemetryIntervalSet: os.Getenv("MINICLOUD_NODE_TELEMETRY_INTERVAL") != "",
		WorkerID:                 getEnv("MINICLOUD_WORKER_ID", ""),
		CoordinatorURL:           getEnv("MINICLOUD_COORDINATOR_URL", "http://127.0.0.1:8080"),
		TotalSlots:               slots,
		HeartbeatInterval:        heartbeat,
		LogLevel:                 getEnv("MINICLOUD_LOG_LEVEL", "info"),
		CAFile:                   os.Getenv("MINICLOUD_CA_FILE"),
		NodeCertFile:             os.Getenv("MINICLOUD_NODE_CERT_FILE"),
		NodeKeyFile:              os.Getenv("MINICLOUD_NODE_KEY_FILE"),
	}

	if cfg.CoordinatorURL == "" {
		return nil, fmt.Errorf("MINICLOUD_COORDINATOR_URL cannot be empty")
	}
	urls, err := pki.ParseCoordinatorURLs(cfg.CoordinatorURL)
	if err != nil {
		return nil, fmt.Errorf("MINICLOUD_COORDINATOR_URL: %w", err)
	}
	cfg.CoordinatorURL = strings.Join(urls, ",")
	if cfg.TotalSlots <= 0 {
		return nil, fmt.Errorf("MINICLOUD_WORKER_SLOTS must be positive, got %d", cfg.TotalSlots)
	}
	if cfg.TotalSlots > MaxWorkerSlots {
		return nil, fmt.Errorf("MINICLOUD_WORKER_SLOTS must be at most %d, got %d", MaxWorkerSlots, cfg.TotalSlots)
	}
	if cfg.HeartbeatInterval <= 0 {
		return nil, fmt.Errorf("MINICLOUD_HEARTBEAT_INTERVAL must be positive")
	}

	if err := loadWorkerContainer(cfg); err != nil {
		return nil, err
	}

	// Examined only when reporting is on; with it off these settings are ignored (the worker warns).
	if cfg.NodeReportingEnabled {
		if cfg.NodeStateDir != "" && !filepath.IsAbs(cfg.NodeStateDir) {
			return nil, fmt.Errorf("MINICLOUD_NODE_STATE_DIR must be an absolute path")
		}
	}

	return cfg, nil
}

// getStrictBoolEnv is false when key is unset or empty; "true" and "false" in any case are accepted
// and anything else (no trimming) is an error naming key and the value.
func getStrictBoolEnv(key string) (bool, error) {
	v := os.Getenv(key)
	switch {
	case v == "" || strings.EqualFold(v, "false"):
		return false, nil
	case strings.EqualFold(v, "true"):
		return true, nil
	}
	return false, fmt.Errorf("%s must be true or false (got %q)", key, v)
}

// dispatchPolicyFromEnv returns the dispatch policy: round_robin when MINICLOUD_DISPATCH_POLICY is
// unset or empty (ADR-0017 Q1), otherwise the lower-cased value, which validateAssignment checks.
func dispatchPolicyFromEnv() string {
	v := strings.ToLower(os.Getenv("MINICLOUD_DISPATCH_POLICY"))
	if v == "" {
		return "round_robin"
	}
	return v
}

func getEnv(key, defaultVal string) string {
	if val, exists := os.LookupEnv(key); exists {
		return val
	}
	return defaultVal
}

// getIntEnv returns defaultVal when key is unset or empty (SEC-062), and an error naming key and
// the value when it is set to something that does not parse as an integer (overflow included).
// The message style matches lookupIntEnvStrict.
func getIntEnv(key string, defaultVal int) (int, error) {
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultVal, nil
	}
	val, err := strconv.Atoi(valStr)
	if err != nil {
		return defaultVal, fmt.Errorf("%s must be an integer (got %q)", key, valStr)
	}
	return val, nil
}

// getPositiveIntEnv is getIntEnv for a variable that must be greater than zero.
func getPositiveIntEnv(key string, defaultVal int) (int, error) {
	val, err := getIntEnv(key, defaultVal)
	if err != nil {
		return defaultVal, err
	}
	if val <= 0 {
		return defaultVal, fmt.Errorf("%s must be positive (got %q)", key, os.Getenv(key))
	}
	return val, nil
}

// getDurationEnv returns defaultVal when key is unset or empty (SEC-062), and an error naming key
// and the value when it is set to something time.ParseDuration rejects (a number without a unit
// and overflow included). The message style matches lookupDurationEnvStrict.
func getDurationEnv(key string, defaultVal time.Duration) (time.Duration, error) {
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultVal, nil
	}
	val, err := time.ParseDuration(valStr)
	if err != nil {
		return defaultVal, fmt.Errorf("%s must be a duration with a unit, such as 5s (got %q)", key, valStr)
	}
	return val, nil
}

// getPositiveDurationEnv is getDurationEnv for a variable that must be greater than zero.
func getPositiveDurationEnv(key string, defaultVal time.Duration) (time.Duration, error) {
	val, err := getDurationEnv(key, defaultVal)
	if err != nil {
		return defaultVal, err
	}
	if val <= 0 {
		return defaultVal, fmt.Errorf("%s must be positive (got %q)", key, os.Getenv(key))
	}
	return val, nil
}

// lookupIntEnvStrict returns defaultVal when key is unset, and an error naming key when it is set
// to a value that does not parse as an integer (an empty value included).
func lookupIntEnvStrict(key string, defaultVal int) (int, error) {
	valStr, ok := os.LookupEnv(key)
	if !ok {
		return defaultVal, nil
	}
	val, err := strconv.Atoi(valStr)
	if err != nil {
		return defaultVal, fmt.Errorf("%s must be an integer (got %q)", key, valStr)
	}
	return val, nil
}

// lookupDurationEnvStrict returns defaultVal when key is unset, and an error naming key when it is
// set to a value that time.ParseDuration rejects (an empty value or a number without a unit
// included).
func lookupDurationEnvStrict(key string, defaultVal time.Duration) (time.Duration, error) {
	valStr, ok := os.LookupEnv(key)
	if !ok {
		return defaultVal, nil
	}
	val, err := time.ParseDuration(valStr)
	if err != nil {
		return defaultVal, fmt.Errorf("%s must be a duration with a unit, such as 5s (got %q)", key, valStr)
	}
	return val, nil
}
