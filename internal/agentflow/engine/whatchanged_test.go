package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// A work reviewer sees the change itself, without asking for it: the lines of a file that was there before, and
// the names of the new files, which it has in full anyway.
func TestTheWorkReviewerSeesWhatChanged(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{{Key: "T1", Phase: "P", Title: "t", Prompt: "p", Acceptance: []string{"ok"}, FilesTouched: []string{"README", "a.txt"}}})
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: changeOneAddOne})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	c.waitComplete()

	_, rest, found := strings.Cut(c.fake.CallsFor("reviewer")[0].Prompt, "## What changed")
	part, _, _ := strings.Cut(rest, "\n## ")
	for _, want := range []string{"-readme\n", "+read this first\n", "added these files", "a.txt"} {
		if !found || !strings.Contains(part, want) {
			t.Errorf("the change does not show %q:\n%s", want, part)
		}
	}
	for _, not := range []string{"+brand new", "git diff "} {
		if strings.Contains(part, not) {
			t.Errorf("the change holds %q:\n%s", not, part)
		}
	}
}

func changeOneAddOne(r runner.Request) error {
	if err := os.WriteFile(filepath.Join(r.Workdir, "README"), []byte("read this first\n"), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("brand new\n"), 0o644)
}

// A change too long for the prompt is left to the command that prints it.
func TestAVeryLongChangeIsNamedNotShown(t *testing.T) {
	long := "diff --git a/x b/x\n--- a/x\n+++ b/x\n" + strings.Repeat("+more\n", reviewTotalCap/5)
	text := changeSection(long, "abc", []string{"x"})
	if !strings.Contains(text, "`git diff abc -- x`") || strings.Contains(text, "+more") {
		t.Errorf("a long change is shown as %.200q", text)
	}
}

// A repair task has to stay readable in one go, so a long change is named and not shown.
func TestALongChangeIsNamedInARepairTask(t *testing.T) {
	short, long := "+one line\n", strings.Repeat("+more\n", maxRepairDiff/5)
	if text := repairChange(short, "abc", 1); !strings.Contains(text, "+one line") {
		t.Errorf("a short change is not shown: %q", text)
	}
	if text := repairChange(long, "abc", 1); !strings.Contains(text, "`git diff abc`") || strings.Contains(text, "+more") {
		t.Errorf("a long change is shown as %.200q", text)
	}
}
