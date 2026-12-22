package engine

import (
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// UNIFIED-204: the critic found something serious -> repair, whatever the verdict word says;
// nothing or only minor -> review; unusable -> a visible failure.
func TestCritiqueNextFollowsTheFindings(t *testing.T) {
	cases := []struct {
		name, parsed string
		want         critiqueStep
	}{
		{"pass clean", `{"verdict":"pass","issues":[]}`, critiqueGoReview},
		{"pass with a minor issue", `{"verdict":"pass","issues":[{"description":"nit","severity":"minor"}]}`, critiqueGoReview},
		{"pass in capitals, minor", `{"verdict":" PASS ","issues":[{"description":"x","severity":" Minor "}]}`, critiqueGoReview},
		{"pass with a major issue", `{"verdict":"pass","issues":[{"description":"x","severity":"major","file":"a.go","line":3}]}`, critiqueGoRepair},
		{"pass with a blocker", `{"verdict":"pass","issues":[{"description":"x","severity":"blocker"}]}`, critiqueGoRepair},
		{"pass with an issue and no severity", `{"verdict":"pass","issues":[{"description":"x"}]}`, critiqueGoRepair},
		{"pass with minor and major", `{"verdict":"pass","issues":[{"description":"a","severity":"minor"},{"description":"b","severity":"major"}]}`, critiqueGoRepair},
		{"repair with prompt", `{"verdict":"repair","issues":[{"description":"x","severity":"minor"}],"repair_prompt":"fix x"}`, critiqueGoRepair},
		{"repair, no prompt, serious issue", `{"verdict":"repair","issues":[{"description":"x","severity":"major"}]}`, critiqueGoRepair},
		{"repair, no prompt, no serious issue", `{"verdict":"repair","issues":[{"description":"x","severity":"minor"}]}`, critiqueGoBad},
		{"repair with nothing", `{"verdict":"repair"}`, critiqueGoBad},
		{"unknown verdict", `{"verdict":"maybe"}`, critiqueGoBad},
		{"not json", `nope`, critiqueGoBad},
		{"empty", ``, critiqueGoBad},
	}
	for _, c := range cases {
		if got := critiqueNext(model.Stage{Parsed: []byte(c.parsed)}); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

// The worker is told what to fix: the critic's own prompt, else the serious issues, never the minor ones.
func TestCritiqueRepairTextCarriesTheSeriousFindings(t *testing.T) {
	own := critiqueRepairText([]byte(`{"verdict":"repair","repair_prompt":" fix it ","issues":[{"description":"x","severity":"major"}]}`))
	if own != "fix it" {
		t.Fatalf("own prompt = %q", own)
	}
	built := critiqueRepairText([]byte(`{"verdict":"pass","issues":[{"description":"missing check","severity":"major","file":"a.go","line":7},{"description":"naming","severity":"minor"}]}`))
	if !strings.Contains(built, "[major] a.go:7 missing check") || strings.Contains(built, "naming") {
		t.Fatalf("built prompt = %q", built)
	}
	if got := critiqueRepairText([]byte(`{"verdict":"pass","issues":[{"description":"nit","severity":"minor"}]}`)); got != "" {
		t.Fatalf("a minor-only critique must give no repair text, got %q", got)
	}
}
