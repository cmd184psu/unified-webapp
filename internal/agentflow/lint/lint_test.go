package lint

import (
	"fmt"
	"strings"
	"testing"
)

func TestLintDiffEntryPointPassing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\n" +
		"new file mode 100644\n" +
		"--- /dev/null\n" +
		"+++ b/a.go\n" +
		"@@ -0,0 +1,3 @@\n" +
		"+package main\n" +
		"+\n" +
		"+func f() {}\n"
	got := LintDiff(diff)
	if len(got) != 0 {
		t.Fatalf("expected no findings, got %+v", got)
	}
}

func TestLintDiffEntryPointFailing(t *testing.T) {
	var b strings.Builder
	b.WriteString("diff --git a/a.go b/a.go\n")
	b.WriteString("new file mode 100644\n")
	b.WriteString("--- /dev/null\n")
	b.WriteString("+++ b/a.go\n")
	added := 64
	fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", added)
	b.WriteString("+package main\n")
	b.WriteString("+\n")
	b.WriteString("+func f() {\n")
	for i := 0; i < 60; i++ {
		b.WriteString("+\t_ = 1\n")
	}
	b.WriteString("+}\n")
	got := LintDiff(b.String())
	if len(got) == 0 {
		t.Fatalf("expected findings, got none")
	}
	if got[0].Rule != "long-function" {
		t.Fatalf("expected long-function, got %+v", got)
	}
	if got[0].File != "a.go" && got[0].Path != "a.go" {
		t.Fatalf("bad file: %+v", got[0])
	}
	if got[0].Line != 3 {
		t.Fatalf("bad line: %+v", got[0])
	}
}

func TestLintDiffEntryPointAlias(t *testing.T) {
	diff := "diff --git a/a.ts b/a.ts\n" +
		"new file mode 100644\n" +
		"--- /dev/null\n" +
		"+++ b/a.ts\n" +
		"@@ -0,0 +1,1 @@\n" +
		"+const x = \"\";\n"
	got := LintDiff(diff)
	_ = got
}

func TestLintDiffEntryPointDuplicateHandler(t *testing.T) {
	diff := "diff --git a/a.tsx b/a.tsx\n" +
		"new file mode 100644\n" +
		"--- /dev/null\n" +
		"+++ b/a.tsx\n" +
		"@@ -0,0 +1,3 @@\n" +
		"+export function Cmp() {\n" +
		"+  return <><button onClick={handleClick}>A</button><button onClick={handleClick}>B</button></>;\n" +
		"+}\n"
	got := LintDiff(diff)
	if len(got) == 0 {
		t.Fatalf("expected findings, got none")
	}
	if got[0].Rule != "duplicate-handler" {
		t.Fatalf("expected duplicate-handler, got %+v", got)
	}
	if got[0].File != "a.tsx" && got[0].Path != "a.tsx" {
		t.Fatalf("bad file: %+v", got[0])
	}
}

// --- per-rule diff tests ---

func TestLintDiffTooManyParametersPassing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,3 @@\n+package main\n+\n+func f(a, b int) {}\n"
	got := LintDiff(diff)
	if len(got) != 0 {
		t.Fatalf("expected no findings, got %+v", got)
	}
}

func TestLintDiffTooManyParametersFailing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,3 @@\n+package main\n+\n+func f(a, b, c, d, e, f, g int) {}\n"
	got := LintDiff(diff)
	if len(got) == 0 || got[0].Rule != "too-many-parameters" {
		t.Fatalf("expected too-many-parameters, got %+v", got)
	}
	if got[0].File != "a.go" && got[0].Path != "a.go" {
		t.Fatalf("bad file: %+v", got[0])
	}
}

func TestLintDiffLongClosurePassing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,5 @@\n+package main\n+\n+func f() {\n+\t_ = func() { _ = 1 }\n+}\n"
	got := LintDiff(diff)
	// closure spans 1 line, ok
	for _, v := range got {
		if v.Rule == "long-closure" {
			t.Fatalf("unexpected long-closure: %+v", got)
		}
	}
}

func TestLintDiffLongClosureFailing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,6 @@\n+package main\n+\n+func f() {\n+\t_ = func() {\n+\t\t_ = 1\n+\t\t_ = 2\n+\t\t_ = 3\n+\t\t_ = 4\n+\t}\n+}\n"
	got := LintDiff(diff)
	found := false
	for _, v := range got {
		if v.Rule == "long-closure" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected long-closure, got %+v", got)
	}
}

func TestLintDiffLongStringLiteralPassing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,3 @@\n+package main\n+\n+var s = \"hi\"\n"
	got := LintDiff(diff)
	if len(got) != 0 {
		t.Fatalf("expected no findings, got %+v", got)
	}
}

