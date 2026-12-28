package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// a.txt and b.txt use names from each other, and the test passes only when both are done. On 28 December such a pair
// waited for each other for ever.
func pairDefs() []model.TaskDef {
	a := model.TaskDef{Key: "T1", Title: "Write a", Prompt: "Provides a. May use b from b.txt.", Acceptance: []string{"a is done"}, FilesTouched: []string{"a.txt", "group_test.txt"}, Cluster: "ab"}
	b := model.TaskDef{Key: "T2", Title: "Write b", Prompt: "Provides b. May use a from a.txt.", Acceptance: []string{"b is done"}, FilesTouched: []string{"b.txt"}, Cluster: "ab"}
	return model.FormGroups([]model.PlannedFile{{TaskDef: a, Uses: []string{"T2"}}, {TaskDef: b, Uses: []string{"T1"}}})
}

// meetingWriters write only when all of them are at work at the same time.
type meetingWriters struct {
	writers
	*meeting
}

func (m meetingWriters) write(r runner.Request) error {
	if key := filepath.Base(r.Workdir); !m.arrive(key) {
		return fmt.Errorf("%s was not written at the same time as the other", key)
	}
	return m.writers.write(r)
}

func TestTwoFilesThatNeedEachOtherAreBuiltOnOneBranch(t *testing.T) {
	c := newGroupRun(t, pairDefs())
	c.moreSlots(2)
	m := &meeting{here: map[string]bool{}, both: make(chan struct{})}
	w := writers{"T1": {"a.txt": "done\n", "group_test.txt": "both\n"}, "T2": {"b.txt": "done\n"}}
	c.work(2, meetingWriters{w, m}.write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if calls := c.fake.CallsFor("reviewer"); len(calls) != 1 || !strings.Contains(calls[0].Prompt, "It added these files, which the FILES section holds: a.txt, b.txt, group_test.txt") {
		t.Errorf("%d reviews, and the reviewer has to see the change in both files", len(calls))
	}
	if got := c.stagesOf("T1"); !slices.Equal(got, []string{"worker pass", "verify pass", "merge pass"}) {
		t.Errorf("T1 went through %v", got)
	}
	if got := c.stagesOf("ab"); !slices.Equal(got, []string{"verify pass", "reviewer pass", "merge pass"}) {
		t.Errorf("the group went through %v", got)
	}
	branches := gitT(t, c.repo, "branch", "--format=%(refname:short)")
	if strings.Contains(branches, "task") {
		t.Errorf("there are more branches than the effort's: %s", branches)
	}
	if merges := gitT(t, c.repo, "rev-list", "--all", "--merges"); strings.TrimSpace(merges) != "" {
		t.Errorf("something was merged: %s", merges)
	}
}

func TestOnlyTheFileAtFaultGetsAnotherRound(t *testing.T) {
	c := newGroupRun(t, pairDefs())
	w := writers{"T1": {"a.txt": "done\n", "group_test.txt": "both\n"}, "T2": {"b.txt": "wrong\n"}, "T2-R1": {"b.txt": "done\n"}}
	c.work(3, w.write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if d := c.task("T2-R1"); d.Part != model.PartMend || !slices.Equal(d.FilesTouched, []string{"b.txt"}) {
		t.Errorf("the correction is %q on %v", d.Part, d.FilesTouched)
	}
	if got := c.stagesOf("T1"); len(got) != 3 {
		t.Errorf("the good file was done again: %v", got)
	}
	if got := c.stagesOf("ab"); !slices.Equal(got, []string{"verify repair", "verify pass", "reviewer pass", "merge pass"}) {
		t.Errorf("the group went through %v", got)
	}
}

func TestAFileIsReadBeforeItGoesOnTheBranch(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"good.go": "package a\nvar  x = 1\n", "bad.go": "package a\nfunc {\n", "bad.json": "{"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := readsAsItsLanguage(dir, []string{"good.go", "bad.go", "bad.json", "gone.go"})
	if got.Pass || len(got.Details) != 2 {
		t.Errorf("found %q", got.Details)
	}
	if text, _ := os.ReadFile(filepath.Join(dir, "good.go")); string(text) != "package a\n\nvar x = 1\n" {
		t.Errorf("not formatted: %q", text)
	}
}

// asker is T1, which asks for a change in another file the first time and writes its own the second time.
type asker struct{ asked bool }

func (a *asker) ask(runner.Request) error {
	a.asked = true
	return nil
}

func (a *asker) asksNow(r runner.Request) bool { return !a.asked && filepath.Base(r.Workdir) == "T1" }

func (a *asker) writesNow(r runner.Request) bool { return !a.asksNow(r) }

// A writer that needs a change in another file does not wait for it: the request goes to that file's own task.
func TestARequestGoesToTheTaskOfThatFile(t *testing.T) {
	c := newGroupRun(t, pairDefs())
	w := writers{"T1": {"a.txt": "done\n", "group_test.txt": "both\n"}, "T2": {"b.txt": "wrong\n"}, "T1-F1": {"b.txt": "done\n"}}
	asks := strings.Replace(workerOK, `"learnings"`, `"blocked":"b.txt lacks a name","needs_files":[{"path":"b.txt","reason":"it must say done"}],"learnings"`, 1)
	first := &asker{}
	for i := 0; i < 4; i++ {
		c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: w.write, Match: first.writesNow})
	}
	c.fake.Script("worker", runner.Step{Reply: asks, Edit: first.ask, Match: first.asksNow})
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if got := c.task("T1").DependsOn; len(got) != 0 {
		t.Errorf("the asker waits for %v", got)
	}
	if text := gitT(t, c.repo, "show", "af/effort-"+strconv.FormatInt(c.effort, 10)+":b.txt"); text != "done" {
		t.Errorf("b.txt = %q", text)
	}
}

func gapIn(key, file string) model.TaskDef {
	return model.TaskDef{Key: key, Phase: acceptancePhase, Title: key, Prompt: "close " + key, Acceptance: []string{key}, FilesTouched: []string{file}}
}

// Two gaps in one file are one task, and two files are written side by side.
func TestGapsInOneFileAreOneTask(t *testing.T) {
	var got []string
	for _, d := range gapsOnBranch([]model.TaskDef{gapIn("A1-1", "a.go"), gapIn("A1-2", "b.go"), gapIn("A1-3", "a.go")}) {
		got = append(got, d.Key+"("+d.Part+"):"+strings.Join(d.DependsOn, ",")+":"+strings.Join(d.Acceptance, ","))
	}
	want := "A1-2(write)::A1-2 A1-1(write)::A1-1,A1-3 check-a1-2(check):A1-2:A1-2 check-a1-1(check):A1-1:A1-1,A1-3"
	if s := strings.Join(got, " "); s != want {
		t.Errorf("tasks = %s\nwant    %s", s, want)
	}
}
