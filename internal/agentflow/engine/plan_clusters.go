package engine

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// The files of a plan (design section 10). Every file has one task, all tasks start at once, and a group says which
// files are tested and reviewed together.

var clusterName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

// planGroup is one group as the planner wrote it.
type planGroup struct {
	name  string
	tasks []schema.PlanTask
}

// planGroups are the groups of a plan, in the order they first appear.
func planGroups(tasks []schema.PlanTask) []*planGroup {
	var out []*planGroup
	byName := map[string]*planGroup{}
	for _, t := range tasks {
		if t.Cluster == "" {
			continue
		}
		g := byName[t.Cluster]
		if g == nil {
			g = &planGroup{name: t.Cluster}
			byName[t.Cluster] = g
			out = append(out, g)
		}
		g.tasks = append(g.tasks, t)
	}
	return out
}

// groupProblems finds groups that could not be built. limit is the most files a group may have.
func groupProblems(plan schema.PlanOut, limit int) []string {
	groups := planGroups(plan.Tasks)
	if limit == 0 && len(groups) > 0 {
		return []string{"Groups of files are switched off. Leave out `cluster`."}
	}
	var out []string
	for _, g := range groups {
		if !clusterName.MatchString(g.name) {
			out = append(out, fmt.Sprintf("The group %q needs a short name of small letters, digits and dashes, such as `loans`.", g.name))
		}
		if strings.HasPrefix(g.name, model.LoneCheck) {
			out = append(out, fmt.Sprintf("The group name %q starts with %q, which AF uses itself. Give the group another name.", g.name, model.LoneCheck))
		}
		if slices.ContainsFunc(plan.Tasks, g.isTaskID) {
			out = append(out, fmt.Sprintf("The group name %q is also the id of a task. Give the group another name.", g.name))
		}
		if len(g.tasks) > limit {
			out = append(out, fmt.Sprintf("The group %s has %d files to write, and %d is the most. Split it into smaller groups.", g.name, len(g.tasks), limit))
		}
	}
	return out
}

func (g *planGroup) isTaskID(t schema.PlanTask) bool { return t.ID == g.name }

// waitProblems finds tasks that wait without a reason, and names of tasks that do not exist.
func waitProblems(plan schema.PlanOut) []string {
	ids := map[string]bool{}
	for _, t := range plan.Tasks {
		ids[t.ID] = true
	}
	var out []string
	for _, t := range plan.Tasks {
		if len(t.DependsOn) > 0 && strings.TrimSpace(t.WaitReason) == "" {
			out = append(out, fmt.Sprintf("Task %s waits for %s and gives no `wait_reason`. When it only uses their names, put them in `uses` "+
				"instead of `depends_on`: then everybody starts at once.", t.ID, strings.Join(t.DependsOn, ", ")))
		}
		for _, u := range t.Uses {
			if !ids[u] {
				out = append(out, fmt.Sprintf("Task %s has %s in `uses`, which is no task of this plan.", t.ID, u))
			}
		}
	}
	return out
}
