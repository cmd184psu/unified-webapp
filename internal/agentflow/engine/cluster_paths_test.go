package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// stuckGroup is a group whose b.txt stays wrong through its first repair, so the planner is asked.
func stuckGroup(t *testing.T, answer string, parts writers) *chainRun {
	c := newGroupRun(t, groupDefs())
	c.addBackend("big", 2, false, false, "plan-1")
	c.candidates("global", "", "planner", "big/plan-1")
	w := goodWriters()
	w["T3"] = map[string]string{"b.txt": "wrong\n"}
	w["T3-R1"] = map[string]string{"b.txt": "still wrong\n"}
	for key, files := range parts {
		w[key] = files
	}
	c.work(8, w.write)
	c.review(answer, reviewPass)
	c.run()
	c.waitComplete()
	return c
}

// T5 inside a group: nobody writes for the closing task, so what the planner rewrites becomes a part of its own.
func TestThePlannerRewritesAGroup(t *testing.T) {
	c := stuckGroup(t, `{"decision":"rewrite","reason":"The task never says what done means.","quotes":[{"file":"b.txt","text":"still wrong"}],"prompt":"Write the word done in b.txt."}`,
		writers{"ab-S1": {"b.txt": "done\n"}})
	part := c.task("ab-S1")
	if part.Cluster != "ab" || part.Part != model.PartRepair || part.Prompt != "Write the word done in b.txt." {
		t.Errorf("part = %+v", part.TaskDef)
	}
	if got := c.task("ab").DependsOn; !slices.Contains(got, "ab-S1") || !slices.Contains(got, "T3-R1") {
		t.Errorf("the group waited for %v", got)
	}
}

func TestThePlannerSplitsAGroup(t *testing.T) {
	c := stuckGroup(t, `{"decision":"split","reason":"Two steps.","quotes":[{"file":"b.txt","text":"still wrong"}],"tasks":[
		{"title":"first","prompt":"Empty b.txt.","acceptance":["empty"],"files_touched":["b.txt"]},
		{"title":"second","prompt":"Write done in b.txt.","acceptance":["done"],"files_touched":["b.txt"]}]}`,
		writers{"ab-S1": {"b.txt": "half\n"}, "ab-S2": {"b.txt": "done\n"}})
	if got := c.task("ab-S2"); got.Cluster != "ab" || !slices.Equal(got.DependsOn, []string{"ab-S1"}) {
		t.Errorf("second part = %+v", got.TaskDef)
	}
	if got := c.stagesOf("T2"); len(got) != 3 {
		t.Errorf("work that was good was done again: %v", got)
	}
}

// A repair may find that another part of the group is at fault. That part is written once more, and the repair goes on
// after it. The task that closes the group writes nothing, so the work cannot go there.
func TestARepairGetsAnotherPartOfItsGroupMended(t *testing.T) {
	c := newGroupRun(t, groupDefs())
	w := goodWriters()
	w["T3"] = map[string]string{"b.txt": "wrong\n"}
	w["T3-R1"] = map[string]string{"b.txt": "done\n"}
	w["T3-R1-F1"] = map[string]string{"a.txt": "done, and with b\n"}
	needsA := `{"summary":"b is right","files_changed":[],"learnings":[],"needs_files":[{"path":"a.txt","reason":"a is at fault"}]}`
	for range 4 {
		c.fake.Script("worker", runner.Step{Match: isNot("T3-R1"), Reply: workerOK, Edit: w.write})
	}
	c.fake.Script("worker", runner.Step{Match: isTask("T3-R1"), Reply: needsA})
	c.fake.Script("worker", runner.Step{Match: isTask("T3-R1"), Reply: workerOK, Edit: w.write})
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if got := c.task("T3-R1-F1"); got.Cluster != "ab" || got.Part != model.PartRepair {
		t.Errorf("the other part's task = %+v", got.TaskDef)
	}
	if got := c.stagesOf("ab"); len(got) != 4 {
		t.Errorf("the group was tested or reviewed without a change: %v", got)
	}
}

const needsExtra = `{"summary":"half","files_changed":["a.txt"],"learnings":[],"needs_files":[{"path":"extra.txt","reason":"a needs the list"}]}`

// A file nobody planned becomes a part of the group, and the part that asked for it goes on with it.
func TestAPartGetsAFileNobodyPlanned(t *testing.T) {
	c := newGroupRun(t, groupDefs())
	w := goodWriters()
	w["T2-F1"] = map[string]string{"extra.txt": "list\n"}
	asked := false
	for range 5 {
		c.fake.Script("worker", runner.Step{Match: isNot("T2"), Reply: workerOK, Edit: w.write})
	}
	c.fake.Script("worker", runner.Step{Match: isTask("T2"), Reply: needsExtra, Edit: func(r runner.Request) error { asked = true; return nil }})
	c.fake.Script("worker", runner.Step{Match: isTask("T2"), Reply: workerOK, Edit: func(r runner.Request) error {
		if _, err := os.Stat(filepath.Join(r.Workdir, "extra.txt")); err != nil {
			t.Errorf("T2 goes on without the file it asked for: %v", err)
		}
		return w.write(r)
	}})
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if got := c.task("T2-F1"); !asked || got.Cluster != "ab" || got.Part != model.PartFile {
		t.Errorf("the file's task = %+v", got.TaskDef)
	}
	if got := c.task("ab"); !slices.Contains(got.FilesTouched, "extra.txt") || !slices.Contains(got.DependsOn, "T2-F1") {
		t.Errorf("the group = %+v", got.TaskDef)
	}
}

