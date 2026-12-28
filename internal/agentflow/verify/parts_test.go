package verify

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	agentflowlint "cmd184psu/unified-webapp/internal/agentflow/lint"
)

func TestHad(t *testing.T) {
	b := Baseline{Failures: []Failure{{Sig: "one"}, {Sig: "two", Vague: "make build"}}}
	if !b.had(Failure{Sig: "one"}) || !b.had(Failure{Sig: "new words", Vague: "make build"}) {
		t.Error("both were there before")
	}
	if b.had(Failure{Sig: "three"}) || b.had(Failure{Sig: "four", Vague: "make test"}) {
		t.Error("neither was there before")
	}
}

func TestViolationText(t *testing.T) {
	if got := violationText(agentflowlint.Violation{Path: "a.go", Line: 3, Rule: "closure", Message: "no"}); got != "a.go:3: closure (no)" {
		t.Errorf("got %q", got)
	}
}

func TestHowGoTestsEnded(t *testing.T) {
	out := `{"Action":"output","Test":"TestA","Output":"why"}` + "\n" + `{"Action":"fail","Test":"TestA"}` + "\nno json\n" + `{"Action":"pass","Test":"TestB"}` + "\n" + `{"Action":"pass"}`
	ended, printed := HowGoTestsEnded(CommandResult{Output: out})
	if len(ended) != 2 || ended["TestA"] != "fail" || ended["TestB"] != "pass" || printed["TestA"] != "why" {
		t.Errorf("ended %v, printed %v", ended, printed)
	}
}

func TestTextOfTests(t *testing.T) {
	dir, _ := newRepo(t)
	write(t, dir, "a_test.go", "tests")
	write(t, dir, "b.go", "code")
	if got := string(textOfTests(dir, []string{"a_test.go", "b.go", "gone_test.go"})); got != "tests\n" {
		t.Errorf("got %q", got)
	}
}

func TestBrokenRules(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "b.go", "package a\n\nfunc b() { go func() {}() }\n")
	got := brokenRules(context.Background(), dir, filepath.Join(dir, ".git"), base, []string{"b.go", "gone.go"}, nil)
	if text := strings.Join(got, "|"); len(got) != 2 || !strings.Contains(text, "b.go:3: closure") || !strings.Contains(text, "b has no test") {
		t.Errorf("got %q", got)
	}
}
