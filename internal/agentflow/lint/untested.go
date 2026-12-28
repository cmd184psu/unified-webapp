package lint

import (
	"regexp"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// RuleUntested is the owner's hard rule of 28 December 2026: every function that is built has a test that matches it.
const RuleUntested = "untested-function"

// Folder is what stands around a changed file: the code of its folder before the change, and the tests there are now.
type Folder struct {
	Before []byte
	Tests  []byte
}

// startNames are called by the language itself; a test cannot call them.
var startNames = []string{"main", "init", "constructor"}

// Untested are the functions a change adds to a file that no test names. A function that was in the folder before is not
// built now, also when it moved to another file.
func Untested(file string, after []byte, around Folder) []Violation {
	extractor := ExtractorForPath(file)
	if extractor == nil || model.IsTestFile(file) || Generated(after) {
		return nil
	}
	facts, err := extractor.Extract(file, after)
	if err != nil {
		return nil // the check for syntax says so
	}
	var out []Violation
	for _, fn := range facts.Functions {
		if fn.Name == "" || slices.Contains(startNames, fn.Name) || isDefinedIn(fn.Name, around.Before) || isNamedIn(fn.Name, around.Tests) {
			continue
		}
		out = append(out, Violation{Path: file, File: file, Line: fn.StartLine, Rule: RuleUntested,
			Message: fn.Name + " has no test. Write one that calls it, and see it fail before the function is there"})
	}
	return out
}

func isDefinedIn(name string, code []byte) bool {
	n := regexp.QuoteMeta(name)
	defined := regexp.MustCompile(`(?m)^(func (\([^)]*\) )?` + n + `\b|.*\bfunction\*? ` + n + `\b|\s+((public|private|protected|static|async|get|set) )*` + n + `\([^;]*\{)`)
	return defined.Match(code)
}

func isNamedIn(name string, tests []byte) bool {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).Match(tests)
}
