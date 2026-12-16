package platform_test

import (
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
)

func TestValidWorkerID(t *testing.T) {
	cases := []struct {
		id   string
		want bool
	}{
		{"w1", true},
		{"worker_01-a", true},
		{strings.Repeat("a", 128), true},
		{"", false},
		{strings.Repeat("a", 129), false},
		{"../escape", false},
		{"a/b", false},
		{"a.b", false},
		{"a b", false},
	}
	for _, tc := range cases {
		if got := platform.ValidWorkerID(tc.id); got != tc.want {
			t.Errorf("ValidWorkerID(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func TestAcquireWorkerLock_Validation(t *testing.T) {
	dir := t.TempDir()
	for _, bad := range []string{"", "../bad", "a/b", "a.b", strings.Repeat("x", 129)} {
		if _, err := platform.AcquireWorkerLock(dir, bad); err == nil {
			t.Errorf("AcquireWorkerLock(%q) succeeded, want validation error", bad)
		}
	}
	if _, err := platform.AcquireWorkerLock("", "w1"); err == nil {
		t.Error("AcquireWorkerLock with empty stateDir succeeded, want error")
	}
}
