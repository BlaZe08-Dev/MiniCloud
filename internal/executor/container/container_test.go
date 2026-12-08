package container_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
)

const testImage = "docker.io/library/busybox@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func testConfig() container.Config {
	return container.Config{
		AllowedImages: []string{testImage},
	}
}

func TestTaskName(t *testing.T) {
	task := &container.Task{}
	if got := task.Name(); got != "container" {
		t.Fatalf("Name() = %q, want %q", got, "container")
	}
}

// TestExecute_InvalidPayloadIsPermanent replaces V3-1a's stub test: Execute now runs (V3-1b), and an
// invalid payload is still PERMANENT before any docker call.
func TestExecute_InvalidPayloadIsPermanent(t *testing.T) {
	task := &container.Task{Config: testConfig()}
	_, err := task.Execute(context.Background(), []byte(`{}`))
	if !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatalf("Execute() err = %v, want wrapping domain.ErrInvalidRequest", err)
	}
	if got := executor.Classify(err); got != domain.ClassPermanent {
		t.Fatalf("executor.Classify(err) = %q, want %q", got, domain.ClassPermanent)
	}
}

func TestDecodeAndValidate_ValidPayloads(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{
			name:    "minimal",
			payload: fmt.Sprintf(`{"image":%q,"command":["echo","ok"]}`, testImage),
		},
		{
			name:    "with_leading_dash_command_args_and_env_and_limits",
			payload: fmt.Sprintf(`{"image":%q,"command":["sh","-c","echo hi"],"env":{"A":"1","_B2":"","EMPTY":""},"limits":{"cpus_milli":100,"pids":16,"tmpfs_mb":1}}`, testImage),
		},
		{
			name:    "empty_env_and_null_limits",
			payload: fmt.Sprintf(`{"image":%q,"command":["true"],"env":{},"limits":null}`, testImage),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := &container.Task{Config: testConfig()}
			if err := task.Validate([]byte(tc.payload)); err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
		})
	}
}

func TestValidate_ImageRules(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	maxImage := strings.Repeat("x", container.MaxImageBytes-len(digest)) + digest
	if len(maxImage) != container.MaxImageBytes {
		t.Fatalf("test setup: len(maxImage)=%d, want %d", len(maxImage), container.MaxImageBytes)
	}
	tooLongImage := "x" + maxImage

	cases := []struct {
		name    string
		image   string
		allowed []string
		wantOK  bool
	}{
		{name: "valid_allowed", image: testImage, allowed: []string{testImage}, wantOK: true},
		{name: "max_255_bytes", image: maxImage, allowed: []string{maxImage}, wantOK: true},
		{name: "256_bytes_rejected", image: tooLongImage, allowed: []string{tooLongImage}, wantOK: false},
		{name: "empty_rejected", image: "", allowed: []string{""}, wantOK: false},
		{name: "leading_dash_rejected", image: "-" + testImage, allowed: []string{"-" + testImage}, wantOK: false},
		{name: "space_rejected", image: "docker.io/library/busy box" + digest, allowed: []string{"docker.io/library/busy box" + digest}, wantOK: false},
		{name: "tab_rejected", image: "docker.io/library/busy\tbox" + digest, allowed: []string{"docker.io/library/busy\tbox" + digest}, wantOK: false},
		{name: "newline_rejected", image: "docker.io/library/busy\nbox" + digest, allowed: []string{"docker.io/library/busy\nbox" + digest}, wantOK: false},
		{name: "del_rejected", image: "docker.io/library/busy\x7fbox" + digest, allowed: []string{"docker.io/library/busy\x7fbox" + digest}, wantOK: false},
		{name: "non_ascii_rejected", image: "docker.io/library/busyé" + digest, allowed: []string{"docker.io/library/busyé" + digest}, wantOK: false},
		{name: "missing_digest_rejected", image: "docker.io/library/busybox:latest", allowed: []string{"docker.io/library/busybox:latest"}, wantOK: false},
		{name: "only_digest_no_repo_rejected", image: digest, allowed: []string{digest}, wantOK: false},
		{name: "63_hex_rejected", image: "busybox@sha256:" + strings.Repeat("a", 63), allowed: []string{"busybox@sha256:" + strings.Repeat("a", 63)}, wantOK: false},
		{name: "65_hex_rejected", image: "busybox@sha256:" + strings.Repeat("a", 65), allowed: []string{"busybox@sha256:" + strings.Repeat("a", 65)}, wantOK: false},
		{name: "uppercase_hex_rejected", image: "busybox@sha256:" + strings.Repeat("A", 64), allowed: []string{"busybox@sha256:" + strings.Repeat("A", 64)}, wantOK: false},
		{name: "non_hex_rejected", image: "busybox@sha256:" + strings.Repeat("g", 64), allowed: []string{"busybox@sha256:" + strings.Repeat("g", 64)}, wantOK: false},
		{name: "empty_allowlist_fail_closed", image: testImage, allowed: nil, wantOK: false},
		{name: "not_in_allowlist", image: testImage, allowed: []string{"docker.io/library/alpine" + digest}, wantOK: false},
		{name: "allowlisted_plus_suffix_rejected", image: testImage + "0", allowed: []string{testImage}, wantOK: false},
		{name: "allowlisted_with_prefix_rejected", image: "x" + testImage, allowed: []string{testImage}, wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{
				"image":   tc.image,
				"command": []string{"true"},
			})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			task := &container.Task{Config: container.Config{AllowedImages: tc.allowed}}
			err = task.Validate(raw)
			if tc.wantOK && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !tc.wantOK && err == nil {
				t.Fatalf("Validate() = nil, want error")
			}
		})
	}
}

