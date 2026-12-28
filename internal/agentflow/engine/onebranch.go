package engine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// An effort has one branch (design section 10). A writer works in a private copy that is on no branch, and its
// finished file goes straight onto the effort's branch. The tests and the review run on that branch, for a group of
// files at a time.

// checkedCommit is the line of a report that says which commit of the branch was checked (C24).
const checkedCommit = "checked_commit"

// onOneBranch says whether the task belongs to a build with one branch.
func onOneBranch(t model.Task) bool { return t.WritesOnBranch() || t.ChecksOnBranch() }

// prepareCopy makes the private copy a writer works in or a check runs in. A copy from an earlier try is kept with
// what is in it.
func (e *Engine) prepareCopy(ctx context.Context, proj store.Project, effort int64, t model.Task) error {
	branch, _, err := e.ensureIntegration(ctx, proj, effort)
	if err != nil {
		return err
	}
	g, name := e.deps.Git, effortName(effort)
	if _, err := g.ReuseCopy(ctx, proj.RepoPath, proj.Slug, name, taskName(t)); err == nil {
		return nil
	}
	start, err := g.HeadOfBranch(ctx, proj.RepoPath, branch)
	if err != nil {
		return err
	}
	if _, err := g.AddCopy(ctx, proj.RepoPath, proj.Slug, name, taskName(t), start); err != nil {
		return err
	}
	return e.writeBaseCommit(t.ID, start)
}

// putOnBranch puts a writer's files onto the effort's branch. Nobody else writes them, so there is nothing to merge
// and nothing to check here: the group's check runs on the branch.
func (e *Engine) putOnBranch(ctx context.Context, c *chain) (StageResult, error) {
	e.branchMu.Lock()
	defer e.branchMu.Unlock()
	branch, dir, err := e.ensureIntegration(ctx, c.proj, c.eff.ID)
	if err != nil {
		return StageResult{}, err
	}
	work, err := e.deps.Git.Head(ctx, c.att.Worktree)
	if err != nil {
		return StageResult{}, err
	}
	files, err := e.filesToPut(ctx, c, work.Commit)
	if err != nil {
		return StageResult{}, err
	}
	commit, err := e.deps.Git.PutFiles(ctx, c.proj.RepoPath, dir, branch, work.Commit, files, c.commitMessage(), c.trailers())
	if err != nil {
		return StageResult{}, err
	}
	return onBranch("on the branch as "+commit, commit)
}

// filesToPut are the files that a task names. One that names none, because the final check could not say which file is
// wrong, works alone, and all it changed goes onto the branch.
func (e *Engine) filesToPut(ctx context.Context, c *chain, work string) ([]string, error) {
	if files := model.WritableFiles(c.task.TaskDef); len(files) > 0 {
		return files, nil
	}
	return e.deps.Git.ChangedFiles(ctx, c.proj.RepoPath, e.notedBase(c.task.ID), work)
}

// allowNoChange lets a correction end that found nothing to correct. The group is checked again after it, and when that
// fails the same way the planner decides. Failing it would push the writer into making something up.
func allowNoChange(rep *verify.VerifyReport) {
	if rep.Pass || len(rep.Checks) != 1 || rep.Checks[0].Name != verify.CheckNoChanges {
		return
	}
	rep.Checks[0] = verify.Check{Name: verify.CheckNoChanges, Pass: true}
	rep.Warnings = append(rep.Warnings, "nothing had to be corrected in this file")
	rep.Finalize()
}

// noteGoodCommit records the commit of the branch that a group was checked and reviewed on.
func (e *Engine) noteGoodCommit(ctx context.Context, c *chain) (StageResult, error) {
	at, err := e.deps.Git.Head(ctx, c.att.Worktree)
	if err != nil {
		return StageResult{}, err
	}
	return onBranch("checked and reviewed on "+at.Commit, at.Commit)
}

// onBranch is the result of a step that ran no checks of its own: its report is empty.
func onBranch(text, commit string) (StageResult, error) {
	return mergeResult(OutcomePass, text, mergeReport{Kind: "merged", Commit: commit, Report: &verify.VerifyReport{}})
}

// moveToNewest brings a check's copy to the newest commit of the branch, with the generated pages made again, and says
// which one that is. It returns a result only when the pages cannot be built.
func (e *Engine) moveToNewest(ctx context.Context, c *chain) (string, *StageResult, error) {
	e.branchMu.Lock()
	defer e.branchMu.Unlock()
	branch, dir, err := e.ensureIntegration(ctx, c.proj, c.eff.ID)
	if err != nil {
		return "", nil, err
	}
	g := e.deps.Git
	tip, err := g.HeadOfBranch(ctx, c.proj.RepoPath, branch)
	if err != nil {
		return "", nil, err
	}
	newest, err := e.rebuildPages(ctx, c.proj.RepoPath, dir, c.eff.BaseCommit, tip, c.trailers())
	var failed *buildFailed
	if errors.As(err, &failed) {
		if err := g.ResetIntegration(ctx, c.proj.RepoPath, dir, branch, tip); err != nil {
			return "", nil, err
		}
		rep := verify.VerifyReport{Checks: []verify.Check{{Name: "pages", Details: []string{failed.output}}}}
		res, err := e.reportResult(ctx, c.payload(""), rep, false, sandbox.UnconfinedResult{})
		return "", &res, err
	}
	if err != nil {
		return "", nil, err
	}
	return newest, nil, g.MoveCopy(ctx, c.proj.RepoPath, c.att.Worktree, newest)
}

