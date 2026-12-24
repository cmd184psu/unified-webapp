// Package prompts embeds the agentflow role prompts so the module never
// depends on prompt files being present on disk.
package prompts

import (
	"embed"
	"fmt"
)

//go:embed *.md
var files embed.FS

// Roles lists the embedded prompt names. Every agent role has one; drafter is
// the prompt of the planner role's FRD draft, polish and split stages and
// acceptance the prompt of the reviewer role's check of a finished effort
// (H31). Neither of these is a stage role of its own.
var Roles = []string{"worker", "reviewer", "planner", "plan_reviewer", "second_reader", "reword", "cleanup", "drafter", "acceptance", "judge", "merger", "merger-review", "coordinator"}

// Resume is what a model whose work was cut off is told when it carries on (R15). It asks for no answer of its own.
const Resume = "resume"

// Load returns the prompt text for a role.
func Load(role string) (string, error) {
	b, err := files.ReadFile(role + ".md")
	if err != nil {
		return "", fmt.Errorf("prompts: unknown role %q", role)
	}
	return string(b), nil
}
