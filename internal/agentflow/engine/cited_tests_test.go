package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// rulesText is what a worker writes into RULES.md, with a Go test beside it.
type rulesText string

func (text rulesText) write(_ *testing.T, r runner.Request) error {
	goTest := "package loans\n\nimport \"testing\"\n\nfunc TestLoanEndsAfterSevenDays(t *testing.T) {}\n"
	if err := os.WriteFile(filepath.Join(r.Workdir, "loan_test.go"), []byte(goTest), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.Workdir, "RULES.md"), []byte(text), 0o644)
}

func rulesTask() []model.TaskDef {
	defs := chainDefs()[:1]
	defs[0].FilesTouched = []string{"T1.txt", "RULES.md", "loan_test.go"}
	return defs
}

// F12: a finished document that names a test nobody wrote becomes a task, without asking a model.
func TestADocumentThatNamesAMissingTestBecomesATask(t *testing.T) {
	c := newChainRun(t, nil, rulesTask())
	c.frd()
	c.script(1, reviewPass, rulesText("| seven days | TestLoanEndsAfterSevenDays, TestLoanCanBeRenewed |\n").write)
	c.script(1, reviewPass, rulesText("| seven days | TestLoanEndsAfterSevenDays |\n").write)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK})
	c.run()
	c.waitComplete()
	tasks, _ := c.st.ListTasks(context.Background(), c.effort)
	if len(tasks) != 2 {
		t.Fatalf("tasks = %d, want a second one about the document", len(tasks))
	}
	about := tasks[1].Title + tasks[1].Prompt
	if !strings.Contains(about, "TestLoanCanBeRenewed") || strings.Contains(about, "TestLoanEndsAfterSevenDays") || !strings.Contains(strings.Join(tasks[1].FilesTouched, " "), "RULES.md") {
		t.Errorf("task = %+v, want one that names only the test that is missing", tasks[1])
	}
	if n := acceptStages(c); n != 1 {
		t.Errorf("final checks by a model = %d, want 1, after the document was corrected", n)
	}
}

// A name may stand in a document for a good reason, such as a test of another project. AF asks about a document once.
func TestADocumentIsAskedAboutItsTestsOnce(t *testing.T) {
	c := newChainRun(t, nil, rulesTask())
	c.frd()
	const other = "TestLoanCanBeRenewed is a test of the other library.\n"
	c.script(1, reviewPass, rulesText(other).write)
	c.script(1, reviewPass, rulesText(other+"It does not run here.\n").write)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK})
	c.run()
	c.waitComplete()
	if tasks, _ := c.st.ListTasks(context.Background(), c.effort); len(tasks) != 2 {
		t.Fatalf("tasks = %d, want 2: the document is asked about once", len(tasks))
	}
}

func TestTheTestsADiffNames(t *testing.T) {
	diff := "diff --git a/RULES.md b/RULES.md\n--- a/RULES.md\n+++ b/RULES.md\n@@ -1,2 +1,3 @@\n-old TestGone\n TestStoodBefore\n+new `TestAdded` and TestAdded/case, Testament, TestRow*\n" +
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n+// TestInCode\n"
	got := testsDocumentsName(diff)
	if len(got) != 1 || got[0].file != "RULES.md" || strings.Join(got[0].tests, " ") != "TestAdded TestRow" {
		t.Errorf("got %+v, want the names on the added lines of the document", got)
	}
}
