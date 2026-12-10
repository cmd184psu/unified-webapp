package lint

import "testing"

func TestRulesLongFunctionPassingGo(t *testing.T) {
	facts := FileFacts{Path: "a.go", Language: "go", Functions: []Function{{Name: "f", StartLine: 1, EndLine: 5}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesLongFunctionFailingGo(t *testing.T) {
	facts := FileFacts{Path: "a.go", Language: "go", Functions: []Function{{Name: "f", StartLine: 1, EndLine: 62}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "long-function" {
		t.Fatalf("expected long-function, got %+v", got)
	}
	if got[0].File != "a.go" || got[0].Line != 1 {
		t.Fatalf("bad location: %+v", got[0])
	}
}
func TestRulesLongFunctionPassingTS(t *testing.T) {
	facts := FileFacts{Path: "a.ts", Language: "typescript", Functions: []Function{{Name: "f", StartLine: 1, EndLine: 5}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesLongFunctionFailingTS(t *testing.T) {
	facts := FileFacts{Path: "a.ts", Language: "typescript", Functions: []Function{{Name: "f", StartLine: 1, EndLine: 62}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "long-function" {
		t.Fatalf("expected long-function, got %+v", got)
	}
}

func TestRulesTooManyParamsPassingGo(t *testing.T) {
	facts := FileFacts{Path: "a.go", Language: "go", Functions: []Function{{Name: "f", Parameters: []string{"a int", "b int"}, StartLine: 1, EndLine: 2}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesTooManyParamsFailingGo(t *testing.T) {
	facts := FileFacts{Path: "a.go", Language: "go", Functions: []Function{{Name: "f", Parameters: []string{"a", "b", "c", "d", "e", "f", "g"}, StartLine: 1, EndLine: 2}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "too-many-parameters" {
		t.Fatalf("expected too-many-parameters, got %+v", got)
	}
}
func TestRulesTooManyParamsPassingTS(t *testing.T) {
	facts := FileFacts{Path: "a.ts", Language: "typescript", Functions: []Function{{Name: "f", Parameters: []string{"a", "b"}, StartLine: 1, EndLine: 2}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesTooManyParamsFailingTS(t *testing.T) {
	facts := FileFacts{Path: "a.ts", Language: "typescript", Functions: []Function{{Name: "f", Parameters: []string{"a", "b", "c", "d", "e", "f", "g"}, StartLine: 1, EndLine: 2}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "too-many-parameters" {
		t.Fatalf("expected too-many-parameters, got %+v", got)
	}
}

func TestRulesLongClosurePassingGo(t *testing.T) {
	facts := FileFacts{Path: "a.go", Language: "go", Closures: []Closure{{StartLine: 1, EndLine: 3}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesLongClosureFailingGo(t *testing.T) {
	facts := FileFacts{Path: "a.go", Language: "go", Closures: []Closure{{StartLine: 1, EndLine: 25}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "long-closure" {
		t.Fatalf("expected long-closure, got %+v", got)
	}
}
func TestRulesLongClosurePassingTS(t *testing.T) {
	facts := FileFacts{Path: "a.ts", Language: "typescript", Closures: []Closure{{StartLine: 1, EndLine: 3}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesLongClosureFailingTS(t *testing.T) {
	facts := FileFacts{Path: "a.ts", Language: "typescript", Closures: []Closure{{StartLine: 1, EndLine: 25}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "long-closure" {
		t.Fatalf("expected long-closure, got %+v", got)
	}
}

func TestRulesLongStringPassingGo(t *testing.T) {
	facts := FileFacts{Path: "a.go", Language: "go", StringLiterals: []StringLiteral{{Value: "hi", Length: 2, Line: 1}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesLongStringFailingGo(t *testing.T) {
	facts := FileFacts{Path: "a.go", Language: "go", StringLiterals: []StringLiteral{{Value: "x", Length: 201, Line: 4}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "long-string-literal" {
		t.Fatalf("expected long-string-literal, got %+v", got)
	}
}
func TestRulesLongStringPassingTS(t *testing.T) {
	facts := FileFacts{Path: "a.ts", Language: "typescript", StringLiterals: []StringLiteral{{Value: "hi", Length: 2, Line: 1}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesLongStringFailingTS(t *testing.T) {
	facts := FileFacts{Path: "a.ts", Language: "typescript", StringLiterals: []StringLiteral{{Value: "x", Length: 201, Line: 4}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "long-string-literal" {
		t.Fatalf("expected long-string-literal, got %+v", got)
	}
}
func TestRulesLongStringPassingCSS(t *testing.T) {
	facts := FileFacts{Path: "a.css", Language: "css", StringLiterals: []StringLiteral{{Value: "hi", Length: 2, Line: 1}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesLongStringFailingCSS(t *testing.T) {
	facts := FileFacts{Path: "a.css", Language: "css", StringLiterals: []StringLiteral{{Value: "x", Length: 201, Line: 4}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "long-string-literal" {
		t.Fatalf("expected long-string-literal, got %+v", got)
	}
}

func TestRulesTooManyAssignmentsPassingGo(t *testing.T) {
	facts := FileFacts{Path: "a.go", Language: "go", Functions: []Function{{Name: "f", Assigned: []string{"a", "b"}, StartLine: 1, EndLine: 2}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesTooManyAssignmentsFailingGo(t *testing.T) {
	assigned := make([]string, 16)
	for i := range assigned {
		assigned[i] = "v"
	}
	facts := FileFacts{Path: "a.go", Language: "go", Functions: []Function{{Name: "f", Assigned: assigned, StartLine: 1, EndLine: 2}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "too-many-assignments" {
		t.Fatalf("expected too-many-assignments, got %+v", got)
	}
}
func TestRulesTooManyAssignmentsPassingTS(t *testing.T) {
	facts := FileFacts{Path: "a.ts", Language: "typescript", Functions: []Function{{Name: "f", Assigned: []string{"a", "b"}, StartLine: 1, EndLine: 2}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesTooManyAssignmentsFailingTS(t *testing.T) {
	assigned := make([]string, 16)
	for i := range assigned {
		assigned[i] = "v"
	}
	facts := FileFacts{Path: "a.ts", Language: "typescript", Functions: []Function{{Name: "f", Assigned: assigned, StartLine: 1, EndLine: 2}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "too-many-assignments" {
		t.Fatalf("expected too-many-assignments, got %+v", got)
	}
}

func TestRulesTooManyCallsPassingGo(t *testing.T) {
	calls := make([]string, 3)
	for i := range calls {
		calls[i] = "f"
	}
	facts := FileFacts{Path: "a.go", Language: "go", Functions: []Function{{Name: "f", Calls: calls, StartLine: 1, EndLine: 2}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesTooManyCallsFailingGo(t *testing.T) {
	calls := make([]string, 21)
	for i := range calls {
		calls[i] = "f"
	}
	facts := FileFacts{Path: "a.go", Language: "go", Functions: []Function{{Name: "f", Calls: calls, StartLine: 1, EndLine: 2}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "too-many-calls" {
		t.Fatalf("expected too-many-calls, got %+v", got)
	}
}
func TestRulesTooManyCallsPassingTS(t *testing.T) {
	calls := make([]string, 3)
	for i := range calls {
		calls[i] = "f"
	}
	facts := FileFacts{Path: "a.ts", Language: "typescript", Functions: []Function{{Name: "f", Calls: calls, StartLine: 1, EndLine: 2}}}
	if got := Lint(facts); len(got) != 0 {
		t.Fatalf("expected pass, got %+v", got)
	}
}
func TestRulesTooManyCallsFailingTS(t *testing.T) {
	calls := make([]string, 21)
	for i := range calls {
		calls[i] = "f"
	}
	facts := FileFacts{Path: "a.ts", Language: "typescript", Functions: []Function{{Name: "f", Calls: calls, StartLine: 1, EndLine: 2}}}
	got := Lint(facts)
	if len(got) == 0 || got[0].Rule != "too-many-calls" {
		t.Fatalf("expected too-many-calls, got %+v", got)
	}
}
