package verify

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

// The pages and the owner's own programs come first: a check that takes every processor must not hold them up.
func TestAChecksPriorityIsLower(t *testing.T) {
	cfg := newFB(t).worktree(t, 10*time.Second)
	priority := func(stepBack int) int {
		cfg.Spec.StepBack = stepBack
		results, err := RunFeedback(context.Background(), cfg, []Argv{{"/usr/bin/perl", "-e", "print getpriority(0,0)"}})
		if err != nil {
			t.Skipf("no sandbox here: %v", err)
		}
		n, err := strconv.Atoi(strings.TrimSpace(results[0].Output))
		if err != nil {
			t.Fatalf("%+v: %v", results[0], err)
		}
		return n
	}
	if normal, lower := priority(0), priority(7); lower != normal+7 {
		t.Errorf("a check runs at %d, want %d", lower, normal+7)
	}
}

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