func TestLintDiffLongStringLiteralFailing(t *testing.T) {
	long := strings.Repeat("x", 201)
	diff := "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,3 @@\n+package main\n+\n+var s = \"" + long + "\"\n"
	got := LintDiff(diff)
	if len(got) == 0 || got[0].Rule != "long-string-literal" {
		t.Fatalf("expected long-string-literal, got %+v", got)
	}
}

func TestLintDiffVariadicAnyParamsPassing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,3 @@\n+package main\n+\n+func f(x int) {}\n"
	got := LintDiff(diff)
	for _, v := range got {
		if v.Rule == "variadic-any-params" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffVariadicAnyParamsFailing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,3 @@\n+package main\n+\n+func f(x ...any) {}\n"
	got := LintDiff(diff)
	if len(got) == 0 {
		t.Fatalf("expected findings, got none")
	}
	found := false
	for _, v := range got {
		if v.Rule == "variadic-any-params" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected variadic-any-params, got %+v", got)
	}
}

func TestLintDiffTestHarnessGlobalPassing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,5 @@\n+package main\n+\n+func f() {\n+\tx := 1\n+\t_ = x\n+}\n"
	got := LintDiff(diff)
	for _, v := range got {
		if v.Rule == "test-harness-global" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffTestHarnessGlobalFailing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,5 @@\n+package main\n+\n+func f() {\n+\tdocument := 1\n+\t_ = document\n+}\n"
	// assignment target must be global/document/window; use direct fact instead
	facts := FileFacts{Path: "a.go", Functions: []Function{{StartLine: 1, Assigned: []string{"document"}}}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "test-harness-global" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected test-harness-global, got %+v", got)
	}
	_ = diff
}

