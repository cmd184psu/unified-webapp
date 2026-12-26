package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// writeAt makes a worker edit that writes text to a path in its copy.
func writeAt(path, text string) func(runner.Request) error {
	return func(r runner.Request) error {
		full := filepath.Join(r.Workdir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		return os.WriteFile(full, []byte(text), 0o644)
	}
}

func truceTask() model.TaskDef {
	return model.TaskDef{Key: "T005", Phase: "P", Title: "port the truce", Prompt: "Port the truce into `src/rules/truce.go`.",
		Acceptance: []string{"ok"}, FilesTouched: []string{"src/rules/truce.go"}}
}

// nothingWaitsForThePerson fails when an effort's task is waiting on an answer.
func (c *chainRun) nothingWaitsForThePerson(t *testing.T) {
	t.Helper()
	for i := range c.tasks {
		for _, a := range c.attempts(i) {
			if a.Outcome == model.OutcomeBlocked {
				t.Errorf("task %s stopped for a person", c.tasks[i].Key)
			}
		}
	}
}

// T2: a file no task owns becomes a small task of its own. The task that asked waits for it, then
// carries on in the same copy, which has both its own work and the new file.
func TestAMissingFileBecomesAFollowUpTask(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, []model.TaskDef{truceTask()})
	c.fake.Script("worker",
		runner.Step{Reply: workerNeedsState, Edit: writeAt("src/rules/truce.go", "package rules\n")},
		runner.Step{Reply: workerOK, Edit: writeAt("src/game/state.go", "package game\n")},
		runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
			for _, f := range []string{"src/rules/truce.go", "src/game/state.go"} {
				if _, err := os.Stat(filepath.Join(r.Workdir, f)); err != nil {
					t.Errorf("the second try has no %s: %v", f, err)
				}
			}
			return writeAt("src/rules/truce.go", "package rules\n\nimport _ \"game\"\n")(r)
		}})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	c.run()
	c.waitComplete()
	c.nothingWaitsForThePerson(t)
	tasks, err := c.st.ListTasks(ctx, c.effort)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks = %+v (%v), want the asker and one follow-up", tasks, err)
	}
	asker, follow := tasks[0], tasks[1]
	if follow.Key != "T005-F1" || strings.Join(follow.FilesTouched, ",") != "src/game/state.go" || !strings.Contains(follow.Prompt, "TruceTurns") {
		t.Errorf("follow-up = %+v", follow.TaskDef)
	}
	// The asker's reason often describes a fault. The task must not ask for the fault: its aim is that the asker can be
	// finished, and the reason is told as how things are today.
	if len(follow.Acceptance) != 1 || !strings.Contains(follow.Acceptance[0], "T005 ("+asker.Title+") can be finished") ||
		!strings.Contains(follow.Acceptance[0], "as things are today") {
		t.Errorf("acceptance = %q", follow.Acceptance)
	}
	if strings.Join(asker.DependsOn, ",") != "T005-F1" || strings.Join(asker.FilesTouched, ",") != "src/rules/truce.go" {
		t.Errorf("asker depends on %v and owns %v", asker.DependsOn, asker.FilesTouched)
	}
	if calls := c.fake.CallsFor("worker"); len(calls) != 3 || !strings.Contains(calls[2].Prompt, "src/game/state.go") {
		t.Errorf("worker calls = %d; the second try must be told the file is there", len(calls))
	}
}

const workerNeedsItsTest = `{"summary":"ported the truce","files_changed":["src/rules/truce.go"],"learnings":[],"needs_files":[{"path":"src/rules/truce_test.go","reason":"the test still expects the old truce"}]}`

// T3: a file and its own test belong to one task. A worker that asks for the test of its file gets it and
// carries on: as a task of its own the test could never pass before the file it covers is changed.
func TestAWorkerGetsTheTestOfItsOwnFile(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{truceTask()})
	c.fake.Script("worker",
		runner.Step{Reply: workerNeedsItsTest, Edit: writeAt("src/rules/truce.go", "package rules\n")},
		runner.Step{Reply: workerOK, Edit: writeAt("src/rules/truce_test.go", "package rules\n")})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	c.waitComplete()
	c.nothingWaitsForThePerson(t)
	tasks, err := c.st.ListTasks(context.Background(), c.effort)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %+v (%v), want no task for the test alone", tasks, err)
	}
	if got := strings.Join(tasks[0].FilesTouched, ","); got != "src/rules/truce.go,src/rules/truce_test.go" {
		t.Errorf("the task owns %s", got)
	}
	if calls := c.fake.CallsFor("worker"); len(calls) != 2 || !strings.Contains(calls[1].Prompt, "truce_test.go") {
		t.Errorf("worker calls = %d; the second try must be told that the test is its own", len(calls))
	}
}

