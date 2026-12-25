package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const (
	loanFRD = `{"title":"Shelf","objective":"Lend tools.","requirements":[` +
		`{"id":"3.1","description":"A loan lasts **7 days**."},{"id":"6.1","description":"A loan is overdue after 14 days."}]}`
	loanPlan = `{"approach":"Two files.","tasks":[` +
		`{"id":"T1","title":"Loans","prompt":"write loans.go","files_touched":["loans.go","loans_test.go"]},` +
		`{"id":"T2","title":"Overdue","prompt":"write overdue.go","files_touched":["overdue.go","overdue_test.go"]}],` +
		`"tests":[{"requirement":"3.1","task":"T1","file":"loans_test.go","name":"TestLoanLength","shows":"it is due after 7 days"},` +
		`{"requirement":"6.1","task":"T2","file":"overdue_test.go","name":"TestOverdue","shows":"it is overdue after 14 days"}]}`
	loanQuestion = `{"questions":[{"kind":"conflict","problem":"A loan ends after 7 days but is overdue after 14.",` +
		`"lines":[{"requirement":"3.1","text":"7 days"},{"requirement":"6.1","text":"14 days"}],` +
		`"changes":[{"requirement":"6.1","text":"A loan is overdue once it is past its due date."}]}]}`
)

// P1, F9: a plan that passes its one review becomes the queue, is approved and starts, with no further
// call. Code writes the requirement and its test into the task.
func TestPlanThatPassesReviewStartsAtOnce(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })

	q, err := f.st.GetQueue(context.Background(), f.effort)
	if err != nil || q.Status != model.QueueApproved || len(q.Tasks) != 1 {
		t.Fatalf("queue = %+v (%v), want one approved task", q, err)
	}
	if got := strings.Join(q.Tasks[0].Acceptance, "|"); got != "R1: a.txt exists (no test can show this: it is plain text)" {
		t.Errorf("acceptance = %q", got)
	}
	if a, err := f.st.ApprovedRevision(context.Background(), f.effort, model.DocPlan); err != nil || a.Revision != 1 {
		t.Errorf("approved plan = %+v (%v), want revision 1", a, err)
	}
	if p, r := f.effortStages("planner"), f.effortStages("plan_reviewer"); len(p) != 1 || len(r) != 1 || p[0].Model == r[0].Model {
		t.Errorf("stages = %+v and %+v, want one of each on different models", p, r)
	}
}

// F12: a plan that leaves a requirement without a test goes back with that said, and no review is spent on it.
func TestPlanWithoutATestForARequirementGoesBack(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	noTest := strings.Replace(loanPlan, `"requirement":"6.1"`, `"requirement":"3.1"`, 1)
	f.fake.Script("planner", runner.Step{Reply: noTest}, runner.Step{Reply: loanPlan})
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	calls := f.fake.CallsFor("planner")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "Requirement 6.1 has no entry in `tests`") || !strings.Contains(calls[1].Prompt, "write loans.go") {
		t.Fatalf("planner calls = %d, want a second one with its plan and the fault", len(calls))
	}
	if n := len(f.fake.CallsFor("plan_reviewer")); n != 1 {
		t.Errorf("plan reviews = %d, want 1", n)
	}
}

// F10: what the plan reviewer proves with the words of a requirement goes back to the planner.
func TestProvenIssueGoesBackToThePlanner(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	issue := `{"summary":"","issues":[{"requirement":"3.1","quote":"a loan lasts 7 days","problem":"T1 lends for a month.","fix":"Lend for 7 days."}],"questions":[]}`
	f.fake.Script("planner", runner.Step{Reply: loanPlan}, runner.Step{Reply: loanPlan})
	f.fake.Script("plan_reviewer", runner.Step{Reply: issue}, runner.Step{Reply: approveReply})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	calls := f.fake.CallsFor("planner")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "T1 lends for a month. Lend for 7 days.") {
		t.Fatalf("planner calls = %d, want a second one with the issue", len(calls))
	}
	if v := f.view(); v.Rounds != 2 || v.Reviews[0].Verdict != planRevise || v.Reviews[1].Verdict != planApproved {
		t.Errorf("view = %+v", v)
	}
}

