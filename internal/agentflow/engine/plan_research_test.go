package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// question is a research task that nothing is wrong with.
func question() schema.PlanTask {
	return schema.PlanTask{ID: "Q1", Title: "How are prices worked out?", Prompt: "p", Kind: model.KindResearch,
		FilesTouched: []string{"notes/prices.md"}, Read: []string{"/data/game"}}
}

func TestResearchProblems(t *testing.T) {
	setup := model.ResearchSetup{Read: []string{"/data"}, Barred: []string{"/data/secret"}}
	good := question()
	twoFiles, code, grouped, renames := question(), question(), question(), question()
	twoFiles.FilesTouched = []string{"a.md", "b.md"}
	code.FilesTouched = []string{"prices.go"}
	grouped.Cluster = "prices"
	renames.Rename = &schema.PlanRename{From: "a", To: "b"}
	outside, barred, part, unknown := question(), question(), question(), question()
	outside.Read = []string{"/etc"}
	barred.Read = []string{"/data/secret/keys"}
	part.Read = []string{"game"}
	unknown.Kind = "study"
	writer := schema.PlanTask{ID: "T1", Prompt: "p", FilesTouched: []string{"a.go"}, Read: []string{"/data/game"}}
	for name, c := range map[string]struct {
		task schema.PlanTask
		want string
	}{
		"a good question":            {good, ""},
		"a writer that reads":        {writer, ""},
		"two notes":                  {twoFiles, "one note"},
		"a note that is code":        {code, "one note"},
		"a question in a group":      {grouped, "group"},
		"a question that renames":    {renames, "rename"},
		"a folder that is not open":  {outside, "/etc"},
		"a folder nobody may read":   {barred, "/data/secret/keys"},
		"a folder without full path": {part, "full path"},
		"a kind AF does not know":    {unknown, "study"},
	} {
		got := strings.Join(researchProblems(setup, schema.PlanOut{Tasks: []schema.PlanTask{c.task}}), "|")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// No test can show that a question was answered, so the final check reads the note.
func TestARequirementAnsweredByResearchHasNoTest(t *testing.T) {
	plan := schema.PlanOut{Tasks: []schema.PlanTask{question()},
		Tests: []schema.PlanTest{{Requirement: "R1", Task: "Q1", File: "notes/prices.md", Name: "TestPrices", Shows: "x"}}}
	setup := model.ResearchSetup{Read: []string{"/data"}}
	if got := strings.Join(researchProblems(setup, plan), "|"); !strings.Contains(got, "cannot_test") {
		t.Errorf("a test for a question: %q", got)
	}
	plan.Tests[0] = schema.PlanTest{Requirement: "R1", Task: "Q1", CannotTest: "a note answers it"}
	if got := researchProblems(setup, plan); len(got) != 0 {
		t.Errorf("a question without a test: %q", got)
	}
}

func TestAResearchTaskReachesTheQueueAsOne(t *testing.T) {
	plan := schema.PlanOut{Tasks: []schema.PlanTask{question()}, Tests: []schema.PlanTest{{Requirement: "R1", Task: "Q1", CannotTest: "a note answers it"}}}
	defs := tasksOfPlan(model.FRD{Requirements: []model.FRDRequirement{{ID: "R1", Description: "Find out how prices work."}}}, plan)
	if len(defs) != 1 || !defs[0].IsResearch() || len(defs[0].Read) != 1 {
		t.Errorf("queue = %+v", defs)
	}
}

// Only a project that lets its tasks research something hears about research.
func TestThePlannerIsToldAboutResearch(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	folder := t.TempDir()
	for _, on := range []bool{false, true} {
		p, err := f.st.GetProject(context.Background(), f.slug)
		if err != nil {
			t.Fatal(err)
		}
		if on {
			p.Research = model.ResearchSetup{Read: []string{folder}, Tools: []model.ResearchTool{{Name: "ghidra", Use: "Run show.sh."}}}
		}
		if err := f.st.UpdateProject(context.Background(), "t", p); err != nil {
			t.Fatal(err)
		}
		for _, role := range []string{rolePlanner, rolePlanReviewer} {
			text, err := f.eng.EffortPrompt(context.Background(), model.Stage{Effort: f.effort, Role: role}, false)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(text, "{{RESEARCH}}") || strings.Contains(text, "`kind`") != on {
				t.Errorf("research %v: the %s's prompt speaks of it: %v", on, role, strings.Contains(text, "`kind`"))
			}
			if on && role == rolePlanner && (!strings.Contains(text, folder) || !strings.Contains(text, "ghidra")) {
				t.Errorf("the planner does not learn what research may use")
			}
		}
	}
}
