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

func TestCompilerPromptHasNoVerifyField(t *testing.T) {
	s, _ := Load("compiler")
	if strings.Contains(strings.ToLower(s), "verify") {
		t.Fatal("compiler prompt must not mention a verify field")
	}
	for _, pitfall := range []string{"grep", "curl", "pytest", "&&", "||"} {
		if strings.Contains(s, pitfall) {
			t.Fatalf("compiler prompt still carries shell-pitfall text %q", pitfall)
		}
	}
}

func TestEmbeddedMatchesDirectory(t *testing.T) {
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".md") && e.Name() != "standards.md" && e.Name() != "critique.md" {
			n++
		}
	}
	if n != len(Roles) {
		t.Fatalf("%d md files, %d roles", n, len(Roles))
	}
	// standards.md is embedded but is not a role prompt.
	if _, err := os.Stat("standards.md"); err != nil {
		t.Fatalf("standards.md missing: %v", err)
	}
	// critique.md is embedded but is not a role prompt.
	if _, err := os.Stat("critique.md"); err != nil {
		t.Fatalf("critique.md missing: %v", err)
	}
	for _, role := range Roles {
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

// The compiler must not chain every task: independent tasks run side by side.
func TestCompilerDoesNotChainEverything(t *testing.T) {
	s, err := Load("compiler")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "side by side") || strings.Contains(s, "Use sequential dependencies") {
		t.Fatal("the compiler prompt must ask for dependencies only where needed, not a chain")
	}
}

func TestPlanReviewersDoNotFileMissingBehaviorAsADefect(t *testing.T) {
	for _, role := range []string{"critic", "architect"} {
		s, err := Load(role)
		if err != nil || !strings.Contains(s, "Never file an issue because the current code lacks the behavior") {
			t.Fatalf("%s prompt must say that missing behavior is the work, not a defect: %v", role, err)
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
	for _, role := range []string{"compiler", "planner", "worker"} {
		s, err := Load(role)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(s, "real bug fix") {
			t.Fatalf("%s prompt must reserve [regression:go] for a real bug fix", role)
		}
	}
	for _, role := range []string{"compiler", "planner", "drafter"} {
		s, err := Load(role)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.ToLower(s), "red/green") || !strings.Contains(s, "FRD") {
			t.Fatalf("%s prompt must keep red/green wording out of FRDs", role)
		}
	}
	s, err := Load("worker")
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

func TestCompilerHasRenameRule(t *testing.T) {
	s, err := Load("compiler")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "A rename or a signature change goes in ONE task together with every file that uses it") {
		t.Fatal("the compiler prompt lacks the rename and signature change rule")
	}
}

func TestCompilerNamesTheTestsInAcceptance(t *testing.T) {
	s, err := Load("compiler")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "name the tests the runner will run for the task, by file and test function") {
		t.Fatal("the compiler prompt does not ask for acceptance criteria that name the tests the runner runs")
	}
}
