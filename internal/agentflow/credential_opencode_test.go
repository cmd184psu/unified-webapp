package agentflow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/opencode"
)

func TestOpenCodeCredentialFailoverByProviderEvidence(t *testing.T) {
	t.Setenv(opencode.KeyEnv("gpu"), "fixture-primary")
	t.Setenv(opencode.KeyEnv("reserve"), "fixture-reserve")
	for _, tc := range []struct {
		name, diagnostic, wantStatus, wantReason string
		wantReserveCalls                         int
	}{
		{"typed-401", `echo '{"type":"error","error":{"status":401,"message":{"detail":"opaque-fixture-detail"}}}'`, model.EffortPlanning, "credential_rejected", 1},
		{"quoted-command", `echo "command failed: grep 'incorrect api key' opaque-fixture-detail" >&2`, model.EffortDraft, "", 0},
		{"truncated", "echo 'Invalid api key: " + strings.Repeat(" ", 8192) + "opaque-fixture-detail' >&2", model.EffortDraft, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "fixture-cli")
			script := `#!/bin/sh
if [ "$1" = --version ]; then echo 1.18.19; exit 0; fi
` + tc.diagnostic + `
exit 1
`
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			reserve := runner.NewFake()
			scriptQuestions(reserve, 1)
			mux := &runner.Mux{Default: reserve, ByType: map[string]runner.Runner{"ollama": &opencode.Adapter{Path: bin, ParentEnv: []string{"PATH=/usr/bin:/bin"}}}}
			e, base, id, _ := liveProject(t, mux, gpuBackend)
			e.must("POST", "/api/backends", `{"name":"reserve","api_type":"openai_compatible","host":"http://reserve.invalid","slots":1,"models":[{"model":"m1"},{"model":"m2"},{"model":"m3"}]}`, 201)
			e.must("PUT", "/api/candidates/planner", `{"candidates":[{"backend":"gpu","model":"m1"},{"backend":"reserve","model":"m1"}]}`, 200)
			e.must("PUT", "/api/candidates/plan_reviewer", `{"candidates":[{"backend":"reserve","model":"m3"}]}`, 200)
			e.must("PUT", "/api/settings", `{"max_infra_retries":"1"}`, 200)
			e.must("POST", base+"/plan/generate", "", 202)
			if tc.wantStatus == model.EffortPlanning {
				e.openQuestion(base, 1) // the other planner answered
			}
			e.waitEffort("demo", id, tc.wantStatus)
			if calls := reserve.CallsFor("planner"); len(calls) != tc.wantReserveCalls {
				t.Fatalf("alternate planner calls=%d, want %d", len(calls), tc.wantReserveCalls)
			}
			var backends []struct {
				Name       string
				DownReason string `json:"down_reason"`
			}
			if err := json.Unmarshal(e.must("GET", "/api/backends", "", 200), &backends); err != nil {
				t.Fatal(err)
			}
			for _, b := range backends {
				if b.Name == "gpu" && b.DownReason == tc.wantReason {
					return
				}
			}
			t.Fatalf("expected primary backend cooldown reason %q", tc.wantReason)
		})
	}
}
