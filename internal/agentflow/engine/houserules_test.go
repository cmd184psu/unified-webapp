package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const someRules = `Rules for code:
1. Reuse before you write.
## For pages
2. Use the shared toggle.
## For Go
3. Return errors.
## For concurrent Go
4. Say what each lock protects.
`

// T17: a task gets the rules for all work and those of its own kind.
func TestRulesFollowTheWork(t *testing.T) {
	cases := []struct {
		name       string
		files      []string
		concurrent bool
		want, not  string
	}{
		{"a page", []string{"static/app.js", "static/app.test.js"}, false, "12", "34"},
		{"Go", []string{"loans.go", "loans_test.go"}, false, "13", "24"},
		{"Go with goroutines", []string{"pool.go"}, true, "134", "2"},
		{"a server with its page", []string{"main.go", "static/index.html"}, false, "123", "4"},
		{"a data file", []string{"tools.csv"}, false, "1", "234"},
		{"a whole plan", nil, false, "1234", ""},
	}
	for _, c := range cases {
		got := rulesFor(someRules, c.files, c.concurrent)
		for _, n := range c.want {
			if !strings.Contains(got, "\n"+string(n)+". ") {
				t.Errorf("%s: rule %c is missing in %q", c.name, n, got)
			}
		}
		for _, n := range c.not {
			if strings.Contains(got, "\n"+string(n)+". ") {
				t.Errorf("%s: rule %c does not belong in %q", c.name, n, got)
			}
		}
	}
}

// T14: the owner's rules are in the database, and a worker is given those of its kind of work.
func TestAWorkerGetsTheOwnersHouseRules(t *testing.T) {
	defs := chainDefs()[:1]
	defs[0].FilesTouched = []string{"loans.go"}
	c := newChainRun(t, nil, defs)
	ctx := context.Background()
	if err := c.st.UpdateSettings(ctx, "owner", map[string]string{"house_rules": someRules}); err != nil {
		t.Fatal(err)
	}
	att, err := c.st.StartAttempt(ctx, c.tasks[0].ID, model.AttemptNormal, t.TempDir(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	st, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "worker", Backend: "gpu", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	text, err := c.eng.buildPrompt(ctx, st, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "3. Return errors.") || strings.Contains(text, "shared toggle") {
		t.Error("a Go worker needs the Go rules and no page rules")
	}
	if strings.Contains(text, "unified-webapp modules") {
		t.Error("the built-in rules were used, not the owner's")
	}
}
