package engine

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A gap is something the finished work lacks. The final check and the release review find them, and each
// becomes a task in the same queue.

// gapTasks turns the gaps of one round into tasks. prefix is A for the final check, R for the release review.
func (e *Engine) gapTasks(ctx context.Context, p store.Project, ef model.Effort, prefix string, round int, gaps []schema.Gap) []model.TaskDef {
	defs := followUpTasksKeyed(prefix, round, gaps)
	branch := gitsvc.IntegrationBranch(effortName(ef.ID), ef.IntegrationBranch)
	// Without the list a task still gets its tests: it asks for them (waitForFile).
	if files, err := e.deps.Git.FilesAt(ctx, p.RepoPath, branch); err == nil {
		addOwnTests(defs, files)
	}
	if tasks, err := e.deps.Store.ListTasks(ctx, ef.ID); err == nil {
		askAgain(defs, tasks)
		buildOnAnswers(defs, tasks)
	}
	orderBySharedFiles(defs)
	return e.AutoRiskTasks(ctx, defs)
}

// addOwnTests gives each task the tests that the project has for the files the task changes (T3).
func addOwnTests(defs []model.TaskDef, files []string) {
	for i := range defs {
		for _, f := range files {
			if !slices.Contains(defs[i].FilesTouched, f) && testsAFileOf(defs[i], f) {
				defs[i].FilesTouched = append(defs[i].FilesTouched, f)
			}
		}
	}
}

// followUpTasksKeyed makes the tasks of one round. orderBySharedFiles says afterwards which of them wait. The
// criterion names the requirement, so the worker and the reviewer are shown its exact
// wording.
func followUpTasksKeyed(prefix string, round int, gaps []schema.Gap) []model.TaskDef {
	defs := make([]model.TaskDef, len(gaps))
	for i, g := range gaps {
		d := model.TaskDef{
			Key:   fmt.Sprintf("%s%d-%d", prefix, round, i+1),
			Phase: acceptancePhase,
			Title: "Close gap in " + g.Requirement + ": " + clip(g.Problem, 80),
			Prompt: fmt.Sprintf("A check of the finished work against the approved requirements found a gap. Close it, and change nothing else: every other task is done and passed.\n\nRequirement: %s\n\nWhat is wrong: %s\n\nEvidence: %s\n\nWhat to change: %s\n\n"+
				"Note: repairs add the asked behaviour only and remove rather than add variants, and wording gaps remove or rename. The follow-up text forbids variants.\n\n"+
				"The engine builds, vets, formats-checks and tests the result itself after you finish; do not stop or ask for input because you cannot run those commands. If the files already meet the requirement, change nothing and say why in no_changes_reason.\n",
				g.Requirement, g.Problem, g.Evidence, g.Fix),
			Acceptance: []string{g.Requirement + ": the gap is closed: " + g.Problem},
		}
		for _, f := range g.Files {
			if f = strings.TrimPrefix(strings.TrimSpace(f), "./"); f != "" && !strings.HasPrefix(f, "/") {
				d.FilesTouched = append(d.FilesTouched, f)
			}
		}
		defs[i] = d
	}
	return defs
}

// orderBySharedFiles makes a task wait for every earlier one that may edit the same file, so that two fixes never
// edit a file at once. Tasks that share nothing run side by side.
func orderBySharedFiles(defs []model.TaskDef) {
	for i := range defs {
		for _, earlier := range defs[:i] {
			if mayShareAFile(earlier, defs[i]) && !slices.Contains(defs[i].DependsOn, earlier.Key) {
				defs[i].DependsOn = append(defs[i].DependsOn, earlier.Key)
			}
		}
	}
}

// mayShareAFile says whether two tasks may edit the same file. A task that names no file may edit any, and a name
// without a folder stands for every file of that name.
func mayShareAFile(a, b model.TaskDef) bool {
	if len(a.FilesTouched) == 0 || len(b.FilesTouched) == 0 {
		return true
	}
	for _, x := range a.FilesTouched {
		for _, y := range b.FilesTouched {
			if sameFile(x, y) {
				return true
			}
		}
	}
	return false
}

func sameFile(x, y string) bool {
	if x == y {
		return true
	}
	bare := !strings.Contains(x, "/") || !strings.Contains(y, "/")
	return bare && path.Base(x) == path.Base(y)
}
