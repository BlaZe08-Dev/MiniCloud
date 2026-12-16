package config_test

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
)

const (
	testImageA = "docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"
	testImageB = "debian@sha256:a64d9dbf633e2a2503afac76be521dc25d9b5765150b30d31a3914d4ae969cab"
)

// unsetForTest unsets key for the test (t.Setenv first registers the restore).
func unsetForTest(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	os.Unsetenv(key)
}

// TestConfig_ContainerJobs_Coordinator (ADR-0025 Section 7.4, Section 11 row "off with the container
// setting true"): true with off is refused at startup; with on it needs a valid digest allowlist; the
// default is false in both modes. Positive control: on with a valid allowlist starts.
func TestConfig_ContainerJobs_Coordinator(t *testing.T) {
	for _, tc := range []struct {
		name, mode, enabled, images string
		wantErr                     string // "" = starts
		wantEnabled                 bool
	}{
		{"off_unset", "off", "-", "-", "", false},
		{"off_false", "off", "false", testImageA, "", false},
		{"off_true_refused", "off", "true", testImageA, "MINICLOUD_CONTAINER_JOBS_ENABLED=true needs MINICLOUD_AUTH_MODE=on", false},
		{"off_TRUE_refused", "off", "TRUE", testImageA, "needs MINICLOUD_AUTH_MODE=on", false},
		{"auth_unset_true_refused", "-", "true", testImageA, "needs MINICLOUD_AUTH_MODE=on", false},
		{"on_unset", "on", "-", "-", "", false},
		{"on_false", "on", "false", "", "", false},
		{"on_true_valid", "on", "true", testImageA, "", true},
		{"on_true_two_images", "on", "true", testImageA + "," + testImageB, "", true},
		{"on_true_no_images", "on", "true", "-", "MINICLOUD_CONTAINER_IMAGES is required", false},
		{"on_true_empty_images", "on", "true", "", "MINICLOUD_CONTAINER_IMAGES is required", false},
		{"on_true_tag_not_digest", "on", "true", "busybox:latest", "MINICLOUD_CONTAINER_IMAGES: entry", false},
		{"on_true_trailing_comma", "on", "true", testImageA + ",", "MINICLOUD_CONTAINER_IMAGES: entry", false},
		{"on_true_space", "on", "true", testImageA + ", " + testImageB, "MINICLOUD_CONTAINER_IMAGES: entry", false},
		{"on_true_uppercase_hex", "on", "true", strings.ToUpper(testImageA), "MINICLOUD_CONTAINER_IMAGES: entry", false},
		{"on_bad_bool", "on", "yes", testImageA, "MINICLOUD_CONTAINER_JOBS_ENABLED must be true or false", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setAuth(t, tc.mode, true)
			for key, v := range map[string]string{"MINICLOUD_CONTAINER_JOBS_ENABLED": tc.enabled, "MINICLOUD_CONTAINER_IMAGES": tc.images} {
				if v == "-" {
					unsetForTest(t, key)
				} else {
					t.Setenv(key, v)
				}
			}
			cfg, err := config.LoadCoordinatorConfig()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want start", err)
			}
			if cfg.ContainerJobsEnabled != tc.wantEnabled {
				t.Fatalf("ContainerJobsEnabled = %v, want %v", cfg.ContainerJobsEnabled, tc.wantEnabled)
			}
			if tc.wantEnabled && !slices.Equal(cfg.ContainerImages, strings.Split(tc.images, ",")) {
				t.Fatalf("ContainerImages = %q", cfg.ContainerImages)
			}
		})
	}
}

