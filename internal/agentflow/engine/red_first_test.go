package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// beakerTests is a writer that corrects beakers() and writes these tests for it.
type beakerTests string

func (text beakerTests) write(r runner.Request) error {
	fix := "package finance\nfunc beakers() int { return 1 }\n"
	if err := os.WriteFile(filepath.Join(r.Workdir, "commerce.go"), []byte(fix), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.Workdir, "commerce_test.go"), []byte(text), 0o644)
}

// S9: a planned test that passes on the old code proves nothing, so the work goes back, whether or not the task is
// marked as a bug fix.
func TestWorkWhoseTestWasNeverRedGoesBack(t *testing.T) {
	c := newBeakerRun(t, "T1", []model.TaskDef{{Key: "T1", Phase: "P1", Title: "Set beakers", Prompt: "Set beakers.",
		Acceptance: []string{"R1"}, FilesTouched: []string{"commerce.go", "commerce_test.go"}}})
	c.work(1, beakerTests(twoBeakerTests).write)
	c.work(1, beakerTests(strings.Replace(twoBeakerTests, "beakers() < 1", "beakers() != 1", 1)).write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	want := []string{"worker pass", "verify repair", "worker pass", "verify pass", "reviewer pass", "merge pass"}
	if got := c.stagesOf("T1"); !slices.Equal(got, want) {
		t.Errorf("T1 went through %v, want %v", got, want)
	}
	calls := c.fake.CallsFor("worker")
	if len(calls) < 2 || !strings.Contains(calls[1].Prompt, "TestBeakersArePositive also passes on the code as it was") {
		t.Error("the writer does not hear which test was never red")
	}
}

func beakerPair() []model.TaskDef {
	code := model.TaskDef{Key: "T1", Title: "Set beakers", Prompt: "Set beakers.", Acceptance: []string{"R1"}, FilesTouched: []string{"commerce.go"}, Cluster: "beakers"}
	tests := model.TaskDef{Key: "T2", Title: "Test beakers", Prompt: "Test beakers.", Acceptance: []string{"R1"}, FilesTouched: []string{"commerce_test.go"}, Cluster: "beakers"}
	return model.FormGroups([]model.PlannedFile{{TaskDef: code, Uses: []string{"T2"}}, {TaskDef: tests, Uses: []string{"T1"}}})
}

// The same holds for files that are written side by side on the build's branch: the writer of the test file is told.
func TestAGroupWhoseTestWasNeverRedGoesBack(t *testing.T) {
	c := newBeakerRun(t, "T2", beakerPair())
	red := strings.Replace(twoBeakerTests, "beakers() < 1", "beakers() != 1", 1)
	w := writers{"T1": {"commerce.go": "package finance\nfunc beakers() int { return 1 }\n"},
		"T2": {"commerce_test.go": twoBeakerTests}, "T2-R1": {"commerce_test.go": red}}
	c.work(3, w.write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	want := []string{"verify repair", "verify pass", "reviewer pass", "merge pass"}
	if got := c.stagesOf("beakers"); !slices.Equal(got, want) {
		t.Errorf("the group went through %v, want %v", got, want)
	}
}

// Only a test whose plan says what stays as it is may pass on the old code.
func TestATestForWhatStaysAsItIsMayPassBefore(t *testing.T) {
	c := newBeakerRun(t, "T1", []model.TaskDef{{Key: "T1", Phase: "P1", Title: "Set beakers", Prompt: "Set beakers.",
		Acceptance: []string{"R1"}, FilesTouched: []string{"commerce.go", "commerce_test.go"}}})
	c.plannedTests(beakerPlan("T1", "there is always at least one beaker")...)
	c.work(1, beakerTests(twoBeakerTests).write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if got := c.stagesOf("T1"); !slices.Equal(got, []string{"worker pass", "verify pass", "reviewer pass", "merge pass"}) {
		t.Errorf("T1 went through %v", got)
	}
}

func TestMustBeRed(t *testing.T) {
	got := mustBeRed(beakerPlan("T1", "stays"))
	if len(got) != 1 || got[0].Name != "TestDisorderBeakers" {
		t.Errorf("must be red: %+v", got)
	}
	if got := mustBeRed(beakerPlan("T1", "  ")); len(got) != 2 {
		t.Errorf("an empty reason excuses nothing: %+v", got)
	}
}

func TestNeedsRedCheck(t *testing.T) {
	var alone, grouped, marked model.Task
	grouped.Cluster = "ab"
	marked.Acceptance, marked.FilesTouched = []string{"R1 [regression:go] beakers"}, []string{"commerce.go", "commerce_test.go"}
	if !needsRedCheck(alone) || needsRedCheck(grouped) || needsRedCheck(marked) {
		t.Errorf("alone %v, grouped %v, marked %v, want only the first", needsRedCheck(alone), needsRedCheck(grouped), needsRedCheck(marked))
	}
}

func TestTheWriterReadsWhatStaysAsItIs(t *testing.T) {
	lines := testLines(beakerPlan("T1", "there is always one"), "T1")
	if len(lines) != 2 || strings.Contains(lines[0], "stays") || !strings.Contains(lines[1], "stays as it is: there is always one") {
		t.Errorf("lines = %q", lines)
	}
}
