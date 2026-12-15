// Package container defines the payload schema, validation rules, and joined
// resource-limit resolution for the "container" task type (ADR-0024).
//
// From V3-1b the task also runs a container through the docker CLI (runner.go) and has the
// startup self-check (selfcheck.go). From V3-2g the coordinator registers it only with
// MINICLOUD_AUTH_MODE=on and MINICLOUD_CONTAINER_JOBS_ENABLED=true, and the worker builds it only
// with mTLS and MINICLOUD_WORKER_CONTAINER_ENABLED=true (ADR-0025 Section 7.4).
//
// Two intentional rules are slightly stricter than ADR-0024 Section 4.2:
//  1. image must have at least one byte before "@sha256:" (a bare digest is rejected).
//  2. integer limit fields (cpus_milli, pids, tmpfs_mb) reject non-integer JSON number
//     forms such as 1e3, 1000.0, or 32.0.
package container

import (
	jsonv2 "encoding/json/v2"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// TaskName is the task_type identifier for container jobs (ADR-0024 Section 4.1).
const TaskName = "container"

// Validation and cap constants (ADR-0024 Section 4.2; all numeric bounds are placeholders).
const (
	// MaxImageBytes is the maximum byte length of payload.image (ADR-0024 Section 4.2).
	MaxImageBytes = 255

	// SHA256DigestPrefix is the required digest algorithm prefix on payload.image (ADR-0024 Section 4.2).
	SHA256DigestPrefix = "@sha256:"

	// SHA256HexLen is the exact lowercase hex digit count after SHA256DigestPrefix (ADR-0024 Section 4.2).
	SHA256HexLen = 64

	// MinCommandArgs is the minimum number of elements in payload.command (ADR-0024 Section 4.2).
	MinCommandArgs = 1

	// MaxCommandArgs is the maximum number of elements in payload.command (ADR-0024 Section 4.2).
	MaxCommandArgs = 64

	// MinCommandArgBytes is the minimum byte length of each payload.command element (ADR-0024 Section 4.2).
	MinCommandArgBytes = 1

	// MaxCommandArgBytes is the maximum byte length of each payload.command element (ADR-0024 Section 4.2).
	MaxCommandArgBytes = 4096

	// MaxEnvEntries is the maximum number of entries in payload.env (ADR-0024 Section 4.2).
	MaxEnvEntries = 32

	// MaxEnvNameBytes is the maximum byte length of a payload.env key matching ^[A-Za-z_][A-Za-z0-9_]{0,63}$ (ADR-0024 Section 4.2).
	MaxEnvNameBytes = 64

	// MaxEnvValueBytes is the maximum byte length of each payload.env value (ADR-0024 Section 4.2).
	MaxEnvValueBytes = 4096

	// DefaultCPUsMilli is the default value of limits.cpus_milli when absent (ADR-0024 Section 4.2).
	DefaultCPUsMilli = 1000

	// MinCPUsMilli is the minimum allowed value of limits.cpus_milli (ADR-0024 Section 4.2).
	MinCPUsMilli = 100

	// MaxCPUsMilli is the maximum allowed value of limits.cpus_milli (ADR-0024 Section 4.2).
	MaxCPUsMilli = 64000

	// DefaultPIDs is the default value of limits.pids when absent (ADR-0024 Section 4.2).
	DefaultPIDs = 256

	// MinPIDs is the minimum allowed value of limits.pids (ADR-0024 Section 4.2).
	MinPIDs = 16

	// MaxPIDs is the maximum allowed value of limits.pids (ADR-0024 Section 4.2).
	MaxPIDs = 4096

	// DefaultTmpfsMB is the default value of limits.tmpfs_mb when absent (ADR-0024 Section 4.2).
	DefaultTmpfsMB = 16

	// MinTmpfsMB is the minimum allowed value of limits.tmpfs_mb (ADR-0024 Section 4.2).
	MinTmpfsMB = 1

	// MaxTmpfsMB is the maximum allowed value of limits.tmpfs_mb (ADR-0024 Section 4.2).
	MaxTmpfsMB = 4096

	// MinMemoryMB is the minimum requirements.memory_mb for container jobs (ADR-0024 Section 4.2).
	MinMemoryMB = 32

	// TmpfsReserveMB is the 8 MiB /tmp tmpfs mount size that counts against memory_mb alongside /work (ADR-0024 Section 4.2 & 6.1).
	TmpfsReserveMB = 8

	// ContainerOverheadMB is host memory outside the container per running attempt (attached docker
	// CLI plus containerd shim), which the worker's final memory check adds to a container job's
	// memory_mb through Task.HostOverheadMB (ADR-0023 Section 7.5, V3-1f). Measured (TestDocker_Measure_ConcurrentOverhead,
	// reports/claude/V3-1f.md): about 39 MiB PSS for one container, about 15 MiB PSS and 14 MiB
	// anonymous per extra one; 48 covers one container with margin.
	ContainerOverheadMB = 48
)

// Config holds the configuration of the container task (ADR-0024 Sections 5, 6.4, 7.1). This package
// reads no environment variable or flag: from V3-2g the coordinator sets AllowedImages from
// MINICLOUD_CONTAINER_IMAGES and the worker sets the Docker fields from its settings (ADR-0025
// Section 7.4, internal/config); tests set it in code.
type Config struct {
	// AllowedImages is the exact-match allowlist of permitted container image references.
	// An empty allowlist fails closed and rejects every image.
	AllowedImages []string
	// DockerPath is the absolute path of the docker CLI; it is never looked up in PATH.
	DockerPath string
	// DockerHost is the DOCKER_HOST given to the CLI: the mcworker rootless daemon's socket.
	DockerHost string
	// ConfigDir is the absolute path of an empty directory passed as --config, so the CLI never
	// reads the user's Docker configuration or credentials.
	ConfigDir string
	// WorkerID labels every container (io.minicloud.worker_id); it must be explicit and stable.
	WorkerID string
	// StopGrace is the docker stop --time of the stop path (Section 7.4 step 2), rounded up to whole
	// seconds; zero means DefaultStopGrace.
	StopGrace time.Duration
	// StopBudget bounds the whole stop path and every other cleanup (Section 7.4 step 5); zero means
	// DefaultStopBudget.
	StopBudget time.Duration
	// TestRun, when set, adds the label io.minicloud.test_run=<TestRun> to every container this task
	// creates and restricts both reapers to containers carrying it (V3-1c, orchestrator decision,
	// Proposed). Tests only: production never sets it (no environment variable, no flag).
	TestRun string
}

// Payload defines the JSON schema for a "container" task payload (ADR-0024 Section 4.1 & 4.2).
type Payload struct {
	Image   string            `json:"image"`
	Command []string          `json:"command"`
	Env     map[string]string `json:"env,omitempty"`
	// Limits is optional; a JSON null value is treated as absent, matching domain.Requirements.
	Limits *Limits `json:"limits,omitempty"`
}

// wirePayload mirrors Payload for JSON decoding so an explicit JSON null value in env
// (which would otherwise unmarshal as "") is rejected.
type wirePayload struct {
	Image   string             `json:"image"`
	Command []string           `json:"command"`
	Env     map[string]*string `json:"env,omitempty"`
	Limits  *Limits            `json:"limits,omitempty"`
}

// Limits holds optional per-job resource caps inside Payload (ADR-0024 Section 4.2).
// Pointer fields distinguish an absent field (nil -> use default) from a present-but-zero
// field (non-nil 0 -> rejected as below minimum).
type Limits struct {
	CPUsMilli *int `json:"cpus_milli,omitempty"`
	PIDs      *int `json:"pids,omitempty"`
	TmpfsMB   *int `json:"tmpfs_mb,omitempty"`
}

// ResolvedLimits holds the validated, defaulted resource limits for a container attempt,
// ready for V3-1b to format as Docker CLI flags (ADR-0024 Section 4.2 & 6.1).
type ResolvedLimits struct {
	MemoryMB  int64 // requirements.memory_mb (MiB), >= MinMemoryMB
	CPUsMilli int   // limits.cpus_milli (millicores), defaulted to DefaultCPUsMilli
	PIDs      int   // limits.pids, defaulted to DefaultPIDs
	TmpfsMB   int   // limits.tmpfs_mb (MiB for /work), defaulted to DefaultTmpfsMB
}

// Task is the "container" task type (ADR-0024). Use it by pointer.
type Task struct {
	Config Config

	// broken is set by a verification mismatch: every further job declines until restart (Section 6.3).
	broken atomic.Bool
}

// Name returns TaskName ("container").
func (t *Task) Name() string {
	return TaskName
}

// HostOverheadMB is ContainerOverheadMB; the worker reads it through an interface.
func (t *Task) HostOverheadMB() int64 { return ContainerOverheadMB }

// ValidateRequirements is the joined check of ADR-0024 Section 4.2 (payload limits with
// requirements.memory_mb) at submission: from V3-2 the coordinator calls it for container jobs, so a
// job Docker would refuse is never stored. Errors wrap domain.ErrInvalidRequest.
func (t *Task) ValidateRequirements(payload []byte, req *domain.Requirements) error {
	p, err := DecodeAndValidate(payload, t.Config)
	if err != nil {
		return fmt.Errorf("%w: %v", domain.ErrInvalidRequest, err)
	}
	_, err = ResolveLimits(p, req)
	return err
}

// ValidateImageRef checks one allowlist entry with the payload image rules of ADR-0024 Section 4.2
// (a digest reference, at most 255 printable bytes), for the allowlist settings (V3-2g).
func ValidateImageRef(image string) error {
	return validateImage(image, []string{image})
}

// Validate decodes and validates a container task payload against t.Config (ADR-0024 Section 4.2).
func (t *Task) Validate(payload []byte) error {
	_, err := DecodeAndValidate(payload, t.Config)
	return err
}

// DecodeAndValidate strictly decodes payload as a single JSON object using encoding/json/v2
// (case-sensitive member names, rejecting unknown fields, duplicate names, invalid UTF-8, null
// env values, and trailing data) and validates every field according to ADR-0024 Section 4.2.
func DecodeAndValidate(payload []byte, cfg Config) (Payload, error) {
	var wp wirePayload
	if err := jsonv2.Unmarshal(payload, &wp, jsonv2.RejectUnknownMembers(true)); err != nil {
		return Payload{}, fmt.Errorf("invalid container payload: %w", err)
	}

	var env map[string]string
	if wp.Env != nil {
		env = make(map[string]string, len(wp.Env))
		for k, v := range wp.Env {
			if v == nil {
				return Payload{}, fmt.Errorf("invalid container payload: env[%q] value must be a string, not null", k)
			}
			env[k] = *v
		}
	}

	p := Payload{
		Image:   wp.Image,
		Command: wp.Command,
		Env:     env,
		Limits:  wp.Limits,
	}
	if err := ValidatePayload(p, cfg); err != nil {
		return Payload{}, err
	}
	return p, nil
}

// ValidatePayload validates a decoded Payload against cfg according to ADR-0024 Section 4.2.
func ValidatePayload(p Payload, cfg Config) error {
	if err := validateImage(p.Image, cfg.AllowedImages); err != nil {
		return err
	}
	if err := validateCommand(p.Command); err != nil {
		return err
	}
	if err := validateEnv(p.Env); err != nil {
		return err
	}
	if err := validateLimits(p.Limits); err != nil {
		return err
	}
	return nil
}

// ResolveLimits validates the joined payload limits and job requirements for a container job
// (ADR-0024 Section 4.2) and returns the resolved resource limits with defaults applied.
func ResolveLimits(p Payload, req *domain.Requirements) (ResolvedLimits, error) {
	if req == nil || req.MemoryMB == nil {
		return ResolvedLimits{}, fmt.Errorf("%w: requirements.memory_mb is required for container tasks", domain.ErrInvalidRequest)
	}
	memMB := *req.MemoryMB
	if memMB < MinMemoryMB {
		return ResolvedLimits{}, fmt.Errorf("%w: requirements.memory_mb must be at least %d (got %d)", domain.ErrInvalidRequest, MinMemoryMB, memMB)
	}
	if err := validateLimits(p.Limits); err != nil {
		return ResolvedLimits{}, fmt.Errorf("%w: %v", domain.ErrInvalidRequest, err)
	}

	cpusMilli := DefaultCPUsMilli
	pids := DefaultPIDs
	tmpfsMB := DefaultTmpfsMB
	if p.Limits != nil {
		if p.Limits.CPUsMilli != nil {
			cpusMilli = *p.Limits.CPUsMilli
		}
		if p.Limits.PIDs != nil {
			pids = *p.Limits.PIDs
		}
		if p.Limits.TmpfsMB != nil {
			tmpfsMB = *p.Limits.TmpfsMB
		}
	}

	if int64(tmpfsMB)+TmpfsReserveMB >= memMB {
		return ResolvedLimits{}, fmt.Errorf(
			"%w: limits.tmpfs_mb (%d) + %d MiB /tmp reserve must be less than requirements.memory_mb (%d)",
			domain.ErrInvalidRequest, tmpfsMB, TmpfsReserveMB, memMB,
		)
	}

	return ResolvedLimits{
		MemoryMB:  memMB,
		CPUsMilli: cpusMilli,
		PIDs:      pids,
		TmpfsMB:   tmpfsMB,
	}, nil
}

func validateImage(image string, allowed []string) error {
	if image == "" {
		return fmt.Errorf("image is required")
	}
	if len(image) > MaxImageBytes {
		return fmt.Errorf("image length %d exceeds maximum %d bytes", len(image), MaxImageBytes)
	}
	if strings.HasPrefix(image, "-") {
		return fmt.Errorf("image must not start with '-'")
	}
	for i := 0; i < len(image); i++ {
		b := image[i]
		if b < 0x21 || b > 0x7E {
			return fmt.Errorf("image must contain only printable ASCII without whitespace")
		}
	}
	suffixLen := len(SHA256DigestPrefix) + SHA256HexLen
	if len(image) <= suffixLen {
		return fmt.Errorf("image must end with %s followed by %d lowercase hex characters", SHA256DigestPrefix, SHA256HexLen)
	}
	prefixEnd := len(image) - suffixLen
	if image[prefixEnd:prefixEnd+len(SHA256DigestPrefix)] != SHA256DigestPrefix {
		return fmt.Errorf("image must end with %s followed by %d lowercase hex characters", SHA256DigestPrefix, SHA256HexLen)
	}
	hexPart := image[prefixEnd+len(SHA256DigestPrefix):]
	for i := 0; i < len(hexPart); i++ {
		c := hexPart[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return fmt.Errorf("image sha256 digest must be %d lowercase hex characters", SHA256HexLen)
		}
	}

	if len(allowed) == 0 {
		return fmt.Errorf("image is not in the configured allowlist (allowlist is empty)")
	}
	for _, entry := range allowed {
		if image == entry {
			return nil
		}
	}
	return fmt.Errorf("image %q is not in the configured allowlist", image)
}

func validateCommand(cmd []string) error {
	if len(cmd) < MinCommandArgs {
		return fmt.Errorf("command must have at least %d element", MinCommandArgs)
	}
	if len(cmd) > MaxCommandArgs {
		return fmt.Errorf("command length %d exceeds maximum %d elements", len(cmd), MaxCommandArgs)
	}
	for i, arg := range cmd {
		if len(arg) < MinCommandArgBytes {
			return fmt.Errorf("command[%d] must be at least %d byte", i, MinCommandArgBytes)
		}
		if len(arg) > MaxCommandArgBytes {
			return fmt.Errorf("command[%d] length %d exceeds maximum %d bytes", i, len(arg), MaxCommandArgBytes)
		}
		if strings.IndexByte(arg, 0) >= 0 {
			return fmt.Errorf("command[%d] must not contain NUL bytes", i)
		}
		if !utf8.ValidString(arg) {
			return fmt.Errorf("command[%d] must be valid UTF-8", i)
		}
	}
	return nil
}

func validateEnv(env map[string]string) error {
	if len(env) > MaxEnvEntries {
		return fmt.Errorf("env has %d entries, exceeds maximum %d", len(env), MaxEnvEntries)
	}
	if len(env) == 0 {
		return nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !isValidEnvName(k) {
			return fmt.Errorf("env name %q must match ^[A-Za-z_][A-Za-z0-9_]{0,63}$", k)
		}
		v := env[k]
		if len(v) > MaxEnvValueBytes {
			return fmt.Errorf("env[%q] value length %d exceeds maximum %d bytes", k, len(v), MaxEnvValueBytes)
		}
		if strings.IndexByte(v, 0) >= 0 {
			return fmt.Errorf("env[%q] value must not contain NUL bytes", k)
		}
		if !utf8.ValidString(v) {
			return fmt.Errorf("env[%q] value must be valid UTF-8", k)
		}
	}
	return nil
}

func isValidEnvName(name string) bool {
	if len(name) == 0 || len(name) > MaxEnvNameBytes {
		return false
	}
	c0 := name[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || c0 == '_') {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func validateLimits(l *Limits) error {
	if l == nil {
		return nil
	}
	if l.CPUsMilli != nil {
		v := *l.CPUsMilli
		if v < MinCPUsMilli || v > MaxCPUsMilli {
			return fmt.Errorf("limits.cpus_milli %d must be between %d and %d", v, MinCPUsMilli, MaxCPUsMilli)
		}
	}
	if l.PIDs != nil {
		v := *l.PIDs
		if v < MinPIDs || v > MaxPIDs {
			return fmt.Errorf("limits.pids %d must be between %d and %d", v, MinPIDs, MaxPIDs)
		}
	}
	if l.TmpfsMB != nil {
		v := *l.TmpfsMB
		if v < MinTmpfsMB || v > MaxTmpfsMB {
			return fmt.Errorf("limits.tmpfs_mb %d must be between %d and %d", v, MinTmpfsMB, MaxTmpfsMB)
		}
	}
	return nil
}
