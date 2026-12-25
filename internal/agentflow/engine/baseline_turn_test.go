package engine

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// No note can break a test, so the tests are not measured before a question is worked on, and they do not run when the
// note is merged. The quick checks do, such as one of the format.
func TestAQuestionDoesNotWaitForTheTests(t *testing.T) {
	c, _ := newResearchRun(t)
	p, err := c.st.GetProject(t.Context(), c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.FeedbackCmds = []string{"sh check.sh", "ls README"}
	if err := c.st.UpdateProject(t.Context(), "t", p); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", writeNote(priceNote))
	c.fake.Script("reviewer", reviewOf(`{"line":3,"mark":"confirmed","why":"Yes."},{"line":4,"mark":"confirmed","why":"Yes."}`))
	c.run()
	c.waitComplete()
	base, err := c.eng.loadBaseline(t.Context(), c.effort)
	if err != nil || !slices.Equal(base.Commands, []string{"ls README"}) {
		t.Errorf("measured before the work: %q, %v", base.Commands, err)
	}
	// Code that comes later finds the tests measured.
	if err := c.eng.ensureBaseline(t.Context(), p, c.effort, c.repo); err != nil {
		t.Fatal(err)
	}
	if base, err = c.eng.loadBaseline(t.Context(), c.effort); err != nil || len(base.Commands) != 2 {
		t.Errorf("measured before the code: %q, %v", base.Commands, err)
	}
}

// Measuring the checks before the work takes minutes. The workers of other builds get their folders meanwhile.
func TestOtherBuildsDoNotWaitForTheMeasurement(t *testing.T) {
	signs := t.TempDir()
	script, goOn := filepath.Join(signs, "wait.sh"), filepath.Join(signs, "go-on")
	writeFile(t, script, "while [ ! -f "+goOn+" ]; do sleep 0.05; done\n")
	c := newChainRun(t, []string{"sh " + script}, []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do",
		Acceptance: []string{"ok"}, FilesTouched: []string{"T1.txt"}}})
	c.script(1, reviewPass, nil)
	c.run()
	waitUntil(t, "the measurement to begin", func() bool {
		return isDir(filepath.Join(c.eng.deps.DataDir, "baselines", strconv.FormatInt(c.effort, 10)))
	})
	if !c.eng.prepMu.TryLock() {
		t.Error("nobody else can prepare a folder while the checks are measured")
	} else {
		c.eng.prepMu.Unlock()
	}
	writeFile(t, goOn, "")
	c.waitComplete()
	if left := c.eng.deps.Git.WorktreeRoot() + "/" + c.slug + "/_reviews/baseline-" + effortName(c.effort); isDir(left) {
		t.Errorf("the copy %s is left behind", left)
	}
}