func TestValidate_CommandRules(t *testing.T) {
	makeArgs := func(n int, elem string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = elem
		}
		return out
	}

	cases := []struct {
		name   string
		cmd    []string
		wantOK bool
	}{
		{name: "nil_rejected", cmd: nil, wantOK: false},
		{name: "empty_rejected", cmd: []string{}, wantOK: false},
		{name: "1_arg_1_byte", cmd: []string{"x"}, wantOK: true},
		{name: "64_args", cmd: makeArgs(container.MaxCommandArgs, "x"), wantOK: true},
		{name: "65_args_rejected", cmd: makeArgs(container.MaxCommandArgs+1, "x"), wantOK: false},
		{name: "empty_element_rejected", cmd: []string{"echo", ""}, wantOK: false},
		{name: "4096_byte_element", cmd: []string{strings.Repeat("a", container.MaxCommandArgBytes)}, wantOK: true},
		{name: "4097_byte_element_rejected", cmd: []string{strings.Repeat("a", container.MaxCommandArgBytes+1)}, wantOK: false},
		{name: "nul_byte_rejected", cmd: []string{"echo", "a\x00b"}, wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{
				"image":   testImage,
				"command": tc.cmd,
			})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			task := &container.Task{Config: testConfig()}
			err = task.Validate(raw)
			if tc.wantOK && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !tc.wantOK && err == nil {
				t.Fatalf("Validate() = nil, want error")
			}
		})
	}

	t.Run("invalid_utf8_in_command_rejected", func(t *testing.T) {
		p := container.Payload{
			Image:   testImage,
			Command: []string{"echo", "\xff\xfe"},
		}
		if err := container.ValidatePayload(p, testConfig()); err == nil {
			t.Fatalf("ValidatePayload() = nil, want error for invalid UTF-8 in command")
		}
	})
}

func TestValidate_EnvRules(t *testing.T) {
	makeEnv := func(n int) map[string]string {
		m := make(map[string]string, n)
		for i := 0; i < n; i++ {
			m[fmt.Sprintf("VAR_%d", i)] = "v"
		}
		return m
	}

	cases := []struct {
		name   string
		env    map[string]string
		wantOK bool
	}{
		{name: "32_entries", env: makeEnv(container.MaxEnvEntries), wantOK: true},
		{name: "33_entries_rejected", env: makeEnv(container.MaxEnvEntries + 1), wantOK: false},
		{name: "name_64_bytes", env: map[string]string{strings.Repeat("A", container.MaxEnvNameBytes): "1"}, wantOK: true},
		{name: "name_65_bytes_rejected", env: map[string]string{strings.Repeat("A", container.MaxEnvNameBytes+1): "1"}, wantOK: false},
		{name: "name_empty_rejected", env: map[string]string{"": "1"}, wantOK: false},
		{name: "name_starts_digit_rejected", env: map[string]string{"1ABC": "1"}, wantOK: false},
		{name: "name_hyphen_rejected", env: map[string]string{"FOO-BAR": "1"}, wantOK: false},
		{name: "name_equals_rejected", env: map[string]string{"FOO=BAR": "1"}, wantOK: false},
		{name: "value_4096_bytes", env: map[string]string{"K": strings.Repeat("v", container.MaxEnvValueBytes)}, wantOK: true},
		{name: "value_4097_bytes_rejected", env: map[string]string{"K": strings.Repeat("v", container.MaxEnvValueBytes+1)}, wantOK: false},
		{name: "value_nul_rejected", env: map[string]string{"K": "a\x00b"}, wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{
				"image":   testImage,
				"command": []string{"true"},
				"env":     tc.env,
			})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			task := &container.Task{Config: testConfig()}
			err = task.Validate(raw)
			if tc.wantOK && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !tc.wantOK && err == nil {
				t.Fatalf("Validate() = nil, want error")
			}
		})
	}

	t.Run("value_invalid_utf8_rejected", func(t *testing.T) {
		p := container.Payload{
			Image:   testImage,
			Command: []string{"true"},
			Env:     map[string]string{"K": "\xff\xfe"},
		}
		if err := container.ValidatePayload(p, testConfig()); err == nil {
			t.Fatalf("ValidatePayload() = nil, want error for invalid UTF-8 in env value")
		}
	})
}

