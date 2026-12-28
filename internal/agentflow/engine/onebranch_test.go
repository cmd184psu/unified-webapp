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

// a.txt and b.txt use names from each other, and the test passes only when both are done. On 28 December such a pair
// waited for each other for ever.
func pairDefs() []model.TaskDef {
	a := model.TaskDef{Key: "T1", Title: "Write a", Prompt: "Provides a. May use b from b.txt.", Acceptance: []string{"a is done"}, FilesTouched: []string{"a.txt", "group_test.txt"}, Cluster: "ab"}
	b := model.TaskDef{Key: "T2", Title: "Write b", Prompt: "Provides b. May use a from a.txt.", Acceptance: []string{"b is done"}, FilesTouched: []string{"b.txt"}, Cluster: "ab"}
	return model.FormGroups([]model.PlannedFile{{TaskDef: a, Uses: []string{"T2"}}, {TaskDef: b, Uses: []string{"T1"}}})
}

func TestTwoFilesThatNeedEachOtherAreBuiltOnOneBranch(t *testing.T) {
	c := newGroupRun(t, pairDefs())
	c.moreSlots(2)
	m := &meeting{here: map[string]bool{}, both: make(chan struct{})}
	w := writers{"T1": {"a.txt": "done\n", "group_test.txt": "both\n"}, "T2": {"b.txt": "done\n"}}
	c.work(2, func(r runner.Request) error {
		if !m.arrive(filepath.Base(r.Workdir)) {
			t.Error("the two were not written at the same time")
		}
		return w.write(r)
	})
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if got := c.stagesOf("T1"); !slices.Equal(got, []string{"worker pass", "verify pass", "merge pass"}) {
		t.Errorf("T1 went through %v", got)
	}
	if got := c.stagesOf("ab"); !slices.Equal(got, []string{"verify pass", "reviewer pass"}) {
		t.Errorf("the group went through %v", got)
	}
	branches := gitT(t, c.repo, "branch", "--format=%(refname:short)")
	if strings.Contains(branches, "task") {
		t.Errorf("there are more branches than the effort's: %s", branches)
	}
	if merges := gitT(t, c.repo, "rev-list", "--all", "--merges"); strings.TrimSpace(merges) != "" {
		t.Errorf("something was merged: %s", merges)
	}
}

func TestOnlyTheFileAtFaultGetsAnotherRound(t *testing.T) {
	c := newGroupRun(t, pairDefs())
	w := writers{"T1": {"a.txt": "done\n", "group_test.txt": "both\n"}, "T2": {"b.txt": "wrong\n"}, "T2-R1": {"b.txt": "done\n"}}
	c.work(3, w.write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if d := c.task("T2-R1"); d.Part != model.PartMend || !slices.Equal(d.FilesTouched, []string{"b.txt"}) {
		t.Errorf("the correction is %q on %v", d.Part, d.FilesTouched)
	}
	if got := c.stagesOf("T1"); len(got) != 3 {
		t.Errorf("the good file was done again: %v", got)
	}
	if got := c.stagesOf("ab"); !slices.Equal(got, []string{"verify repair", "verify pass", "reviewer pass"}) {
		t.Errorf("the group went through %v", got)
	}
}

func TestAFileIsReadBeforeItGoesOnTheBranch(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"good.go": "package a\nvar  x = 1\n", "bad.go": "package a\nfunc {\n", "bad.json": "{"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := readsAsItsLanguage(dir, []string{"good.go", "bad.go", "bad.json", "gone.go"})
	if got.Pass || len(got.Details) != 2 {
		t.Errorf("found %q", got.Details)
	}
	if text, _ := os.ReadFile(filepath.Join(dir, "good.go")); string(text) != "package a\n\nvar x = 1\n" {
		t.Errorf("not formatted: %q", text)
	}
}
