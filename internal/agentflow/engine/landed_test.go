package engine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func worksFromMain(p *store.Project) { p.BaseBranch = "main" }

// A build released to a side branch was called complete while the branch the project works from never got its
// code. It stays open and says so, and completes once the code is there.
func TestABuildIsNotCompleteUntilItsCodeIsOnTheBaseBranch(t *testing.T) {
	ctx := context.Background()
	f, _, remote, _ := startConsolidation(t, worksFromMain, nil, nil)
	waitFor(t, "the build says its code is not on main", func() bool {
		got, err := f.eng.ReleaseStatus(ctx, f.effort)
		return err == nil && got != nil && got.State == "blocked" && strings.Contains(got.Reason, "not on main")
	})
	if ef, err := f.st.GetEffort(ctx, f.effort); err != nil || ef.Status == model.EffortComplete {
		t.Fatalf("build = %s, %v, want it still open", ef.Status, err)
	}
	merge := filepath.Join(t.TempDir(), "merge")
	gitT(t, filepath.Dir(merge), "clone", "-q", remote, merge)
	gitT(t, merge, "merge", "-q", "--no-edit", "origin/"+releaseTestBranch)
	gitT(t, merge, "push", "-q", "origin", "main")
	waitFor(t, "the build completes", func() bool {
		_ = f.eng.Advance(ctx) // its own next look is half a minute away; a pass that meets another one is tried again
		return f.status() == model.EffortComplete
	})
}
