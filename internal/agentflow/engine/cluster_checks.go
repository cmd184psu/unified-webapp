package engine

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// What is checked when, inside a group (C8, S9). The setup task writes the tests, and they must fail. A file is
// only built and linted, because the tests cannot pass before the group is finished. The closing task runs
// everything.

const checkTestsFirst = "tests_fail_first"

// testsPassAlready is what a setup task is told when nothing fails.
const testsPassAlready = "The tests of this group pass already, so they show nothing. They must fail until the files are written: " +
	"let every test check what its requirement asks for, and leave the bodies in the other files empty."

// testWords are the words in a command that say it runs tests.
var testWords = []string{"test", "tests", "pytest", "jest", "vitest", "mocha", "unittest", "spec"}

// isTestCommand says whether a command runs tests. A command it takes for one by mistake still runs when the
// group is closed.
func isTestCommand(cmd verify.Argv) bool {
	for _, arg := range cmd {
		for _, word := range strings.FieldsFunc(strings.ToLower(arg), isWordBreak) {
			if slices.Contains(testWords, word) {
				return true
			}
		}
		if ext := path.Ext(arg); ext != "" && strings.HasPrefix(path.Base(arg), "check") {
			return true // check.py, check.sh
		}
	}
	return false
}

func isWordBreak(r rune) bool { return strings.ContainsRune(" ./:_-=", r) }

func withoutTests(cmds []verify.Argv) []verify.Argv {
	var out []verify.Argv
	for _, c := range cmds {
		if !isTestCommand(c) {
			out = append(out, c)
		}
	}
	return out
}

// checksFor are the commands that fit the work at hand. The tests of a group wait until it is closed, and a note cannot
// break any.
func (c *chain) checksFor(cmds []verify.Argv) []verify.Argv {
	if c.task.IsResearch() || c.task.JoinsCluster() && !c.writesTestsFirst() {
		return withoutTests(cmds)
	}
	return cmds
}

// writesTestsFirst says that this is the check of a setup task, whose tests have to fail.
func (c *chain) writesTestsFirst() bool {
	return c.task.Part == model.PartSetup && !c.merging
}

// compareResults puts the results into the report. The tests of a setup task are judged the other way round.
func (e *Engine) compareResults(ctx context.Context, c *chain, rep *verify.VerifyReport, results []verify.CommandResult, base verify.Baseline, touched []string) error {
	if !c.writesTestsFirst() {
		verify.Compare(rep, results, base, touched)
		return nil
	}
	var tests, others []verify.CommandResult
	for _, r := range results {
		if isTestCommand(r.Argv) {
			tests = append(tests, r)
		} else {
			others = append(others, r)
		}
	}
	verify.Compare(rep, others, base, touched)
	if !rep.Pass && len(rep.Checks) > 0 {
		return nil // it does not build, so what the tests did says nothing
	}
	planned, err := e.plannedTests(ctx, c.eff.ID)
	if err != nil || len(tests) == 0 {
		return err
	}
	rep.Checks = append(rep.Checks, testsFirstCheck(c, tests, planned, base))
	rep.Finalize()
	return nil
}

// testsFirstCheck passes when the group's tests run and fail, and nothing else does.
func testsFirstCheck(c *chain, results []verify.CommandResult, planned []schema.PlanTest, base verify.Baseline) verify.Check {
	check := verify.Check{Name: checkTestsFirst}
	failed := false
	for _, r := range results {
		fresh := freshFailures(r, base)
		if len(fresh) == 0 {
			continue
		}
		failed = true
		check.Details = append(check.Details, wrongFailures(c, r, fresh, planned)...)
	}
	if !failed {
		check.Details = []string{testsPassAlready}
	}
	check.Pass = len(check.Details) == 0
	return check
}

