package engine

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// groupPlan is a plan with one group: a setup task and two files.
func groupPlan() schema.PlanOut {
	return schema.PlanOut{Approach: "One group.", Tasks: []schema.PlanTask{
		{ID: "T1", Title: "Set up loans", Prompt: "Names: Loan, Due.", Cluster: "loans", Setup: true, FilesTouched: []string{"loans.go", "due.go", "loans_test.go"}},
		{ID: "T2", Title: "Loans", Prompt: "Write Loan.", Cluster: "loans", FilesTouched: []string{"loans.go"}},
		{ID: "T3", Title: "Due dates", Prompt: "Write Due.", Cluster: "loans", FilesTouched: []string{"due.go"}},
	}, Tests: []schema.PlanTest{
		{Requirement: "3.1", Task: "T3", File: "loans_test.go", Name: "TestLoanLength", Shows: "it is due after 7 days"},
		{Requirement: "6.1", Task: "T2", File: "loans_test.go", Name: "TestOverdue", Shows: "it is overdue after that"},
	}}
}

func groupFRD() model.FRD {
	return model.FRD{Requirements: []model.FRDRequirement{{ID: "3.1", Description: "A loan lasts 7 days."}, {ID: "6.1", Description: "Then it is overdue."}}}
}

func defOf(t *testing.T, defs []model.TaskDef, key string) model.TaskDef {
	t.Helper()
	for _, d := range defs {
		if d.Key == key {
			return d
		}
	}
	t.Fatalf("no task %s", key)
	return model.TaskDef{}
}

func TestAGroupPlanStandsUpToTheChecks(t *testing.T) {
	plan := groupPlan()
	if got := clusterProblems(plan, 8); len(got) != 0 {
		t.Errorf("group problems: %q", got)
	}
	plan = tidyClusters(plan)
	if got := append(fileProblems(t.TempDir(), plan), tooWide(t.TempDir(), plan, 8)...); len(got) != 0 {
		t.Errorf("file problems: %q", got)
	}
	if got := testProblems(groupFRD(), plan); len(got) != 0 {
		t.Errorf("test problems: %q", got)
	}
}

// The setup task is told which tests to write; the files carry the requirements they deliver.
func TestTheSetupTaskIsGivenTheTestsOfItsGroup(t *testing.T) {
	defs := tasksOfPlan(groupFRD(), groupPlan())
	setup := defOf(t, defs, "T1")
	if want := []string{"3.1: write the test TestLoanLength in loans_test.go. It shows this: it is due after 7 days",
		"6.1: write the test TestOverdue in loans_test.go. It shows this: it is overdue after that"}; !reflect.DeepEqual(setup.Acceptance, want) {
		t.Errorf("setup acceptance = %q", setup.Acceptance)
	}
	if d := defOf(t, defs, "T3"); d.Part != model.PartFile || !reflect.DeepEqual(d.DependsOn, []string{"T1"}) || !strings.Contains(d.Acceptance[0], "TestLoanLength") {
		t.Errorf("file task = %+v", d)
	}
	closing := defOf(t, defs, "loans")
	if len(closing.Acceptance) != 2 || !closing.ClosesCluster() {
		t.Errorf("closing task = %+v", closing)
	}
}

// Code puts small slips right instead of spending a planning round on them.
func TestSlipsInAGroupArePutRight(t *testing.T) {
	plan := groupPlan()
	plan.Tasks[0].FilesTouched = []string{"loans.go"}
	plan.Tasks[0].DependsOn = []string{"T2"}
	plan.Tasks[1].FilesTouched = []string{"loans.go", "loans_test.go"}
	defs := tasksOfPlan(groupFRD(), plan)
	if got, want := defOf(t, defs, "T1").FilesTouched, []string{"loans.go", "loans_test.go", "due.go"}; !reflect.DeepEqual(got, want) {
		t.Errorf("setup files = %v, want %v", got, want)
	}
	if got := defOf(t, defs, "T2").FilesTouched; !reflect.DeepEqual(got, []string{"loans.go"}) {
		t.Errorf("a file task keeps the test: %v", got)
	}
	if err := model.ValidateTasks(defs); err != nil {
		t.Error(err)
	}
	if plan.Tasks[1].FilesTouched[1] != "loans_test.go" {
		t.Error("the planner's own plan was changed")
	}
}