// T4: a test that another unfinished task will write is the asker's too, but only after that task.
func TestATestAnotherTaskOwnsIsWaitedFor(t *testing.T) {
	ctx := context.Background()
	owner := model.TaskDef{Key: "T006", Phase: "P", Title: "truce tests", Prompt: "Write them.", Acceptance: []string{"ok"}, FilesTouched: []string{"src/rules/truce_test.go"}}
	c := newChainRun(t, nil, []model.TaskDef{truceTask(), owner})
	if err := c.eng.waitForFile(ctx, c.askerChain(t), []schema.NeededFile{{Path: "src/rules/truce_test.go", Reason: "old test"}}); err != nil {
		t.Fatal(err)
	}
	tasks, _ := c.st.ListTasks(ctx, c.effort)
	if len(tasks) != 2 || strings.Join(tasks[0].DependsOn, ",") != "T006" || strings.Join(tasks[0].FilesTouched, ",") != "src/rules/truce.go,src/rules/truce_test.go" {
		t.Fatalf("tasks = %+v", tasks)
	}
}

// T33: an old test that expects what the task changes passes only together with the task's code, wherever it is.
func TestATestOfAnotherFolderBecomesTheAskersOwn(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, []model.TaskDef{truceTask()})
	if err := c.eng.waitForFile(ctx, c.askerChain(t), []schema.NeededFile{{Path: "src/session/techs_test.go", Reason: "it expects the old rule"}}); err != nil {
		t.Fatal(err)
	}
	tasks, _ := c.st.ListTasks(ctx, c.effort)
	if len(tasks) != 1 || len(tasks[0].DependsOn) != 0 || !strings.Contains(strings.Join(tasks[0].FilesTouched, ","), "src/session/techs_test.go") {
		t.Fatalf("tasks = %+v, want the test in the task that asked", tasks)
	}
}

// T2: when a task that has not finished owns the file, the asker waits for that one and its owner is
// told what is needed. No new task is made.
func TestAFileAnotherTaskOwnsIsWaitedFor(t *testing.T) {
	ctx := context.Background()
	owner := model.TaskDef{Key: "T006", Phase: "P", Title: "game state", Prompt: "Write `src/game/state.go`.", Acceptance: []string{"ok"}, FilesTouched: []string{"src/game/state.go"}}
	c := newChainRun(t, nil, []model.TaskDef{truceTask(), owner})
	if err := c.eng.waitForFile(ctx, c.askerChain(t), []schema.NeededFile{{Path: "src/game/state.go", Reason: "needs TruceTurns"}}); err != nil {
		t.Fatal(err)
	}
	tasks, _ := c.st.ListTasks(ctx, c.effort)
	if len(tasks) != 2 || strings.Join(tasks[0].DependsOn, ",") != "T006" || !strings.Contains(tasks[1].Prompt, "needs TruceTurns") {
		t.Fatalf("asker waits on %v, owner's prompt %q", tasks[0].DependsOn, tasks[1].Prompt)
	}
}

// T2: a task that waits on the asker cannot go first, so the file still gets a task of its own.
func TestAFileOfATaskThatWaitsOnTheAskerGetsItsOwnTask(t *testing.T) {
	ctx := context.Background()
	later := model.TaskDef{Key: "T006", Phase: "P", Title: "save truce", Prompt: "Save it.", Acceptance: []string{"ok"}, DependsOn: []string{"T005"}, FilesTouched: []string{"src/game/state.go"}}
	c := newChainRun(t, nil, []model.TaskDef{truceTask(), later})
	if err := c.eng.waitForFile(ctx, c.askerChain(t), []schema.NeededFile{{Path: "src/game/state.go", Reason: "needs TruceTurns"}}); err != nil {
		t.Fatal(err)
	}
	tasks, _ := c.st.ListTasks(ctx, c.effort)
	if len(tasks) != 3 || tasks[2].Key != "T005-F1" || strings.Join(tasks[0].DependsOn, ",") != "T005-F1" {
		t.Fatalf("tasks = %+v", tasks)
	}
}