// namesToPrint tells the writer of tests that run without a test program how their failure is recognized.
func namesToPrint(c *chain, planned []schema.PlanTest) string {
	var names []string
	for _, t := range planned {
		if slices.Contains(c.task.FilesTouched, t.File) && !strings.HasSuffix(t.File, ".go") {
			names = append(names, strconv.Quote(t.Name))
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "\nIf they did run, they do not say which one failed. A planned test prints its planned name when it fails: " + strings.Join(names, ", ")
}

func freshFailures(r verify.CommandResult, base verify.Baseline) []verify.Failure {
	var out []verify.Failure
	for _, f := range r.Failures {
		if !base.Has(f.Sig) {
			out = append(out, f)
		}
	}
	return out
}

// wrongFailures are the failures that do not come from a test of the group looking at an empty body.
func wrongFailures(c *chain, r verify.CommandResult, fresh []verify.Failure, planned []schema.PlanTest) []string {
	if r.TimedOut {
		return []string{fmt.Sprintf("%s did not end in time. An empty body returns at once.", r.Argv)}
	}
	own := testTexts(c)
	var out []string
	for _, f := range fresh {
		name, isGo := goTestName(f.Sig)
		switch {
		case !isGo:
			if !r.Truncated && !namesATest(r.Output, planned) {
				out = append(out, fmt.Sprintf("%s failed, but its output names none of the planned tests, so they did not run: %s%s", r.Argv, clip(lastLines(r.Output, 12), maxEntryDetail), namesToPrint(c, planned)))
			}
		case name == "":
			out = append(out, "The tests do not build or stopped before they ran: "+f.Sig+" "+f.Text)
		case !strings.Contains(own, "func "+name+"(") && !namesATest(name, planned):
			out = append(out, fmt.Sprintf("%s fails now and is not a test of this group. What was there before must keep working. %s", name, f.Text))
		}
	}
	return out
}

// goTestName is the top-level test in a failure of `go test`, or empty when the package failed as a whole.
func goTestName(sig string) (name string, isGo bool) {
	parts := strings.Split(sig, "|")
	if parts[0] != "go test" {
		return "", false
	}
	if len(parts) != 3 || parts[2] == "FAIL" {
		return "", true
	}
	name, _, _ = strings.Cut(parts[2], "/")
	return name, true
}

// testTexts is the text of the test files the setup task wrote.
func testTexts(c *chain) string {
	var b strings.Builder
	for _, f := range c.task.FilesTouched {
		if model.IsTestFile(f) {
			text, _ := os.ReadFile(filepath.Join(c.att.Worktree, filepath.FromSlash(f))) // a missing one is another check's fault
			b.Write(text)
		}
	}
	return b.String()
}

// namesATest says whether text names one of the planned tests. A plan without tests has none to name.
func namesATest(text string, planned []schema.PlanTest) bool {
	for _, t := range planned {
		name, _, _ := strings.Cut(t.Name, "/")
		if strings.Contains(text, strings.TrimSpace(name)) {
			return true
		}
	}
	return len(planned) == 0
}

func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// testsOfTask are the planned tests a task answers for: its own, and for the setup and the closing task those
// of the whole group.
func testsOfTask(tasks []model.Task, t model.Task, planned []schema.PlanTest) []schema.PlanTest {
	group := map[string]string{}
	for _, o := range tasks {
		group[o.Key] = o.Cluster
	}
	var out []schema.PlanTest
	for _, p := range planned {
		mine := p.Task == t.Key
		if t.Cluster != "" && !t.WritesForCluster() {
			mine = group[p.Task] == t.Cluster
		}
		if mine && slices.Contains(t.FilesTouched, p.File) {
			out = append(out, p)
		}
	}
	return out
}

// needsRegression says whether the task owes the proof that its test failed before the change. In a group the
// setup task has shown that already.
func needsRegression(t model.Task) bool {
	return t.Cluster == "" && model.RequiresGoRegression(t.Prompt, t.Acceptance, t.FilesTouched)
}