// F10: an issue whose words are not in the requirement proves nothing. The reviewer is asked once more,
// and then the plan is built.
func TestUnprovenIssueDoesNotHoldThePlan(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	made := `{"summary":"","issues":[{"requirement":"3.1","quote":"a loan lasts 30 days","problem":"p","fix":"f"}],"questions":[]}`
	f.fake.Script("planner", runner.Step{Reply: loanPlan})
	f.fake.Script("plan_reviewer", runner.Step{Reply: made}, runner.Step{Reply: made})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if p, r := len(f.fake.CallsFor("planner")), len(f.fake.CallsFor("plan_reviewer")); p != 1 || r != 2 {
		t.Errorf("planner %d and plan reviewer %d calls, want 1 and 2", p, r)
	}
	if v := f.view(); len(v.Reviews) != 2 || len(v.Reviews[0].Unproven) != 1 {
		t.Errorf("reviews = %+v, want the dropped issue kept to see", v.Reviews)
	}
}

// After the last round the plan is built with the open issues shown, not held for the owner.
func TestPlanIsBuiltAfterTheLastRound(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	if err := f.st.UpdateSettings(context.Background(), "t", map[string]string{"plan_max_rounds": "2"}); err != nil {
		t.Fatal(err)
	}
	issue := `{"summary":"","issues":[{"requirement":"3.1","quote":"7 days","problem":"T1 lends for a month.","fix":"Lend for 7 days."}],"questions":[]}`
	f.fake.Script("planner", runner.Step{Reply: loanPlan}, runner.Step{Reply: loanPlan})
	f.fake.Script("plan_reviewer", runner.Step{Reply: issue}, runner.Step{Reply: issue})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if v := f.view(); v.Rounds != 2 || len(v.Warnings) != 1 || !strings.Contains(v.Warnings[0], "requirement 3.1, T1 lends for a month.") {
		t.Errorf("rounds %d, warnings %v", v.Rounds, v.Warnings)
	}
	tasks, err := f.st.ListTasks(context.Background(), f.effort)
	if err != nil || len(tasks) == 0 || !strings.Contains(tasks[0].Prompt, "T1 lends for a month. Lend for 7 days.") {
		t.Errorf("the worker is not told what is still open: %v, %+v", err, tasks)
	}
}

// An issue that is still open goes to the tasks that deliver its requirement and to those whose files it names.
// One that fits no task goes to all of them.
func TestWhoIsToldWhatIsStillOpen(t *testing.T) {
	tests := []schema.PlanTest{{Requirement: "3.1", Task: "T1"}, {Requirement: "4.1", Task: "T2"}}
	for _, c := range []struct {
		issue schema.PlanIssue
		told  string
	}{
		{schema.PlanIssue{Requirement: "3.1", Problem: "It lends for a month."}, "T1"},
		{schema.PlanIssue{Requirement: "3.1", Problem: "No row for the new file.", Fix: "Add rows for fines.go and page.js."}, "T1 T2 T3"},
		{schema.PlanIssue{Requirement: "9.9", Problem: "The license header is missing."}, "T1 T2 T3"},
	} {
		defs := []model.TaskDef{{Key: "T1", FilesTouched: []string{"loans.go"}}, {Key: "T2", FilesTouched: []string{"fines.go"}}, {Key: "T3", FilesTouched: []string{"page.js"}}}
		tellOpenIssues(defs, tests, []schema.PlanIssue{c.issue})
		var told []string
		for _, d := range defs {
			if strings.Contains(d.Prompt, c.issue.Problem) {
				told = append(told, d.Key)
			}
		}
		if got := strings.Join(told, " "); got != c.told {
			t.Errorf("%q: told %s, want %s", c.issue.Problem, got, c.told)
		}
	}
}

