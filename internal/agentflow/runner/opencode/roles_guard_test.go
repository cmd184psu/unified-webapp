package opencode

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// engineOnly are stage roles the engine runs itself, never through an LLM
// backend, so they need no opencode agent.
var engineOnly = map[string]bool{"verify": true, "merge": true}

// TestEveryDispatchableRoleHasAnAgent guards the regression behind UNIFIED-125:
// the engine added the "critique" stage role, the adapter had no af-critique
// agent, and every critique on an opencode-routed backend (Beam, any
// openai_compatible backend) crashed. A role the engine can dispatch to an LLM
// backend must have an agent definition.
func TestEveryDispatchableRoleHasAnAgent(t *testing.T) {
	have := map[string]bool{}
	for _, r := range Roles {
		have[r] = true
	}
	for _, role := range model.StageRoles {
		if engineOnly[role] {
			continue
		}
		if !have[role] {
			t.Errorf("stage role %q has no opencode agent (AgentName %q); add it to Roles and embed/agents", role, AgentName(role))
		}
	}
}
