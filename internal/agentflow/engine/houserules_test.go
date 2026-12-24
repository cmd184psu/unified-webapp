package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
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

// T18: a server answers many people at once, and a database is shared by them, without any goroutine in sight.
func TestServersAndDatabasesCountAsConcurrent(t *testing.T) {
	cases := []struct {
		name, prompt, code string
		want               bool
	}{
		{"a database", "Write the loans.", "package main\n\nimport \"database/sql\"\n", true},
		{"a server", "Write the routes.", "package main\n\nimport \"net/http\"\n", true},
		{"a server still to be written", "Write the HTTP server and its JSON API.", "", true},
		{"loans kept in SQLite", "BorrowTool checks the limit and saves the loan in the SQLite store.", "", true},
		{"a calculation", "Write the due date rule.", "package main\n\nimport \"time\"\n", false},
	}
	for _, c := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(c.code), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := concurrentGo(dir, model.Task{TaskDef: model.TaskDef{Prompt: c.prompt, FilesTouched: []string{"a.go"}}}); got != c.want {
			t.Errorf("%s: concurrent = %v, want %v", c.name, got, c.want)
		}
	}
	text, err := prompts.Load("standards")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rulesFor(text, []string{"loans.go"}, true), "one transaction") {
		t.Error("the built-in rules do not say that a check and its write belong in one transaction")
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

// A writer reads its task once, in words: no field of the prompt's form is left unfilled.
func TestAWorkersPromptHasNoEmptyFields(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{model.AttemptNormal, model.AttemptRepair} {
		c := newChainRun(t, nil, []model.TaskDef{truceTask()})
		att, err := c.st.StartAttempt(ctx, c.tasks[0].ID, kind, t.TempDir(), "m1")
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
		if i := strings.Index(text, "{{"); i >= 0 {
			t.Errorf("%s: left unfilled: %.60s", kind, text[i:])
		}
		if n := strings.Count(text, "Port the truce into"); n != 1 {
			t.Errorf("%s: the task is described %d times, want once", kind, n)
		}
	}
}
