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

// Files that use each other's names belong together, and in a new program somebody has to write main.go.
func TestTheGroupRulesSayWhenAndHow(t *testing.T) {
	text, err := prompts.Load(prompts.GroupPlan)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"uses names", "go before rules 1 to 4", "`main.go`"} {
		if !strings.Contains(text, want) {
			t.Errorf("the planner is not told %q", want)
		}
	}
}

// Emptying a function that is already there breaks what works, so everybody who has a say in the names is told not to.
func TestTheGroupRulesKeepWhatIsAlreadyThere(t *testing.T) {
	for _, name := range []string{prompts.GroupPlan, prompts.GroupSetup, prompts.GroupReview} {
		text, err := prompts.Load(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, "already there keeps its body") {
			t.Errorf("%s does not say what happens to a function that is already there", name)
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
