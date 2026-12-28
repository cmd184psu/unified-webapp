package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func noon() time.Time { return time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC) }

func writerFor(key string, files ...string) model.Task {
	return model.Task{TaskDef: model.TaskDef{Key: key, Part: model.PartWrite, FilesTouched: files}}
}

func TestJoinTasks(t *testing.T) {
	a := model.TaskDef{Key: "A", Prompt: "one", Acceptance: []string{"R1"}, FilesTouched: []string{"a.go"}, DependsOn: []string{"X"}}
	b := model.TaskDef{Key: "B", Prompt: "two", Acceptance: []string{"R2"}, FilesTouched: []string{"a.go", "b.go"}, DependsOn: []string{"X", "Y"}}
	got := joinTasks(a, b)
	if got.Key != "A" || !strings.Contains(got.Prompt, "one") || !strings.Contains(got.Prompt, "two") || !slices.Equal(got.Acceptance, []string{"R1", "R2"}) ||
		!slices.Equal(got.FilesTouched, []string{"a.go", "b.go"}) || !slices.Equal(got.DependsOn, []string{"X", "Y"}) {
		t.Errorf("got %+v", got)
	}
}

func TestJoinSharers(t *testing.T) {
	list := []model.TaskDef{gapIn("A", "a.go"), gapIn("B", "b.go")}
	got := joinSharers(list, gapIn("C", "a.go"))
	if len(got) != 2 || got[0].Key != "B" || got[1].Key != "A" || !slices.Equal(got[1].Acceptance, []string{"A", "C"}) {
		t.Errorf("got %+v, want C in the task of its file", got)
	}
	if got := joinSharers(list, gapIn("C", "c.go")); len(got) != 3 {
		t.Errorf("a file of its own is a task of its own: %+v", got)
	}
}

func TestOwnFilesOf(t *testing.T) {
	if got := ownFilesOf([]string{"a.go", "a_test.go", "b.md"}); !slices.Equal(got, []string{"a.go", "b.md"}) {
		t.Errorf("got %q", got)
	}
}

func TestOneTaskForEachFile(t *testing.T) {
	two := schema.JudgeOut{Tasks: []schema.SplitPart{{FilesTouched: []string{"a.go"}}, {FilesTouched: []string{"b.go"}}}}
	same := schema.JudgeOut{Tasks: []schema.SplitPart{{FilesTouched: []string{"a.go"}}, {FilesTouched: []string{"a.go"}}}}
	if err := oneTaskForEachFile(writerFor("T1", "a.go", "b.go"), two); err != nil {
		t.Errorf("a file for each: %v", err)
	}
	if oneTaskForEachFile(writerFor("T1", "a.go", "b.go"), same) == nil {
		t.Error("two writers for a.go were let through")
	}
	if oneTaskForEachFile(writerFor("T1", "a.go", "a_test.go"), two) == nil {
		t.Error("a task with one file was split")
	}
}

func TestNoCommand(t *testing.T) {
	missing := &verify.NoCommandError{Argv: verify.Argv{"make"}}
	if got := noCommand(fmt.Errorf("check: %w", missing)); got != missing {
		t.Errorf("got %v", got)
	}
	if got := noCommand(errors.New("other")); got != nil {
		t.Errorf("got %v", got)
	}
}

func TestInWords(t *testing.T) {
	if got := inWords(5 * time.Second); got != "5s" {
		t.Errorf("got %q", got)
	}
	if got := inWords(3 * time.Minute); got != "3 minutes" {
		t.Errorf("got %q", got)
	}
}

func TestMissingText(t *testing.T) {
	got := missingText(&verify.NoCommandError{Argv: verify.Argv{"make", "build"}, Output: "make: not found\n"})
	if !strings.HasPrefix(got, cannotStart) || !strings.Contains(got, "`make build`") || !strings.Contains(got, `"make: not found"`) {
		t.Errorf("got %q", got)
	}
}

func TestNoteMissing(t *testing.T) {
	e := &Engine{deps: Deps{Clock: noon}}
	lint := &verify.NoCommandError{Argv: verify.Argv{"lint"}}
	e.noteMissing(store.Project{VerifyInCopy: true}, 7, lint, []verify.Argv{{"make"}, {"lint"}})
	got, there := e.missingOf(7)
	if !there || len(got.cmds) != 2 || got.cmds[0].String() != "make" || !got.since.Equal(noon()) || !strings.Contains(got.text, "`lint`") {
		t.Errorf("got %+v, want the first command too, which makes what lint needs", got)
	}
	e.noteMissing(store.Project{}, 8, lint, []verify.Argv{{"make"}, {"lint"}})
	if got, _ := e.missingOf(8); len(got.cmds) != 1 {
		t.Errorf("got %+v, want lint alone", got)
	}
	e.forgetMissing(7)
	if _, there := e.missingOf(7); there {
		t.Error("it was not forgotten")
	}
	if _, there := e.missingOf(8); !there {
		t.Error("that of another build was forgotten too")
	}
}

