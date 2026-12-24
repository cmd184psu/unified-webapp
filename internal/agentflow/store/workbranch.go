package store

import (
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
)

const (
	newProjectBranchKey     = "new_project_branch"
	defaultNewProjectBranch = "dev"
)

// parseWorkBranch reads the name of the branch that takes a new project's finished work. main is refused:
// merging there stays with the owner.
func parseWorkBranch(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return defaultNewProjectBranch, nil
	}
	if err := gitsvc.ValidateReleaseBranch(v); err != nil {
		return "", Invalid(newProjectBranchKey, err.Error())
	}
	return v, nil
}
