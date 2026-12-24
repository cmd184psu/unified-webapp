package engine

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// A node that builds for another one only builds: the final check and the release belong to the node the
// effort came from (M14). Otherwise both would merge into a release branch of their own.
func TestABuildForAnotherNodeIsNotReleasedHere(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, []string{"test -r README"}, chainDefs()[:1])
	c.eng.deps.Verify = testReleaseExecutor{eng: c.eng}
	c.frd()
	if _, err := c.st.ApproveDoc(ctx, "owner", c.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch, p.AllowSameFamilyReview = releaseTestBranch, true
	if err := c.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	gitT(t, c.repo, "branch", releaseTestBranch)
	before := gitT(t, c.repo, "rev-parse", releaseTestBranch)
	if _, err := c.st.DB().Exec(`INSERT INTO delegations(id,peer,project,effort,source_effort,remote_effort,base_commit,direction,status,request,predecessor,digest,created)
		VALUES('received','home',?,?,7,?,?,'in','running','r','','d',1)`, c.slug, c.effort, c.effort, before); err != nil {
		t.Fatal(err)
	}
	c.script(1, reviewPass, nil)
	c.run()
	waitFor(t, "the helper's part to be complete", func() bool {
		ef, err := c.st.GetEffort(ctx, c.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	if got := gitT(t, c.repo, "rev-parse", releaseTestBranch); got != before {
		t.Errorf("the helper released the build: %s became %s", before, got)
	}
	if calls := c.fake.CallsFor("reviewer"); len(calls) != 1 {
		t.Errorf("%d reviewer calls, want only the one for the task", len(calls))
	}
}
