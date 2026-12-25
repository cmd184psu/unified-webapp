package engine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// releasedRun is a build with one task whose project already has a fault that its check reports. The checks are real.
func releasedRun(t *testing.T) *chainRun {
	t.Helper()
	ctx := context.Background()
	fastPoll(t)
	c := newChainRun(t, []string{"test ! -e old-fault"}, chainDefs()[:1])
	writeFile(t, filepath.Join(c.repo, "old-fault"), "nobody has time for it\n")
	gitT(t, c.repo, "add", "old-fault")
	gitT(t, c.repo, "commit", "-q", "-m", "a fault")
	gitT(t, c.repo, "branch", releaseTestBranch)
	c.frd()
	if _, err := c.st.ApproveDoc(ctx, "owner", c.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true // these fixtures run on one model family
	if err := c.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK}, runner.Step{Reply: acceptOK})
	logReleaseFailure(t, c.st, c.eng, c.effort)
	return c
}

// A check that fails on the release branch already does not hold the work up.
func TestAnOldFaultDoesNotHoldTheReleaseUp(t *testing.T) {
	c := releasedRun(t)
	c.run()
	waitFor(t, "the release", func() bool {
		r, err := c.eng.ReleaseStatus(context.Background(), c.effort)
		return err == nil && r != nil && r.State == "merged"
	})
	if files := gitT(t, c.repo, "ls-tree", "--name-only", releaseTestBranch); !strings.Contains(files, "T1.txt") {
		t.Errorf("the work is not on the release branch: %s", files)
	}
}

// A failure that the release branch does not have comes from the work.
func TestAFaultTheReleaseBranchDoesNotHaveIsBlamedOnTheWork(t *testing.T) {
	results := []verify.CommandResult{{Argv: verify.Argv{"test"}, ExitCode: 1, Failures: []verify.Failure{{Sig: "old"}, {Sig: "new"}}}}
	got, err := releaseFeedbackResult(results, verify.Baseline{Failures: []verify.Failure{{Sig: "old"}}})
	if err != nil || got.Outcome != OutcomeRepair || !strings.Contains(got.Raw, "new") || strings.Contains(got.Raw, "old") {
		t.Errorf("outcome %s, %q, %v", got.Outcome, got.Raw, err)
	}
}