// A plan that code keeps finding faults in stops planning, with the faults named, and planning can be
// started again.
func TestPlanWithFaultsAtTheEndStops(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	ctx := context.Background()
	if err := f.st.UpdateSettings(ctx, "t", map[string]string{"plan_max_rounds": "1"}); err != nil {
		t.Fatal(err)
	}
	f.fake.Script("planner", runner.Step{Reply: strings.Replace(loanPlan, `"loans.go"`, `"../loans.go"`, 1)}, runner.Step{Reply: loanPlan})
	f.plan()
	f.waitStatus(model.EffortDraft)
	if v := f.view(); !strings.Contains(v.Waiting, `Task T1 lists "../loans.go", which is not a path inside the project.`) {
		t.Fatalf("waiting = %q", v.Waiting)
	}
	if err := f.eng.GeneratePlan(ctx, "alice", f.effort); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
}

// F3, F4, F7: the planner's question waits for the owner. Accepting the wording changes the requirement,
// and planning starts again from the new text with the point listed as settled.
func TestAcceptedWordingChangesTheRequirement(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	f.fake.Script("planner", runner.Step{Reply: loanQuestion}, runner.Step{Reply: loanPlan})
	f.plan()
	q := f.openQuestions(1)[0]
	if len(q.Lines) != 2 || q.Lines[0].Text != "A loan lasts **7 days**." {
		t.Errorf("lines = %+v, want the full text from the requirements", q.Lines)
	}
	if v := f.view(); v.Waiting != "1 question about the requirements waits for you" {
		t.Errorf("waiting = %q", v.Waiting)
	}
	items, err := f.eng.Attention(context.Background())
	if err != nil || len(items) != 1 || items[0].Kind != "questions" {
		t.Errorf("attention = %+v (%v), want the question", items, err)
	}
	f.answer(q, QuestionAnswer{Accept: true})
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if got := f.line("6.1"); got != "A loan is overdue once it is past its due date." {
		t.Errorf("6.1 = %q", got)
	}
	second := f.fake.CallsFor("planner")[1].Prompt
	if !strings.Contains(second, "6.1 A loan is overdue once it is past its due date.") || !strings.Contains(second, "Points the owner has settled") {
		t.Error("the second planner did not get the settled requirements")
	}
	if err := f.eng.AnswerQuestion(context.Background(), "alice", f.effort, q.ID, QuestionAnswer{Accept: true}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("answering twice = %v, want a conflict", err)
	}
}

// F4: the owner's own words become new wording that the owner sees before it counts.
func TestOwnersWordsBecomeWordingToAccept(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	f.fake.Script("planner", runner.Step{Reply: loanQuestion},
		runner.Step{Reply: `{"changes":[{"requirement":"3.1","text":"A loan lasts 14 days."}]}`}, runner.Step{Reply: loanPlan})
	f.plan()
	f.answer(f.openQuestions(1)[0], QuestionAnswer{Text: "make both two weeks"})
	var q model.FRDQuestion
	waitFor(t, "new wording", func() bool {
		q = f.view().Questions[0]
		return q.State == store.QuestionOpen && len(q.Changes) == 1 && q.Changes[0].Requirement == "3.1"
	})
	if p := f.fake.CallsFor("planner")[1].Prompt; !strings.Contains(p, "make both two weeks") || !strings.Contains(p, "A loan ends after 7 days but") {
		t.Errorf("the rewording prompt lacks the answer or the point:\n%s", p)
	}
	if f.line("3.1") != "A loan lasts **7 days**." {
		t.Error("the requirement changed without the owner's yes")
	}
	f.answer(q, QuestionAnswer{Accept: true})
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if got := f.line("3.1"); got != "A loan lasts 14 days." {
		t.Errorf("3.1 = %q", got)
	}
}

// Lines the owner keeps are not asked about again: the same question from the plan reviewer is dropped,
// while both read the requirements and when it reviews the plan.
func TestKeptLinesAreNotAskedAboutAgain(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	again := strings.Replace(loanQuestion, `{"questions"`, `{"summary":"","issues":[],"questions"`, 1)
	f.fake.Script("planner", runner.Step{Reply: loanQuestion}, runner.Step{Reply: loanPlan})
	f.fake.Script("plan_reviewer", runner.Step{Reply: again}, runner.Step{Reply: again})
	f.plan()
	f.answer(f.openQuestions(1)[0], QuestionAnswer{Keep: true, Text: "a week of grace"})
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if p := f.fake.CallsFor("planner")[1].Prompt; !strings.Contains(p, "wants the lines as they are. a week of grace") {
		t.Error("the planner was not told what the owner decided")
	}
	if n := len(f.view().Questions); n != 1 {
		t.Errorf("questions = %d, want only the first", n)
	}
}

