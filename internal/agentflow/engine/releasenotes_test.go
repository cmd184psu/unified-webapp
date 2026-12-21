package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func TestReleaseNotesWrittenToEffortBranch(t *testing.T) {
	ctx := context.Background()
	fastPoll(t)
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "start\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "initial")
	main := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "switch", "-qc", releaseTestBranch)
	writeFile(t, filepath.Join(repo, "target.txt"), "target-only\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "advance target")
	base := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "switch", "-q", "main")

	h := newHarness(t)
	data := t.TempDir()
	g, err := gitsvc.New(data)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, data }
	h.start()
	f := seedPlanFix(t, h, repo)
	h.eng.deps.Verify = testReleaseExecutor{eng: h.eng}
	if _, err := f.st.ApproveDoc(ctx, "owner", f.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	f.standardPool()
	f.candidates("global", "", "worker", "gpu/m1")
	f.candidates("global", "", "reviewer", "gpu/m1", "gpu/m2")
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true // these fixtures run on one model family
	p.FeedbackCmds = []string{"test -r README"}
	p.KeepMergedBranches = true
	if err := f.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("compiler", runner.Step{Reply: compileOne})
	f.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("from effort\n"), 0o644)
	}})
	f.fake.Script("reviewer",
		runner.Step{Reply: reviewPass},
		runner.Step{Reply: acceptOK},
		runner.Step{Reply: acceptOK, Edit: func(r runner.Request) error {
			if r.Model != "m2" {
				return fmt.Errorf("release reviewer model is %s", r.Model)
			}
			for _, name := range []string{"a.txt", "target.txt"} {
				if _, err := os.Stat(filepath.Join(r.Workdir, name)); err != nil {
					return err
				}
			}
			return nil
		}},
	)
	logReleaseFailure(t, f.st, f.eng, f.effort)

	ef, err := f.st.GetEffort(ctx, f.effort)
	if err != nil {
		t.Fatal(err)
	}
	p, err = f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	// Write the release notes before the release runs, so they are part of the
	// source branch the candidate is prepared from.
	if _, _, err := f.eng.ensureIntegration(ctx, p, f.effort); err != nil {
		t.Fatal(err)
	}
	ef, err = f.st.GetEffort(ctx, f.effort)
	if err != nil {
		t.Fatal(err)
	}
	p, err = f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.writeReleaseNotes(ctx, p, ef); err != nil {
		t.Fatal(err)
	}
	integrationFiles := gitT(t, repo, "ls-tree", "-r", "--name-only", ef.IntegrationBranch)
	if !strings.Contains(integrationFiles, "docs/releases/") {
		t.Fatalf("release notes missing from %s:\n%s", ef.IntegrationBranch, integrationFiles)
	}
	before := gitT(t, repo, "rev-parse", ef.IntegrationBranch)
	// A second call changes nothing.
	if err := f.eng.writeReleaseNotes(ctx, p, ef); err != nil {
		t.Fatal(err)
	}
	after := gitT(t, repo, "rev-parse", ef.IntegrationBranch)
	if after != before {
		t.Fatalf("second call changed the branch: %s -> %s", before, after)
	}

	f.startEngine()
	if err := f.eng.SetYOLO(ctx, "owner", f.effort, true, true); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.GeneratePlan(ctx, "owner", f.effort); err != nil {
		t.Fatal(err)
	}
	f.waitStatus(model.EffortComplete)

	receipt, err := f.eng.ReleaseStatus(ctx, f.effort)
	if err != nil || receipt == nil || receipt.State != "merged" || receipt.Branch != releaseTestBranch || receipt.Candidate.Base != base {
		t.Fatalf("release receipt = %+v, %v", receipt, err)
	}
	want := receipt.Candidate.Commit + " " + base + " " + receipt.Candidate.Source
	if got := gitT(t, repo, "rev-list", "--parents", "-1", releaseTestBranch); got != want {
		t.Fatalf("target commit and parents = %s, want %s", got, want)
	}
	if got := gitT(t, repo, "rev-parse", "HEAD"); got != main {
		t.Fatalf("operator checkout HEAD = %s, want %s", got, main)
	}
	if got := gitT(t, repo, "status", "--porcelain"); got != "" {
		t.Fatalf("operator checkout changed: %s", got)
	}
	releaseFiles := gitT(t, repo, "ls-tree", "-r", "--name-only", releaseTestBranch)
	if !strings.Contains(releaseFiles, "docs/releases/") {
		t.Fatalf("release notes missing from release branch %s:\n%s", releaseTestBranch, releaseFiles)
	}
	// Idempotency survives the completed effort too.
	ef2, err := f.st.GetEffort(ctx, f.effort)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	tip := gitT(t, repo, "rev-parse", ef2.IntegrationBranch)
	if err := f.eng.writeReleaseNotes(ctx, p2, ef2); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, repo, "rev-parse", ef2.IntegrationBranch); got != tip {
		t.Fatalf("post-completion call changed the branch: %s -> %s", tip, got)
	}
}

// AC4, R4: an accepted overrides event puts a Work not delivered (overridden)
// section in the release notes with the task key, title, override reason and
// acceptance reason, and a second call leaves the branch unchanged.
func TestReleaseNotesNameAcceptedOverrides(t *testing.T) {
	ctx := context.Background()
	c := haltedRun(t, chainDefs()[:2])
	if err := c.st.OverrideTask(ctx, "owner", c.tasks[0].ID, "fixed by hand"); err != nil {
		t.Fatal(err)
	}
	acceptReason := "operator accepts the overridden task"
	if err := c.eng.AcceptReleaseOverrides(ctx, "owner", c.effort, acceptReason); err != nil {
		t.Fatal(err)
	}
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.eng.ensureIntegration(ctx, p, c.effort); err != nil {
		t.Fatal(err)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	p, err = c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.eng.writeReleaseNotes(ctx, p, ef); err != nil {
		t.Fatal(err)
	}
	notes := gitT(t, c.repo, "show", ef.IntegrationBranch+":docs/releases/"+releaseNotesFileName(ef))
	for _, want := range []string{"Work not delivered (overridden)", c.tasks[0].Key, c.tasks[0].Title, "fixed by hand", acceptReason} {
		if !strings.Contains(notes, want) {
			t.Fatalf("release notes lack %q:\n%s", want, notes)
		}
	}
	before := gitT(t, c.repo, "rev-parse", ef.IntegrationBranch)
	if err := c.eng.writeReleaseNotes(ctx, p, ef); err != nil {
		t.Fatal(err)
	}
	if after := gitT(t, c.repo, "rev-parse", ef.IntegrationBranch); after != before {
		t.Fatalf("second call changed the branch: %s -> %s", before, after)
	}
}

// A title with slashes and colons must not name a path: the notes file lands
// directly in docs/releases.
func TestReleaseNotesFileNameIsAPlainName(t *testing.T) {
	for title, want := range map[string]string{
		"UNIFIED-28/29/26/22: AF drives an approved FRD to merge by itself": "unified-28-29-26-22-af-drives-an-approved-frd-to-merge-by-it.md",
		"  ":   "effort-7.md",
		"a/b":  "a-b.md",
		"../x": "x.md",
	} {
		got := releaseNotesFileName(model.Effort{ID: 7, Title: title})
		if got != want || strings.ContainsAny(got, "/:\\\\") {
			t.Errorf("title %q -> %q, want %q", title, got, want)
		}
	}
}
