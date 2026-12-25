package model

import "testing"

func TestIsTestFile(t *testing.T) {
	for p, want := range map[string]bool{
		"src/rules/peace_test.go":              true,
		"src/rules/peace.go":                   false,
		"web/app/js/board.test.ts":             true,
		"web/app/js/board.ts":                  false,
		"web/app/js/x.spec.js":                 true,
		"scripts/test-popup.js":                true,
		"scripts/popup-test.mjs":               true,
		"scripts/popup_test.cjs":               true,
		"scripts/contest.js":                   false,
		"scripts/latest-popup.js":              false,
		"tools/test_parse.py":                  true,
		"tools/parse_test.py":                  true,
		"tools/testing.py":                     false,
		"EngineTests/CombatTests.cs":           true,
		"EngineTests/Helpers/Fixture.cs":       true,
		"Engine/Combat.cs":                     false,
		"Engine/Contest.cs":                    false,
		"QueryCiv3/QueryCiv3.Tests/SavTest.cs": true,
		"go.mod":                               false,
	} {
		if got := IsTestFile(p); got != want {
			t.Errorf("IsTestFile(%q) = %v, want %v", p, got, want)
		}
	}
}

// T3: a file's own test is the one beside it, or in a test folder, with the same name.
func TestIsOwnTest(t *testing.T) {
	cases := []struct {
		test, code string
		want       bool
	}{
		{"static/app.test.js", "static/app.js", true},
		{"static/index.test.js", "static/index.html", true},
		{"rules/truce_test.go", "rules/truce.go", true},
		{"pkg/test_loans.py", "pkg/loans.py", true},
		{"tests/test_loans.py", "pkg/loans.py", true},
		{"scripts/test-popup.js", "scripts/popup.js", true},
		{"scripts/popup-test.js", "scripts/popup.js", true},
		{"static/app.test.js", "static/index.html", false},
		{"other/app.test.js", "static/app.js", false},
		{"rules/truce.go", "rules/truce.go", false},
		{"rules/truce_test.go", "rules/truce_test.go", false},
	}
	for _, c := range cases {
		if got := IsOwnTest(c.test, c.code); got != c.want {
			t.Errorf("IsOwnTest(%s, %s) = %v, want %v", c.test, c.code, got, c.want)
		}
	}
}

func TestIsTestData(t *testing.T) {
	for p, want := range map[string]bool{
		"src/engine/testdata/turn.json": true, "web/__snapshots__/page.snap": true, "fixtures/a.txt": true,
		"src/testdata.go": false, "data/rules.json": false, "main.go": false,
	} {
		if got := IsTestData(p); got != want {
			t.Errorf("IsTestData(%q) = %v, want %v", p, got, want)
		}
	}
}
