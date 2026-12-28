package engine

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func TestReleaseVerifyRequiresRunnableChecks(t *testing.T) {
	for _, tt := range []struct {
		name, cmd, file, reason string
	}{
		{"direct dotnet", "dotnet test", "main.go", "qualified host verifier"},
		{"inferred dotnet", "make verify", "src/Game.cs", "qualified host verifier"},
		{"direct Godot", "godot4 --headless", "scene.tscn", "qualified host verifier"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			defs := chainDefs()
			defs[0].FilesTouched = []string{tt.file}
			c := newChainRun(t, []string{tt.cmd}, defs)
			got, err := c.eng.verifyRelease(context.Background(), io.Discard, model.Stage{}, StagePayload{Project: c.slug, Effort: c.effort})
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

// A project that names no checks of its own is released on the checks its files call for, the ones every task
// was checked with.
func TestReleaseChecksAreFoundFromTheFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module x\n")
	cmds, reason := releaseCommands(store.Project{}, dir)
	if reason != "" || len(cmds) != 3 || cmds[2].String() != "go test ./..." {
		t.Fatalf("commands = %v (%s)", cmds, reason)
	}
	if cmds, reason = releaseCommands(store.Project{FeedbackCmds: []string{"make check"}}, dir); reason != "" || len(cmds) != 1 {
		t.Fatalf("a project's own checks come first: %v (%s)", cmds, reason)
	}
	if _, reason = releaseCommands(store.Project{}, t.TempDir()); !strings.Contains(reason, "no checks") {
		t.Fatalf("reason = %q", reason)
	}
}

// The planner is told which checks run, also when AF finds them itself.
func TestThePlannerIsToldTheChecksAFFinds(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	got := c.eng.verifyScopeText(context.Background(), c.slug)
	for _, want := range []string{"go.mod", "go test ./...", "node --test"} {
		if !strings.Contains(got, want) {
			t.Errorf("the planner is not told about %s: %q", want, got)
		}
	}
}

// RunFeedback fingerprints every nonzero exit and timeout. Release verification
// must retain every such failure, even one already known on the integration branch. Only what fails on the branch the
// work goes into does not hold it up.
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
			got, err := releaseFeedbackResult(tc.results, verify.Baseline{})
			if err != nil || got.Outcome != tc.outcome {
				t.Fatalf("outcome %s, err %v", got.Outcome, err)
			}
			if len(tc.results) > 1 && (!strings.Contains(got.Raw, "existing-on-base") || !strings.Contains(got.Raw, "build|timeout")) {
				t.Fatalf("missing failing checks: %s", got.Raw)
			}
		})
	}
}
