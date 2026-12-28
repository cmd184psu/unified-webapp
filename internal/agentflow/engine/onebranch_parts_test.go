package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

var bg = context.Background()

// pair is a build of beakerPair that nobody runs: the tests take its steps one at a time.
type pair struct {
	*chainRun
	t   *testing.T
	set store.Settings
}

func newPair(t *testing.T) pair {
	t.Helper()
	p := pair{chainRun: newBeakerRun(t, "T2", beakerPair()), t: t}
	set, err := p.st.EffectiveSettings(bg, p.slug)
	p.must(err)
	p.set = set
	return p
}

func (p pair) must(err error) {
	p.t.Helper()
	if err != nil {
		p.t.Fatal(err)
	}
}

func (p pair) project() store.Project {
	p.t.Helper()
	proj, err := p.st.GetProject(bg, p.slug)
	p.must(err)
	return proj
}

func (p pair) build() model.Effort {
	p.t.Helper()
	ef, err := p.st.GetEffort(bg, p.effort)
	p.must(err)
	return ef
}

// at is a task at work in its own copy.
func (p pair) at(key string) *chain {
	p.t.Helper()
	task := p.task(key)
	p.must(p.eng.prepareCopy(bg, p.project(), p.effort, task))
	att, err := p.st.StartAttempt(bg, task.ID, model.AttemptNormal, p.eng.taskWorktreePath(p.slug, p.effort, task), "m1")
	p.must(err)
	return &chain{proj: p.project(), eff: p.build(), task: task, att: att}
}

// commits commits what a writer has in its copy and returns the commit.
func (p pair) commits(c *chain) string {
	p.t.Helper()
	made, err := p.eng.deps.Git.CommitAll(bg, p.repo, c.att.Worktree, "work", gitsvc.Trailers{Task: c.task.Key, Attempt: 1})
	p.must(err)
	return made
}

// written puts both files on the branch and has the check of the group stand on them.
func (p pair) written(tests string) *chain {
	p.t.Helper()
	c := p.at("beakers")
	p.must(p.putByHand(map[string]string{"commerce.go": beakersSet, "commerce_test.go": tests}))
	_, res, err := p.eng.moveToNewest(bg, c)
	p.must(err)
	if res != nil {
		p.t.Fatalf("the pages were not built: %+v", res)
	}
	return c
}

func (p pair) reads(c *chain, name string) string {
	p.t.Helper()
	text, err := os.ReadFile(filepath.Join(c.att.Worktree, name))
	if err != nil {
		return ""
	}
	return string(text)
}

func TestPrepareCopyAndFreshCopy(t *testing.T) {
	p := newPair(t)
	c := p.at("T1")
	if got := p.reads(c, "commerce.go"); !strings.Contains(got, "return 2") {
		t.Fatalf("the copy holds %q", got)
	}
	writeFile(t, filepath.Join(c.att.Worktree, "commerce.go"), "half done")
	p.must(p.eng.prepareCopy(bg, c.proj, p.effort, c.task))
	if got := p.reads(c, "commerce.go"); got != "half done" {
		t.Errorf("a second try lost what was written: %q", got)
	}
	p.commits(c)
	p.must(p.eng.freshCopy(bg, c.proj, p.effort, c.task))
	if got := p.reads(c, "commerce.go"); !strings.Contains(got, "return 2") {
		t.Errorf("a fresh copy still holds %q", got)
	}
}

func TestPutOnBranchTakesOnlyTheWritersFile(t *testing.T) {
	p := newPair(t)
	c := p.at("T1")
	writeFile(t, filepath.Join(c.att.Worktree, "commerce.go"), beakersSet)
	writeFile(t, filepath.Join(c.att.Worktree, "stray.go"), "package finance\n")
	work := p.commits(c)
	files, err := p.eng.filesToPut(bg, c, work)
	if err != nil || !slices.Equal(files, []string{"commerce.go"}) {
		t.Errorf("filesToPut = %q (%v)", files, err)
	}
	res, err := p.eng.putOnBranch(bg, c)
	if err != nil || res.Outcome != OutcomePass {
		t.Fatalf("got %+v (%v)", res, err)
	}
	branch := p.build().IntegrationBranch
	if got := gitT(t, p.repo, "show", branch+":commerce.go"); !strings.Contains(got, "return 1") {
		t.Errorf("on the branch: %q", got)
	}
	if got := gitT(t, p.repo, "ls-tree", "--name-only", branch); strings.Contains(got, "stray.go") {
		t.Errorf("a file of nobody is on the branch: %s", got)
	}
}

