package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func TestReleaseVerifyRequiresExplicitRunnableChecks(t *testing.T) {
	for _, tt := range []struct {
		name, cmd, file, reason string
	}{
		{"unconfigured", "", "main.go", "no project feedback commands"},
		{"direct dotnet", "dotnet test", "main.go", "qualified host verifier"},
		{"inferred dotnet", "make verify", "src/Game.cs", "qualified host verifier"},
		{"direct Godot", "godot4 --headless", "scene.tscn", "qualified host verifier"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			defs := chainDefs()
			defs[0].FilesTouched = []string{tt.file}
			var commands []string
			if tt.cmd != "" {
				commands = []string{tt.cmd}
			}
			c := newChainRun(t, commands, defs)
			got, err := c.eng.verifyRelease(context.Background(), model.Stage{}, StagePayload{Project: c.slug, Effort: c.effort})
			if err != nil || got.Outcome != OutcomeRepair || !strings.Contains(got.Raw, tt.reason) {
				t.Fatalf("outcome=%s raw=%q err=%v", got.Outcome, got.Raw, err)
			}
			var report mergeReport
			if err := json.Unmarshal(got.Parsed, &report); err != nil || report.Kind != "release_verify" || report.Report == nil || report.Report.Pass {
				t.Fatalf("release report=%s err=%v", got.Parsed, err)
			}
		})
	}
}

// RunFeedback fingerprints every nonzero exit and timeout. Release verification
// must retain every such failure, even one already known on the integration branch.
func TestReleaseFeedbackRequiresAllCommandsGreen(t *testing.T) {
	pass := verify.CommandResult{Argv: verify.Argv{"lint"}}
	bad := verify.CommandResult{Argv: verify.Argv{"test"}, ExitCode: 1, Failures: []verify.Failure{{Sig: "existing-on-base"}}}
	timeout := verify.CommandResult{Argv: verify.Argv{"build"}, ExitCode: -1, TimedOut: true, Failures: []verify.Failure{{Sig: "build|timeout"}}}
	for _, tc := range []struct {
		name    string
		results []verify.CommandResult
		outcome string
	}{
		{"empty", nil, OutcomeRepair},
		{"green", []verify.CommandResult{pass}, OutcomePass},
		{"failed and timed out", []verify.CommandResult{pass, bad, timeout}, OutcomeRepair},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := releaseFeedbackResult(tc.results)
			if err != nil || got.Outcome != tc.outcome {
				t.Fatalf("outcome %s, err %v", got.Outcome, err)
			}
			if len(tc.results) > 1 && (!strings.Contains(got.Raw, "existing-on-base") || !strings.Contains(got.Raw, "build|timeout")) {
				t.Fatalf("missing failing checks: %s", got.Raw)
			}
		})
	}
}