// checkGroup runs the project's checks for a group on the newest state of the branch.
func (e *Engine) checkGroup(ctx context.Context, c *chain, st model.Stage, p StagePayload, set store.Settings) (StageResult, error) {
	commit, res, err := e.moveToNewest(ctx, c)
	if err != nil {
		return StageResult{}, err
	}
	if res != nil {
		return *res, nil
	}
	if err := e.recordTree(ctx, p.Project, st); err != nil {
		return StageResult{}, err
	}
	admin, err := e.deps.Git.AdminGitDir(ctx, c.proj.RepoPath, c.att.Worktree)
	if err != nil {
		return StageResult{}, err
	}
	rep := verify.VerifyReport{Checks: []verify.Check{{Name: checkedCommit, Pass: true, Details: []string{commit}}}, Pass: true, Warnings: []string{}, NewFailures: []string{}, BaselineFailures: []string{}}
	tools := model.MergeToolchains(c.proj.Toolchains, model.TaskToolchains(c.task.TaskDef))
	home := filepath.Join(e.StageDir(st.ID), "home")
	if _, err := e.feedback(ctx, c, &rep, c.att.Worktree, admin, home, st.ID, set, c.touchedFiles(), tools, model.HasToolchain(c.task.TaskDef, model.ToolchainDotnet)); err != nil {
		return StageResult{}, err
	}
	if rep.Pass {
		if err := e.addPlannedTestsCheck(ctx, c, &rep); err != nil {
			return StageResult{}, err
		}
	}
	if rep.Pass {
		e.addOldCodeCheck(ctx, c, st.ID, set, tools, &rep)
	}
	rep.Finalize()
	return e.reportResult(ctx, p, rep, false, sandbox.UnconfinedResult{})
}

// addOldCodeCheck runs the group's tests on the code from before the build. A test that passes there shows nothing: for a
// mistake that must be fixed the check fails, for anything else the reviewer is told.
func (e *Engine) addOldCodeCheck(ctx context.Context, c *chain, stage int64, set store.Settings, tools []string, rep *verify.VerifyReport) {
	found := e.passOnOldCode(ctx, c, stage, c.eff.BaseCommit, set, tools)
	if !model.RequiresGoRegression(c.task.Prompt, c.task.Acceptance, c.task.FilesTouched) {
		rep.Warnings = append(rep.Warnings, found...)
		return
	}
	rep.Checks = append(rep.Checks, verify.Check{Name: goRegressionCheck, Pass: len(found) == 0, Details: found})
}

// closeCheck takes the next step of a group whose files are written. It says whether something was started.
func (e *Engine) closeCheck(ctx context.Context, ef model.Effort, hash string, p store.Project, t model.Task) (bool, error) {
	open, last, err := e.unrepaired(ctx, ef.ID, t)
	if err != nil {
		return false, err
	}
	if open {
		return e.mendGroup(ctx, p, ef, t, last)
	}
	if err := e.submitAdmission(ctx, VerifyLane); err != nil {
		return false, err
	}
	if err := e.prepareCopy(ctx, p, ef.ID, t); err != nil {
		return false, err
	}
	writer, err := e.mainWriter(ctx, ef.ID, t.Cluster)
	if err != nil {
		return false, err
	}
	att, err := e.deps.Store.StartAttempt(ctx, t.ID, model.AttemptNormal, e.taskWorktreePath(p.Slug, ef.ID, t), writer)
	if err != nil {
		return false, err
	}
	if err := e.submitVerify(ctx, &chain{proj: p, eff: ef, task: t, att: att}, model.Stage{QueueHash: hash}); err != nil {
		_ = e.deps.Store.FinishAttempt(context.WithoutCancel(ctx), att.ID, model.OutcomeAbandoned, "", "")
		return false, err
	}
	return true, e.setWaiting(ctx, t, "")
}

