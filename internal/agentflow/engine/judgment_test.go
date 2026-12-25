package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

const (
	reviewPhasePlayers1 = `{"verdict":"repair","summary":"no","issues":[{"description":"PhasePlayers is never enabled after the players step","severity":"major","file":"src/engine/turn.go","line":40}],"repair_prompt":"enable PhasePlayers"}`
	reviewPhasePlayers2 = `{"verdict":"repair","summary":"still no","issues":[{"description":"the players step still never enables PhasePlayers","severity":"major","file":"src/engine/turn.go","line":44}],"repair_prompt":"enable it"}`
	reviewSaveLoader    = `{"verdict":"repair","summary":"no","issues":[{"description":"the save loader drops the truce counter","severity":"major","file":"src/save/load.go","line":9}],"repair_prompt":"keep it"}`
	judgeOverrule       = `{"decision":"overrule","reason":"Another task enables it.","quotes":[{"file":"T1.txt","text":"work of T1"}],"finding":"PhasePlayers is never enabled after the players step"}`
	judgeInvented       = `{"decision":"overrule","reason":"Another task enables it.","quotes":[{"file":"T1.txt","text":"func EnablePlayers() bool"}],"finding":"PhasePlayers is never enabled after the players step"}`
	judgeRewrite        = `{"decision":"rewrite","reason":"The task never says where the players step is.","quotes":[{"file":"T1.txt","text":"work of T1"}],"prompt":"Write T1.txt. The players step is the last line; enable PhasePlayers there."}`
)

func TestSameFinding(t *testing.T) {
	a := schema.Issue{File: "src/engine/turn.go", Line: 40, Description: "PhasePlayers is never enabled after the players step"}
	b := schema.Issue{File: "src/engine/turn.go", Line: 44, Description: "the players step still never enables PhasePlayers"}
	if !sameFinding(a, b) {
		t.Fatal("the same finding in other words")
	}
	if sameFinding(a, schema.Issue{File: "src/engine/turn.go", Line: 200, Description: a.Description}) {
		t.Fatal("a line far away is another finding")
	}
	if sameFinding(a, schema.Issue{File: "src/engine/turn.go", Line: 41, Description: "the save loader drops the truce counter"}) {
		t.Fatal("other words are another finding")
	}
}

// judged is a chain with a planner to judge failing tasks and a worker that always writes its file.
func judged(t *testing.T, tries int, reviews ...string) *chainRun {
	t.Helper()
	c := newChainRun(t, nil, []model.TaskDef{{Key: "T1", Phase: "P", Title: "the players step", Prompt: "Port the players step.",
		Acceptance: []string{"PhasePlayers is on"}, FilesTouched: []string{"T1.txt"}}})
	c.addBackend("big", 2, false, false, "plan-1")
	c.candidates("global", "", "planner", "big/plan-1")
	c.setLimits(map[string]string{"review_repair_limit": "0"})
	for range tries {
		c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	}
	for _, r := range reviews {
		c.fake.Script("reviewer", runner.Step{Reply: r})
	}
	return c
}

func (c *chainRun) judgments(t *testing.T) []judgmentEvent {
	t.Helper()
	evs, err := c.eng.effortEvents(context.Background(), c.effort, eventTaskJudged)
	if err != nil {
		t.Fatal(err)
	}
	return judgmentsOf(evs, c.tasks[0].Key)
}

