package engine

import (
	"fmt"
	"os"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// howToSeeChanges names the command that shows a work reviewer only what this work changed, or "" when AF has
// not noted where the work started.
func (e *Engine) howToSeeChanges(task model.Task) string {
	b, err := os.ReadFile(e.baseCommitFile(task.ID))
	base := strings.TrimSpace(string(b))
	if err != nil || base == "" || len(task.FilesTouched) == 0 {
		return ""
	}
	return fmt.Sprintf("\n\n## What changed\n\n`git diff %s -- %s` shows what this work changed. Run it once, first. A file that is not in it is new or unchanged. You need no other git command.\n",
		base, strings.Join(task.FilesTouched, " "))
}