// F6: what the plan reviewer finds in the requirements goes to the owner too, before anything is built.
func TestPlanReviewersQuestionGoesToTheOwner(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	asks := strings.Replace(loanQuestion, `{"questions"`, `{"summary":"","issues":[],"questions"`, 1)
	f.fake.Script("planner", runner.Step{Reply: loanPlan}, runner.Step{Reply: loanPlan})
	f.fake.Script("plan_reviewer", runner.Step{Reply: asks}, runner.Step{Reply: approveReply})
	f.plan()
	q := f.openQuestions(1)[0]
	if f.eng.Runs().State(f.slug) == model.RunRunning || !strings.HasPrefix(q.Source, "plan_reviewer:") {
		t.Fatalf("question = %+v, want the plan reviewer's, with nothing started", q)
	}
	f.answer(q, QuestionAnswer{Accept: true})
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if p := f.fake.CallsFor("planner")[1].Prompt; !strings.Contains(p, "before the requirements changed") {
		t.Error("the planner did not get its earlier plan to start from")
	}
}

// While its questions wait for the owner, planning is not stuck: only the questions are named.
func TestWaitingForAnswersIsNotAStall(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	f.fake.Script(rolePlanner, runner.Step{Reply: loanQuestion})
	f.fake.Script(rolePlanReviewer, runner.Step{Reply: approveReply})
	f.plan()
	f.openQuestions(1)
	f.eng.deps.Clock = anHourAhead
	needs, err := f.eng.OwnerNeeds(context.Background())
	if err != nil || len(needs) != 1 || needs[0].Kind != NeedAnswers {
		t.Errorf("needs = %+v, %v; want the questions and nothing else", needs, err)
	}
}

// Two answers that change the same line are brought together instead of one overwriting the other.
func TestTwoAnswersOnOneLineAreBroughtTogether(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	two := `{"questions":[` +
		`{"kind":"unclear","problem":"p1","lines":[{"requirement":"3.1","text":"x"}],"changes":[{"requirement":"3.1","text":"A loan lasts 7 days, Sundays included."}]},` +
		`{"kind":"missing","problem":"p2","lines":[{"requirement":"3.1","text":"x"}],"changes":[{"requirement":"3.1","text":"A loan lasts 7 days and can be extended once."}]}]}`
	f.fake.Script("planner", runner.Step{Reply: two},
		runner.Step{Reply: `{"changes":[{"requirement":"3.1","text":"A loan lasts 7 days, Sundays included, and can be extended once."}]}`},
		runner.Step{Reply: loanPlan})
	f.plan()
	qs := f.openQuestions(2)
	f.answer(qs[0], QuestionAnswer{Accept: true})
	f.answer(qs[1], QuestionAnswer{Accept: true})
	var q model.FRDQuestion
	waitFor(t, "joined wording", func() bool {
		q = f.view().Questions[1]
		return q.State == store.QuestionOpen && strings.Contains(q.Changes[0].Text, "Sundays")
	})
	f.answer(q, QuestionAnswer{Accept: true})
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if got := f.line("3.1"); !strings.Contains(got, "Sundays") || !strings.Contains(got, "extended once") {
		t.Errorf("3.1 = %q, want both answers", got)
	}
}