// TestConfig_ContainerJobs_Worker (ADR-0025 Section 7.4): the worker's container settings are read
// and validated only with MINICLOUD_WORKER_CONTAINER_ENABLED=true; a bad docker path, a non-unix
// DOCKER_HOST and an empty or malformed allowlist refuse startup. Positive control: valid settings.
func TestConfig_ContainerJobs_Worker(t *testing.T) {
	const host = "unix:///run/user/997/docker.sock"
	for _, tc := range []struct {
		name, enabled, path, host, images string
		wantErr                           string
		wantPath                          string
	}{
		{"disabled_ignores_garbage", "false", "docker", "tcp://x", "bad", "", ""},
		{"unset_ignores_garbage", "-", "docker", "tcp://x", "bad", "", ""},
		{"valid_default_path", "true", "-", host, testImageA, "", config.DefaultDockerPath},
		{"valid_explicit_path", "true", "/opt/docker/bin/docker", host, testImageA + "," + testImageB, "", "/opt/docker/bin/docker"},
		{"relative_path", "true", "docker", host, testImageA, "MINICLOUD_WORKER_DOCKER_PATH must be an absolute clean path", ""},
		{"unclean_path", "true", "/usr/bin/../bin/docker", host, testImageA, "MINICLOUD_WORKER_DOCKER_PATH must be an absolute clean path", ""},
		{"empty_path_refused", "true", "", host, testImageA, "MINICLOUD_WORKER_DOCKER_PATH must be an absolute clean path", ""},
		{"host_unset", "true", "-", "-", testImageA, "MINICLOUD_WORKER_DOCKER_HOST must be unix://", ""},
		{"host_tcp", "true", "-", "tcp://127.0.0.1:2375", testImageA, "MINICLOUD_WORKER_DOCKER_HOST must be unix://", ""},
		{"host_unix_relative", "true", "-", "unix://run/docker.sock", testImageA, "MINICLOUD_WORKER_DOCKER_HOST must be unix://", ""},
		{"host_bare_path", "true", "-", "/run/user/997/docker.sock", testImageA, "MINICLOUD_WORKER_DOCKER_HOST must be unix://", ""},
		{"host_unclean", "true", "-", "unix:///run/user/997/../0/docker.sock", testImageA, "MINICLOUD_WORKER_DOCKER_HOST must be unix://", ""},
		{"images_unset", "true", "-", host, "-", "MINICLOUD_WORKER_CONTAINER_IMAGES is required", ""},
		{"images_empty", "true", "-", host, "", "MINICLOUD_WORKER_CONTAINER_IMAGES is required", ""},
		{"images_tag", "true", "-", host, "busybox:1.37", "MINICLOUD_WORKER_CONTAINER_IMAGES: entry", ""},
		{"images_empty_entry", "true", "-", host, testImageA + ",," + testImageB, "MINICLOUD_WORKER_CONTAINER_IMAGES: entry", ""},
		{"images_leading_dash", "true", "-", host, "-x@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec", "MINICLOUD_WORKER_CONTAINER_IMAGES: entry", ""},
		{"bad_bool", "on", "-", host, testImageA, "MINICLOUD_WORKER_CONTAINER_ENABLED must be true or false", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for key, v := range map[string]string{
				"MINICLOUD_WORKER_CONTAINER_ENABLED": tc.enabled, "MINICLOUD_WORKER_DOCKER_PATH": tc.path,
				"MINICLOUD_WORKER_DOCKER_HOST": tc.host, "MINICLOUD_WORKER_CONTAINER_IMAGES": tc.images,
			} {
				if v == "-" {
					unsetForTest(t, key)
				} else {
					t.Setenv(key, v)
				}
			}
			cfg, err := config.LoadWorkerConfig()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want start", err)
			}
			enabled := tc.enabled == "true"
			if cfg.ContainerEnabled != enabled || cfg.DockerPath != tc.wantPath {
				t.Fatalf("ContainerEnabled %v DockerPath %q, want %v %q", cfg.ContainerEnabled, cfg.DockerPath, enabled, tc.wantPath)
			}
			if enabled && (cfg.DockerHost != tc.host || !slices.Equal(cfg.ContainerImages, strings.Split(tc.images, ","))) {
				t.Fatalf("DockerHost %q ContainerImages %q", cfg.DockerHost, cfg.ContainerImages)
			}
			if !enabled && (cfg.DockerHost != "" || cfg.ContainerImages != nil) {
				t.Fatalf("disabled: settings read anyway: %q %q", cfg.DockerHost, cfg.ContainerImages)
			}
		})
	}
}

// TestConfig_ContainerRecheckInterval (ADR-0026 Section 8a.3): absent is 5 min; outside 30 s to 1 h or
// unparsable refuses startup naming the setting; with the container task disabled it is not read.
func TestConfig_ContainerRecheckInterval(t *testing.T) {
	const key = "MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL"
	for _, tc := range []struct {
		name, enabled, value, wantErr string
		want                          time.Duration
	}{
		{"absent_default", "true", "-", "", 5 * time.Minute},
		{"lower_bound", "true", "30s", "", 30 * time.Second},
		{"upper_bound", "true", "1h", "", time.Hour},
		{"29s_refused", "true", "29s", key + " must be between", 0},
		{"61m_refused", "true", "61m", key + " must be between", 0},
		{"no_unit_refused", "true", "300", key + " must be a duration", 0},
		{"disabled_not_read", "false", "1s", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MINICLOUD_WORKER_CONTAINER_ENABLED", tc.enabled)
			t.Setenv("MINICLOUD_WORKER_DOCKER_HOST", "unix:///run/user/997/docker.sock")
			t.Setenv("MINICLOUD_WORKER_CONTAINER_IMAGES", testImageA)
			if tc.value == "-" {
				unsetForTest(t, key)
			} else {
				t.Setenv(key, tc.value)
			}
			cfg, err := config.LoadWorkerConfig()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || cfg.ContainerRecheckInterval != tc.want {
				t.Fatalf("err %v, interval %v, want %v", err, cfg.ContainerRecheckInterval, tc.want)
			}
		})
	}
}
