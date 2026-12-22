package docs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemdUnitTemplates(t *testing.T) {
	root := findRepoRoot(t)

	tests := []struct {
		name      string
		relPath   string
		mustLines []string
	}{
		{
			name:    "coordinator",
			relPath: "deployments/systemd/minicloud-coordinator.service",
			mustLines: []string{
				"Wants=docker.service",
				"After=docker.service network-online.target",
				"StartLimitIntervalSec=600",
				"StartLimitBurst=10",
				"User=minicloud",
				"Group=minicloud",
				"EnvironmentFile=/etc/minicloud/coordinator.service.env",
				"ExecStart=/usr/local/lib/minicloud/coordinator",
				"Restart=on-failure",
				"NoNewPrivileges=yes",
				"PrivateTmp=yes",
				"ProtectSystem=full",
				"WantedBy=multi-user.target",
			},
		},
		{
			name:    "worker-local",
			relPath: "deployments/systemd/minicloud-worker-local.service",
			mustLines: []string{
				"After=minicloud-coordinator.service",
				"PartOf=minicloud-coordinator.service",
				"User=minicloud",
				"Group=minicloud",
				"Environment=MINICLOUD_COORDINATOR_URL=https://127.0.0.1:8443",
				"Environment=MINICLOUD_CA_FILE=/etc/minicloud/tls/ca.crt",
				"Environment=MINICLOUD_WORKER_ID=zorin-1",
				"StateDirectory=minicloud-worker",
				"StateDirectoryMode=0700",
				"Environment=MINICLOUD_NODE_STATE_DIR=/var/lib/minicloud-worker",
				"ExecStart=/usr/local/lib/minicloud/worker",
				"Restart=on-failure",
				"RestartPreventExitStatus=78",
				"NoNewPrivileges=yes",
				"PrivateTmp=yes",
				"ProtectSystem=full",
				"WantedBy=minicloud-coordinator.service",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join(root, tc.relPath))
			if err != nil {
				t.Fatalf("read %s: %v", tc.relPath, err)
			}
			lines := make(map[string]bool)
			for _, line := range strings.Split(string(b), "\n") {
				lines[strings.TrimSpace(line)] = true
			}
			for _, want := range tc.mustLines {
				if !lines[want] {
					t.Errorf("%s missing required line %q", tc.relPath, want)
				}
			}
		})
	}
}