// A task that keeps asking for files is not getting anywhere: past the limit its next request is an
// ordinary failure, which T5 deals with.
func TestATaskMayAskForFilesOnlySoOften(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, []model.TaskDef{truceTask()})
	ch := c.askerChain(t)
	for i, path := range []string{"a.go", "b.go", "c.go"} {
		if ok, err := c.eng.mayFollowUp(ctx, ch.eff, ch.task); err != nil || !ok {
			t.Fatalf("request %d refused: %v", i+1, err)
		}
		if err := c.eng.waitForFile(ctx, ch, []schema.NeededFile{{Path: path, Reason: "r"}}); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := c.eng.mayFollowUp(ctx, ch.eff, ch.task); err != nil || ok {
		t.Fatalf("a fourth request was allowed (%v)", err)
	}
}

// askerChain is the chain of the first task with an attempt open, as failAttempt sees it.
func (c *chainRun) askerChain(t *testing.T) *chain {
	t.Helper()
	ctx := context.Background()
	proj, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	eff, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	att, err := c.st.StartAttempt(ctx, c.tasks[0].ID, model.AttemptNormal, t.TempDir(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	return &chain{proj: proj, eff: eff, task: c.tasks[0], att: att}
}

// T2: a path outside the project, or one the requirements rule out, gets no task.
func TestAFileTheRequirementsForbidGetsNoTask(t *testing.T) {
	frd := model.FRD{Constraints: []string{"Tasks must not change static/style.css.", "Use the style of static/app.js."}, OutOfScope: []string{"docs/plan.md"}}
	for _, p := range []string{"static/style.css", "docs/plan.md"} {
		if forbiddenBy(frd, p) == "" {
			t.Errorf("%s was not refused", p)
		}
	}
	if why := forbiddenBy(frd, "static/app.js"); why != "" {
		t.Errorf("static/app.js was refused: %s", why)
	}
	c := newChainRun(t, nil, []model.TaskDef{truceTask()})
	for _, p := range []string{"../other/x.go", "/etc/hosts", ".git/config"} {
		if c.eng.offLimits(context.Background(), c.effort, []schema.NeededFile{{Path: p}}) == "" {
			t.Errorf("%s was not refused", p)
		}
	}
}

// A new test beside a file of the task is the task's own, whatever its name: written by another task, before the code
// it tests, it could only fail.
func TestAWorkerGetsANewTestBesideItsFile(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{truceTask()})
	asks := `{"summary":"ported the truce","files_changed":["src/rules/truce.go"],"learnings":[],"needs_files":[{"path":"src/rules/truce_order_test.go","reason":"shows the order of events"}]}`
	c.fake.Script("worker", runner.Step{Reply: asks, Edit: writeAt("src/rules/truce.go", "package rules\n")},
		runner.Step{Reply: workerOK, Edit: writeAt("src/rules/truce_order_test.go", "package rules\n")})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	c.waitComplete()
	tasks, err := c.st.ListTasks(context.Background(), c.effort)
	if err != nil || len(tasks) != 1 || strings.Join(tasks[0].FilesTouched, ",") != "src/rules/truce.go,src/rules/truce_order_test.go" {
		t.Errorf("tasks = %+v (%v), want one that owns both files", tasks, err)
	}
}

// The setup task of a cluster has written its tests, so a member brings none. A repair does: its new test shows that
// the fault is gone.
func TestOnlyARepairOfAClusterBringsItsOwnTest(t *testing.T) {
	for part, want := range map[string]bool{model.PartFile: false, model.PartRepair: true, "": true} {
		task := model.TaskDef{Part: part, FilesTouched: []string{"src/titles/biq.go"}}
		if part != "" {
			task.Cluster = "titles"
		}
		if got := besideAFileOf(task, "src/titles/flav_test.go"); got != want {
			t.Errorf("a new test of a task of the part %q belongs to it: %v, want %v", part, got, want)
		}
		if besideAFileOf(task, "src/titles/flav.go") || besideAFileOf(task, "src/other/flav_test.go") {
			t.Errorf("part %q: a file that is no test, or stands elsewhere, was taken for the task's own", part)
		}
	}
}

// The place where a new file of the task is listed changes together with that file: apart, neither passes its checks.
func TestAWorkerGetsTheListOfItsNewFile(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{truceTask()})
	asks := `{"summary":"ported the truce","files_changed":["src/rules/truce.go"],"learnings":[],"needs_files":[{"path":"FILES.md","reason":"the audit wants a row for src/rules/truce.go"}]}`
	c.fake.Script("worker", runner.Step{Reply: asks, Edit: writeAt("src/rules/truce.go", "package rules\n")},
		runner.Step{Reply: workerOK, Edit: writeAt("FILES.md", "src/rules/truce.go\n")})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	c.waitComplete()
	tasks, err := c.st.ListTasks(context.Background(), c.effort)
	if err != nil || len(tasks) != 1 || strings.Join(tasks[0].FilesTouched, ",") != "src/rules/truce.go,FILES.md" {
		t.Errorf("tasks = %+v (%v), want one that owns both files", tasks, err)
	}
}

