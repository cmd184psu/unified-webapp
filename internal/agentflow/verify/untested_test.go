package verify

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func lintOf(t *testing.T, dir, base string, files ...string) Check {
	t.Helper()
	check, _, _ := LintCheck(context.Background(), dir, filepath.Join(dir, ".git"), base, files, "enforce")
	return check
}

// AF sends work back when a function that it adds has no test, and says which.
func TestAFunctionWithoutATestSendsTheWorkBack(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "lib/due.go", "package lib\n\nfunc due() int { return 7 }\n")
	if got := lintOf(t, dir, base, "lib/due.go"); got.Pass || !strings.Contains(strings.Join(got.Details, "|"), "due has no test") {
		t.Errorf("without a test: %+v", got)
	}
	write(t, dir, "lib/due_test.go", "package lib\n\nvar seven = due()\n")
	if got := lintOf(t, dir, base, "lib/due.go"); !got.Pass {
		t.Errorf("a test beside it: %+v", got)
	}
}

func TestATestInAnotherFolderOfTheTaskCounts(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "lib/due.js", "export function due() {}\n")
	write(t, dir, "tests/due.test.js", "due();\n")
	if got := lintOf(t, dir, base, "lib/due.js", "tests/due.test.js"); !got.Pass {
		t.Errorf("got %+v", got)
	}
}

func TestFolderAround(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "new_test.go", "package a\n\nvar x = 1\n")
	got := folderAround(context.Background(), dir, filepath.Join(dir, ".git"), base, "a.go", nil)
	if !strings.Contains(string(got.Before), "package a") || !strings.Contains(string(got.Tests), "var x = 1") {
		t.Errorf("before %q, tests %q", got.Before, got.Tests)
	}
}