// A file that a task outside the group is writing is waited for, and then the group has it.
func TestAPartWaitsForAFileFromOutside(t *testing.T) {
	defs := append(groupDefs(), model.TaskDef{Key: "T9", Title: "The list", Prompt: "p", Acceptance: []string{"ok"}, FilesTouched: []string{"extra.txt"}})
	c := newGroupRun(t, defs)
	c.moreSlots(4)
	asked := make(chan struct{})
	w := goodWriters()
	c.fake.Script("worker", runner.Step{Match: isTask("T9"), Reply: workerOK, Edit: func(r runner.Request) error {
		select {
		case <-asked:
		case <-time.After(30 * time.Second):
			t.Error("T2 never asked")
		}
		time.Sleep(200 * time.Millisecond) // let T2's try end first
		return os.WriteFile(filepath.Join(r.Workdir, "extra.txt"), []byte("list\n"), 0o644)
	}})
	// It is told what T2 needs, so it starts again.
	c.fake.Script("worker", runner.Step{Match: isTask("T9"), Reply: workerOK, Edit: writeAt("extra.txt", "list\n")})
	c.fake.Script("worker", runner.Step{Match: isTask("T2"), Reply: needsExtra, Edit: func(runner.Request) error { close(asked); return nil }})
	c.fake.Script("worker", runner.Step{Match: isTask("T2"), Reply: workerOK, Edit: func(r runner.Request) error {
		if b, err := os.ReadFile(filepath.Join(r.Workdir, "extra.txt")); err != nil || string(b) != "list\n" {
			t.Errorf("T2 goes on without the file it waited for: %q %v", b, err)
		}
		return w.write(r)
	}})
	for _, key := range []string{"T1", "T3"} {
		c.fake.Script("worker", runner.Step{Match: isTask(key), Reply: workerOK, Edit: w.write})
	}
	c.review(reviewPass, reviewPass)
	c.run()
	c.waitComplete()
	if got := c.task("T2").DependsOn; !slices.Equal(got, []string{"T1", "T9"}) {
		t.Errorf("T2 waited for %v", got)
	}
}

func isTask(key string) func(runner.Request) bool {
	return (&taskIs{key, true}).match
}

func isNot(key string) func(runner.Request) bool {
	return (&taskIs{key, false}).match
}

// taskIs matches the calls of one task, or of all others.
type taskIs struct {
	key  string
	same bool
}

func (m *taskIs) match(r runner.Request) bool { return (filepath.Base(r.Workdir) == m.key) == m.same }

const mergerKeepsBoth = `{"summary":"kept both","files":["a.txt"],"notes":[]}`

// A finished group that clashes with work merged in the meantime goes to the merger, like any other work.
func TestAGroupThatClashesGoesToTheMerger(t *testing.T) {
	defs := append(groupDefs(), model.TaskDef{Key: "T9", Title: "Outside", Prompt: "p", Acceptance: []string{"ok"}, FilesTouched: []string{"a.txt"}})
	c := newGroupRun(t, defs)
	c.candidates("global", "", "merger", "gpu/m2")
	w := goodWriters()
	started := make(chan struct{})
	c.fake.Script("worker", runner.Step{Match: isTask("T1"), Reply: workerOK, Edit: func(r runner.Request) error {
		close(started)
		return w.write(r)
	}})
	c.fake.Script("worker", runner.Step{Match: isTask("T9"), Reply: workerOK, Edit: func(r runner.Request) error {
		<-started // the group starts from code without this
		return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("outside\n"), 0o644)
	}})
	c.fake.Script("worker", runner.Step{Match: isTask("T2"), Reply: workerOK, Edit: w.write})
	c.fake.Script("worker", runner.Step{Match: isTask("T3"), Reply: workerOK, Edit: w.write})
	c.fake.Script("merger", runner.Step{Reply: mergerKeepsBoth, Edit: writeAt("a.txt", "outside\ndone\n")})
	c.review(reviewPass, reviewPass, reviewPass)
	c.run()
	ef := c.waitComplete()
	if got := gitT(t, c.repo, "show", ef.IntegrationBranch+":a.txt"); got != "outside\ndone" {
		t.Errorf("a.txt = %q", got)
	}
}

// A merge into a group that was cut off by a crash is taken back in the group's own copy.
func TestALostMergeIntoAGroupIsTakenBack(t *testing.T) {
	ctx := context.Background()
	c := newGroupRun(t, groupDefs())
	proj, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	pl, err := c.eng.clusterPlace(ctx, proj, c.effort, "ab")
	if err != nil {
		t.Fatal(err)
	}
	before := gitT(t, pl.dir, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(pl.dir, "a.txt"), "half a merge\n")
	gitT(t, pl.dir, "add", "-A")
	gitT(t, pl.dir, "commit", "-q", "-m", "lost merge")
	att, err := c.st.StartAttempt(ctx, c.task("T2").ID, model.AttemptNormal, "/wt", "m1")
	if err != nil {
		t.Fatal(err)
	}
	st, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "merge", Backend: mergeBackend})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.eng.recordPreMerge(st.ID, preMerge{Project: c.slug, Effort: c.effort, Commit: before, Branch: pl.branch, Dir: pl.dir}); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.undoLostMerge(ctx, st.ID); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, pl.dir, "rev-parse", "HEAD"); got != before {
		t.Errorf("the group is at %s, want %s", got, before)
	}
	if ef, _ := c.st.GetEffort(ctx, c.effort); strings.Contains(gitT(t, c.repo, "log", "--format=%s", ef.IntegrationBranch), "lost") {
		t.Error("the effort's branch was touched")
	}
}
