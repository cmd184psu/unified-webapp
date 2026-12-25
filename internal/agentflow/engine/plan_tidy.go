package engine

import (
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// tidyTests adds the file of a test to the task that writes it, when the planner forgot to list it there.
func tidyTests(plan schema.PlanOut) schema.PlanOut {
	plan.Tasks = slices.Clone(plan.Tasks)
	for _, x := range plan.Tests {
		i := testWriter(plan.Tasks, x.Task)
		if i < 0 || x.CannotTest != "" || !model.IsTestFile(x.File) || slices.Contains(plan.Tasks[i].FilesTouched, x.File) {
			continue
		}
		plan.Tasks[i].FilesTouched = append(slices.Clone(plan.Tasks[i].FilesTouched), x.File)
	}
	return plan
}

// testWriter is the index of the task that writes the tests of a task: the task itself, or the setup of its group.
// It is -1 for a task that does not exist and for research, which writes a note and no test.
func testWriter(tasks []schema.PlanTask, id string) int {
	for i, t := range tasks {
		if t.ID != id || t.Kind == model.KindResearch {
			continue
		}
		for _, g := range planGroups(tasks) {
			if g.name == t.Cluster && len(g.setup) == 1 {
				return g.setup[0]
			}
		}
		return i
	}
	return -1
}
