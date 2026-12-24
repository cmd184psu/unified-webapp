package engine

import (
	"context"
	"fmt"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func TestClassifyRunSeatInUse(t *testing.T) {
	live := context.Background()
	cases := []struct {
		name string
		err  error
	}{
		{"direct", &runner.Error{Class: runner.ErrSeatInUse}},
		{"wrapped", fmt.Errorf("seat: %w", &runner.Error{Class: runner.ErrSeatInUse})},
	}
	for _, tc := range cases {
		if got := classifyRun(live, "worker", tc.err); got != "infra:seat_in_use" {
			t.Errorf("%s: classifyRun = %q, want %q", tc.name, got, "infra:seat_in_use")
		}
	}
	dead, cancel := context.WithCancel(live)
	cancel()
	if got := classifyRun(dead, "worker", &runner.Error{Class: runner.ErrSeatInUse}); got != OutcomeInfraCancel {
		t.Errorf("cancelled parent: classifyRun = %q, want %q", got, OutcomeInfraCancel)
	}
}
