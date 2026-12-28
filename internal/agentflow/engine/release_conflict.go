package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// A finished build can clash with work that reached the release branch in the meantime. AF then adds one task that
// brings the release branch into the build: its copy starts with that merge and the clashes marked, a worker settles
// them, and the build is checked, reviewed and released like any other work.

const (
	eventReleaseConflict = "release.conflict"
	// conflictRounds is how often in one run a build is brought up to date before the owner is asked.
	conflictRounds = 3
)

// releaseConflict is what is noted for a round: the task that settles it, the commit of the release branch it brings in,
// and the files that clash.
type releaseConflict struct {
	Task   string   `json:"task"`
	Commit string   `json:"commit"`
	Files  []string `json:"files"`
}

// settleReleaseConflict adds the task that brings the release branch into the build. When that did not help often
// enough, or git cannot name the files, the release is held back and the owner told.
func (e *Engine) settleReleaseConflict(ctx context.Context, ef model.Effort, plan releasePlan, clash error) (bool, error) {
	var found *gitsvc.ReleaseConflictError
	if !errors.As(clash, &found) {
		return e.releaseBlocked(ctx, ef.ID, plan.Branch, notReleased+"it conflicts with "+plan.Branch+", and git does not say in which files.")
	}
	prior, err := e.effortEvents(ctx, ef.ID, eventReleaseConflict)
	if err != nil {
		return false, err
	}
	if roundsSince(prior, plan.RunStart) >= conflictRounds {
		return e.releaseBlocked(ctx, ef.ID, plan.Branch, fmt.Sprintf("%sit conflicts with %s in %s. AF brought it up to date %d times, and it conflicts again. “Check again” lets AF go on trying.",
			notReleased, plan.Branch, strings.Join(found.Files, ", "), conflictRounds))
	}
	round := releaseConflict{Task: fmt.Sprintf("M%d-1", len(prior)+1), Commit: found.Base, Files: found.Files}
	detail := map[string]any{"task": round.Task, "commit": round.Commit, "files": round.Files}
	if err := e.deps.Store.AddTasks(ctx, SystemActor, ef.ID, []model.TaskDef{conflictTask(round, plan.Branch)}, eventReleaseConflict, detail); err != nil {
		return false, err
	}
	if err := e.releaseGoesOn(ctx, ef.ID, plan); err != nil {
		return false, err
	}
	e.changed()
	return false, nil
}

// releaseGoesOn takes back the notice that the release is held up.
func (e *Engine) releaseGoesOn(ctx context.Context, effort int64, plan releasePlan) error {
	status, err := e.ReleaseStatus(ctx, effort)
	if err != nil || status == nil || status.State != "blocked" {
		return err
	}
	return e.noteEffort(ctx, SystemActor, eventReleaseResumed, effort, plan)
}

// roundsSince counts the events after another one.
func roundsSince(evs []store.Event, id int64) int {
	n := 0
	for _, ev := range evs {
		if ev.ID > id {
			n++
		}
	}
	return n
}

func conflictTask(c releaseConflict, branch string) model.TaskDef {
	files := strings.Join(c.Files, ", ")
	return model.TaskDef{
		Key:   c.Task,
		Phase: acceptancePhase,
		Title: clip("Bring this build up to date with "+branch+": "+files, 120),
		Prompt: fmt.Sprintf("This build is finished, but other work reached the branch %[1]s in the meantime, and both changed the same places. "+
			"The merge of %[1]s into this build is already under way in your copy. Finish it by editing files only; AF makes the commit.\n\n"+
			"These files hold both versions between conflict marks (<<<<<<<, =======, >>>>>>>), or were deleted on one side: %[2]s\n"+
			"The first version is this build's, the second is the one of %[1]s.\n\n"+
			"Keep what both sides are for, and take every mark out. Never settle a clash by dropping one side's work. When both sides added something "+
			"under the same name or number, such as two database migrations with one number, %[1]s keeps its own and this build's takes the next free one, everywhere it is used.\n"+
			"`git diff HEAD...MERGE_HEAD -- <file>` shows what %[1]s changed, and `git diff MERGE_HEAD...HEAD -- <file>` what this build changed.\n\n"+
			"Change nothing else. If another file has to change to fit, or a new one is needed, ask for it in needs_files.", branch, files),
		Acceptance: []string{
			"No conflict mark is left in " + files,
			"What this build does and what " + branch + " got in the meantime both still work",
		},
		FilesTouched: c.Files,
	}
}

// releaseToBringIn is the commit of the release branch that a task brings into the build, or "" for any other task.
func (e *Engine) releaseToBringIn(ctx context.Context, effort int64, task string) (string, error) {
	evs, err := e.effortEvents(ctx, effort, eventReleaseConflict)
	if err != nil {
		return "", err
	}
	for _, ev := range evs {
		var c releaseConflict
		if err := json.Unmarshal([]byte(ev.DetailJSON), &c); err != nil {
			return "", err
		}
		if c.Task == task {
			return c.Commit, nil
		}
	}
	return "", nil
}

// bringInRelease starts the merge of the release branch in the copy of the task that settles its clashes. A merge that
// is under way or done already is left as it is.
func (e *Engine) bringInRelease(ctx context.Context, proj store.Project, effort int64, task model.Task, wt string) error {
	commit, err := e.releaseToBringIn(ctx, effort, task.Key)
	if err != nil || commit == "" {
		return err
	}
	g := e.deps.Git
	admin, err := g.AdminGitDir(ctx, proj.RepoPath, wt)
	if err != nil || mergeInProgress(admin) {
		return err
	}
	branch := gitsvc.TaskBranch(effortName(effort), taskName(task))
	if common, err := g.MergeBase(ctx, proj.RepoPath, commit, branch); err != nil || common == commit {
		return err
	}
	clashes, err := g.PrepareMerge(ctx, proj.RepoPath, wt, commit)
	if err != nil {
		return errors.Join(err, g.AbortMerge(ctx, proj.RepoPath, wt))
	}
	if len(clashes) > 0 {
		return nil // the worker settles them; the check of its work completes the merge
	}
	if err := g.CompleteMerge(ctx, proj.RepoPath, wt); err != nil {
		return errors.Join(err, g.AbortMerge(ctx, proj.RepoPath, wt))
	}
	return e.writeBaseCommit(task.ID, commit)
}

// dropReleaseMerge ends that merge when the task is started over. The next try begins it again.
func (e *Engine) dropReleaseMerge(ctx context.Context, proj store.Project, effort int64, task model.Task, wt string) error {
	commit, err := e.releaseToBringIn(ctx, effort, task.Key)
	if err != nil || commit == "" {
		return err
	}
	return e.deps.Git.AbortMerge(ctx, proj.RepoPath, wt) // nothing to abort is fine
}

// withoutScopeWarnings leaves out what the rest of the build changed: seen from the release branch, that is all of it.
func withoutScopeWarnings(warnings []string) []string {
	var out []string
	for _, w := range warnings {
		if !strings.HasPrefix(w, verify.OutsideFiles) {
			out = append(out, w)
		}
	}
	return out
}
