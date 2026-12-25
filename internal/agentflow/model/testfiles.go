package model

import (
	"path"
	"slices"
	"strings"
)

// IsTestFile reports whether p (a repository-relative path) is a test file that sits next to the
// code it tests: Go's *_test.go, *.test.*, *.spec.* and the other names Node runs as tests (test-*,
// *-test, *_test) for JavaScript and TypeScript, Python's test_*.py and *_test.py, and C# test files
// (*Tests.cs, *Test.cs, or any .cs file in a directory whose name ends in Tests).
//
// Such a file is shared, not owned (AF-13): many tasks add tests to the same package's test
// file, and they are ordered by the merge stage, not by depends_on. The scope check and the
// compiler's shared-file rule leave them out.
func IsTestFile(p string) bool {
	p = path.Clean(strings.ReplaceAll(p, "\\", "/"))
	base := path.Base(p)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	switch ext {
	case ".go":
		return strings.HasSuffix(stem, "_test")
	case ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".mts":
		return strings.HasPrefix(stem, "test-") || hasAnySuffix(stem, ".test", ".spec", "-test", "_test")
	case ".py":
		return strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test")
	case ".cs":
		if strings.HasSuffix(stem, "Tests") || strings.HasSuffix(stem, "Test") {
			return true
		}
		for _, dir := range strings.Split(path.Dir(p), "/") {
			if strings.HasSuffix(dir, "Tests") {
				return true
			}
		}
	}
	return false
}

func hasAnySuffix(s string, suffixes ...string) bool {
	for _, suffix := range suffixes {
		if strings.HasSuffix(s, suffix) {
			return true
		}
	}
	return false
}

// IsOwnTest reports whether test is the test of the file code: it has the same name and lies beside it or
// in a folder for tests. The two belong to one task (T3).
func IsOwnTest(test, code string) bool {
	if !IsTestFile(test) || IsTestFile(code) || testedName(test) != testedName(code) {
		return false
	}
	dir := path.Dir(path.Clean(test))
	return dir == path.Dir(path.Clean(code)) || strings.Contains(strings.ToLower(path.Base(dir)), "test")
}

// testedName is a file's name without its ending and without what marks it as a test.
func testedName(p string) string {
	base := path.Base(p)
	name := strings.TrimSuffix(base, path.Ext(base))
	if !IsTestFile(p) {
		return name
	}
	for _, mark := range []string{"_test", "-test", ".test", ".spec", "Tests", "Test"} {
		name = strings.TrimSuffix(name, mark)
	}
	return strings.TrimPrefix(strings.TrimPrefix(name, "test_"), "test-")
}

// testDataFolders hold what tests read or compare with: recorded results, sample files. One run of a program writes
// them again, so they belong to the task that changes the result.
var testDataFolders = []string{"testdata", "fixtures", "__snapshots__"}

// IsTestData reports whether a path lies in a folder for the data of tests.
func IsTestData(p string) bool {
	for _, folder := range strings.Split(path.Dir(path.Clean(p)), "/") {
		if slices.Contains(testDataFolders, folder) {
			return true
		}
	}
	return false
}
