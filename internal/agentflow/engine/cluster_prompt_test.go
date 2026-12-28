package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
)

// Each part of a group is told its own job, once, and a task on its own hears nothing about groups.
func TestPartsOfAGroupAreToldTheirJob(t *testing.T) {
	setup := model.Task{TaskDef: model.TaskDef{Key: "T1", Cluster: "loans", Part: model.PartSetup}}
	file := model.Task{TaskDef: model.TaskDef{Key: "T2", Cluster: "loans", Part: model.PartFile}}
	if got := section(t, setup); !strings.Contains(got, "must fail") || !strings.Contains(got, "`loans`") {
		t.Errorf("setup is told:\n%s", got)
	}
	if got := section(t, file); !strings.Contains(got, "Keep every name") || strings.Contains(got, "must fail") {
		t.Errorf("a file is told:\n%s", got)
	}
	repair := model.Task{TaskDef: model.TaskDef{Key: "T2-R1", Cluster: "loans", Part: model.PartRepair}}
	if got := section(t, repair); !strings.Contains(got, "must pass") || strings.Contains(got, "no reason to stop") {
		t.Errorf("a repair is told:\n%s", got)
	}
	if got := section(t, model.Task{}); got != "" {
		t.Errorf("a task on its own is told:\n%s", got)
	}
}

func section(t *testing.T, task model.Task) string {
	t.Helper()
	text, err := clusterSection(task)
	if err != nil || strings.Contains(text, "{{") {
		t.Fatalf("%v in %q", err, text)
	}
	return text
}

// The owner's ruling: one task for each file, no task that everybody waits for, and every name fixed by the plan.
func TestThePlannerIsToldOneTaskForEachFile(t *testing.T) {
	text, err := prompts.Load(rolePlanner)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Every file has exactly one task, in the whole plan", "All tasks start at the same time, on one branch",
		"you fix every name that one file needs from another", "Never make a task that first writes empty functions"} {
		if !strings.Contains(text, want) {
			t.Errorf("the planner is not told %q", want)
		}
	}
	for _, name := range []string{rolePlanner, prompts.GroupPlan, prompts.GroupReview, rolePlanReviewer} {
		if text, err := prompts.Load(name); err != nil || strings.Contains(text, `"setup"`) {
			t.Errorf("%s still speaks of a setup task (%v)", name, err)
		}
	}
}

// The planner hears about groups, with the owner's limit, unless they are switched off.
func TestThePlannerIsToldAboutGroups(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	for limit, want := range map[string]string{"4": "at most 4 files", "0": ""} {
		if err := f.st.UpdateSettings(context.Background(), "t", map[string]string{"group_files": limit}); err != nil {
			t.Fatal(err)
		}
		for _, role := range []string{rolePlanner, rolePlanReviewer} {
			text, err := f.eng.EffortPrompt(context.Background(), model.Stage{Effort: f.effort, Role: role}, false)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(text, "{{GROUPS}}") || strings.Contains(text, "`cluster`") != (want != "") {
				t.Errorf("limit %s: the %s's prompt speaks of groups: %v", limit, role, strings.Contains(text, "`cluster`"))
			}
			if role == rolePlanner && !strings.Contains(text, want) {
				t.Errorf("limit %s: the planner is not told %q", limit, want)
			}
		}
	}
}
