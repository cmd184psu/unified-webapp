package engine

import (
	"context"
	"fmt"
	"os"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// taskDiff is what a try changed since its task started, cut to maxBytes (0: no cut). It is empty when AF has
// not noted where the task started.
func (e *Engine) taskDiff(ctx context.Context, proj store.Project, att model.Attempt, maxBytes int) (string, error) {
	base := e.startOf(ctx, proj, att)
	if base == "" {
		return "", nil
	}
	return e.deps.Git.Diff(ctx, proj.RepoPath, att.Worktree, base, maxBytes)
}

// startOf is the commit a try's own changes are measured from. While finished work of other tasks is being merged
// into the copy, that is the commit coming in: the copy holds that work already, and it is not the task's.
func (e *Engine) startOf(ctx context.Context, proj store.Project, att model.Attempt) string {
	if e.deps.Git == nil || att.Worktree == "" {
		return ""
	}
	if admin, err := e.deps.Git.AdminGitDir(ctx, proj.RepoPath, att.Worktree); err == nil {
		if merged, err := mergedCommit(admin); err == nil {
			return merged
		}
	}
	return e.notedBase(att.Task)
}

// notedBase is the commit a task started from, or "" when AF has not noted it.
func (e *Engine) notedBase(task int64) string {
	b, err := os.ReadFile(e.baseCommitFile(task))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// changesForReview shows a work reviewer what this work changed, or nothing when AF cannot tell.
func (e *Engine) changesForReview(ctx context.Context, p *taskPrompt) string {
	proj, err := e.deps.Store.GetProject(ctx, p.project)
	if err != nil {
		return ""
	}
	diff, err := e.taskDiff(ctx, proj, p.att, 0)
	if err != nil || strings.TrimSpace(diff) == "" {
		return ""
	}
	return changeSection(diff, e.startOf(ctx, proj, p.att), p.task.FilesTouched)
}

// repairChange writes down for the next try what the task has changed so far. A task's text has to stay short
// enough to be read in one go, so a long change is left to the command that prints it.
func repairChange(diff, base string, tries int) string {
	head := fmt.Sprintf("\n### Changes so far (diff against the commit this task started from, after attempt %d)\n\n", tries)
	if len(diff) > maxRepairDiff {
		return head + fmt.Sprintf("The change is too long to show here: `git diff %s` prints it.\n", base)
	}
	return head + "```diff\n" + diff + "\n```\n"
}

// changeSection writes a change down for a reviewer. New files are only named: the FILES section has them in
// full. A change too long for the prompt is left to the command that prints it.
func changeSection(diff, base string, files []string) string {
	changed, added := splitChange(diff)
	text := "\n\n## What changed\n"
	switch {
	case len(changed) > reviewTotalCap:
		text += fmt.Sprintf("\nThe change is too long to show here: `git diff %s -- %s` prints it.\n", base, strings.Join(files, " "))
	case changed != "":
		text += "\nThis work changed these lines:\n\n```diff\n" + changed + "```\n"
	}
	if len(added) > 0 {
		text += "\nIt added these files, which the FILES section holds: " + strings.Join(added, ", ") + "\n"
	}
	return text + "\nNothing else changed.\n"
}

// splitChange parts a diff into the changes of files that were there before and the names of new files.
func splitChange(diff string) (changed string, added []string) {
	const start = "diff --git "
	for _, part := range strings.Split("\n"+diff, "\n"+start) {
		if strings.TrimSpace(part) == "" {
			continue
		}
		head, _, _ := strings.Cut(part, "\n@@")
		if strings.Contains(head, "\nnew file mode ") {
			first, _, _ := strings.Cut(part, "\n")
			added = append(added, first[strings.LastIndex(first, " b/")+len(" b/"):])
			continue
		}
		changed += start + strings.TrimSuffix(part, "\n") + "\n"
	}
	return changed, added
}
