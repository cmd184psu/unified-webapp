package model

import (
	"slices"
	"strings"
	"testing"
)

func file(key, group, name string, uses ...string) PlannedFile {
	return PlannedFile{TaskDef: TaskDef{Key: key, Title: key, Prompt: "Write " + name, Cluster: group, FilesTouched: []string{name}, Acceptance: []string{name + " is right"}}, Uses: uses}
}

func byKey(t *testing.T, defs []TaskDef, key string) TaskDef {
	t.Helper()
	for _, d := range defs {
		if d.Key == key {
			return d
		}
	}
	t.Fatalf("no task %s", key)
	return TaskDef{}
}

// The deadlock of 28 December: two files that need names from each other. Both start at once.
func TestFilesThatNeedEachOtherStartAtOnce(t *testing.T) {
	defs := FormGroups([]PlannedFile{file("T1", "", "config.go", "T2"), file("T2", "", "build.go", "T1")})
	for _, key := range []string{"T1", "T2"} {
		if d := byKey(t, defs, key); len(d.DependsOn) != 0 || !d.WritesOnBranch() {
			t.Errorf("%s waits for %v, part %q", key, d.DependsOn, d.Part)
		}
	}
	for _, key := range []string{"check-t1", "check-t2"} {
		d := byKey(t, defs, key)
		if !d.ChecksOnBranch() || !slices.Contains(d.DependsOn, "T1") || !slices.Contains(d.DependsOn, "T2") {
			t.Errorf("%s waits for %v, part %q", key, d.DependsOn, d.Part)
		}
	}
	if err := ValidateTasks(defs); err != nil {
		t.Error(err)
	}
}

func TestAGroupHasOneCheckAndNoSetup(t *testing.T) {
	defs := FormGroups([]PlannedFile{file("T1", "loans", "loans.go", "T2"), file("T2", "loans", "due.go", "T3"), file("T3", "", "clock.go")})
	if len(defs) != 5 {
		t.Fatalf("%d tasks, want three writers and two checks", len(defs))
	}
	d := byKey(t, defs, "loans")
	if !slices.Equal(d.FilesTouched, []string{"loans.go", "due.go"}) || !slices.Equal(d.DependsOn, []string{"T1", "T2", "T3"}) {
		t.Errorf("files %v, waits for %v", d.FilesTouched, d.DependsOn)
	}
	if !strings.Contains(d.Prompt, "Write due.go") {
		t.Error("the reviewer is not told what due.go had to do")
	}
}

func TestAFileWithTwoTasksIsFound(t *testing.T) {
	one, two := file("T1", "", "main.go").TaskDef, file("T2", "", "main.go").TaskDef
	if got := FilesWithTwoTasks([]TaskDef{one, two}); len(got) != 1 || !strings.Contains(got[0], "T1 and T2") {
		t.Errorf("got %q", got)
	}
	if got := FilesWithTwoTasks([]TaskDef{one}); len(got) != 0 {
		t.Errorf("got %q", got)
	}
}
