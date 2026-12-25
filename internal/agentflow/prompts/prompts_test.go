package prompts

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestLoadWithNoFilesOnDisk(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, role := range Roles {
		s, err := Load(role)
		if err != nil || strings.TrimSpace(s) == "" {
			t.Fatalf("%s: %q %v", role, s, err)
		}
	}
	if _, err := Load("nope"); err == nil {
		t.Fatal("unknown role must error")
	}
}

func TestEmbeddedMatchesDirectory(t *testing.T) {
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".md") && e.Name() != "standards.md" {
			n++
		}
	}
	if n != len(Roles)+len(Sections)+1 { // and Resume
		t.Fatalf("%d md files, %d roles, %d sections and the resume note", n, len(Roles), len(Sections))
	}
	// standards.md is embedded but is not a role prompt.
	if _, err := os.Stat("standards.md"); err != nil {
		t.Fatalf("standards.md missing: %v", err)
	}
	for _, role := range append(Sections, Roles...) {
		if _, err := Load(role); err != nil {
			t.Fatalf("role %s: %v", role, err)
		}
	}
}

func TestPromptsNeverInstructGitMutation(t *testing.T) {
	forbidden := regexp.MustCompile(`(?i)\bgit\s+(add|commit|push|branch|stash|reset|checkout)\b|\b(commit|push|stash)\s+(the|your|any)\b`)
	for _, role := range Roles {
		s, err := Load(role)
		if err != nil {
			t.Fatal(err)
		}
		if m := forbidden.FindString(s); m != "" {
			t.Errorf("%s prompt contains git-mutation text %q", role, m)
		}
	}
}

// A person-facing interface must reach what the programmatic one offers (UI/API parity):
// the drafter writes it into the FRD or flags the gap, and the acceptance check looks for it.
func TestParityRulesArePresent(t *testing.T) {
	for role, phrase := range map[string]string{
		"drafter":    "reach every capability",
		"acceptance": "enter or trigger",
	} {
		s, err := Load(role)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(s, phrase) {
			t.Fatalf("%s prompt lacks the UI/API parity rule (%q)", role, phrase)
		}
	}
}

// standards.md carries the twenty rules of D0; it must exist and contain all of them.
// A missing or incomplete standards document fails this test.
func TestStandardsDocumentHasTwentyRules(t *testing.T) {
	b, err := os.ReadFile("standards.md")
	if err != nil {
		t.Fatal(err)
	}
	standards := strings.TrimSpace(string(b))
	if standards == "" {
		t.Fatal("standards.md is missing its text")
	}
	for i := 1; i <= 20; i++ {
		if !strings.Contains(standards, fmt.Sprintf("%d.", i)) {
			t.Fatalf("standards.md lacks numbered rule %d", i)
		}
	}
}

// The regression qualifier is only for real bug fixes, and red/green proof
// wording belongs in the engine, not in an FRD.
func TestRegressionQualifierIsReservedForBugFixes(t *testing.T) {
	for role, phrase := range map[string]string{
		"planner": "For a mistake in existing Go code that must be fixed",
		"worker":  "real bug fix",
	} {
		s, err := Load(role)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(s, phrase) {
			t.Fatalf("%s prompt must reserve [regression:go] for a real bug fix", role)
		}
	}
	s, err := Load("drafter")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(s), "red/green") || !strings.Contains(s, "FRD") {
		t.Fatal("the drafter prompt must keep red/green wording out of FRDs")
	}
	s, err = Load("worker")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "failure") || !strings.Contains(strings.ToLower(s), "informational") {
		t.Fatal("worker prompt must say the regression failure text is informational")
	}
}

func TestNoSynonymsRulePresent(t *testing.T) {
	for _, role := range []string{"worker", "reviewer", "acceptance"} {
		s, err := Load(role)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(s, "Never add a second name for something that already exists") {
			t.Fatalf("%s prompt lacks the no-synonyms rule", role)
		}
	}
}

// C11: a prompt says each rule once.
func TestReviewPromptsSayEachRuleOnce(t *testing.T) {
	for _, role := range []string{"reviewer", "acceptance"} {
		s, err := Load(role)
		if err != nil {
			t.Fatal(err)
		}
		for _, rule := range []string{"excess code", "second name", "check-only code", "beyond the FRD", "no test of this change needs"} {
			if n := strings.Count(strings.ToLower(s), strings.ToLower(rule)); n > 1 {
				t.Errorf("%s prompt says %q %d times", role, rule, n)
			}
		}
	}
}

// A model that repeats the checks costs minutes and finds nothing new.
func TestTheReadersOfFinishedWorkDoNotRepeatTheChecks(t *testing.T) {
	for _, role := range []string{"reviewer", "acceptance"} {
		text, err := Load(role)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, "ran on exactly these files. Do not run them, the build or") {
			t.Errorf("%s is not told that the checks have run", role)
		}
	}
}