func TestGroupsThatCannotWorkGoBackToThePlanner(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*schema.PlanOut)
		limit  int
		want   string
	}{
		"no setup":       {func(p *schema.PlanOut) { p.Tasks[0].Setup = false }, 8, "needs one task with \"setup\": true"},
		"two setups":     {func(p *schema.PlanOut) { p.Tasks[1].Setup = true }, 8, "has 2 tasks with \"setup\": true"},
		"setup only":     {func(p *schema.PlanOut) { p.Tasks = p.Tasks[:1] }, 8, "has no task that writes a file"},
		"no group":       {func(p *schema.PlanOut) { p.Tasks[0].Cluster = "" }, 8, "Task T1 has \"setup\": true but no `cluster`"},
		"a bad name":     {func(p *schema.PlanOut) { renameGroup(p, "The Loans!") }, 8, "small letters, digits and dashes"},
		"a task's name":  {func(p *schema.PlanOut) { renameGroup(p, "t2"); p.Tasks[1].ID = "t2" }, 8, "is also the id of a task"},
		"no test":        {func(p *schema.PlanOut) { p.Tasks[0].FilesTouched = []string{"loans.go"} }, 8, "names no test file"},
		"too many files": {func(*schema.PlanOut) {}, 1, "has 2 files to write, and 1 is the most"},
		"switched off":   {func(*schema.PlanOut) {}, 0, "Leave out `cluster` and `setup`"},
	} {
		plan := groupPlan()
		tc.change(&plan)
		if got := strings.Join(clusterProblems(plan, tc.limit), "|"); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func renameGroup(p *schema.PlanOut, name string) {
	for i := range p.Tasks {
		p.Tasks[i].Cluster = name
	}
}

// Groups that wait for each other can never start.
func TestGroupsInACircleAreExplained(t *testing.T) {
	plan := groupPlan()
	plan.Tasks = append(plan.Tasks,
		schema.PlanTask{ID: "T4", Title: "Set up web", Prompt: "p", Cluster: "web", Setup: true, FilesTouched: []string{"web.go", "web_test.go"}, DependsOn: []string{"T1"}},
		schema.PlanTask{ID: "T5", Title: "Web", Prompt: "p", Cluster: "web", FilesTouched: []string{"web.go"}})
	plan.Tasks[1].DependsOn = []string{"T5"}
	got := strings.Join(orderProblems(groupFRD(), plan), "|")
	if !strings.Contains(got, "groups wait for each other") {
		t.Errorf("problems = %q", got)
	}
}

const groupPlanReply = `{"approach":"One group.","tasks":[` +
	`{"id":"T1","title":"Set up","prompt":"Names: Loan, Due.","cluster":"loans","setup":true,"files_touched":["loans.go","due.go","loans_test.go"]},` +
	`{"id":"T2","title":"Loans","prompt":"Write Loan.","cluster":"loans","files_touched":["loans.go"]},` +
	`{"id":"T3","title":"Due","prompt":"Write Due.","cluster":"loans","files_touched":["due.go"]}],` +
	`"tests":[{"requirement":"3.1","task":"T3","file":"loans_test.go","name":"TestLoanLength","shows":"it is due after 7 days"},` +
	`{"requirement":"6.1","task":"T2","file":"loans_test.go","name":"TestOverdue","shows":"it is overdue after 14 days"}]}`

// A plan with a group goes the whole way: past code's checks and the plan review, into the queue.
func TestAPlanWithAGroupIsBuilt(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	noSetup := strings.Replace(groupPlanReply, `"setup":true,`, ``, 1)
	f.fake.Script("planner", runner.Step{Reply: noSetup}, runner.Step{Reply: groupPlanReply})
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if calls := f.fake.CallsFor("planner"); len(calls) != 2 || !strings.Contains(calls[1].Prompt, "needs one task with \"setup\": true") {
		t.Fatalf("planner calls = %d, want a second one that names the missing setup", len(calls))
	}
	q, err := f.st.GetQueue(context.Background(), f.effort)
	if err != nil {
		t.Fatal(err)
	}
	keys := ""
	for _, d := range q.Tasks {
		keys += d.Key + "(" + d.Part + ") "
	}
	if keys != "T1(setup) T2(file) T3(file) loans(close) " {
		t.Errorf("queue = %s", keys)
	}
}

// A task with several files goes back with the way out that fits: a group, as long as groups are switched on.
func TestATaskWithManyFilesIsSentTowardsAGroup(t *testing.T) {
	plan := schema.PlanOut{Tasks: []schema.PlanTask{{ID: "T3", FilesTouched: []string{"web/index.html", "web/app.js"}}}}
	if got := strings.Join(tooWide(t.TempDir(), plan, 8), "|"); !strings.Contains(got, "`cluster`") || !strings.Contains(got, "\"setup\": true") {
		t.Errorf("with groups: %q", got)
	}
	if got := strings.Join(tooWide(t.TempDir(), plan, 0), "|"); !strings.Contains(got, "Give each file its own task") || strings.Contains(got, "cluster") {
		t.Errorf("without groups: %q", got)
	}
}
