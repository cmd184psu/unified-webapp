package engine

import (
	"fmt"
	"regexp"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// Groups of files in a plan (design section 10). The planner names the group of a task and marks its setup task;
// everything that follows from that is worked out here, by code.

var clusterName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

// planGroup is one group as the planner wrote it.
type planGroup struct {
	name  string
	setup []int // indexes of its setup tasks
	files []int // indexes of the tasks that each fill in a file
}

// planGroups are the groups of a plan, in the order they first appear.
func planGroups(tasks []schema.PlanTask) []*planGroup {
	var out []*planGroup
	byName := map[string]*planGroup{}
	for i, t := range tasks {
		if t.Cluster == "" {
			continue
		}
		g := byName[t.Cluster]
		if g == nil {
			g = &planGroup{name: t.Cluster}
			byName[t.Cluster] = g
			out = append(out, g)
		}
		if t.Setup {
			g.setup = append(g.setup, i)
		} else {
			g.files = append(g.files, i)
		}
	}
	return out
}

// clusterProblems finds groups that could not be built. limit is the most files a group may have.
func clusterProblems(plan schema.PlanOut, limit int) []string {
	groups := planGroups(plan.Tasks)
	if limit == 0 && len(groups) > 0 {
		return []string{"Groups of files are switched off. Leave out `cluster` and `setup`, and give each file and its test a task of its own."}
	}
	var out []string
	for _, t := range plan.Tasks {
		if t.Setup && t.Cluster == "" {
			out = append(out, fmt.Sprintf("Task %s has \"setup\": true but no `cluster`.", t.ID))
		}
	}
	for _, g := range groups {
		out = append(out, groupProblems(plan.Tasks, g, limit)...)
	}
	return out
}

func groupProblems(tasks []schema.PlanTask, g *planGroup, limit int) []string {
	var out []string
	if !clusterName.MatchString(g.name) {
		out = append(out, fmt.Sprintf("The group %q needs a short name of small letters, digits and dashes, such as `loans`.", g.name))
	}
	for _, t := range tasks {
		if t.ID == g.name {
			out = append(out, fmt.Sprintf("The group name %q is also the id of a task. Give the group another name.", g.name))
		}
	}
	switch {
	case len(g.setup) == 0:
		return append(out, fmt.Sprintf("The group %s needs one task with \"setup\": true, which writes its tests and the agreed names of every file.", g.name))
	case len(g.setup) > 1:
		out = append(out, fmt.Sprintf("The group %s has %d tasks with \"setup\": true. It can have only one.", g.name, len(g.setup)))
	case !slices.ContainsFunc(tasks[g.setup[0]].FilesTouched, model.IsTestFile):
		out = append(out, fmt.Sprintf("Task %s sets up the group %s but names no test file. List the group's tests in its files_touched.", tasks[g.setup[0]].ID, g.name))
	}
	if len(g.files) == 0 {
		out = append(out, fmt.Sprintf("The group %s has no task that writes a file. Add one task for each file, or make the group one task without `cluster`.", g.name))
	}
	if len(g.files) > limit {
		out = append(out, fmt.Sprintf("The group %s has %d files to write, and %d is the most. Split it into smaller groups.", g.name, len(g.files), limit))
	}
	return out
}

// tidyClusters puts small slips right: the setup task lists every file of its group, only it writes the tests,
// and it waits for nobody in the group.
func tidyClusters(plan schema.PlanOut) schema.PlanOut {
	plan.Tasks = slices.Clone(plan.Tasks)
	for _, g := range planGroups(plan.Tasks) {
		if len(g.setup) == 1 {
			tidyGroup(plan.Tasks, g)
		}
	}
	return plan
}

func tidyGroup(tasks []schema.PlanTask, g *planGroup) {
	setup := &tasks[g.setup[0]]
	setup.FilesTouched = slices.Clone(setup.FilesTouched)
	inGroup := map[string]bool{setup.ID: true}
	for _, i := range g.files {
		t := &tasks[i]
		inGroup[t.ID] = true
		var own []string
		for _, f := range t.FilesTouched {
			if !slices.Contains(setup.FilesTouched, f) {
				setup.FilesTouched = append(setup.FilesTouched, f)
			}
			if !model.IsTestFile(f) {
				own = append(own, f)
			}
		}
		if len(own) > 0 { // a task that only writes a test keeps it
			t.FilesTouched = own
		}
	}
	var waits []string
	for _, d := range setup.DependsOn {
		if !inGroup[d] {
			waits = append(waits, d)
		}
	}
	setup.DependsOn = waits
	for _, i := range g.files {
		if !slices.Contains(tasks[i].DependsOn, setup.ID) {
			tasks[i].DependsOn = append([]string{setup.ID}, tasks[i].DependsOn...)
		}
	}
}

// setupOf is the setup task of each group, by the group's name.
func setupOf(tasks []schema.PlanTask) map[string]schema.PlanTask {
	out := map[string]schema.PlanTask{}
	for _, t := range tasks {
		if t.Setup && t.Cluster != "" {
			out[t.Cluster] = t
		}
	}
	return out
}

func partOf(t schema.PlanTask) string {
	switch {
	case t.Cluster == "":
		return ""
	case t.Setup:
		return model.PartSetup
	}
	return model.PartFile
}

// addGroupTests tells each setup task which tests to write: those that show what its group delivers.
func addGroupTests(defs []model.TaskDef, tests []schema.PlanTest) {
	group := map[string]string{}
	for _, d := range defs {
		group[d.Key] = d.Cluster
	}
	for i := range defs {
		if defs[i].Part != model.PartSetup {
			continue
		}
		var lines []string
		for _, t := range tests {
			if group[t.Task] == defs[i].Cluster && t.CannotTest == "" {
				lines = append(lines, fmt.Sprintf("%s: write the test %s in %s. It shows this: %s", t.Requirement, t.Name, t.File, t.Shows))
			}
		}
		if len(lines) > 0 {
			defs[i].Acceptance = lines
		}
	}
}

// orderProblems finds tasks that could never start. Tasks that are fine one by one can still wait in a circle
// once a group is waited for as a whole.
func orderProblems(f model.FRD, plan schema.PlanOut) []string {
	if err := model.ValidateTasks(plainTasks(f, plan)); err != nil {
		return []string{err.Error()}
	}
	if err := model.ValidateTasks(tasksOfPlan(f, plan)); err != nil {
		return []string{"Some groups wait for each other in a circle, so none of them could start (" + err.Error() + "). Put the files that need each other in one group."}
	}
	return nil
}