// waitHeld waits for the first task to be held and returns the reason on it.
func (c *chainRun) waitHeld(t *testing.T) string {
	t.Helper()
	waitFor(t, "the task to be held", func() bool {
		js := c.judgments(t)
		return len(js) > 0 && js[len(js)-1].Decision == judgeHold
	})
	tk, err := c.st.GetTask(context.Background(), c.tasks[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	return tk.WaitingReason
}

// T5: the same finding twice in other words goes to the planner, which overrules it with a line that
// exists. The task carries on, and the finding is on record for the final check.
func TestThePlannerOverrulesAFinding(t *testing.T) {
	ctx := context.Background()
	c := judged(t, 3, reviewPhasePlayers1, reviewPhasePlayers2, judgeOverrule, reviewPass)
	c.run()
	c.waitComplete()
	as := c.attempts(0)
	if len(as) != 3 || as[0].Fingerprint != as[1].Fingerprint {
		t.Fatalf("attempts = %+v, want two of the same failure and one that passed", as)
	}
	js := c.judgments(t)
	if len(js) != 1 || js[0].Decision != judgeOverruled || js[0].Model != "plan-1" || js[0].Finding == "" {
		t.Fatalf("judgments = %+v", js)
	}
	if tk, _ := c.st.GetTask(ctx, c.tasks[0].ID); !strings.Contains(tk.Prompt, "PhasePlayers is never enabled") {
		t.Fatalf("the next work reviewer is not told: %q", tk.Prompt)
	}
	call := c.fake.CallsFor("reviewer")[2]
	if call.Request.Answer != "judge" {
		t.Errorf("the judge is asked for the form %q", call.Request.Answer)
	}
	if !strings.Contains(call.Prompt, "PhasePlayers") || call.Request.Workdir != as[1].Worktree {
		t.Fatalf("the planner was called in %s with %.300q", call.Request.Workdir, call.Prompt)
	}
}

// A seat reads 40 KiB in one go. Long reports and a long change are shortened, or no seat could ever judge the task.
func TestTheTextForTheJudgmentFitsASeat(t *testing.T) {
	long := strings.Repeat("the step is wrong here and there. ", 600)
	c := judged(t, 0, strings.Replace(reviewPhasePlayers1, "enable PhasePlayers\"", "enable PhasePlayers "+long+"\"", 1),
		strings.Replace(reviewPhasePlayers2, "enable it", "enable it "+long, 1), judgeRewrite, reviewPass)
	report := strings.Replace(workerOK, "did it", "did it "+long, 1)
	for range 3 {
		c.fake.Script("worker", runner.Step{Reply: report, Edit: writeAt("T1.txt", "work of T1\n"+strings.Repeat("a line of the players step\n", 2000))})
	}
	c.run()
	c.waitComplete()
	call := c.fake.CallsFor("reviewer")[2]
	if call.Request.Answer != "judge" || len(call.Prompt) > 40<<10 {
		t.Fatalf("%s: the text is %d bytes", call.Request.Answer, len(call.Prompt))
	}
	for _, want := range []string{"Port the players step.", "### Try 2", "PhasePlayers is never enabled", "a line of the players step"} {
		if !strings.Contains(call.Prompt, want) {
			t.Errorf("the planner is not shown %q", want)
		}
	}
}

// T5: an answer that quotes a line that does not exist is sent back once with the reason, then the task is held.
func TestAnInventedQuoteIsRefused(t *testing.T) {
	c := judged(t, 2, reviewPhasePlayers1, reviewPhasePlayers2, judgeInvented, judgeInvented)
	c.run()
	if reason := c.waitHeld(t); !strings.Contains(reason, "EnablePlayers") {
		t.Fatalf("reason = %q", reason)
	}
	calls := c.fake.CallsFor("reviewer")
	if len(calls) != 4 || !strings.Contains(calls[3].Prompt, "could not be used") {
		t.Fatalf("planner calls = %d; the second must say what was wrong with the first", len(calls)-2)
	}
	if n := len(c.attempts(0)); n != 2 {
		t.Fatalf("attempts = %d: a refused answer must not run the task again", n)
	}
}

// T5: a rewrite replaces what the task says. What it must achieve stays as the plan has it.
func TestThePlannerRewritesATask(t *testing.T) {
	ctx := context.Background()
	c := judged(t, 3, reviewPhasePlayers1, reviewPhasePlayers2, judgeRewrite, reviewPass)
	before := c.tasks[0]
	c.run()
	c.waitComplete()
	tk, _ := c.st.GetTask(ctx, before.ID)
	if !strings.Contains(tk.Prompt, "The players step is the last line") || strings.Contains(tk.Prompt, before.Prompt) {
		t.Fatalf("prompt = %q", tk.Prompt)
	}
	if strings.Join(tk.Acceptance, "|") != strings.Join(before.Acceptance, "|") {
		t.Fatalf("acceptance changed to %v", tk.Acceptance)
	}
}

// T5: one turn for each failure. The same failure again after a decision holds the task (T6).
func TestTheSameFailureAfterADecisionIsHeld(t *testing.T) {
	c := judged(t, 4, reviewPhasePlayers1, reviewPhasePlayers2, judgeOverrule, reviewPhasePlayers1, reviewPhasePlayers2)
	c.run()
	if reason := c.waitHeld(t); !strings.Contains(reason, "same way") {
		t.Fatalf("reason = %q", reason)
	}
	if js := c.judgments(t); len(js) != 2 {
		t.Fatalf("judgments = %+v, want the decision and the hold", js)
	}
}

// T5: another failure gets another turn.
func TestAnotherFailureGetsAnotherTurn(t *testing.T) {
	c := judged(t, 5, reviewPhasePlayers1, reviewPhasePlayers2, judgeOverrule, reviewSaveLoader, reviewSaveLoader, judgeRewrite, reviewPass)
	c.run()
	c.waitComplete()
	if js := c.judgments(t); len(js) != 2 || js[1].Decision != judgeRewritten {
		t.Fatalf("judgments = %+v", js)
	}
}

func inT1(r runner.Request) bool { return strings.HasSuffix(r.Workdir, "T1") }
func inT2(r runner.Request) bool { return strings.HasSuffix(r.Workdir, "T2") }

// T6: a held task stops nothing else, and only then is it listed as needing attention.
func TestAHeldTaskDoesNotStopTheRest(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "one", Prompt: "Write T1.txt.", Acceptance: []string{"ok"}, FilesTouched: []string{"T1.txt"}},
		{Key: "T2", Phase: "P", Title: "two", Prompt: "Write T2.txt.", Acceptance: []string{"ok"}, DependsOn: nil, FilesTouched: []string{"T2.txt"}},
	})
	blocked := `{"summary":"cannot","files_changed":[],"learnings":[],"blocked":"the players step is in no file"}`
	c.fake.Script("worker", runner.Step{Reply: blocked, Match: inT1}, runner.Step{Reply: blocked, Match: inT1},
		runner.Step{Reply: workerOK, Edit: writeWork, Match: inT2})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	if reason := c.waitHeld(t); !strings.Contains(reason, "players step is in no file") || !strings.Contains(reason, "no planner") {
		t.Fatalf("reason = %q", reason)
	}
	waitFor(t, "the other task to finish", func() bool {
		as := c.attempts(1)
		return len(as) == 1 && as[0].Outcome == model.OutcomePassed
	})
	c.nothingWaitsForThePerson(t)
	if ok, err := c.st.UpdateEffortStatusIf(ctx, "t", c.effort, model.EffortDraft, model.EffortRunning); err != nil || !ok {
		t.Fatalf("effort to running: %v %v", ok, err)
	}
	items, err := c.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	held := 0
	for _, it := range items {
		if it.Task == "T1" && it.Kind == "task_halted" && strings.Contains(it.Message, "players step is in no file") {
			held++
		}
	}
	if held != 1 {
		t.Fatalf("attention = %+v, want the held task once with its reason", items)
	}
}

