package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/lint"
	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// nearLimit is how many lines below the limit a file is called long already: a change may take it over.
const nearLimit = 100

// longFilesText tells the planner the limit on lines and which files of the project are near it or over it, so that
// the plan takes a file apart before a writer has to be sent back (S1, S3).
func (e *Engine) longFilesText(ctx context.Context, ef model.Effort) (string, error) {
	p, err := e.deps.Store.GetProject(ctx, ef.Project)
	if err != nil {
		return "", err
	}
	text := fmt.Sprintf("\n## Long files\n\nNo file of code may have more than %d lines, tests included. AF sends back a file that gets longer than that.", lint.MaxFileLines)
	if ef.BaseCommit == "" || p.RepoPath == "" {
		return text + "\n", nil
	}
	lengths, err := e.deps.Git.FileLengths(ctx, p.RepoPath, ef.BaseCommit, lint.SourceEndings)
	if err != nil {
		return text + "\n", nil // a project without code yet
	}
	var long []string
	for name, n := range lengths {
		if n > lint.MaxFileLines-nearLimit {
			long = append(long, fmt.Sprintf("- %s: %d lines", name, n))
		}
	}
	if len(long) == 0 {
		return text + "\n", nil
	}
	slices.Sort(long)
	return text + " Put new code and new tests that belong to one of these in a new file. When one of them has to grow, plan its split: one task writes the part that moves into a new file, the task of the long file deletes it there.\n\n" +
		strings.Join(long, "\n") + "\n", nil
}
