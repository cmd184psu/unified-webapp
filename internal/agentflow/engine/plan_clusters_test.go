package engine

import (
	"context"
	"slices"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// groupPlan is a plan with one group: two files that use names from each other.
func groupPlan() schema.PlanOut {
	return schema.PlanOut{Approach: "One group.", Tasks: []schema.PlanTask{
		{ID: "T1", Title: "Loans", Prompt: "Write Loan.", Cluster: "loans", Uses: []string{"T2"}, FilesTouched: []string{"loans.go", "loans_test.go"}},
		{ID: "T2", Title: "Due dates", Prompt: "Write Due.", Cluster: "loans", Uses: []string{"T1"}, FilesTouched: []string{"due.go", "due_test.go"}},
	}, Tests: []schema.PlanTest{
		{Requirement: "3.1", Task: "T2", File: "due_test.go", Name: "TestLoanLength", Shows: "it is due after 7 days"},
		{Requirement: "6.1", Task: "T1", File: "loans_test.go", Name: "TestOverdue", Shows: "it is overdue after that"},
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
	got := slices.Concat(groupProblems(plan, 8), waitProblems(plan), model.FilesWithTwoTasks(plainTasks(groupFRD(), plan)),
		fileProblems(t.TempDir(), plan), tooWide(t.TempDir(), plan), testProblems(groupFRD(), plan))
	if len(got) != 0 {
		t.Errorf("problems: %q", got)
	}
}

// C6, C7, C9: both files start at once, and the group's check answers for the tests of both.
func TestThePlanBecomesWritersAndOneCheck(t *testing.T) {
	defs := tasksOfPlan(groupFRD(), groupPlan())
	for _, key := range []string{"T1", "T2"} {
		if d := defOf(t, defs, key); d.Part != model.PartWrite || len(d.DependsOn) != 0 {
			t.Errorf("%s is %q and waits for %v", key, d.Part, d.DependsOn)
		}
	}
	check := defOf(t, defs, "loans")
	if len(defs) != 3 || !check.ChecksOnBranch() || len(check.Acceptance) != 2 || !slices.Equal(check.DependsOn, []string{"T1", "T2"}) {
		t.Errorf("%d tasks, check = %+v", len(defs), check)
	}
}

func TestPlansThatCannotWorkGoBackToThePlanner(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*schema.PlanOut)
		limit  int
		want   string
	}{
		"a bad name":      {func(p *schema.PlanOut) { renameGroup(p, "The Loans!") }, 8, "small letters, digits and dashes"},
		"a task's name":   {func(p *schema.PlanOut) { renameGroup(p, "t2"); p.Tasks[1].ID = "t2" }, 8, "is also the id of a task"},
		"AF's own name":   {func(p *schema.PlanOut) { renameGroup(p, "check-t1") }, 8, "which AF uses itself"},
		"too many files":  {func(*schema.PlanOut) {}, 1, "has 2 files to write, and 1 is the most"},
		"switched off":    {func(*schema.PlanOut) {}, 0, "Leave out `cluster`"},
		"an idle wait":    {func(p *schema.PlanOut) { p.Tasks[1].DependsOn = []string{"T1"} }, 8, "gives no `wait_reason`"},
		"an unknown name": {func(p *schema.PlanOut) { p.Tasks[1].Uses = []string{"T7"} }, 8, "T7 in `uses`, which is no task"},
		"a shared file":   {func(p *schema.PlanOut) { p.Tasks[1].FilesTouched = []string{"loans.go"} }, 8, "A file has one task"},
		"a shared test":   {func(p *schema.PlanOut) { p.Tasks[1].FilesTouched = []string{"due.go", "loans_test.go"} }, 8, "A file has one task"},
	} {
		plan := groupPlan()
		tc.change(&plan)
		got := strings.Join(slices.Concat(groupProblems(plan, tc.limit), waitProblems(plan), model.FilesWithTwoTasks(plainTasks(groupFRD(), plan))), "|")
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func renameGroup(p *schema.PlanOut, name string) {
	for i := range p.Tasks {
		p.Tasks[i].Cluster = name
	}
}

const groupPlanReply = `{"approach":"One group.","tasks":[` +
	`{"id":"T1","title":"Loans","prompt":"Write Loan.","cluster":"loans","uses":["T2"],"files_touched":["loans.go","loans_test.go"]},` +
	`{"id":"T2","title":"Due","prompt":"Write Due.","cluster":"loans","uses":["T1"],"files_touched":["due.go","due_test.go"]}],` +
	`"tests":[{"requirement":"3.1","task":"T2","file":"due_test.go","name":"TestLoanLength","shows":"it is due after 7 days"},` +
	`{"requirement":"6.1","task":"T1","file":"loans_test.go","name":"TestOverdue","shows":"it is overdue after 14 days"}]}`

// A plan goes the whole way: one that gives a file two tasks is refused, the next is reviewed and queued.
func TestAPlanWithAGroupIsBuilt(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	shared := strings.Replace(groupPlanReply, `["due.go","due_test.go"]`, `["due.go","due_test.go","loans.go"]`, 1)
	f.fake.Script("planner", runner.Step{Reply: shared}, runner.Step{Reply: groupPlanReply})
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply})
	f.plan()
	waitFor(t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if calls := f.fake.CallsFor("planner"); len(calls) != 2 || !strings.Contains(calls[1].Prompt, "both name the file loans.go") {
		t.Fatalf("planner calls = %d, want a second one that names the shared file", len(calls))
	}
	q, err := f.st.GetQueue(context.Background(), f.effort)
	if err != nil {
		t.Fatal(err)
	}
	keys := ""
	for _, d := range q.Tasks {
		keys += d.Key + "(" + d.Part + ") "
	}
	if keys != "T1(write) T2(write) loans(check) " {
		t.Errorf("queue = %s", keys)
	}
}

func TestATaskWithManyFilesIsSentBack(t *testing.T) {
	plan := schema.PlanOut{Tasks: []schema.PlanTask{{ID: "T3", FilesTouched: []string{"web/index.html", "web/app.js"}}}}
	if got := strings.Join(tooWide(t.TempDir(), plan), "|"); !strings.Contains(got, "Give each file its own task") {
		t.Errorf("told %q", got)
	}
}
