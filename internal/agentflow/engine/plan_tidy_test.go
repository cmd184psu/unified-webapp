package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// wideLoanPlan is the plan with a task that writes two files.
var wideLoanPlan = strings.Replace(loanPlan, `"loans_test.go"]`, `"loans_test.go","store.go"]`, 1)

// A planner that cannot give each file its own task does not stop the build: after the last round such a plan is
// reviewed and built like any other.
func TestATaskWithTwoFilesDoesNotStopTheBuild(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	if err := f.st.UpdateSettings(context.Background(), "t", map[string]string{"plan_max_rounds": "2"}); err != nil {
		t.Fatal(err)
	}
	f.fake.Script("planner", runner.Step{Reply: wideLoanPlan}, runner.Step{Reply: wideLoanPlan})
	f.fake.Script("plan_reviewer", runner.Step{Reply: `{"summary":"fine","issues":[],"questions":[]}`})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	planners := f.fake.CallsFor("planner")
	if len(planners) != 2 || !strings.Contains(planners[1].Prompt, "Task T1 writes 2 files (loans.go, store.go)") {
		t.Fatalf("%d planners ran, want a second one that is told of the two files", len(planners))
	}
	if n := len(f.fake.CallsFor("plan_reviewer")); n != 1 {
		t.Errorf("%d plan reviews, want 1", n)
	}
}

// A test's file that the planner forgot to list belongs to the task that delivers the requirement, or to the setup of
// its group. Nothing else is added.
func TestAForgottenTestFileIsAddedToItsTask(t *testing.T) {
	task := func(id, cluster string, setup bool, files ...string) schema.PlanTask {
		return schema.PlanTask{ID: id, Cluster: cluster, Setup: setup, FilesTouched: files}
	}
	plan := schema.PlanOut{Tasks: []schema.PlanTask{
		task("T1", "", false, "loans.go"), task("T2", "fines", true, "fines_test.go"), task("T3", "fines", false, "fines.go"),
		{ID: "T4", Kind: model.KindResearch, FilesTouched: []string{"notes.md"}}, task("T5", "", false, "page.js"),
	}, Tests: []schema.PlanTest{
		{Requirement: "1", Task: "T1", File: "loans_test.go"}, {Requirement: "2", Task: "T1", File: "loans_test.go"},
		{Requirement: "3", Task: "T3", File: "rates_test.go"}, {Requirement: "4", Task: "T4", File: "notes_test.go"},
		{Requirement: "5", Task: "T5", File: "page.js"}, {Requirement: "6", Task: "T5", File: "page.test.js", CannotTest: "it needs a person"},
		{Requirement: "7", Task: "T9", File: "x_test.go"},
	}}
	given := planJSON(plan)
	var got []string
	for _, x := range tidyTests(plan).Tasks {
		got = append(got, x.ID+":"+strings.Join(x.FilesTouched, ","))
	}
	want := "T1:loans.go,loans_test.go T2:fines_test.go,rates_test.go T3:fines.go T4:notes.md T5:page.js"
	if s := strings.Join(got, " "); s != want {
		t.Errorf("files = %s\nwant    %s", s, want)
	}
	if planJSON(plan) != given {
		t.Error("the planner's own answer was changed")
	}
}