func TestValidate_LimitsAndStrictDecoding(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		wantOK bool
	}{
		{name: "cpus_min_100", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"cpus_milli":100}}`, testImage), wantOK: true},
		{name: "cpus_max_64000", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"cpus_milli":64000}}`, testImage), wantOK: true},
		{name: "cpus_zero_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"cpus_milli":0}}`, testImage), wantOK: false},
		{name: "cpus_99_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"cpus_milli":99}}`, testImage), wantOK: false},
		{name: "cpus_64001_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"cpus_milli":64001}}`, testImage), wantOK: false},
		{name: "pids_min_16", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"pids":16}}`, testImage), wantOK: true},
		{name: "pids_max_4096", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"pids":4096}}`, testImage), wantOK: true},
		{name: "pids_zero_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"pids":0}}`, testImage), wantOK: false},
		{name: "pids_15_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"pids":15}}`, testImage), wantOK: false},
		{name: "pids_4097_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"pids":4097}}`, testImage), wantOK: false},
		{name: "tmpfs_min_1", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"tmpfs_mb":1}}`, testImage), wantOK: true},
		{name: "tmpfs_max_4096", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"tmpfs_mb":4096}}`, testImage), wantOK: true},
		{name: "tmpfs_zero_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"tmpfs_mb":0}}`, testImage), wantOK: false},
		{name: "tmpfs_4097_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"tmpfs_mb":4097}}`, testImage), wantOK: false},
		{name: "unknown_top_level_field_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"privileged":true}`, testImage), wantOK: false},
		{name: "unknown_limits_field_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"memory_mb":64}}`, testImage), wantOK: false},
		{name: "case_variant_key_Image_rejected", body: fmt.Sprintf(`{"Image":%q,"command":["true"]}`, testImage), wantOK: false},
		{name: "case_variant_key_COMMAND_rejected", body: fmt.Sprintf(`{"image":%q,"COMMAND":["true"]}`, testImage), wantOK: false},
		{name: "case_variant_limits_key_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"CPUS_MILLI":100}}`, testImage), wantOK: false},
		{name: "dup_image_key_rejected", body: fmt.Sprintf(`{"image":"evil@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","image":%q,"command":["true"]}`, testImage), wantOK: false},
		{name: "dup_env_key_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"env":{"A":"1","A":"2"}}`, testImage), wantOK: false},
		{name: "lone_surrogate_cmd_json_rejected", body: fmt.Sprintf(`{"image":%q,"command":["\udc00"]}`, testImage), wantOK: false},
		{name: "raw_invalid_utf8_cmd_json_rejected", body: fmt.Sprintf(`{"image":%q,"command":["`+"\xff\xfe"+`"]}`, testImage), wantOK: false},
		{name: "raw_invalid_utf8_env_json_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"env":{"A":"`+"\xc3"+`"}}`, testImage), wantOK: false},
		{name: "env_value_null_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"env":{"A":null}}`, testImage), wantOK: false},
		{name: "env_null_accepted", body: fmt.Sprintf(`{"image":%q,"command":["true"],"env":null}`, testImage), wantOK: true},
		{name: "limits_null_accepted", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":null}`, testImage), wantOK: true},
		{name: "cpus_1e3_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"cpus_milli":1e3}}`, testImage), wantOK: false},
		{name: "cpus_1000_0_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"],"limits":{"cpus_milli":1000.0}}`, testImage), wantOK: false},
		{name: "trailing_data_rejected", body: fmt.Sprintf(`{"image":%q,"command":["true"]} {"extra":1}`, testImage), wantOK: false},
		{name: "malformed_json_rejected", body: `{`, wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := &container.Task{Config: testConfig()}
			err := task.Validate([]byte(tc.body))
			if tc.wantOK && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !tc.wantOK && err == nil {
				t.Fatalf("Validate() = nil, want error")
			}
		})
	}

	t.Run("value_invalid_utf8_rejected", func(t *testing.T) {
		p := container.Payload{
			Image:   testImage,
			Command: []string{"true"},
			Env:     map[string]string{"K": "\xff\xfe"},
		}
		if err := container.ValidatePayload(p, testConfig()); err == nil {
			t.Fatalf("ValidatePayload() = nil, want error for invalid UTF-8 in env value")
		}
	})
}

func TestRegistry_PayloadCapApplies(t *testing.T) {
	reg := executor.NewRegistry()
	reg.Register(&container.Task{Config: testConfig()})

	// Build a payload exceeding executor.MaxPayloadSizeBytes (64 KiB).
	bigArg := strings.Repeat("a", executor.MaxPayloadSizeBytes+100)
	payload, err := json.Marshal(map[string]any{
		"image":   testImage,
		"command": []string{"echo", bigArg},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if len(payload) <= executor.MaxPayloadSizeBytes {
		t.Fatalf("test setup: payload len %d <= %d", len(payload), executor.MaxPayloadSizeBytes)
	}

	_, _, err = reg.Execute(context.Background(), container.TaskName, payload, time.Second)
	if !errors.Is(err, domain.ErrPayloadTooLarge) {
		t.Fatalf("Execute() err = %v, want domain.ErrPayloadTooLarge", err)
	}
	if got := executor.Classify(err); got != domain.ClassPermanent {
		t.Fatalf("Classify(err) = %q, want %q", got, domain.ClassPermanent)
	}
}

func TestResolveLimits(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	int64Ptr := func(v int64) *int64 { return &v }

	cases := []struct {
		name    string
		limits  *container.Limits
		req     *domain.Requirements
		want    container.ResolvedLimits
		wantErr bool
	}{
		{
			name:    "nil_requirements_rejected",
			limits:  nil,
			req:     nil,
			wantErr: true,
		},
		{
			name:    "nil_memory_mb_rejected",
			limits:  nil,
			req:     &domain.Requirements{},
			wantErr: true,
		},
		{
			name:    "memory_31_rejected",
			limits:  nil,
			req:     &domain.Requirements{MemoryMB: int64Ptr(31)},
			wantErr: true,
		},
		{
			name:   "memory_32_defaults_pass",
			limits: nil,
			req:    &domain.Requirements{MemoryMB: int64Ptr(32)},
			want: container.ResolvedLimits{
				MemoryMB:  32,
				CPUsMilli: container.DefaultCPUsMilli,
				PIDs:      container.DefaultPIDs,
				TmpfsMB:   container.DefaultTmpfsMB,
			},
		},
		{
			name:    "tmpfs_24_vs_memory_32_fails",
			limits:  &container.Limits{TmpfsMB: intPtr(24)},
			req:     &domain.Requirements{MemoryMB: int64Ptr(32)},
			wantErr: true,
		},
		{
			name:   "tmpfs_23_vs_memory_32_passes",
			limits: &container.Limits{TmpfsMB: intPtr(23)},
			req:    &domain.Requirements{MemoryMB: int64Ptr(32)},
			want: container.ResolvedLimits{
				MemoryMB:  32,
				CPUsMilli: container.DefaultCPUsMilli,
				PIDs:      container.DefaultPIDs,
				TmpfsMB:   23,
			},
		},
		{
			name:   "tmpfs_24_vs_memory_33_passes",
			limits: &container.Limits{TmpfsMB: intPtr(24)},
			req:    &domain.Requirements{MemoryMB: int64Ptr(33)},
			want: container.ResolvedLimits{
				MemoryMB:  33,
				CPUsMilli: container.DefaultCPUsMilli,
				PIDs:      container.DefaultPIDs,
				TmpfsMB:   24,
			},
		},
		{
			name: "explicit_all_fields",
			limits: &container.Limits{
				CPUsMilli: intPtr(500),
				PIDs:      intPtr(64),
				TmpfsMB:   intPtr(32),
			},
			req: &domain.Requirements{MemoryMB: int64Ptr(128)},
			want: container.ResolvedLimits{
				MemoryMB:  128,
				CPUsMilli: 500,
				PIDs:      64,
				TmpfsMB:   32,
			},
		},
		{
			name:    "present_zero_cpus_rejected",
			limits:  &container.Limits{CPUsMilli: intPtr(0)},
			req:     &domain.Requirements{MemoryMB: int64Ptr(64)},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := container.Payload{
				Image:   testImage,
				Command: []string{"true"},
				Limits:  tc.limits,
			}
			got, err := container.ResolveLimits(p, tc.req)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ResolveLimits() = %+v, want error", got)
				}
				if !errors.Is(err, domain.ErrInvalidRequest) {
					t.Fatalf("ResolveLimits() err = %v, want domain.ErrInvalidRequest", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveLimits() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("ResolveLimits() = %+v, want %+v", got, tc.want)
			}
		})
	}
}
