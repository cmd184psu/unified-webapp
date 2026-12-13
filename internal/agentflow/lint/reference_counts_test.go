package lint

import (
	"os"
	"testing"
)

// referenceRuleNames is the full set of rule names reported by LintDiff, used
// for per-rule count logging.
var referenceRuleNames = []string{
	"long-function", "too-many-parameters", "long-closure", "long-string-literal",
	"too-many-calls", "too-many-assignments", "exported-alias", "variadic-any-params",
	"test-harness-global", "affix-literal-lists", "multi-shape-retry",
	"alert-confirm-prompt", "checkbox", "two-word-button-label", "1000-line-file",
	"style-attribute", "single-call-wrapper", "call-chains", "nested-ternary",
	"reduce", "closure-as-argument", "package-global-assignment", "lock-discipline",
	"duplicate-handler", "unchecked",
}

func runReferenceCount(t *testing.T, env, effort string) {
	path := os.Getenv(env)
	if path == "" {
		t.Skipf("no diff file provided via %s", env)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("cannot read %s: %v", path, err)
	}
	violations := LintDiff(string(data))
	counts := map[string]int{}
	for _, v := range violations {
		counts[v.Rule]++
	}
	t.Logf("effort %s: total violations=%d", effort, len(violations))
	for _, name := range referenceRuleNames {
		t.Logf("effort %s rule %s: %d", effort, name, counts[name])
	}
	if effort == "118" && len(violations) != 0 {
		t.Fatalf("effort 118 reports %d violations", len(violations))
	}
}

func TestReferenceCounts(t *testing.T) {
	efforts := []struct {
		env    string
		effort string
	}{
		{"LINT_REFERENCE_DIFF_118", "118"},
		{"LINT_REFERENCE_DIFF_119", "119"},
		{"LINT_REFERENCE_DIFF_120", "120"},
	}
	for _, e := range efforts {
		runReferenceCount(t, e.env, e.effort)
	}
}
