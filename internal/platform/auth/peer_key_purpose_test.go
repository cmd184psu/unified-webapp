package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"cmd184psu/unified-webapp/internal/platform/config"
)

func TestPeerKeyPurposePolicy(t *testing.T) {
	for _, tc := range []struct {
		name, purpose  string
		operator, peer bool
	}{
		{"peer:laptop-manual", "operator", true, true},
		{"peer:laptop-manual", "", false, true},
		{"node-a", "peer-transport", false, true},
		{"ordinary", "", true, true},
		{"ordinary", "unknown", false, false},
	} {
		t.Run(tc.name+tc.purpose, func(t *testing.T) {
			k := config.NamedHash{Name: tc.name, Purpose: tc.purpose, Modules: []string{"agentflow"}}
			if got := keyPurposeAllows(k, "agentflow", "/api/projects"); got != tc.operator {
				t.Errorf("operator policy = %t", got)
			}
			if got := keyPurposeAllows(k, "agentflow", "/api/peer/status"); got != tc.peer {
				t.Errorf("transport policy = %t", got)
			}
			if tc.purpose == "peer-transport" && (keyPurposeAllows(k, "other", "/api/peer/status") || keyPurposeAllows(k, config.AgentflowHostGrantScope, "/api/peer/status") || keyPurposeAllows(k, "agentflow", "/api/peer/../projects")) {
				t.Error("transport accepted outside native routes")
			}
		})
	}
}

func TestGateRetainsExplicitManualPeerOperatorScope(t *testing.T) {
	const fake = "test-input"
	for _, tc := range []struct {
		purpose, module, route string
		allowed                bool
	}{
		{"operator", "agentflow", "/api/projects", true},
		{"operator", "todo", "/api/projects", false},
		{"peer-transport", "agentflow", "/api/peer/status", true},
		{"peer-transport", "agentflow", "/api/projects", false},
		{"", "agentflow", "/api/projects", false},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.route, nil)
		r.Header.Set("X-API-Key", fake)
		k, ok := matchAPIKey([]config.NamedHash{{Name: "peer:laptop-manual", Purpose: tc.purpose, Hash: hashKey(fake), Modules: []string{"agentflow"}}}, tc.module, r)
		if ok != tc.allowed || ok && k.Purpose != tc.purpose {
			t.Errorf("unexpected policy decision for purpose %q module %q", tc.purpose, tc.module)
		}
	}
}
