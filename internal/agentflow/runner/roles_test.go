package runner

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// The roles that edit the task worktree. The merger resolves conflict markers
// in it, so a runner that made it read-only could never finish a merge.
func TestWritesWorktree(t *testing.T) {
	writers := map[string]bool{"worker": true, "cleanup": true, "merger": true}
	for _, role := range model.StageRoles {
		if got := WritesWorktree(role); got != writers[role] {
			t.Errorf("WritesWorktree(%q) = %v, want %v", role, got, writers[role])
		}
	}
}