// T39: only the task itself can add the line about its new file, also when another task changes the list now.
func TestAListAnotherTaskChangesIsWrittenAfterIt(t *testing.T) {
	asker := model.Task{TaskDef: truceTask()}
	other := model.Task{TaskDef: model.TaskDef{Key: "T006", FilesTouched: []string{"src/rules/moods.go", "FILES.md"}}}
	files := []schema.NeededFile{{Path: "FILES.md", Reason: "the audit wants a row for src/rules/truce.go"}, {Path: "src/game/state.go", Reason: "needs TruceTurns"}}
	own, others := splitOwn(asker, files, []string{"src/rules/moods.go", "src/game/state.go", "FILES.md"})
	if strings.Join(own, ",") != "FILES.md" || strings.Join(neededPaths(others), ",") != "src/game/state.go" {
		t.Errorf("own %v, others %v", own, others)
	}
	for dependent, want := range map[bool]string{false: "T006", true: ""} {
		owners := []fileOwner{{task: other, file: "FILES.md", dependent: dependent}}
		if got := strings.Join(earlierWriters(asker, owners, own), ","); got != want {
			t.Errorf("waits for %q, want %q", got, want)
		}
	}
}

// A follow-up task that needs what the asking task has written belongs to it. Another task for that file would go in
// a circle: each passes only together with the other.
func TestAFollowUpThatNeedsTheAskersFileJoinsIt(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{truceTask()})
	needsTruce := `{"summary":"the state cannot be built","files_changed":[],"learnings":[],"needs_files":[{"path":"src/rules/truce.go","reason":"the state needs the type Truce"}]}`
	c.fake.Script("worker", runner.Step{Reply: workerNeedsState, Edit: writeAt("src/rules/truce.go", "package rules\n")},
		runner.Step{Reply: needsTruce},
		runner.Step{Reply: workerOK, Edit: writeAt("src/game/state.go", "package game\n")})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	c.waitComplete()
	c.nothingWaitsForThePerson(t)
	tasks, err := c.st.ListTasks(context.Background(), c.effort)
	if err != nil || len(tasks) != 2 || strings.Join(tasks[0].FilesTouched, ",") != "src/rules/truce.go,src/game/state.go" {
		t.Fatalf("tasks = %+v (%v), want the asker with both files and the follow-up that ended", tasks, err)
	}
	if calls := c.fake.CallsFor("worker"); len(calls) != 3 || !strings.Contains(calls[2].Prompt, "belong to this task now: src/game/state.go") {
		t.Errorf("worker calls = %d; the asker must be told that the file is its own now", len(calls))
	}
}

// What a group writes reaches a task outside it only when the whole group is done (C9), so that is what it waits for.
func TestAFileOfAnotherGroupIsWaitedForUntilTheGroupIsDone(t *testing.T) {
	task := func(key, cluster string) model.Task {
		return model.Task{TaskDef: model.TaskDef{Key: key, Cluster: cluster}}
	}
	writer, closing := task("T2", "popup"), task("popup", "popup")
	for name, c := range map[string]struct {
		asker       model.Task
		closesAfter bool // the group is closed after the asker
		want        string
	}{
		"outside":                       {task("T9", ""), false, "popup"},
		"in another group":              {task("T9", "log"), false, "popup"},
		"in the same group":             {task("T3", "popup"), true, "T2"},
		"the group waits for the asker": {task("T9", "log"), true, "T2"},
	} {
		owners := []fileOwner{{task: writer}, {task: closing, dependent: c.closesAfter}}
		if got := doneWith(c.asker, writer, owners); got != c.want {
			t.Errorf("%s: waits for %s, want %s", name, got, c.want)
		}
	}
}
