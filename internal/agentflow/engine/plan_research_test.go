package engine

import (
	"context"
	"os"
	"path/filepath"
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
	unmarked, unread := question(), writer
	unmarked.Kind = ""
	unread.Read, unread.Prompt = nil, "Take the list from /data/game/list.txt."
	for name, c := range map[string]struct {
		task schema.PlanTask
		want string
	}{
		"a question without its kind": {unmarked, "\"research\""},
		"a folder that is only named": {unread, "`read`"},
		"a good question":             {good, ""},
		"a writer that reads":         {writer, ""},
		"two notes":                   {twoFiles, "one note"},
		"a note that is code":         {code, "one note"},
		"a question in a group":       {grouped, "group"},
		"a question that renames":     {renames, "rename"},
		"a folder that is not open":   {outside, "/etc"},
		"a folder nobody may read":    {barred, "/data/secret/keys"},
		"a folder without full path":  {part, "full path"},
		"a kind AF does not know":     {unknown, "study"},
	} {
		got := strings.Join(researchProblems(setup, schema.PlanOut{Tasks: []schema.PlanTask{c.task}}), "|")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A planner once listed the first half of two file names as a folder. It was told of nothing, and the task failed
// as a crash until it gave up.
func TestAQuestionReadsOnlyWhatIsThere(t *testing.T) {
	area := t.TempDir()
	if err := os.WriteFile(filepath.Join(area, "game.gpr"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	setup := model.ResearchSetup{Read: []string{area}}
	there, gone := question(), question()
	there.Read = []string{filepath.Join(area, "game.gpr")}
	gone.Read = []string{filepath.Join(area, "game")}
	if got := readProblems(setup, there); len(got) != 0 {
		t.Errorf("a file that is there: %q", got)
	}
	if got := strings.Join(readProblems(setup, gone), "|"); !strings.Contains(got, "not there") {
		t.Errorf("a path that is not there: %q", got)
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

// The plan is written before the note is there. So whoever builds on the note, and whoever reviews that work,
// hears that the note counts where the plan says something else, also when other tasks lie between.
func TestWorkOnAnAnswerFollowsTheNote(t *testing.T) {
	ok := []string{"it is done"}
	c := newChainRun(t, nil, []model.TaskDef{
		{Key: "Q1", Phase: "P", Title: "How are prices worked out?", Prompt: "p", Acceptance: ok, FilesTouched: []string{"notes/prices.md"}, Kind: model.KindResearch},
		{Key: "T1", Phase: "P", Title: "Set up", Prompt: "p", Acceptance: ok, FilesTouched: []string{"a.txt"}, DependsOn: []string{"Q1"}},
		{Key: "T2", Phase: "P", Title: "Prices", Prompt: "p", Acceptance: ok, FilesTouched: []string{"b.txt"}, DependsOn: []string{"T1"}},
		{Key: "T3", Phase: "P", Title: "Colors", Prompt: "p", Acceptance: ok, FilesTouched: []string{"c.txt"}}})
	ctx := context.Background()
	tasks, err := c.st.ListTasks(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks[1:] {
		att, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, "", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, role := range []string{"worker", "reviewer"} {
			got, err := c.eng.buildStagePrompt(ctx, model.Stage{Attempt: att.ID, Role: role}, c.slug, true)
			if err != nil {
				t.Fatal(err)
			}
			want := task.Key == "T1" || task.Key == "T2"
			if strings.Contains(got, "## The answer this work builds on") != want {
				t.Errorf("%s of %s hears about the note: %v, want %v", role, task.Key, !want, want)
			}
			if want && !strings.Contains(got, "notes/prices.md: How are prices worked out?") {
				t.Errorf("%s of %s is not told which note", role, task.Key)
			}
		}
	}
}

// A task that the final check makes builds on the plan's answers like any other. Only the correction of a note itself
// does not wait for that note.
func TestAGapTaskBuildsOnTheNotes(t *testing.T) {
	ok := []string{"it is done"}
	c := newChainRun(t, nil, []model.TaskDef{
		{Key: "Q1", Phase: "P", Title: "How are prices worked out?", Prompt: "p", Acceptance: ok, FilesTouched: []string{"notes/prices.md"}, Kind: model.KindResearch},
		{Key: "T1", Phase: "P", Title: "Set up", Prompt: "p", Acceptance: ok, FilesTouched: []string{"a.txt"}}})
	ch := c.askerChain(t)
	defs := c.eng.gapTasks(t.Context(), ch.proj, ch.eff, "A", 1, []schema.Gap{
		{Requirement: "R1", Problem: "p", Fix: "f", Files: []string{"a.txt"}},
		{Requirement: "R2", Problem: "p", Fix: "f", Files: []string{"b.txt"}},
		{Requirement: "R3", Problem: "p", Fix: "f", Files: []string{"notes/prices.md"}},
	})
	for i, want := range []string{"Q1", "A1-1,Q1", "A1-2"} {
		if got := strings.Join(defs[i].DependsOn, ","); got != want {
			t.Errorf("%s waits for %q, want %q", defs[i].Key, got, want)
		}
	}
}
