package opencode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// TestRunSelectsAnAgentTheGeneratedConfigDefines drives every stage role the
// engine can dispatch through Adapter.Run with a recording stand-in for the
// opencode binary, and checks that the agent named on its command line is
// defined in the config Run generated. This is the live path of UNIFIED-125:
// a critique on Beam (an opencode-routed backend) ran with --agent
// af-critique while the config defined no such agent, so opencode refused to
// start and every critique crashed.
func TestRunSelectsAnAgentTheGeneratedConfigDefines(t *testing.T) {
	for _, role := range model.StageRoles {
		if engineOnly[role] {
			continue
		}
		t.Run(role, func(t *testing.T) {
			h := newHarness(t, "ok", 0, "")
			req := h.request([]byte("prompt"))
			req.Role = role
			// The caller freezes the stage config before Run, as the engine does.
			if _, err := GenerateConfig(specs(), h.stage); err != nil {
				t.Fatalf("GenerateConfig: %v", err)
			}
			if _, err := h.adapter().Run(runCtx(t), req); err != nil {
				t.Fatalf("Run(%s): %v", role, err)
			}

			argv := strings.Split(strings.TrimSpace(h.read("argv")), "\n")
			agent := ""
			for i, a := range argv {
				if a == "--agent" && i+1 < len(argv) {
					agent = argv[i+1]
				}
			}
			if agent != AgentName(role) {
				t.Fatalf("--agent = %q, want %q (argv %v)", agent, AgentName(role), argv)
			}

			cfg, err := os.ReadFile(filepath.Join(h.stage, "xdg", "opencode", "opencode.json"))
			if err != nil {
				t.Fatalf("generated config: %v", err)
			}
			var parsed struct {
				Agent map[string]json.RawMessage `json:"agent"`
			}
			if err := json.Unmarshal(cfg, &parsed); err != nil {
				t.Fatal(err)
			}
			if _, ok := parsed.Agent[agent]; !ok {
				t.Errorf("config defines no agent %q for role %q; opencode would refuse to start", agent, role)
			}
		})
	}
}