// mendGroup gives each file at fault another round, by a task of its own, and nobody else waits for it. When no
// file can be named, the planner decides.
func (e *Engine) mendGroup(ctx context.Context, p store.Project, ef model.Effort, check model.Task, failed model.Attempt) (bool, error) {
	stages, err := e.deps.Store.ListAttemptStages(ctx, failed.ID)
	if err != nil || len(stages) == 0 {
		return false, err
	}
	tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
	if err != nil {
		return false, err
	}
	planned, err := e.plannedTests(ctx, ef.ID)
	if err != nil {
		return false, err
	}
	f := newFaultFinder(tasks, check, planned, p.RepoPath)
	f.sort(faultsIn(stages[len(stages)-1]))
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Slug)
	if err != nil {
		return false, err
	}
	status, err := e.deps.Store.TaskStatuses(ctx, ef.ID, e.limitsFor(set))
	if err != nil {
		return false, err
	}
	mends, waits := f.mends(status)
	if len(mends) == 0 && len(waits) == 0 {
		return false, e.askPlanner(ctx, p, ef, check)
	}
	if len(waits) > 0 {
		if err := e.deps.Store.AddTaskDeps(ctx, SystemActor, check.ID, waits); err != nil {
			return false, err
		}
	}
	detail := map[string]any{"task": check.Key, "after_attempt": failed.ID, "repairs": keysOf(mends)}
	if len(mends) == 0 {
		return true, e.noteEffort(ctx, SystemActor, eventClusterRepair, ef.ID, detail)
	}
	return true, e.deps.Store.AddTasks(ctx, SystemActor, ef.ID, e.AutoRiskTasks(ctx, mends), eventClusterRepair, detail)
}

func (e *Engine) askPlanner(ctx context.Context, p store.Project, ef model.Effort, check model.Task) error {
	stages, err := e.deps.Store.ListEffortStages(ctx, ef.ID)
	if err != nil {
		return err
	}
	events, err := e.effortEvents(ctx, ef.ID, eventTaskJudged)
	if err != nil {
		return err
	}
	return e.judgeTask(ctx, &judgment{proj: p, eff: ef, task: check, past: judgmentsOf(events, check.Key)}, stages)
}

// mends are the tasks that correct the files at fault. waits are the tasks still at work on such a file: a fault in a
// file that is being written counts against nobody, and the group is checked again when that file is there (C24).
func (f *faultFinder) mends(status map[string]model.Status) (mends []model.TaskDef, waits []string) {
	for _, t := range f.parts {
		faults := f.faults[t.Key]
		if len(faults) == 0 {
			continue
		}
		if busy := openWriters(f.tasks, t, status); len(busy) > 0 {
			waits = append(waits, busy...)
			continue
		}
		mends = append(mends, f.mend(t, faults))
	}
	slices.Sort(waits)
	return mends, slices.Compact(waits)
}

// openWriters are the tasks that still work on a file of t, t itself included.
func openWriters(tasks []model.Task, t model.Task, status map[string]model.Status) []string {
	var out []string
	for _, o := range tasks {
		if o.WritesOnBranch() && !status[o.Key].Done() && model.SharesFile(o.FilesTouched, t.FilesTouched) {
			out = append(out, o.Key)
		}
	}
	return out
}

func (f *faultFinder) mend(t model.Task, faults []string) model.TaskDef {
	d := t.TaskDef
	d.Key, d.Cluster, d.Part, d.DependsOn = nextTaskKey(f.tasks, t.Key, "R"), f.closing.Key, model.PartMend, nil
	d.Title = "Correct " + t.Title
	d.Prompt = fmt.Sprintf("Your file is written, but the work does not pass with it. Correct it. Leave what works as it is.\n\nWhat is wrong:\n\n%s\n\nWhat the file had to do:\n\n%s",
		joinLines(faults), t.Prompt)
	return d
}

func keysOf(defs []model.TaskDef) []string {
	out := make([]string, len(defs))
	for i, d := range defs {
		out[i] = d.Key
	}
	return out
}

// groupChange shows the reviewer of a group what the build changed in the group's files, from its beginning.
func (e *Engine) groupChange(ctx context.Context, proj store.Project, p *taskPrompt) string {
	effort, err := e.deps.Store.QueueEffort(ctx, p.task.Queue)
	if err != nil {
		return ""
	}
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return ""
	}
	at, err := e.deps.Git.Head(ctx, p.att.Worktree)
	if err != nil {
		return ""
	}
	diff, err := e.deps.Git.DiffOfFiles(ctx, proj.RepoPath, ef.BaseCommit, at.Commit, p.task.FilesTouched)
	if err != nil {
		return ""
	}
	return changeSection(diff, ef.BaseCommit, p.task.FilesTouched)
}

// freshCopy throws a task's private copy away and makes a new one from the newest state of the branch.
func (e *Engine) freshCopy(ctx context.Context, proj store.Project, effort int64, t model.Task) error {
	g, name := e.deps.Git, effortName(effort)
	if old, err := g.ReuseCopy(ctx, proj.RepoPath, proj.Slug, name, taskName(t)); err == nil {
		if err := g.RemoveWorktree(ctx, proj.RepoPath, old.Path); err != nil {
			return err
		}
	}
	return e.prepareCopy(ctx, proj, effort, t)
}
