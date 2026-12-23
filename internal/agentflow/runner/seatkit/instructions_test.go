package seatkit

import (
	"strings"
	"testing"
)

// Offered a way to ask, a seat stopped an unattended run to ask whether it might add a test file.
func TestInstructionsInviteNoQuestion(t *testing.T) {
	for _, role := range []string{"worker", "cleanup", "reviewer", "critique", "planner"} {
		got := Instructions(role, "/tmp/RESULT.json")
		if strings.Contains(got, `"status":"question"`) {
			t.Errorf("%s is offered a question:\n%s", role, got)
		}
		if worker := role == "worker" || role == "cleanup"; strings.Contains(got, "needs_files") != worker {
			t.Errorf("%s: needs_files offered = %v, want %v", role, !worker, worker)
		}
	}
}
