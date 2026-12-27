package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

const (
	acceptGap = `{"verdict":"gaps","summary":"one gap","gaps":[{"requirement":"R1","evidence":"a.txt line 1","problem":"the page does the sums itself","fix":"call the API","files":["fix.txt"]}]}`
	acceptOK  = `{"verdict":"pass","summary":"all met","gaps":[]}`
)

func (c *chainRun) frd() {
	c.t.Helper()
	raw := `{"title":"T","objective":"Do.","requirements":[{"id":"R1","description":"All sums go through the API","priority":"must"}],"acceptance_criteria":[{"id":"AC1","requirements":["R1"],"criterion":"it works"}]}`
	if _, err := c.st.SaveDoc(context.Background(), "t", c.effort, model.DocFRD, []byte(raw)); err != nil {
		c.t.Fatal(err)
	}
}

// writeFix writes the file the gap names, as the follow-up task's worker does.
func writeFix(_ *testing.T, r runner.Request) error {
	return os.WriteFile(filepath.Join(r.Workdir, "fix.txt"), []byte("calls the API\n"), 0o644)
}

func (c *chainRun) acceptanceRounds(n string) {
	c.t.Helper()
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"acceptance_rounds": n}); err != nil {
		c.t.Fatal(err)
	}
}

func acceptStages(c *chainRun) int {
	n := 0
	stages, _ := c.st.ListEffortStages(context.Background(), c.effort)
	for _, st := range stages {
		if isAcceptance(st) {
			n++
		}
	}
	return n
}

// H31: a gap found in the finished work becomes a follow-up task that goes
// through the usual worker, verify and review; the effort completes when a
// second check passes.
func TestH31_AGapBecomesAFollowUpTaskAndTheEffortCompletesWhenTheCheckPasses(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.frd()
	// Reviewer calls come in order: T1's review, the first check, the
	// follow-up's review, the second check.
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: acceptGap})
	c.script(1, reviewPass, writeFix)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK})
	c.run()
	c.waitComplete()
	if n := acceptStages(c); n != 2 {
		t.Fatalf("acceptance checks = %d, want 2", n)
	}
	tasks, _ := c.st.ListTasks(context.Background(), c.effort)
	if len(tasks) != 2 || tasks[1].Key != "A1-1" || tasks[1].Phase != "acceptance" {
		t.Fatalf("tasks = %+v", tasks)
	}
	if !strings.Contains(tasks[1].Prompt, "the page does the sums itself") || !strings.Contains(tasks[1].Acceptance[0], "R1") {
		t.Fatalf("follow-up task = %+v", tasks[1])
	}
	if got := c.frdFor(tasks[1]); !strings.Contains(got, "All sums go through the API") {
		t.Fatalf("worker is not shown the requirement wording: %q", got)
	}
}

func (c *chainRun) frdFor(t model.Task) string { return c.eng.frdSection(context.Background(), t) }

// H31: a check that finds nothing completes the effort at once.
func TestH31_ACleanCheckCompletesTheEffort(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.frd()
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK})
	c.run()
	c.waitComplete()
	if n := acceptStages(c); n != 1 {
		t.Fatalf("acceptance checks = %d, want 1", n)
	}
	if tasks, _ := c.st.ListTasks(context.Background(), c.effort); len(tasks) != 1 {
		t.Fatalf("tasks = %d", len(tasks))
	}
	calls := c.fake.CallsFor("reviewer")
	last := calls[len(calls)-1]
	if filepath.Base(last.Request.Workdir) != "_integration" || !strings.Contains(last.Prompt, "All sums go through the API") {
		t.Fatalf("the check ran in %s with prompt %.200q", last.Request.Workdir, last.Prompt)
	}
}

