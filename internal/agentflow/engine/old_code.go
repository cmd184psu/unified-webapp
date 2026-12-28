package engine

import (
	"context"
	"log"
	"path"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Tests come first, red then green (S9). A test that passes on the code as it was shows no change, so AF runs the planned
// Go tests on the old code itself, and work with a test that was never red goes back. The plan can say that a test is for
// something that stays as it is.

const (
	checkOwnTests = "own_tests"
	checkRedFirst = "red_first"
)

// needsRedCheck says whether a task's tests run on the old code when the task is checked. Those of a group run when the
// group is checked, and a marked mistake has a run of its own.
func needsRedCheck(t model.Task) bool { return t.Cluster == "" && !needsRegression(t) }

// mustBeRed are the tests that have to fail on the old code: all but those for something that stays as it is.
func mustBeRed(tests []schema.PlanTest) []schema.PlanTest {
	var out []schema.PlanTest
	for _, t := range tests {
		if strings.TrimSpace(t.Keeps) == "" {
			out = append(out, t)
		}
	}
	return out
}

// redCheck fails when a planned test passes on the code of the commit base too. A run that gives no answer, such as old
// code that lacks a name the test uses, counts as red.
func (e *Engine) redCheck(ctx context.Context, c *chain, stage int64, base string, set store.Settings, toolchains []string) verify.Check {
	found := e.passOnOldCode(ctx, c, stage, base, set, toolchains)
	return verify.Check{Name: checkRedFirst, Pass: len(found) == 0, Details: found}
}

// passOnOldCode names the planned Go tests of the work that pass on the code of the commit base as well.
func (e *Engine) passOnOldCode(ctx context.Context, c *chain, stage int64, base string, set store.Settings, toolchains []string) []string {
	tests, err := e.testsPlannedFor(ctx, c)
	if err != nil {
		log.Printf("agentflow: tests planned for %s: %v", c.task.Key, err)
		return nil
	}
	if !slices.ContainsFunc(c.task.FilesTouched, isCodeFile) && c.eff.BaseCommit != "" {
		base = c.eff.BaseCommit // the change it tests was there before the task
	}
	files := writtenTests(c)
	var out []string
	for dir, names := range goTestsByFolder(mustBeRed(tests)) {
		run := goTestRun{stage: stage, side: "base", args: verify.GoTestArgs(dir, names), set: set, toolchains: toolchains}
		result, _, err := e.runOnOldCode(ctx, c, base, files, run)
		if err != nil {
			log.Printf("agentflow: %s on the old code: %v", c.task.Key, err)
			continue
		}
		for _, name := range verify.PassedGoTests(result, names) {
			out = append(out, name+" also passes on the code as it was before the change, so it does not show the change. Let it check something that the old code gets wrong")
		}
	}
	slices.Sort(out)
	return out
}

// addOwnTestsCheck runs the planned Go tests of a group by their names. The project's own checks may not cover them, and
// then nobody would notice that they fail (UNIFIED-262).
func (e *Engine) addOwnTestsCheck(ctx context.Context, c *chain, stage int64, set store.Settings, toolchains []string, rep *verify.VerifyReport) {
	tests, err := e.testsPlannedFor(ctx, c)
	if err != nil || len(tests) == 0 {
		return
	}
	check := verify.Check{Name: checkOwnTests, Pass: true}
	for dir, names := range goTestsByFolder(tests) {
		run := goTestRun{stage: stage, side: "head", args: verify.GoTestArgs(dir, names), set: set, toolchains: toolchains}
		result, err := e.runGoTests(ctx, c, c.att.Worktree, run)
		if err != nil {
			log.Printf("agentflow: the tests of %s: %v", c.task.Key, err)
		}
		failed, silent := ownTestResults(result, names)
		check.Details = append(check.Details, failed...)
		for _, name := range silent {
			rep.Warnings = append(rep.Warnings, "AF could not see "+name+" run")
		}
	}
	slices.Sort(check.Details)
	check.Pass = len(check.Details) == 0
	rep.Checks = append(rep.Checks, check)
	rep.Finalize()
}

// ownTestResults are the tests that failed, with what they said, and those that did not run at all.
func ownTestResults(result verify.CommandResult, names []string) (failed, silent []string) {
	ended, printed := verify.HowGoTestsEnded(result)
	for _, name := range names {
		switch ended[name] {
		case "":
			silent = append(silent, name)
		case "fail":
			failed = append(failed, name+" fails:\n"+clip(strings.TrimSpace(printed[name]), maxEntryDetail))
		}
	}
	return failed, silent
}

// writtenTests are the tests and the test data that the task wrote, by file.
func writtenTests(c *chain) map[string][]byte {
	out := map[string][]byte{}
	for _, f := range c.touchedFiles() {
		if isCodeFile(f) {
			continue
		}
		if data, err := readTestFile(c.att.Worktree, f); err == nil {
			out[f] = data
		}
	}
	return out
}

// goTestsByFolder sorts the names of planned Go tests by the folder they are in. A case inside a test, written
// Function/case, counts as its function.
func goTestsByFolder(tests []schema.PlanTest) map[string][]string {
	out := map[string][]string{}
	for _, t := range tests {
		name, _, _ := strings.Cut(t.Name, "/")
		proof := model.RegressionProof{File: t.File, Test: strings.TrimSpace(name)}
		dir := path.Dir(t.File)
		if proof.Validate() == nil && !slices.Contains(out[dir], proof.Test) {
			out[dir] = append(out[dir], proof.Test)
		}
	}
	return out
}
