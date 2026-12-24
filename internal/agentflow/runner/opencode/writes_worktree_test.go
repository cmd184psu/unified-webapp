package opencode

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// Every runner decides which roles may edit the worktree with the one shared
// definition. Each used to keep its own copy, and only the opencode copy
// learned about the merger, so on the other runners a merger ran read-only.
func TestWritesWorktreeIsTheSharedDefinition(t *testing.T) {
	for _, role := range model.StageRoles {
		if got, want := writesWorktree(role), runner.WritesWorktree(role); got != want {
			t.Errorf("writesWorktree(%q) = %v, runner.WritesWorktree = %v", role, got, want)
		}
	}
}