func TestMoveToNewestAndNoteGoodCommit(t *testing.T) {
	p := newPair(t)
	c := p.at("beakers")
	p.must(p.putByHand(map[string]string{"commerce.go": beakersSet}))
	commit, res, err := p.eng.moveToNewest(bg, c)
	tip := gitT(t, p.repo, "rev-parse", p.build().IntegrationBranch)
	if err != nil || res != nil || commit != tip || p.reads(c, "commerce.go") != beakersSet {
		t.Fatalf("moved to %q, want %q (%+v, %v)", commit, tip, res, err)
	}
	got, err := p.eng.noteGoodCommit(bg, c)
	if err != nil || got.Outcome != OutcomePass || !strings.Contains(string(got.Parsed), tip) {
		t.Errorf("got %+v (%v), want the commit %s", got, err, tip)
	}
}

func TestGroupChangeShowsTheFilesOfTheGroup(t *testing.T) {
	p := newPair(t)
	c := p.written(twoBeakerTests)
	got := p.eng.groupChange(bg, c.proj, &taskPrompt{task: c.task, att: c.att})
	if !strings.Contains(got, "+func beakers() int { return 1 }") || !strings.Contains(got, "commerce_test.go") {
		t.Errorf("got %q", got)
	}
}

func TestRedCheckAndPassOnOldCode(t *testing.T) {
	p := newPair(t)
	c := p.written(twoBeakerTests)
	found := p.eng.passOnOldCode(bg, c, 1, c.eff.BaseCommit, p.set, nil)
	if len(found) != 1 || !strings.HasPrefix(found[0], "TestBeakersArePositive also passes") {
		t.Errorf("found %q", found)
	}
	if got := p.eng.redCheck(bg, c, 1, c.eff.BaseCommit, p.set, nil); got.Name != checkRedFirst || got.Pass || len(got.Details) != 1 {
		t.Errorf("got %+v", got)
	}
}

func TestAddOwnTestsCheckNamesTheTestThatFails(t *testing.T) {
	p := newPair(t)
	c := p.written(strings.Replace(twoBeakerTests, "beakers() < 1", "beakers() < 9", 1))
	var rep verify.VerifyReport
	p.eng.addOwnTestsCheck(bg, c, 1, p.set, nil, &rep)
	if len(rep.Checks) != 1 || rep.Checks[0].Pass || !strings.Contains(strings.Join(rep.Checks[0].Details, "|"), "TestBeakersArePositive") {
		t.Errorf("got %+v", rep)
	}
}

