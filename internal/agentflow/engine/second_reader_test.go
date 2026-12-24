package engine

import (
	"errors"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

const readerQuestion = `{"summary":"","issues":[],"questions":[{"kind":"missing","problem":"Nothing says who may lend a tool.","lines":[{"requirement":"3.1","text":"x"}],"changes":[{"requirement":"3.1","text":"A loan lasts 7 days. Only a librarian lends tools."}]}]}`

// F3, F5: two models read the requirements before the owner is asked anything, so the questions come in one
// sitting. Later plan reviews do not read them from the start again.
func TestTwoModelsReadTheRequirementsBeforeTheOwnerIsAsked(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	f.fake.Script(rolePlanner, runner.Step{Reply: loanQuestion}, runner.Step{Reply: loanPlan})
	f.fake.Script(rolePlanReviewer, runner.Step{Reply: readerQuestion}, runner.Step{Reply: approveReply})
	f.plan()
	qs := f.openQuestions(2)
	if !strings.HasPrefix(qs[0].Source, rolePlanner) || !strings.HasPrefix(qs[1].Source, rolePlanReviewer) {
		t.Errorf("sources = %q and %q", qs[0].Source, qs[1].Source)
	}
	reading := f.fake.CallsFor(rolePlanReviewer)[0].Prompt
	if !strings.Contains(reading, "A loan ends after 7 days but") || strings.Contains(reading, "## Plan") || strings.Contains(reading, "{{") {
		t.Errorf("the reader must be told what was asked already, and it has no plan to see:\n%s", reading)
	}
	for _, q := range qs {
		f.answer(q, QuestionAnswer{Accept: true})
	}
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	calls := f.fake.CallsFor(rolePlanReviewer)
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "were read before") {
		t.Errorf("plan reviewer calls = %d, want the reading and one plan review that knows of it", len(calls))
	}
}

// A second reading that cannot run does not keep the planner's questions from the owner.
func TestQuestionsDoNotWaitForAReaderThatFails(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	f.fake.Script(rolePlanner, runner.Step{Reply: loanQuestion})
	f.fake.Script(rolePlanReviewer, runner.Step{ErrClass: runner.ErrUsageTapped, Err: errors.New("used up")})
	f.plan()
	f.openQuestions(1)
}
