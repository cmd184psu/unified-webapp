package verify

import (
	"context"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

func TestFeedbackCannotBaselineUnavailableHostVerifier(t *testing.T) {
	ctx := context.Background()
	cfg := newFB(t).worktree(t, 10*time.Second)
	spec := cfg.Spec
	spec.Argv = []string{"/usr/bin/true"}
	spec.ReadOnlyWorktree = true
	probe, err := sandbox.Command(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	launchErr := probe.Run()
	results, err := RunFeedback(ctx, cfg, []Argv{{"/usr/bin/false"}})
	if launchErr != nil {
		if err == nil || len(results) != 0 {
			t.Fatalf("sandbox launch failed (%v) but returned baseline-eligible results: %+v", launchErr, results)
		}
		t.Log("unavailable host verifier returned an error before baseline comparison")
	} else if err != nil || len(results) != 1 || results[0].ExitCode != 1 {
		t.Fatalf("ordinary test failure lost: %+v, %v", results, err)
	}
}
