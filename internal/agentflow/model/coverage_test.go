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
		"main.go after other code":          {[]TaskDef{task("T1", "store.go"), task("T2", "main.go")}, "main.go comes later in T2"},
		"no main.go in the plan":            {[]TaskDef{task("T1", "store.go")}, ""},
		"a store without a model beside it": {[]TaskDef{task("T1", "main.go", "store.go")}, ""},
	} {
		got := strings.Join(QueueOrderProblems(tc.defs), "|")
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
