package model

import (
	"strings"
	"testing"
)

func TestQueueOrderProblems(t *testing.T) {
	task := func(key string, files ...string) TaskDef { return TaskDef{Key: key, FilesTouched: files} }
	for name, tc := range map[string]struct {
		defs []TaskDef
		want string
	}{
		"a test beside its code":            {[]TaskDef{task("T1", "main.go", "main_test.go")}, ""},
		"a Go test in a tests folder":       {[]TaskDef{task("T1", "main.go", "tests/main_test.go")}, "puts a Go test at tests/main_test.go"},
		"a store without a model beside it": {[]TaskDef{task("T1", "main.go", "store.go")}, ""},
	} {
		got := strings.Join(QueueOrderProblems(tc.defs), "|")
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestMainComesLate(t *testing.T) {
	store := TaskDef{Key: "T1", FilesTouched: []string{"store.go"}}
	start := TaskDef{Key: "T2", FilesTouched: []string{"main.go"}}
	if got := strings.Join(MainComesLate([]TaskDef{store, start}), "|"); !strings.Contains(got, "main.go comes later in T2") {
		t.Errorf("main.go after other code: %q", got)
	}
	if got := MainComesLate([]TaskDef{store}); len(got) != 0 {
		t.Errorf("no main.go in the plan: %q", got)
	}
}
