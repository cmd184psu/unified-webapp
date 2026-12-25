package engine

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// A document that names a test sends its reader there. This file sees that the tests which a build's documents name
// are there at all. It knows Go's names only: other languages call their tests by plain sentences.

var (
	testInADocument = regexp.MustCompile(`\bTest[A-Z][A-Za-z0-9_]{2,}`)
	goTestFunction  = regexp.MustCompile(`(?m)^func (Test[A-Z][A-Za-z0-9_]*)\(`)
)

// documentTests are the tests a document names on the lines that a build added.
type documentTests struct {
	file  string
	tests []string
}

// testsDocumentsName reads them from the build's diff.
func testsDocumentsName(diff string) []documentTests {
	var out []documentTests
	file := ""
	for _, line := range strings.Split(diff, "\n") {
		if name, ok := strings.CutPrefix(line, "+++ "); ok {
			file = strings.TrimPrefix(strings.TrimSpace(name), "b/")
			continue
		}
		if !strings.HasPrefix(line, "+") || !strings.EqualFold(path.Ext(file), ".md") {
			continue
		}
		for _, test := range testInADocument.FindAllString(line, -1) {
			if len(out) == 0 || out[len(out)-1].file != file {
				out = append(out, documentTests{file: file})
			}
			last := &out[len(out)-1]
			if !slices.Contains(last.tests, test) {
				last.tests = append(last.tests, test)
			}
		}
	}
	return out
}

// citedTestGaps are the tests that the finished work's documents name and nobody wrote, one gap for each document.
func (e *Engine) citedTestGaps(ctx context.Context, c finalCheck) ([]schema.Gap, error) {
	branch, merged, err := e.ensureIntegration(ctx, c.proj, c.ef.ID)
	if err != nil || c.ef.BaseCommit == "" {
		return nil, err
	}
	diff, err := e.deps.Git.DiffRefs(ctx, c.proj.RepoPath, c.ef.BaseCommit, branch, 0)
	if err != nil {
		return nil, err
	}
	named := testsDocumentsName(diff)
	if len(named) == 0 {
		return nil, nil
	}
	files, err := e.deps.Git.FilesAt(ctx, c.proj.RepoPath, branch)
	if err != nil {
		return nil, err
	}
	have, err := goTestsIn(merged, files)
	if err != nil || len(have) == 0 {
		return nil, err
	}
	asked, err := e.documentsAskedAbout(ctx, c.ef.ID)
	if err != nil {
		return nil, err
	}
	var gaps []schema.Gap
	for _, d := range named {
		missing := namesNoTest(d.tests, have)
		if len(missing) > 0 && !slices.Contains(asked, d.file) {
			gaps = append(gaps, citedTestGap(d.file, missing))
		}
	}
	return gaps, nil
}

func citedTestGap(file string, missing []string) schema.Gap {
	return schema.Gap{Requirement: file, Files: []string{file},
		Problem:  "it names tests that do not exist: " + strings.Join(missing, ", "),
		Evidence: "AF looked for a test function of each name in the whole project.",
		Fix: "For each name, find the test that really shows what the document says there, and name that one. When there is none, take the name out; do not write a test only to have the name. " +
			"A name that belongs to another project may stay, with a word on whose it is.",
	}
}

// goTestsIn are the names of the Go tests in these files under dir.
func goTestsIn(dir string, files []string) ([]string, error) {
	var out []string
	for _, f := range files {
		if !strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			return nil, err
		}
		for _, m := range goTestFunction.FindAllStringSubmatch(string(b), -1) {
			out = append(out, m[1])
		}
	}
	return out, nil
}

// namesNoTest are the names that no test has. The beginning of a name counts too: documents write TestLoan* for a
// whole group.
func namesNoTest(names, tests []string) []string {
	var out []string
	for _, name := range names {
		found := false
		for _, test := range tests {
			found = found || strings.HasPrefix(test, name)
		}
		if !found {
			out = append(out, name)
		}
	}
	return out
}

// documentsAskedAbout are the documents an earlier round already asked about: a name can stand there for a good reason.
func (e *Engine) documentsAskedAbout(ctx context.Context, effort int64) ([]string, error) {
	rounds, err := e.effortEvents(ctx, effort, eventAcceptanceFound)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ev := range rounds {
		var d struct{ Gaps []schema.Gap }
		if err := json.Unmarshal([]byte(ev.DetailJSON), &d); err != nil {
			return nil, err
		}
		for _, g := range d.Gaps {
			out = append(out, g.Requirement)
		}
	}
	return out, nil
}
