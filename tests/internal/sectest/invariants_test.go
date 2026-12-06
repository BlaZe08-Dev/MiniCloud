package sectest

import (
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

func TestUsedAttempts_SubtractsDeclined(t *testing.T) {
	mk := func(states ...domain.AttemptState) []*domain.Attempt {
		var out []*domain.Attempt
		for _, s := range states {
			out = append(out, &domain.Attempt{State: s})
		}
		return out
	}
	d, f := domain.AttemptDeclined, domain.AttemptFailed
	for _, tc := range []struct {
		name string
		atts []*domain.Attempt
		max  int
		over bool
	}{
		{"max used plus declines is accepted", mk(d, d, f, d, f), 2, false},
		{"one used attempt too many is flagged", mk(d, f, f, f), 2, true},
		{"declines alone never exceed", mk(d, d, d, d, d, d), 1, false},
	} {
		if got := usedAttempts(tc.atts) > tc.max; got != tc.over {
			t.Errorf("%s: over = %v, want %v", tc.name, got, tc.over)
		}
	}
}