// H31: gaps left after the last round are recorded and the effort completes;
// acceptance_rounds 0 turns the check off.
func TestH31_GapsLeftAfterTheLastRoundDoNotBlockCompletion(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.frd()
	c.acceptanceRounds("1")
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: acceptGap})
	c.script(1, reviewPass, writeFix)
	c.fake.Script("reviewer", runner.Step{Reply: acceptGap})
	c.run()
	c.waitComplete()
	evs, _ := c.eng.effortEvents(context.Background(), c.effort, eventAcceptanceLeft)
	if len(evs) != 1 {
		t.Fatalf("gaps_left events = %d", len(evs))
	}
}

func TestH31_RoundsZeroTurnsTheCheckOff(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.frd()
	c.acceptanceRounds("0")
	c.script(1, reviewPass, nil)
	c.run()
	c.waitComplete()
	if n := acceptStages(c); n != 0 {
		t.Fatalf("acceptance checks = %d, want 0", n)
	}
}

// H31: a check that cannot run never holds the effort back.
func TestH31_ACheckThatCannotRunIsSkippedAndTheEffortCompletes(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.frd()
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: reviewBad}, runner.Step{Reply: reviewBad}, runner.Step{Reply: reviewBad}, runner.Step{Reply: reviewBad})
	c.run()
	c.waitComplete()
	evs, _ := c.eng.effortEvents(context.Background(), c.effort, eventAcceptanceSkipped)
	if len(evs) != 1 {
		t.Fatalf("skipped events = %d", len(evs))
	}
}

// The owner sees that the check was left out, and starting the build again makes it after all.
func TestASkippedFinalCheckIsShownAndMadeAfterANewStart(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	c.frd()
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: reviewBad}, runner.Step{Reply: reviewBad}, runner.Step{Reply: reviewBad}, runner.Step{Reply: reviewBad})
	c.run()
	c.waitComplete()
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	warned, err := c.eng.effortEvents(ctx, c.effort, eventPlanWarn)
	if err != nil || len(warned) != 1 || !strings.Contains(warned[0].DetailJSON, "final check") {
		t.Fatalf("warnings = %+v, %v; want one that says the final check was not made", warned, err)
	}
	proj, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := c.eng.acceptance(ctx, proj, ef); err != nil || !done {
		t.Fatalf("acceptance = %v, %v; want it left alone until the build is started again", done, err)
	}
	before := acceptStages(c)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK})
	if err := c.st.RecordRunState(ctx, "owner", "run.start", c.slug, c.effort, model.RunRunning); err != nil {
		t.Fatal(err)
	}
	if done, err := c.eng.acceptance(ctx, proj, ef); err != nil || done {
		t.Fatalf("acceptance after a new start = %v, %v; want the check to run", done, err)
	}
	if n := acceptStages(c); n != before+1 {
		t.Fatalf("acceptance checks = %d, want %d", n, before+1)
	}
	waitFor(t, "the note about the missing check to go", func() bool {
		notes, err := c.eng.planWarnings(ctx, c.effort)
		return err == nil && len(notes) == 0
	})
}

// Gaps left at the round limit are taken up again when the limit is raised, and
// a later round supersedes them at the release gate.
func TestH31_RaisingTheLimitTakesLeftoverGapsUpAgain(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	c.frd()
	c.acceptanceRounds("1")
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: acceptGap})
	c.script(1, reviewPass, writeFix)
	c.fake.Script("reviewer", runner.Step{Reply: acceptGap})
	c.run()
	c.waitComplete()
	if evs, _ := c.eng.effortEvents(ctx, c.effort, eventAcceptanceLeft); len(evs) != 1 {
		t.Fatalf("gaps_left events = %d, want 1", len(evs))
	}
	c.acceptanceRounds("3")
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := c.eng.acceptance(ctx, proj, ef); err != nil || done {
		t.Fatalf("acceptance after raising the limit = %v, %v; want follow-up tasks added", done, err)
	}
	if tasks, _ := c.st.ListTasks(ctx, c.effort); len(tasks) != 3 || tasks[2].Key != "A2-1" {
		t.Fatalf("tasks = %+v, want the second round's follow-up added", tasks)
	}
}

