package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Every numbered requirement got a test when the plan was made (F12). The project's checks run the tests
// that are there; this file sees that the planned ones are there at all.

const checkPlannedTests = "planned_tests"

// plannedTests are the tests of an effort's newest plan, without the points no test can show.
func (e *Engine) plannedTests(ctx context.Context, effort int64) ([]schema.PlanTest, error) {
	plans, err := e.effortPlans(ctx, effort)
	if err != nil || len(plans) == 0 {
		return nil, err
	}
	var out []schema.PlanTest
	for _, t := range plans[len(plans)-1].Tests {
		if t.CannotTest == "" && t.File != "" && t.Name != "" {
			t.Name = nameWithoutFile(t.Name, t.File)
			out = append(out, t)
		}
	}
	return out, nil
}

// nameWithoutFile is what a test is called when the plan wrote its file in front: "loans.test.js: lends a book".
func nameWithoutFile(name, file string) string {
	for _, place := range []string{file, path.Base(file)} {
		rest, found := strings.CutPrefix(name, place)
		called := strings.TrimLeft(rest, " :>")
		if found && called != "" && called != rest {
			return called
		}
	}
	return name
}

// missingTests are the tests that are not in their file under dir. files are the files of the tasks the tests belong
// to: a plan may name a test's file without its folder, and then these say where it is.
func missingTests(dir string, tests []schema.PlanTest, files []string) ([]schema.PlanTest, error) {
	var out []schema.PlanTest
	for _, t := range tests {
		found, err := testIsThere(dir, t, files)
		if err != nil {
			return nil, err
		}
		if !found {
			out = append(out, t)
		}
	}
	return out, nil
}

// testIsThere looks for a test in every place its file may be.
func testIsThere(dir string, t schema.PlanTest, files []string) (bool, error) {
	for _, file := range placesOfTest(t.File, files) {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if holdsTest(string(b), t) {
			return true, nil
		}
	}
	return false, nil
}

// placesOfTest are the file as the plan writes it and, for a name without a folder, the task files of that name.
func placesOfTest(file string, files []string) []string {
	places := []string{file}
	if strings.Contains(file, "/") {
		return places
	}
	for _, f := range files {
		if f != file && path.Base(f) == file {
			places = append(places, f)
		}
	}
	return places
}

// filesOfTasks are all the files the tasks name.
func filesOfTasks(tasks []model.Task) []string {
	var files []string
	for _, t := range tasks {
		files = append(files, t.FilesTouched...)
	}
	return files
}

// holdsTest says whether a test's file holds it. A script that is one test goes by the name of its file. A case inside
// a test function is written Function/case, and only the function has to be found.
func holdsTest(text string, t schema.PlanTest) bool {
	if t.Name == t.File || t.Name == path.Base(t.File) {
		return strings.TrimSpace(text) != ""
	}
	name, _, _ := strings.Cut(t.Name, "/")
	return strings.Contains(text, strings.TrimSpace(name))
}

// testsPlannedFor are the tests that the plan gives to the task at work.
func (e *Engine) testsPlannedFor(ctx context.Context, c *chain) ([]schema.PlanTest, error) {
	all, err := e.plannedTests(ctx, c.eff.ID)
	if err != nil {
		return nil, err
	}
	tasks, err := e.deps.Store.ListTasks(ctx, c.eff.ID)
	if err != nil {
		return nil, err
	}
	return testsOfTask(tasks, c.task, all), nil
}

// addPlannedTestsCheck fails the report when a test the plan gives this task is not in the task's files.
func (e *Engine) addPlannedTestsCheck(ctx context.Context, c *chain, rep *verify.VerifyReport) error {
	mine, err := e.testsPlannedFor(ctx, c)
	if err != nil || len(mine) == 0 {
		return err
	}
	missing, err := missingTests(c.att.Worktree, mine, c.task.FilesTouched)
	if err != nil {
		return err
	}
	check := verify.Check{Name: checkPlannedTests, Pass: len(missing) == 0}
	for _, t := range missing {
		check.Details = append(check.Details, fmt.Sprintf("the test %q for requirement %s is not in %s", t.Name, t.Requirement, t.File))
	}
	rep.Checks = append(rep.Checks, check)
	rep.Finalize()
	return nil
}

// missingTestGaps are the planned tests the finished work still lacks, one gap for each file.
func (e *Engine) missingTestGaps(ctx context.Context, proj store.Project, effort int64) ([]schema.Gap, error) {
	tests, err := e.plannedTests(ctx, effort)
	if err != nil || len(tests) == 0 {
		return nil, err
	}
	_, merged, err := e.ensureIntegration(ctx, proj, effort)
	if err != nil {
		return nil, err
	}
	tasks, err := e.deps.Store.ListTasks(ctx, effort)
	if err != nil {
		return nil, err
	}
	missing, err := missingTests(merged, tests, filesOfTasks(tasks))
	if err != nil {
		return nil, err
	}
	var gaps []schema.Gap
	at := map[string]int{}
	for _, t := range missing {
		i, ok := at[t.File]
		if !ok {
			i = len(gaps)
			at[t.File] = i
			gaps = append(gaps, schema.Gap{Requirement: t.Requirement, Files: []string{t.File},
				Problem: "tests the plan names are missing from " + t.File, Evidence: "AF looked for each test by its name.", Fix: "Write these tests in " + t.File + ":"})
		}
		gaps[i].Fix += fmt.Sprintf("\n- %s (requirement %s): %s", t.Name, t.Requirement, t.Shows)
	}
	return gaps, nil
}
