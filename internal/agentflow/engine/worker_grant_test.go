package engine

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func TestDeliveredWorkerGrantsOnInitialAndRepair(t *testing.T) {
	paths := []string{"T1.txt", "src/fixture.go", "docs/README.md", "docs/gaps.md", "src/military_test.go", "src/serve.go", "src/serve_test.go", "src/rules/strength.go"}
	defs := chainDefs()[:1]
	defs[0].Prompt = "Update T1.txt for the fixtures."
	defs[0].FilesTouched = paths
	c := newChainRun(t, nil, defs)
	c.fake.Script("worker", runner.Step{Reply: `{"summary":"updated fixture","files_changed":["T1.txt"],"learnings":["Only the fixture is granted; source files must stay untouched."]}`, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"repair","summary":"missing regression","issues":[{"description":"an assertion is missing","severity":"major"}],"repair_prompt":"Include the regression."}`}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "ordinary task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 {
		t.Fatalf("worker calls %d", len(calls))
	}
	for i, call := range calls {
		p := call.Prompt
		marker := "## Current task file list"
		before, section, ok := strings.Cut(p, marker)
		if !ok || strings.Contains(section, marker) {
			t.Fatalf("attempt %d lacks one current grant section", i+1)
		}
		lines := strings.Split(strings.TrimSpace(section), "\n")
		var got []string
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &got); err != nil || !reflect.DeepEqual(got, paths) {
			t.Fatalf("attempt %d file list %v, want %v: %v", i+1, got, paths, err)
		}
		if !strings.Contains(section, "earlier learnings") {
			t.Errorf("attempt %d lacks authority for conflicting historical file lists", i+1)
		}
		if i == 1 && (!strings.Contains(before, "Only the fixture is granted") || !strings.Contains(before, "Include the regression.")) {
			t.Fatal("lost repair evidence or moved current grant before it")
		}
	}
}