func TestLintDiffAffixLiteralListsPassing(t *testing.T) {
	facts := FileFacts{Path: "a.go", StringLiterals: []StringLiteral{{Value: "abc", Line: 1}, {Value: "def", Line: 2}}}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "affix-literal-lists" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffAffixLiteralListsFailing(t *testing.T) {
	facts := FileFacts{Path: "a.go", AffixLiterals: []string{"x"}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "affix-literal-lists" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected affix-literal-lists, got %+v", got)
	}
}

func TestLintDiffMultiShapeRetryPassing(t *testing.T) {
	facts := FileFacts{Path: "a.go"}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "multi-shape-retry" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffMultiShapeRetryFailing(t *testing.T) {
	facts := FileFacts{Path: "a.go", Retries: []string{"r"}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "multi-shape-retry" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected multi-shape-retry, got %+v", got)
	}
}

func TestLintDiffAlertConfirmPromptPassing(t *testing.T) {
	diff := "diff --git a/a.ts b/a.ts\nnew file mode 100644\n--- /dev/null\n+++ b/a.ts\n@@ -0,0 +1,3 @@\n+export function f() { console.log(\"hi\"); }\n"
	got := LintDiff(diff)
	for _, v := range got {
		if v.Rule == "alert-confirm-prompt" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffAlertConfirmPromptFailing(t *testing.T) {
	diff := "diff --git a/a.ts b/a.ts\nnew file mode 100644\n--- /dev/null\n+++ b/a.ts\n@@ -0,0 +1,3 @@\n+export function f() { alert(\"hi\"); }\n"
	got := LintDiff(diff)
	found := false
	for _, v := range got {
		if v.Rule == "alert-confirm-prompt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected alert-confirm-prompt, got %+v", got)
	}
}

func TestLintDiffCheckboxPassing(t *testing.T) {
	facts := FileFacts{Path: "a.tsx", Controls: []Control{{Kind: "button", Line: 1}}}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "checkbox" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffCheckboxFailing(t *testing.T) {
	facts := FileFacts{Path: "a.tsx", Controls: []Control{{Kind: "checkbox", Line: 1}}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "checkbox" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected checkbox, got %+v", got)
	}
}

func TestLintDiffTwoWordButtonLabelPassing(t *testing.T) {
	facts := FileFacts{Path: "a.tsx", Controls: []Control{{Kind: "button", Label: "Save Now", Line: 1}}}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "two-word-button-label" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffTwoWordButtonLabelFailing(t *testing.T) {
	facts := FileFacts{Path: "a.tsx", Controls: []Control{{Kind: "button", Label: "Save Progress Now", Line: 1}}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "two-word-button-label" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected two-word-button-label, got %+v", got)
	}
}

func TestLintDiffLongFilePassing(t *testing.T) {
	facts := FileFacts{Path: "a.go", Lines: 10}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "1000-line-file" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffLongFileFailing(t *testing.T) {
	facts := FileFacts{Path: "a.go", Lines: 1001}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "1000-line-file" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected 1000-line-file, got %+v", got)
	}
}

func TestLintDiffStyleAttributePassing(t *testing.T) {
	facts := FileFacts{Path: "a.tsx"}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "style-attribute" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffStyleAttributeFailing(t *testing.T) {
	facts := FileFacts{Path: "a.tsx", StyleAttributes: []string{"color:red"}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "style-attribute" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected style-attribute, got %+v", got)
	}
}

func TestLintDiffSingleCallWrapperPassing(t *testing.T) {
	facts := FileFacts{Path: "a.go", Functions: []Function{{StartLine: 1, Calls: []string{"a", "b"}}}}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "single-call-wrapper" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffSingleCallWrapperFailing(t *testing.T) {
	facts := FileFacts{Path: "a.go", Functions: []Function{{StartLine: 1, Calls: []string{"a"}}}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "single-call-wrapper" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected single-call-wrapper, got %+v", got)
	}
}

func TestLintDiffCallChainsPassing(t *testing.T) {
	facts := FileFacts{Path: "a.go"}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "call-chains" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffCallChainsFailing(t *testing.T) {
	facts := FileFacts{Path: "a.go", CallExpressions: []CallExpression{{Callee: "arr.map(x).filter(y).reduce(z)", Line: 1}}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "call-chains" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected call-chains, got %+v", got)
	}
}

func TestLintDiffNestedTernaryPassing(t *testing.T) {
	facts := FileFacts{Path: "a.ts"}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "nested-ternary" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffNestedTernaryFailing(t *testing.T) {
	facts := FileFacts{Path: "a.ts", NestedTernaryCount: 1}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "nested-ternary" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected nested-ternary, got %+v", got)
	}
}

func TestLintDiffReducePassing(t *testing.T) {
	diff := "diff --git a/a.ts b/a.ts\nnew file mode 100644\n--- /dev/null\n+++ b/a.ts\n@@ -0,0 +1,3 @@\n+export function f() { return arr.map(x => x); }\n"
	got := LintDiff(diff)
	for _, v := range got {
		if v.Rule == "reduce" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffReduceFailing(t *testing.T) {
	diff := "diff --git a/a.ts b/a.ts\nnew file mode 100644\n--- /dev/null\n+++ b/a.ts\n@@ -0,0 +1,3 @@\n+export function f() { return arr.reduce((a, b) => a + b); }\n"
	got := LintDiff(diff)
	found := false
	for _, v := range got {
		if v.Rule == "reduce" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected reduce, got %+v", got)
	}
}

func TestLintDiffClosureAsArgumentPassing(t *testing.T) {
	facts := FileFacts{Path: "a.ts"}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "closure-as-argument" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffClosureAsArgumentFailing(t *testing.T) {
	facts := FileFacts{Path: "a.ts", ClosureAsArguments: 1}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "closure-as-argument" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected closure-as-argument, got %+v", got)
	}
}

func TestLintDiffPackageGlobalAssignmentPassing(t *testing.T) {
	facts := FileFacts{Path: "a.go"}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "package-global-assignment" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffPackageGlobalAssignmentFailing(t *testing.T) {
	facts := FileFacts{Path: "a.go", PackageGlobals: []string{"X"}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "package-global-assignment" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected package-global-assignment, got %+v", got)
	}
}

func TestLintDiffLockDisciplinePassing(t *testing.T) {
	facts := FileFacts{Path: "a.go", Functions: []Function{{StartLine: 1, Calls: []string{"lock", "unlock"}}}}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "lock-discipline" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffLockDisciplineFailing(t *testing.T) {
	facts := FileFacts{Path: "a.go", LockIssues: []string{"x"}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "lock-discipline" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected lock-discipline, got %+v", got)
	}
}

func TestLintDiffExportedAliasPassing(t *testing.T) {
	facts := FileFacts{Path: "a.go"}
	got := Lint(facts)
	for _, v := range got {
		if v.Rule == "exported-alias" {
			t.Fatalf("unexpected: %+v", got)
		}
	}
}

func TestLintDiffExportedAliasFailing(t *testing.T) {
	facts := FileFacts{Path: "a.go", Aliases: []string{"Foo = Bar"}}
	got := Lint(facts)
	found := false
	for _, v := range got {
		if v.Rule == "exported-alias" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected exported-alias, got %+v", got)
	}
}