// closeCheck starts the check of a written group, checkGroup makes it, and mendGroup gives the file at fault back.
func TestCloseCheckGroupAndMendGroup(t *testing.T) {
	p := newPair(t)
	_, _, err := p.eng.ensureIntegration(bg, p.project(), p.effort)
	p.must(err)
	p.must(p.putByHand(map[string]string{"commerce.go": beakersSet, "commerce_test.go": twoBeakerTests}))
	check := p.task("beakers")
	started, err := p.eng.closeCheck(bg, p.build(), "", p.project(), check)
	if err != nil || !started {
		t.Fatalf("started %v (%v)", started, err)
	}
	atts, err := p.st.ListAttempts(bg, check.ID)
	p.must(err)
	stages, err := p.st.ListAttemptStages(bg, atts[0].ID)
	if err != nil || len(stages) != 1 || stages[0].Role != "verify" {
		t.Fatalf("stages %+v (%v)", stages, err)
	}
	c := &chain{proj: p.project(), eff: p.build(), task: check, att: atts[0], stages: stages}
	res, err := p.eng.checkGroup(bg, c, stages[0], c.payload(""), p.set)
	if err != nil || res.Outcome != OutcomeRepair || !strings.Contains(string(res.Parsed), checkRedFirst) {
		t.Fatalf("got %+v (%v)", res, err)
	}
	p.must(p.st.FinishStage(bg, stages[0].ID, res.Outcome, res.Raw, res.Parsed))
	p.must(p.st.FinishAttempt(bg, atts[0].ID, model.OutcomeFailed, "f", ""))
	mended, err := p.eng.mendGroup(bg, c.proj, c.eff, check, atts[0])
	if err != nil || !mended {
		t.Fatalf("mended %v (%v)", mended, err)
	}
	if got := p.task("beakers").DependsOn; !slices.Contains(got, "T2") {
		t.Errorf("T2 is still at work on the test file, and the check waits for %q", got)
	}
}

func TestAskPlannerHoldsTheGroupWithoutAPlanner(t *testing.T) {
	p := newPair(t)
	c := p.at("beakers")
	p.must(p.st.FinishAttempt(bg, c.att.ID, model.OutcomeFailed, "f", ""))
	p.must(p.eng.askPlanner(bg, c.proj, c.eff, c.task))
	if got := p.task("beakers").WaitingReason; !strings.Contains(got, "no planner to ask") {
		t.Errorf("the group says %q", got)
	}
}

func TestPassOnGivesARequestToTheFilesTask(t *testing.T) {
	p := newPair(t)
	c := p.at("T1")
	p.must(p.eng.passOn(bg, c, []schema.NeededFile{{Path: "commerce_test.go", Reason: "it lacks a case"}, {Path: "extra_test.go", Reason: "mine"}}))
	if got := p.task("T2").Prompt; !strings.Contains(got, "Task T1 needs this in `commerce_test.go`: it lacks a case") {
		t.Errorf("T2 reads %q", got)
	}
	if got := p.task("T1").FilesTouched; !slices.Contains(got, "extra_test.go") {
		t.Errorf("T1 may write %q", got)
	}
	tasks, err := p.st.ListTasks(bg, p.effort)
	p.must(err)
	status, err := p.eng.TaskStatuses(bg, p.slug, p.effort)
	p.must(err)
	p.at("T2")
	p.must(p.eng.passOnFile(bg, c, schema.NeededFile{Path: "commerce_test.go", Reason: "one more"}, tasks, status))
	if got := p.task("T1-F1"); !slices.Equal(got.DependsOn, []string{"T2"}) || !slices.Equal(got.FilesTouched, []string{"commerce_test.go"}) {
		t.Errorf("T2 has begun, so the request is a task of its own after it: %+v", got)
	}
}

func TestOnBuildBranchIsAskedOnlyForWorkWithoutAChange(t *testing.T) {
	p := newPair(t)
	c := p.at("T1")
	if got := p.eng.onBuildBranch(bg, c); got != nil {
		t.Errorf("nothing was declared: %q", got)
	}
	parsed, err := json.Marshal(schema.WorkerOut{Summary: "s", FilesChanged: []string{}, Learnings: []string{}, NoChangesReason: "it is there"})
	p.must(err)
	c.stages = []model.Stage{{Role: "worker", Outcome: OutcomePass, Parsed: parsed}}
	if got := p.eng.onBuildBranch(bg, c); !slices.Contains(got, "commerce.go") {
		t.Errorf("got %q", got)
	}
}

func TestUselessChecks(t *testing.T) {
	p := newPair(t)
	p.must(p.eng.saveBaseline(bg, p.effort, verify.Baseline{Commit: "c1", Failures: []verify.Failure{{Sig: "s", Vague: "make build"}}}))
	if got := p.eng.uselessChecks(bg, p.effort); !slices.Equal(got, []string{"make build"}) {
		t.Errorf("got %q", got)
	}
}