func TestCorrectedNothing(t *testing.T) {
	report := verify.VerifyReport{Warnings: []string{nothingToCorrect}}
	parsed, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	mend := model.Task{TaskDef: model.TaskDef{Part: model.PartMend}}
	if !correctedNothing(mend, model.Stage{Parsed: parsed}) {
		t.Error("a correction that changed nothing was not seen")
	}
	if correctedNothing(writerFor("T1"), model.Stage{Parsed: parsed}) || correctedNothing(mend, model.Stage{Parsed: []byte("{}")}) {
		t.Error("a first writer, or a correction with a change, was taken for one")
	}
}

func TestAnyoneLists(t *testing.T) {
	tasks := []model.Task{writerFor("T1", "a.go"), writerFor("T2", "b.go")}
	if !anyoneLists(tasks, "b.go") || anyoneLists(tasks, "c.go") {
		t.Error("only b.go is listed")
	}
}

func TestPassedOnNote(t *testing.T) {
	got := passedOnNote([]string{"a_test.go"}, []string{"b.go"})
	if !strings.Contains(got, "a_test.go. It belongs to this task now") || !strings.Contains(got, "a change in b.go. Its own writer makes it") {
		t.Errorf("got %q", got)
	}
}

func TestIsTaskID(t *testing.T) {
	g := &planGroup{name: "T1"}
	if !g.isTaskID(schema.PlanTask{ID: "T1"}) || g.isTaskID(schema.PlanTask{ID: "T2"}) {
		t.Error("only T1 has the name of the group")
	}
}

func TestReadFile(t *testing.T) {
	place := filepath.Join(t.TempDir(), "a.go")
	if err := readFile(place, []byte("package a\nvar  x=1\n")); err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile(place); err != nil || string(text) != "package a\n\nvar x = 1\n" {
		t.Errorf("formatted: %q (%v)", text, err)
	}
	if readFile(place, []byte("package")) == nil || readFile("a.json", []byte("{")) == nil {
		t.Error("a broken file was read")
	}
	if err := readFile("a.json", []byte("{}")); err != nil {
		t.Error(err)
	}
}

func TestPickOf(t *testing.T) {
	v := &view{seatHome: map[string]string{"fb-1-beam": "home-1"}, fastHome: map[string]bool{}}
	if pk, why := v.pickOf(store.Candidate{Backend: "opencode", Model: "big"}); pk.Model != "big" || pk.SeatModel != "" || why != "" {
		t.Errorf("got %+v %q", pk, why)
	}
	want := store.FixedSeatModel("fb-1-beam", false)
	if pk, why := v.pickOf(store.Candidate{Backend: "fb-1-beam", Model: "fb-1-beam"}); pk.Backend != "fb-1-beam" || pk.Model != want || pk.SeatModel != want || why != "" {
		t.Errorf("got %+v %q, want the seat's own model %q", pk, why, want)
	}
}

func TestOnOneBranch(t *testing.T) {
	check := model.Task{TaskDef: model.TaskDef{Part: model.PartCheck}}
	if !onOneBranch(writerFor("T1")) || !onOneBranch(check) || onOneBranch(model.Task{}) {
		t.Error("writers and checks work on the one branch, a task of the old kind does not")
	}
}

func TestOnBranch(t *testing.T) {
	got, err := onBranch("on the branch as c1", "c1")
	if err != nil || got.Outcome != OutcomePass || got.Raw != "on the branch as c1" || !strings.Contains(string(got.Parsed), `"c1"`) {
		t.Errorf("got %+v (%v)", got, err)
	}
}

func TestOpenWriters(t *testing.T) {
	tasks := []model.Task{writerFor("T1", "a.go"), writerFor("T2", "a.go"), writerFor("T3", "b.go")}
	status := map[string]model.Status{"T1": model.StatusPassed, "T2": model.StatusRunning, "T3": model.StatusRunning}
	if got := openWriters(tasks, tasks[0], status); !slices.Equal(got, []string{"T2"}) {
		t.Errorf("got %q", got)
	}
}

func TestMendAndMends(t *testing.T) {
	first, second := writerFor("T1", "a.go"), writerFor("T2", "b.go")
	first.Prompt, first.DependsOn = "Write a.", []string{"T9"}
	f := &faultFinder{tasks: []model.Task{first, second}, parts: []model.Task{first, second}, closing: model.Task{TaskDef: model.TaskDef{Key: "ab"}},
		faults: map[string][]string{"T1": {"a is wrong"}, "T2": {"b is wrong"}}}
	got := f.mend(first, []string{"a is wrong"})
	if got.Key != "T1-R1" || got.Part != model.PartMend || got.Cluster != "ab" || len(got.DependsOn) != 0 || !strings.Contains(got.Prompt, "a is wrong") || !strings.Contains(got.Prompt, "Write a.") {
		t.Errorf("got %+v", got)
	}
	mends, waits := f.mends(map[string]model.Status{"T1": model.StatusPassed, "T2": model.StatusRunning})
	if !slices.Equal(keysOf(mends), []string{"T1-R1"}) || !slices.Equal(waits, []string{"T2"}) {
		t.Errorf("mends %q, waits for %q", keysOf(mends), waits)
	}
}
