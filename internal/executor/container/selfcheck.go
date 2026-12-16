package container

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

const (
	// MinServerAPIVersion is the oldest daemon API the self-check accepts (ADR-0024 Section 8.1 item 3).
	MinServerAPIVersion = "1.40"
	// CanaryCommand cannot exist in any image, so docker-init fails its exec and no image code runs.
	CanaryCommand = "/minicloud-canary-does-not-exist"
)

// SelfCheck runs ADR-0024 Section 8.1 items 1 to 8 against the configured daemon and returns the
// first failure. nodeReporting says whether the worker's node reporting is on (item 1). There is no
// setting to skip any item, the rootless check included (item 5). Item 8, the startup reaper sweep,
// runs before item 7, so a canary left by a worker killed during an earlier self-check is removed.
func (t *Task) SelfCheck(ctx context.Context, nodeReporting bool) error {
	return t.selfCheck(ctx, nodeReporting, true)
}

// Recheck is the capability refresh check (ADR-0026 Section 8a.2): items 1 to 7 without item 8, the
// startup reaper, which would remove the containers of this worker's running attempts.
func (t *Task) Recheck(ctx context.Context, nodeReporting bool) error {
	return t.selfCheck(ctx, nodeReporting, false)
}

func (t *Task) selfCheck(ctx context.Context, nodeReporting, reap bool) error {
	// Item 1 (and the Section 6.4 configuration the CLI needs).
	if err := t.Config.configErr(); err != nil {
		return fmt.Errorf("self-check config: %w", err)
	}
	if !nodeReporting {
		return errors.New("self-check: node reporting is off")
	}
	// Item 2.
	if fi, err := os.Stat(t.Config.DockerPath); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return errors.New("self-check: docker binary missing or not executable")
	}
	// Item 3.
	raw, err := t.dockerOut(ctx, "version", "--format", "{{json .Server}}")
	if err != nil {
		return fmt.Errorf("self-check: docker version: %w", err)
	}
	var ver struct {
		APIVersion string `json:"ApiVersion"`
	}
	if err := jsonv2.Unmarshal(raw, &ver); err != nil || !apiAtLeast(ver.APIVersion, MinServerAPIVersion) {
		return fmt.Errorf("self-check: server API version %q is below %s or unreadable", ver.APIVersion, MinServerAPIVersion)
	}
	// Items 4 and 5.
	raw, err = t.dockerOut(ctx, "info", "--format", "{{json .}}")
	if err != nil {
		return fmt.Errorf("self-check: docker info: %w", err)
	}
	var info struct {
		CgroupVersion   string
		SecurityOptions []string
		MemoryLimit     bool
		PidsLimit       bool
		CPUCfsQuota     bool `json:"CpuCfsQuota"`
	}
	if err := jsonv2.Unmarshal(raw, &info); err != nil {
		return errors.New("self-check: docker info output unreadable")
	}
	if info.CgroupVersion != "2" {
		return fmt.Errorf("self-check: cgroup version %q, want 2", info.CgroupVersion)
	}
	// The daemon reports a limit it cannot apply as unsupported: the proxy for cpu, memory and pids
	// delegated to it.
	if !info.MemoryLimit || !info.PidsLimit || !info.CPUCfsQuota {
		return errors.New("self-check: memory, pids or cpu controller not available to the daemon")
	}
	if !hasSecurityOption(info.SecurityOptions, "seccomp") {
		return errors.New("self-check: seccomp not in SecurityOptions")
	}
	if !hasSecurityOption(info.SecurityOptions, "rootless") {
		return errors.New("self-check: daemon is not rootless")
	}
	// Item 6.
	image := ""
	for _, img := range t.Config.AllowedImages {
		if _, err := t.dockerOut(ctx, "image", "inspect", "--format", "{{.Id}}", img); err == nil {
			image = img
			break
		}
	}
	if image == "" {
		return errors.New("self-check: no allowlisted image is present")
	}
	// Item 8, before item 7.
	if reap {
		if _, err := t.ReapStartup(ctx); err != nil {
			return fmt.Errorf("self-check: %w", err)
		}
	}
	// Item 7.
	return t.canary(ctx, image)
}

// canary creates, verifies and starts a container whose command cannot exist, and requires the
// docker-init exec failure (exit 127 and the line), which proves the start path and the exit mapping.
func (t *Task) canary(ctx context.Context, image string) error {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Errorf("self-check: canary name: %w", err)
	}
	s := spec{
		name:    "mc-canary-" + hex.EncodeToString(b[:]),
		labels:  t.managedLabels([2]string{LabelWorkerID, t.Config.WorkerID}),
		image:   image,
		command: []string{CanaryCommand},
		lim:     ResolvedLimits{MemoryMB: MinMemoryMB, CPUsMilli: DefaultCPUsMilli, PIDs: DefaultPIDs, TmpfsMB: DefaultTmpfsMB},
	}
	defer t.remove(s.name)
	if err := t.createAndVerify(ctx, s); err != nil {
		return fmt.Errorf("self-check canary: %w", err)
	}
	_, stderrTail, _ := t.startAttached(ctx, s.name)
	state, err := t.inspect(ctx, s.name)
	if err != nil {
		return fmt.Errorf("self-check canary: %w", err)
	}
	if v, ok := field(state, "AppArmorProfile"); ok {
		slog.Info("container self-check: canary AppArmor profile", "apparmor_profile", v)
	}
	// Only exit 127 with the docker-init line maps to 127 PERMANENT (Section 7.5).
	_, runErr := mapExit(state, CanaryCommand, "", stderrTail)
	var ee *executor.ExitError
	if !errors.As(runErr, &ee) || ee.Code != 127 || ee.Class != domain.ClassPermanent {
		return fmt.Errorf("self-check canary: want exit 127 with the docker-init exec failure, got %v", runErr)
	}
	return nil
}

// hasSecurityOption reports whether an entry of docker info SecurityOptions has name=<want>
// (entries look like "name=seccomp,profile=builtin").
func hasSecurityOption(opts []string, want string) bool {
	return slices.ContainsFunc(opts, func(o string) bool {
		return slices.Contains(strings.Split(o, ","), "name="+want)
	})
}

// apiAtLeast compares two "major.minor" API versions numerically; anything unparsable is false.
func apiAtLeast(got, min string) bool {
	parse := func(v string) (int, int, bool) {
		maj, minr, ok := strings.Cut(v, ".")
		a, err1 := strconv.Atoi(maj)
		b, err2 := strconv.Atoi(minr)
		return a, b, ok && err1 == nil && err2 == nil
	}
	ga, gb, ok1 := parse(got)
	ma, mb, ok2 := parse(min)
	return ok1 && ok2 && (ga > ma || ga == ma && gb >= mb)
}

// AdvertisedTasks returns base plus "container" only when the self-check passed (ADR-0024 Section
// 4.4); otherwise it logs the failed check and returns base unchanged.
func AdvertisedTasks(ctx context.Context, t *Task, base []string, nodeReporting bool) []string {
	if err := t.SelfCheck(ctx, nodeReporting); err != nil {
		slog.Warn("container self-check failed; not advertising the container task", "err", err)
		return base
	}
	return append(slices.Clone(base), TaskName)
}
