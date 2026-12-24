package lint

import "testing"

// ruleFixture is one flagged/unflagged pair (or group) for a single rule.
type ruleFixtureCase struct {
	name  string
	facts FileFacts
	want  bool // true = should be flagged
}

type ruleFixtureGroup struct {
	rule string
	list []ruleFixtureCase
}

// ruleFixtureGroups holds every per-rule fixture table.
var ruleFixtureGroups = []ruleFixtureGroup{
	{"long-function", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Functions: []Function{{StartLine: 1, EndLine: 62}}}, true},
		{"unflagged", FileFacts{Path: "a.go", Functions: []Function{{StartLine: 1, EndLine: 5}}}, false},
	}},
	{"too-many-parameters", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Functions: []Function{{Parameters: []string{"a", "b", "c", "d", "e", "f", "g"}, StartLine: 1, EndLine: 2}}}, true},
		{"unflagged", FileFacts{Path: "a.go", Functions: []Function{{Parameters: []string{"a", "b"}, StartLine: 1, EndLine: 2}}}, false},
	}},
	{"long-closure", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Closures: []Closure{{StartLine: 1, EndLine: 25, Callee: "foo"}}}, true},
		{"unflagged-allowed", FileFacts{Path: "a.ts", Closures: []Closure{{StartLine: 1, EndLine: 25, Callee: "sort.Slice"}}}, false},
		{"unflagged", FileFacts{Path: "a.go", Closures: []Closure{{StartLine: 1, EndLine: 3}}}, false},
	}},
	{"long-string-literal", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", StringLiterals: []StringLiteral{{Length: 201, Line: 4}}}, true},
		{"unflagged", FileFacts{Path: "a.go", StringLiterals: []StringLiteral{{Length: 2, Line: 1}}}, false},
	}},
	{"too-many-calls", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Functions: []Function{{Calls: make([]string, 21), StartLine: 1, EndLine: 2}}}, true},
		{"unflagged", FileFacts{Path: "a.go", Functions: []Function{{Calls: make([]string, 3), StartLine: 1, EndLine: 2}}}, false},
	}},
	{"too-many-assignments", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Functions: []Function{{Assigned: make([]string, 16), StartLine: 1, EndLine: 2}}}, true},
		{"unflagged", FileFacts{Path: "a.go", Functions: []Function{{Assigned: []string{"a", "b"}, StartLine: 1, EndLine: 2}}}, false},
	}},
	{"exported-alias", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Aliases: []string{"Foo = Bar"}}, true},
		{"unflagged", FileFacts{Path: "a.go"}, false},
	}},
	{"variadic-any-params", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Functions: []Function{{Parameters: []string{"x ...any"}, StartLine: 1, EndLine: 2}}}, true},
		{"unflagged", FileFacts{Path: "a.go", Functions: []Function{{Parameters: []string{"x int"}, StartLine: 1, EndLine: 2}}}, false},
	}},
	{"test-harness-global", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Functions: []Function{{Assigned: []string{"document"}, StartLine: 1, EndLine: 2}}}, true},
		{"unflagged", FileFacts{Path: "a.go", Functions: []Function{{Assigned: []string{"x"}, StartLine: 1, EndLine: 2}}}, false},
	}},
	{"affix-literal-lists", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", AffixLiterals: []string{"x"}}, true},
		{"unflagged", FileFacts{Path: "a.go"}, false},
	}},
	{"multi-shape-retry", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Retries: []string{"r"}}, true},
		{"unflagged", FileFacts{Path: "a.go"}, false},
	}},
	{"alert-confirm-prompt", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.ts", CallExpressions: []CallExpression{{Callee: "alert", Line: 1}}}, true},
		{"unflagged", FileFacts{Path: "a.ts", CallExpressions: []CallExpression{{Callee: "console.log", Line: 1}}}, false},
	}},
	{"checkbox", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.tsx", Controls: []Control{{Kind: "checkbox", Line: 1}}}, true},
		{"unflagged", FileFacts{Path: "a.tsx", Controls: []Control{{Kind: "button", Line: 1}}}, false},
	}},
	{"two-word-button-label", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.tsx", Controls: []Control{{Kind: "button", Label: "Save Progress Now", Line: 1}}}, true},
		{"unflagged", FileFacts{Path: "a.tsx", Controls: []Control{{Kind: "button", Label: "Save Now", Line: 1}}}, false},
	}},
	{"1000-line-file", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Lines: 1001}, true},
		{"unflagged", FileFacts{Path: "a.go", Lines: 10}, false},
	}},
	{"style-attribute", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.tsx", StyleAttributes: []string{"color:red"}}, true},
		{"unflagged", FileFacts{Path: "a.tsx"}, false},
	}},
	{"single-call-wrapper", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", Functions: []Function{{Parameters: []string{"x int"}, Calls: []string{"foo"}, Arguments: []string{"x"}, StartLine: 1, EndLine: 2}}}, true},
		{"flagged-noparams", FileFacts{Path: "a.go", Functions: []Function{{Calls: []string{"foo"}, StartLine: 1, EndLine: 2}}}, true},
		{"unflagged-multicall", FileFacts{Path: "a.go", Functions: []Function{{Parameters: []string{"x int"}, Calls: []string{"foo", "bar"}, StartLine: 1, EndLine: 2}}}, false},
		{"unflagged-conversion", FileFacts{Path: "a.go", Functions: []Function{{Parameters: []string{"x int"}, Calls: []string{"foo"}, Arguments: []string{"int(x)"}, StartLine: 1, EndLine: 2}}}, false},
		{"unflagged-fixedarg", FileFacts{Path: "a.go", Functions: []Function{{Parameters: []string{"x int"}, Calls: []string{"foo"}, Arguments: []string{"x", "0"}, StartLine: 1, EndLine: 2}}}, false},
		{"unflagged-errorwrap", FileFacts{Path: "a.go", Functions: []Function{{Parameters: []string{"x int"}, Calls: []string{"foo"}, Arguments: []string{"x"}, Assigned: []string{"err"}, StartLine: 1, EndLine: 2}}}, false},
	}},
	{"call-chains", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.ts", CallExpressions: []CallExpression{{Callee: "arr.map(x).filter(y).reduce(z)", Line: 1}}}, true},
		{"flagged-simple", FileFacts{Path: "a.go", CallChains: []string{"arr.map.filter.reduce"}}, true},
		{"unflagged-ordinary", FileFacts{Path: "a.go", CallExpressions: []CallExpression{{Callee: "a.b.c", Line: 1}}}, false},
		{"unflagged-builder", FileFacts{Path: "a.go", CallExpressions: []CallExpression{{Callee: "b.withX().withY().build()", Line: 1}}}, false},
		{"unflagged-short", FileFacts{Path: "a.go", CallExpressions: []CallExpression{{Callee: "arr.map(x).filter(y)", Line: 1}}}, false},
	}},
	{"nested-ternary", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.ts", NestedTernaryCount: 1}, true},
		{"unflagged", FileFacts{Path: "a.ts"}, false},
	}},
	{"reduce", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.ts", CallExpressions: []CallExpression{{Callee: "reduce", Line: 1}}}, true},
		{"unflagged", FileFacts{Path: "a.ts", CallExpressions: []CallExpression{{Callee: "map", Line: 1}}}, false},
	}},
	{"closure-as-argument", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.ts", ClosureAsArguments: 1}, true},
		{"unflagged", FileFacts{Path: "a.ts"}, false},
	}},
	{"package-global-assignment", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", PackageGlobals: []string{"X"}}, true},
		{"unflagged", FileFacts{Path: "a.go"}, false},
	}},
	{"lock-discipline", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.go", LockIssues: []string{"x"}}, true},
		{"unflagged", FileFacts{Path: "a.go", Functions: []Function{{Calls: []string{"lock", "unlock"}, StartLine: 1, EndLine: 2}}}, false},
	}},
	{"duplicate-handler", []ruleFixtureCase{
		{"flagged", FileFacts{Path: "a.tsx", Controls: []Control{{Handler: "h", Line: 1}, {Handler: "h", Line: 2}}}, true},
		{"unflagged", FileFacts{Path: "a.tsx", Controls: []Control{{Handler: "a", Line: 1}, {Handler: "b", Line: 2}}}, false},
	}},
}