// The second reader builds on the wording that was proposed before it, so two answers about one line go in
// without another turn of the planner, and the owner is shown the line as it reads by then.
func TestAWordingBuiltOnTheEarlierOneGoesStraightIn(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	first := `{"questions":[{"kind":"unclear","problem":"p1","lines":[{"requirement":"3.1","text":"x"}],"changes":[{"requirement":"3.1","text":"A loan lasts 7 days, Sundays included."}]}]}`
	second := `{"summary":"","issues":[],"questions":[{"kind":"missing","problem":"p2","lines":[{"requirement":"3.1","text":"x"}],"changes":[{"requirement":"3.1","text":"A loan lasts 7 days, Sundays included, and can be extended once."}]}]}`
	f.fake.Script(rolePlanner, runner.Step{Reply: first}, runner.Step{Reply: loanPlan})
	f.fake.Script(rolePlanReviewer, runner.Step{Reply: second}, runner.Step{Reply: approveReply})
	f.plan()
	qs := f.openQuestions(2)
	if p := f.fake.CallsFor(rolePlanReviewer)[0].Prompt; !strings.Contains(p, "A loan lasts 7 days, Sundays included.") {
		t.Error("the second reader was not shown the wording proposed before")
	}
	f.answer(qs[0], QuestionAnswer{Accept: true})
	left := f.openQuestions(1)[0]
	if left.Lines[0].Text != "A loan lasts 7 days, Sundays included." {
		t.Errorf("the owner is shown %q as the line, which is not what it says now", left.Lines[0].Text)
	}
	f.answer(left, QuestionAnswer{Accept: true})
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if n := len(f.fake.CallsFor(rolePlanner)); n != 2 {
		t.Errorf("planner calls = %d, want the reading and the plan", n)
	}
	if got := f.line("3.1"); !strings.Contains(got, "extended once") {
		t.Errorf("3.1 = %q", got)
	}
}

// F5: the plan reviewer comes from another family than the planner when there is one, and AF says so
// when there is not.
func TestPlanReviewerIsAnotherFamily(t *testing.T) {
	f := newPlanFix(t, false)
	f.addBackend("solo", 2, false, false, "m1")
	f.candidates("global", "", "planner", "solo/m1")
	f.candidates("global", "", "plan_reviewer", "solo/m1")
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if w := f.view().Warnings; len(w) != 1 || !strings.Contains(w[0], "plan_reviewer and planner are the same kind of model") {
		t.Errorf("warnings = %v", w)
	}
}

// A start that is refused is tried again: nothing waits for a person to press start.
func TestRefusedStartIsTriedAgain(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	ctx := context.Background()
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply, Edit: func(runner.Request) error {
		_, err := f.st.HoldService(ctx, "t", "testing", nil, false)
		return err
	}})
	f.plan()
	waitFor(t, "the review to end", func() bool { r := f.effortStages("plan_reviewer"); return len(r) == 1 && r[0].State == model.StageDone })
	if f.eng.Runs().State(f.slug) == model.RunRunning {
		t.Fatal("a run started while the service was held")
	}
	if _, err := f.st.LiftServiceHold(ctx, "t"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the run to start", func() bool { _ = f.eng.AdvancePlans(ctx); return f.eng.Runs().State(f.slug) == model.RunRunning })
}

// BK4: a planning stage queued on a backend that is then retired is moved to another backend, and one
// lost with a server restart is submitted again; neither counts against the stage's retries.
func TestC10_PlanStagesSurviveBackendRetireAndRestart(t *testing.T) {
	f := newPlanFix(t, true)
	f.addBackend("gpu1", 1, false, false, "m1")
	f.addBackend("gpu2", 1, false, false, "m2")
	f.candidates("global", "", "planner", "gpu1/m1", "gpu2/m2")
	ctx := context.Background()
	if err := f.eng.GeneratePlan(ctx, "alice", f.effort); err != nil {
		t.Fatal(err)
	}
	if st := f.effortStages("planner"); len(st) != 1 || st[0].Backend != "gpu1" {
		t.Fatalf("stages = %+v, want one planner on gpu1", st)
	}
	if _, err := f.eng.RetireBackend(ctx, "alice", "gpu1", RetireOptions{}); err != nil {
		t.Fatal(err)
	}
	st := f.effortStages("planner")
	if len(st) != 2 || st[0].Outcome != OutcomeInfraRerouted || st[1].Backend != "gpu2" || st[1].State != model.StageQueued {
		t.Fatalf("after retire: %+v", st)
	}
	f.restart()
	f.startEngine()
	st = f.effortStages("planner")
	if len(st) != 3 || st[1].Outcome != OutcomeInfraLost || st[2].Backend != "gpu2" || st[2].State != model.StageQueued {
		t.Fatalf("after restart: %+v", st)
	}
	if n := len(f.openStages()); n != 1 || f.status() != model.EffortPlanning {
		t.Fatalf("open stages = %d, status %s, want the resubmitted planner", n, f.status())
	}
}

