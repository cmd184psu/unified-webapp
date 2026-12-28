package model

import (
	"fmt"
	"slices"
	"strings"
)

// An effort has one branch, and every file has one task and one writer (design section 10). All writers start at
// once. A group is a set of files that is tested and reviewed together, on that branch; it has no branch of its own.

// The parts of a build with one branch. PartSetup, PartFile, PartRepair and PartClose are those of builds that were
// planned before.
const (
	// PartWrite writes one file. Nothing but that file goes onto the branch.
	PartWrite = "write"
	// PartMend is another round for the writer of a file at fault.
	PartMend = "mend"
	// PartCheck tests and reviews a group on the branch. Nobody writes for it.
	PartCheck = "check"
)

// WritesOnBranch says whether the task's files go straight onto the effort's branch, without checks of their own.
func (t TaskDef) WritesOnBranch() bool { return t.Part == PartWrite || t.Part == PartMend }

// ChecksOnBranch says whether the task tests and reviews a group on the effort's branch.
func (t TaskDef) ChecksOnBranch() bool { return t.Part == PartCheck }

// PlannedFile is a task of a plan with the tasks whose names its file uses. Using a name is no reason to wait.
type PlannedFile struct {
	TaskDef
	Uses []string
}

// LoneCheck starts the name of the check of a file that has no group.
const LoneCheck = "check-"

// FormGroups turns a plan into the tasks of a build with one branch: a writer for each file, and one check for each
// group. A file without a group is checked alone. The note of a question is a file like any other, with a check of its own kind.
func FormGroups(plan []PlannedFile) []TaskDef {
	groups := namedGroups(plan)
	uses := usedBy(plan)
	var out []TaskDef
	for _, p := range plan {
		out = append(out, writerOf(p.TaskDef, groups[p.Key]))
	}
	for _, name := range groupNames(plan, groups) {
		out = append(out, checkOf(name, plan, groups, uses))
	}
	return out
}

func writerOf(d TaskDef, group string) TaskDef {
	d.Cluster, d.Part = group, PartWrite
	return d
}

// namedGroups is the group of each task, by the task's key.
func namedGroups(plan []PlannedFile) map[string]string {
	out := map[string]string{}
	for _, p := range plan {
		switch {
		case p.IsResearch():
		case p.Cluster != "":
			out[p.Key] = p.Cluster
		default:
			out[p.Key] = LoneCheck + strings.ToLower(p.Key)
		}
	}
	return out
}

// groupNames are the groups in the order of the plan.
func groupNames(plan []PlannedFile, groups map[string]string) []string {
	var out []string
	for _, p := range plan {
		if name := groups[p.Key]; name != "" {
			out = addNew(out, name)
		}
	}
	return out
}

func usedBy(plan []PlannedFile) map[string][]string {
	out := map[string][]string{}
	for _, p := range plan {
		out[p.Key] = addNew(slices.Clone(p.Uses), p.DependsOn...)
	}
	return out
}

// needed are the given tasks and every task whose names they use, directly or through another one. The group's code
// cannot be built before all of these are written.
func needed(keys []string, uses map[string][]string) []string {
	out := slices.Clone(keys)
	for i := 0; i < len(out); i++ {
		out = addNew(out, uses[out[i]]...)
	}
	return out
}

// checkOf is the task that tests and reviews a group.
func checkOf(name string, plan []PlannedFile, groups map[string]string, uses map[string][]string) TaskDef {
	d := TaskDef{Key: name, Cluster: name, Part: PartCheck, Title: "Test and review " + name}
	var keys []string
	var text strings.Builder
	text.WriteString("These files were written at the same time, each by a worker that saw only its own part.\n\n" +
		"Judge them together: do they fit, does each do what it had to do, and would the tests fail if a requirement were not met?\n")
	for _, p := range plan {
		if groups[p.Key] != name {
			continue
		}
		keys = append(keys, p.Key)
		d.Phase = p.Phase
		d.FilesTouched = addNew(d.FilesTouched, p.FilesTouched...)
		d.Toolchains = addNew(d.Toolchains, p.Toolchains...)
		d.Acceptance = addNew(d.Acceptance, p.Acceptance...)
		fmt.Fprintf(&text, "\n### %s: %s\n\n%s\n", strings.Join(p.FilesTouched, ", "), p.Title, p.Prompt)
	}
	d.DependsOn = needed(keys, uses)
	d.Prompt = text.String()
	return d
}

// FilesWithTwoTasks finds the files that more than one task names. The planner has to put everything that happens to
// a file into one task (C3).
func FilesWithTwoTasks(defs []TaskDef) []string {
	owner := map[string]string{}
	var out []string
	for _, d := range defs {
		for _, f := range d.FilesTouched {
			first, taken := owner[f]
			if !taken {
				owner[f] = d.Key
			} else if first != d.Key {
				out = append(out, fmt.Sprintf("Tasks %s and %s both name the file %s. A file has one task: put everything that happens to %s into one of them, "+
					"and take it out of the other.", first, d.Key, f, f))
			}
		}
	}
	return out
}
