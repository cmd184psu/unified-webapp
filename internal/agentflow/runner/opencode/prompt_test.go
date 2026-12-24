package opencode

import (
	"strings"
	"testing"
)

// AgentPrompt hands the other runners the same role definitions opencode
// runs, so a role has one prompt however its backend is reached.
func TestAgentPromptServesEveryRole(t *testing.T) {
	for _, role := range Roles {
		p, temp, err := AgentPrompt(role)
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if strings.TrimSpace(p) == "" {
			t.Errorf("%s: empty prompt", role)
		}
		if temp != temperatureFor(role) {
			t.Errorf("%s: temperature %v, want %v", role, temp, temperatureFor(role))
		}
	}
	if _, _, err := AgentPrompt("nonsense"); err == nil {
		t.Error("an unknown role returned a prompt")
	}
}