// RP5: in deliberate mode a plan without three ways to fail goes back to the same model, and the plan
// reviewer is told to check them. A plain effort sees none of it.
func TestRP5_DeliberateModeWantsAPremortem(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	on := true
	if _, err := f.st.UpdateEffort(context.Background(), "t", f.effort, store.EffortPatch{Deliberate: &on}); err != nil {
		t.Fatal(err)
	}
	full := strings.TrimSuffix(planReply, "}") + `,"premortem":["s1","s2","s3"]}`
	f.fake.Script("planner", runner.Step{Reply: planReply}, runner.Step{Reply: full})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	calls := f.fake.CallsFor("planner")
	if len(calls) != 2 || !strings.Contains(calls[0].Prompt, "how could this plan fail?") || !strings.Contains(calls[1].Prompt, "premortem: deliberate mode needs exactly 3") {
		t.Fatalf("planner calls = %d, want the plan and one correction", len(calls))
	}
	if p := f.fake.CallsFor("plan_reviewer")[0].Prompt; !strings.Contains(p, "Also check `premortem`") {
		t.Error("the plan reviewer is not told to check it")
	}
}

func TestPlanPromptsAreComplete(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	ctx := context.Background()
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.FeedbackCmds = []string{"go test ./internal/..."}
	if err := f.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.plan()
	waitFor(t, "a plan review", func() bool { return len(f.fake.CallsFor("plan_reviewer")) == 1 })
	for _, role := range []string{"planner", "plan_reviewer"} {
		text := f.fake.CallsFor(role)[0].Prompt
		if strings.Contains(text, "{{") || strings.Contains(text, "how could this plan fail?") {
			t.Errorf("%s prompt has a placeholder left or deliberate text", role)
		}
		if !strings.Contains(text, "- `go test ./internal/...`") || !strings.Contains(text, "R1 a.txt holds a greeting") {
			t.Errorf("%s prompt lacks the check commands or the requirement", role)
		}
	}
}

// A refused key moves the planner to another model; a seat in use elsewhere is no strike and is tried again.
func TestPlannerMovesOnAfterFailuresOutsideTheWork(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.addBackend("primary", 1, false, false, "first", "second")
	f.candidates("global", "", "planner", "primary/first", "primary/second", "gpu/m1")
	if err := f.st.UpdateSettings(context.Background(), "t", map[string]string{"max_infra_retries": "2"}); err != nil {
		t.Fatal(err)
	}
	f.eng.deps.Clock = func() time.Time { return time.Now().Add(time.Hour) }
	f.fake.Script("planner", runner.Step{ErrClass: runner.ErrCredentialRejected},
		runner.Step{ErrClass: runner.ErrSeatInUse, Err: errors.New("seat is in use elsewhere")},
		runner.Step{ErrClass: runner.ErrCrash, Err: os.ErrInvalid}, runner.Step{Reply: planReply})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	st := f.effortStages("planner")
	if len(st) != 4 || st[0].Outcome != OutcomeInfraCredential || st[1].Outcome != OutcomeInfraSeatInUse || st[2].Outcome != OutcomeInfraCrash || st[3].Backend != "gpu" {
		t.Fatalf("planner stages = %+v", st)
	}
}