// ruleByName maps a rule name to its implementation so fixture tables can
// exercise each rule in isolation.
func ruleByName(name string) Rule {
	switch name {
	case "long-function":
		return ruleLongFunction
	case "too-many-parameters":
		return ruleTooManyParameters
	case "long-closure":
		return ruleLongClosure
	case "long-string-literal":
		return ruleLongStringLiteral
	case "too-many-calls":
		return ruleTooManyCalls
	case "too-many-assignments":
		return ruleTooManyAssignments
	case "exported-alias":
		return ruleExportedAlias
	case "variadic-any-params":
		return ruleVariadicAnyParams
	case "test-harness-global":
		return ruleTestHarnessGlobal
	case "affix-literal-lists":
		return ruleAffixLiteralLists
	case "multi-shape-retry":
		return ruleMultiShapeRetry
	case "alert-confirm-prompt":
		return ruleAlertConfirmPrompt
	case "checkbox":
		return ruleCheckbox
	case "two-word-button-label":
		return ruleTwoWordButtonLabel
	case "1000-line-file":
		return ruleLongFile
	case "style-attribute":
		return ruleStyleAttribute
	case "single-call-wrapper":
		return ruleSingleCallWrapper
	case "call-chains":
		return ruleCallChains
	case "nested-ternary":
		return ruleNestedTernary
	case "reduce":
		return ruleReduce
	case "closure-as-argument":
		return ruleClosureAsArgument
	case "package-global-assignment":
		return rulePackageGlobalAssignment
	case "lock-discipline":
		return ruleLockDiscipline
	case "duplicate-handler":
		return ruleDuplicateHandler
	}
	return nil
}

func TestRulesFixtures(t *testing.T) {
	for _, tc := range ruleFixtureGroups {
		rule := ruleByName(tc.rule)
		if rule == nil {
			t.Fatalf("unknown rule %s", tc.rule)
		}
		for _, c := range tc.list {
			got := rule(c.facts)
			flagged := len(got) > 0
			if flagged != c.want {
				t.Errorf("rule %s case %s: got flagged=%v want %v (%+v)", tc.rule, c.name, flagged, c.want, got)
			}
		}
	}
}
