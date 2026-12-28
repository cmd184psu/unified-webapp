package engine

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// A task may change a test, move it or add to it, but not drop it: only a task whose text names the test may do that
// (UNIFIED-271).

const checkKeptTests = "tests_kept"

// testStarts find the name of a test in a line of a diff: Go, JavaScript and TypeScript, Python.
var testStarts = []*regexp.Regexp{
	regexp.MustCompile(`^[+-]func (Test\w+)\(`),
	regexp.MustCompile("^[+-]\\s*(?:test|it)(?:\\.\\w+)?\\(\\s*(?:'([^']+)'|\"([^\"]+)\"|`([^`]+)`)"),
	regexp.MustCompile(`^[+-]\s*(?:async )?def (test_\w+)\(`),
}

// testNamed is the name of the test that starts on a line of a diff, empty for any other line.
func testNamed(line string) string {
	for _, re := range testStarts {
		if found := re.FindStringSubmatch(line); found != nil {
			return strings.Join(found[1:], "")
		}
	}
	return ""
}

// droppedTests are the tests that a diff takes away and puts back nowhere, in the order they stood.
func droppedTests(diff string) []string {
	added := map[string]bool{}
	var gone, dropped []string
	for line := range strings.Lines(diff) {
		name := testNamed(line)
		switch {
		case name == "":
		case line[0] == '+':
			added[name] = true
		default:
			gone = append(gone, name)
		}
	}
	for _, name := range gone {
		if !added[name] {
			dropped = append(dropped, name)
		}
	}
	return dropped
}

// addKeptTestsCheck fails the report when the task drops a test that its text does not name.
func (e *Engine) addKeptTestsCheck(ctx context.Context, c *chain, rep *verify.VerifyReport, base string) error {
	diff, err := e.deps.Git.Diff(ctx, c.proj.RepoPath, c.att.Worktree, base, 0)
	if err != nil {
		return err
	}
	check := verify.Check{Name: checkKeptTests, Pass: true}
	for _, name := range droppedTests(diff) {
		if strings.Contains(c.task.Prompt, name) {
			continue
		}
		check.Pass = false
		check.Details = append(check.Details, fmt.Sprintf("the test %q was there before this task and is gone; put it back", name))
	}
	rep.Checks = append(rep.Checks, check)
	rep.Finalize()
	return nil
}