// A release block that waited on the acceptance check is not shown once a later round took the findings up.
func TestH31_ALaterAcceptanceRoundEndsTheReleaseBlock(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	if err := c.eng.noteEffort(ctx, SystemActor, eventReleaseBlocked, c.effort, ReleaseView{Branch: "dev", Reason: "The effort has unresolved final acceptance findings."}); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.eng.ReleaseStatus(ctx, c.effort); v == nil || v.State != "blocked" {
		t.Fatalf("release = %+v, want blocked", v)
	}
	if err := c.eng.noteEffort(ctx, SystemActor, eventAcceptanceFound, c.effort, map[string]any{"round": 3}); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.eng.ReleaseStatus(ctx, c.effort); v != nil {
		t.Fatalf("release = %+v, want none once a later round took the findings up", v)
	}
}

// FR4: acceptance and release gap repairs forbid variants in their follow-up text.
func TestFollowUpTasksForbidVariants(t *testing.T) {
	gaps := []schema.Gap{{Requirement: "R1", Evidence: "a.txt line 1", Problem: "the page does the sums itself", Fix: "call the API", Files: []string{"fix.txt"}}}
	defs := followUpTasksKeyed("A", 1, gaps)
	if len(defs) != 1 {
		t.Fatalf("defs = %d, want 1", len(defs))
	}
	for _, want := range []string{"repairs add the asked behaviour only", "remove rather than add variants", "wording gaps remove or rename", "forbids variants"} {
		if !strings.Contains(defs[0].Prompt, want) {
			t.Fatalf("follow-up prompt lacks %q:\n%s", want, defs[0].Prompt)
		}
	}
	rdefs := followUpTasksKeyed("R", 1, gaps)
	if len(rdefs) != 1 || !strings.Contains(rdefs[0].Prompt, "forbids variants") {
		t.Fatalf("release follow-up prompt missing variant ban: %+v", rdefs)
	}
}

// T3: a gap task owns the tests that already cover the files it changes; otherwise it could not finish
// without asking for them.
func TestAGapTaskOwnsTheTestsOfItsFiles(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{truceTask()})
	for _, f := range []string{"static/app.js", "static/app.test.js", "static/other.test.js", "main.go"} {
		if err := os.MkdirAll(filepath.Join(c.repo, filepath.Dir(f)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(c.repo, f), "x\n")
	}
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-q", "-m", "the finished work")
	gitT(t, c.repo, "branch", gitsvc.IntegrationBranch(effortName(c.effort), ""))
	ch := c.askerChain(t)
	defs := c.eng.gapTasks(context.Background(), ch.proj, ch.eff, "A", 1, []schema.Gap{
		{Requirement: "8.1", Problem: "p", Fix: "f", Files: []string{"static/app.js", "main.go"}},
		{Requirement: "8.2", Problem: "p", Fix: "f", Files: []string{"static/app.js", "static/app.test.js"}},
	})
	if got := strings.Join(defs[0].FilesTouched, ","); got != "static/app.js,main.go,static/app.test.js" {
		t.Errorf("the first task owns %s", got)
	}
	if got := strings.Join(defs[1].FilesTouched, ","); got != "static/app.js,static/app.test.js" {
		t.Errorf("the second task owns %s", got)
	}
}

func TestFollowUpTasksWaitOnlyForSharedFiles(t *testing.T) {
	defs := []model.TaskDef{
		{Key: "a", FilesTouched: []string{"x/one.go"}},
		{Key: "b", FilesTouched: []string{"x/two.go"}},
		{Key: "c", FilesTouched: []string{"x/one.go", "x/three.go"}},
		{Key: "d", FilesTouched: []string{"two.go"}},
		{Key: "e"},
	}
	orderBySharedFiles(defs)
	want := []string{"", "", "a", "b", "a,b,c,d"}
	for i, d := range defs {
		if got := strings.Join(d.DependsOn, ","); got != want[i] {
			t.Fatalf("%s waits for %q, want %q", d.Key, got, want[i])
		}
	}
}