func TestFileProblems(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(repo+"/a.go", []byte("package a // OldName"), 0o644); err != nil {
		t.Fatal(err)
	}
	one := func(files ...string) schema.PlanOut {
		return schema.PlanOut{Tasks: []schema.PlanTask{{ID: "T1", FilesTouched: files}}}
	}
	for name, tc := range map[string]struct {
		plan schema.PlanOut
		want string
	}{
		"one file and its test":      {one("loans.go", "loans_test.go"), ""},
		"setup files come along":     {one("go.mod", "main.go", "store.go", "store_test.go"), ""},
		"two files":                  {one("loans.go", "store.go"), "writes 2 files"},
		"a path outside the project": {one("../x.go"), "not a path inside"},
		"a text beside the code":     {one("loans.go", "loans_test.go", "docs/loans.md", "README.md"), ""},
		"two texts":                  {one("docs/loans.md", "docs/fines.md"), "writes 2 files"},
	} {
		got := strings.Join(append(fileProblems(repo, tc.plan), tooWide(repo, tc.plan, 0)...), "|")
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// A rename may write every file that uses the old name, with its own tests and one more file.
func TestFilesOfARename(t *testing.T) {
	repo := t.TempDir()
	for _, f := range []string{"a.go", "b.go"} {
		if err := os.WriteFile(filepath.Join(repo, f), []byte("package a // OldName"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		files []string
		want  string
	}{
		"every file that uses the name": {[]string{"a.go", "b.go"}, ""},
		"with new tests and a file":     {[]string{"a.go", "b.go", "new_test.go", "page.js"}, ""},
		"with two more files":           {[]string{"a.go", "page.js", "store.js"}, "writes 2 files (page.js, store.js)"},
		"a name that is not there":      {[]string{"page.js"}, "none of its files uses that name"},
	} {
		plan := schema.PlanOut{Tasks: []schema.PlanTask{{ID: "T1", FilesTouched: tc.files, Rename: &schema.PlanRename{From: "OldName", To: "NewName"}}}}
		got := strings.Join(append(fileProblems(repo, plan), tooWide(repo, plan, 0)...), "|")
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// T4: tasks that write the same file are put in the planner's order; an order that is there is kept.
func TestTasksThatShareAFileAreOrdered(t *testing.T) {
	var plan schema.PlanOut
	for _, x := range []struct{ id, file, dep string }{{"T1", "q.go", ""}, {"T2", "other.go", ""}, {"T3", "q.go", ""}, {"T4", "q.go", "T3"}} {
		task := schema.PlanTask{ID: x.id, Title: x.id, Prompt: "p", FilesTouched: []string{x.file}}
		if x.dep != "" {
			task.DependsOn = []string{x.dep}
		}
		plan.Tasks = append(plan.Tasks, task)
	}
	got := ""
	for _, d := range tasksOfPlan(model.FRD{}, plan) {
		got += d.Key + ":" + strings.Join(d.DependsOn, ",") + " "
	}
	if got != "T1: T2: T3:T1 T4:T3 " {
		t.Errorf("order = %q", got)
	}
}

// A new program needs its main function first. One that has main.go already builds without that.
func TestMainFirstIsOnlyForANewProgram(t *testing.T) {
	repo := t.TempDir()
	defs := []model.TaskDef{{Key: "T1", FilesTouched: []string{"laps.go"}}, {Key: "T2", FilesTouched: []string{"main.go"}}}
	if got := firstBuildProblems(repo, defs); len(got) != 1 || !strings.Contains(got[0], "main.go comes later in T2") {
		t.Fatalf("new program: %q", got)
	}
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := firstBuildProblems(repo, defs); len(got) != 0 {
		t.Fatalf("a program that has main.go already: %q", got)
	}
}

// A test that fails until another task is done can never be merged alone, so it belongs to that task or to a group.
func TestATestThatFailsFirstHasNoTaskOfItsOwn(t *testing.T) {
	first := []string{"R2 " + model.GoRegressionMarker + " TestLoan fails today"}
	for name, tc := range map[string]struct {
		task schema.PlanTask
		bad  bool
	}{
		"only the test":            {schema.PlanTask{ID: "T1", FilesTouched: []string{"loans_test.go", "testdata/loans.json"}, Acceptance: first}, true},
		"with the correction":      {schema.PlanTask{ID: "T1", FilesTouched: []string{"loans.go", "loans_test.go"}, Acceptance: first}, false},
		"the setup of a group":     {schema.PlanTask{ID: "T1", FilesTouched: []string{"loans_test.go"}, Acceptance: first, Cluster: "loans", Setup: true}, false},
		"a test that passes today": {schema.PlanTask{ID: "T1", FilesTouched: []string{"loans_test.go"}, Acceptance: []string{"R2 is shown"}}, false},
	} {
		if got := loneTestProblems(schema.PlanOut{Tasks: []schema.PlanTask{tc.task}}); (len(got) > 0) != tc.bad {
			t.Errorf("%s: %q", name, got)
		}
	}
}