// T5: a split is held to the task's own files, and to parts that can be told apart.
func TestASplitStaysInsideTheTask(t *testing.T) {
	task := model.Task{TaskDef: model.TaskDef{Key: "T1", FilesTouched: []string{"a.go", "b.go"}}}
	part := func(files ...string) schema.SplitPart {
		return schema.SplitPart{Title: "part", Prompt: "Do it.", Acceptance: []string{"ok"}, FilesTouched: files}
	}
	good := schema.JudgeOut{Decision: judgeSplit, Tasks: []schema.SplitPart{part("a.go"), part("b.go")}}
	if err := checkSplit(task, good); err != nil {
		t.Errorf("a good split was refused: %v", err)
	}
	for name, parts := range map[string][]schema.SplitPart{
		"a file of another task": {part("a.go"), part("c.go")},
		"no file":                {part("a.go"), part()},
		"no parts":               nil,
	} {
		if err := checkSplit(task, schema.JudgeOut{Decision: judgeSplit, Tasks: parts}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// T5: the parts of a split run one after another, and the task itself finishes what is left on top of them.
func TestASplitTaskIsDoneInParts(t *testing.T) {
	ctx := context.Background()
	split := `{"decision":"split","reason":"It is two pieces of work.","quotes":[{"file":"T1.txt","text":"work of T1"}],"tasks":[
		{"title":"first","prompt":"Write the first half of T1.txt.","acceptance":["half"],"files_touched":["T1.txt"]},
		{"title":"second","prompt":"Write the second half of T1.txt.","acceptance":["whole"],"files_touched":["T1.txt"]}]}`
	c := judged(t, 2, reviewPhasePlayers1, reviewPhasePlayers2, split, reviewPass, reviewPass, reviewPass)
	c.fake.Script("worker",
		runner.Step{Reply: workerOK, Edit: writeAt("T1.txt", "first\n")},
		runner.Step{Reply: workerOK, Edit: writeAt("T1.txt", "first\nsecond\n")},
		runner.Step{Reply: workerOK, Edit: writeAt("T1.txt", "first\nsecond\nchecked\n")})
	c.run()
	c.waitComplete()
	tasks, _ := c.st.ListTasks(ctx, c.effort)
	if len(tasks) != 3 || tasks[1].Key != "T1-S1" || tasks[2].Key != "T1-S2" {
		t.Fatalf("tasks = %+v", tasks)
	}
	if strings.Join(tasks[2].DependsOn, ",") != "T1-S1" || strings.Join(tasks[0].DependsOn, ",") != "T1-S2" {
		t.Fatalf("order: second part waits on %v, the task on %v", tasks[2].DependsOn, tasks[0].DependsOn)
	}
}

// The task, the requirement and the tries are parts of one page. A quote that is on it counts under any of their names.
func TestAQuoteCountsAnywhereOnThePage(t *testing.T) {
	ev := judgeEvidence{task: "write laps.go", requirement: "R1 count the laps", attempts: "TestLaps did not fail on base"}
	for _, name := range []string{"task", "requirement", "attempts"} {
		text, err := quotedText(ev, &judgment{}, name)
		if err != nil || !strings.Contains(text, ev.task) || !strings.Contains(text, ev.requirement) || !strings.Contains(text, ev.attempts) {
			t.Errorf("%s: %q %v", name, text, err)
		}
	}
}
