package domain

import (
	"errors"
	"testing"
	"time"
)

func TestResolveDecline_Table(t *testing.T) {
	for _, max := range []int{1, 5, 20} {
		for _, tc := range []struct {
			name     string
			job      JobState
			declines int
			want     DeclineOutcome
		}{
			{"one_below_cap", StateRunning, max - 1, DeclineRequeue},
			{"at_cap", StateRunning, max, DeclineCap},
			{"one_above_cap", StateRunning, max + 1, DeclineCap},
			{"cancel_below_cap", StateCancelRequested, max - 1, DeclineCancel},
			{"cancel_wins_at_cap", StateCancelRequested, max, DeclineCancel},
		} {
			if got := ResolveDecline(tc.job, tc.declines, max); got != tc.want {
				t.Errorf("cap %d %s: %s, want %s", max, tc.name, got, tc.want)
			}
		}
	}
	for o, s := range map[DeclineOutcome]JobState{DeclineRequeue: StateQueued, DeclineCap: StateFailed, DeclineCancel: StateCancelled} {
		if o.JobState() != s {
			t.Errorf("%s -> %s, want %s", o, o.JobState(), s)
		}
		if err := ValidateJobTransition(StateRunning, s); o != DeclineCancel && err != nil {
			t.Errorf("RUNNING -> %s is not an allowed edge: %v", s, err)
		}
	}
	if err := ValidateJobTransition(StateCancelRequested, StateCancelled); err != nil {
		t.Errorf("CANCEL_REQUESTED -> CANCELLED: %v", err)
	}
}

func TestDeclineDetails_Shapes(t *testing.T) {
	node := "n1"
	a := &Attempt{ID: "att_1", AttemptNo: 2, WorkerID: "w1", NodeID: &node}
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	d := DeclinedDetails(a, DeclineMemory, 3, now, time.Minute, StateRunning, StateQueued)
	want := map[string]any{"attempt_id": "att_1", "attempt_no": 2, "worker_id": "w1", "node_id": "n1", "reason": "memory",
		"cooldown_scope": "node", "declines": 3, "cooldown_until": "2026-12-05T10:01:00Z", "from_state": "RUNNING", "to_state": "QUEUED"}
	if len(d) != len(want) {
		t.Fatalf("keys %v, want exactly %v", d, want)
	}
	for k, v := range want {
		if d[k] != v {
			t.Errorf("%s = %v, want %v", k, d[k], v)
		}
	}
	if DeclineCooldownScope(DeclineProbeUnknown) != "worker" || DeclineCooldownScope(DeclineMemory) != "node" ||
		DeclineCooldownScope(DeclineContainerUnavailable) != "worker" {
		t.Error("cooldown scope")
	}
	if got := DeclinedDetails(&Attempt{ID: "x"}, DeclineProbeUnknown, 1, now, time.Minute, StateRunning, StateFailed)["node_id"]; got != nil {
		t.Errorf("node_id of a node-less attempt = %v, want null", got)
	}
	if f := DeclineCapFailedDetails(5, DeclineMemory); len(f) != 3 || f["reason"] != "declined_cap" || f["declines"] != 5 || f["last_reason"] != "memory" {
		t.Errorf("cap details %v", f)
	}
	if c := DeclineCancelledDetails(); len(c) != 1 || c["resolved_by"] != "worker_declined" {
		t.Errorf("cancel details %v", c)
	}
}

func TestValidateDecline_Table(t *testing.T) {
	mb, node := int64(512), "n"
	for _, tc := range []struct {
		name     string
		reason   DeclineReason
		taskType string
		req      *Requirements
		node     *string
		want     error
	}{
		{"ok_memory", DeclineMemory, "echo", &Requirements{MemoryMB: &mb}, &node, nil},
		{"ok_probe_without_node", DeclineProbeUnknown, "echo", &Requirements{MemoryMB: &mb}, nil, nil},
		{"no_requirements", DeclineMemory, "echo", nil, &node, ErrDeclineNotAllowed},
		{"constraint_only", DeclineProbeUnknown, "echo", &Requirements{OS: new(string)}, &node, ErrDeclineNotAllowed},
		{"memory_without_node", DeclineMemory, "echo", &Requirements{MemoryMB: &mb}, nil, ErrDeclineNotAllowed},
		{"unknown_reason", DeclineReason("x"), "echo", &Requirements{MemoryMB: &mb}, &node, ErrInvalidRequest},
		// ADR-0025 Section 7.4: container_unavailable only for a container attempt.
		{"container_unavailable_on_container", DeclineContainerUnavailable, ContainerTaskType, &Requirements{MemoryMB: &mb}, &node, nil},
		{"container_unavailable_on_container_without_node", DeclineContainerUnavailable, ContainerTaskType, &Requirements{MemoryMB: &mb}, nil, nil},
		{"container_unavailable_on_echo", DeclineContainerUnavailable, "echo", &Requirements{MemoryMB: &mb}, &node, ErrDeclineNotAllowed},
		{"container_unavailable_on_empty_type", DeclineContainerUnavailable, "", &Requirements{MemoryMB: &mb}, &node, ErrDeclineNotAllowed},
		{"memory_on_container", DeclineMemory, ContainerTaskType, &Requirements{MemoryMB: &mb}, &node, nil},
	} {
		if err := ValidateDecline(tc.reason, tc.taskType, tc.req, tc.node); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
}
