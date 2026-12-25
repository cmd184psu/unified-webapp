package engine

import (
	"context"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// localFiles links the project's files that are not in git into a working copy, and returns where they are, so that
// they can be opened for reading. In the project's own folder they are there already, and nothing happens.
func (e *Engine) localFiles(ctx context.Context, p store.Project, dir string) ([]string, error) {
	if e.deps.Git == nil || len(p.LocalFiles) == 0 {
		return nil, nil
	}
	return e.deps.Git.LinkLocalFiles(ctx, p.RepoPath, dir, p.LocalFiles)
}
