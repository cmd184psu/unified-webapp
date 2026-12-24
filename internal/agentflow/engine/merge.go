package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
	"cmd184psu/unified-webapp/internal/taskmaster/golane"
)

// mergeExecutor is the engine-owned merge stage on the width-1 merge lane
// (PX3): merge the task branch into the integration worktree, then verify the
// integrated tree inside the same stage, so no other merge can slip in
// between. A conflict or a post-merge verify failure leaves the integration
// branch exactly as it was and ends the stage as repair.
type mergeExecutor struct{ e *Engine }

// mergeReport is the merge stage's parsed output.
type mergeReport struct {
	Kind   string               `json:"kind"` // merged, conflict, verify
	Commit string               `json:"commit,omitempty"`
	Files  []string             `json:"files,omitempty"`
	Report *verify.VerifyReport `json:"report,omitempty"`
}

func mergeResult(outcome, raw string, m mergeReport) (StageResult, error) {
	b, err := json.Marshal(m)
	return StageResult{Outcome: outcome, Raw: raw, Parsed: b}, err
}

// Execute implements Executor.
func (x mergeExecutor) Execute(ctx context.Context, rc golane.RunContext, st model.Stage, p StagePayload) (StageResult, error) {
	if strings.HasPrefix(st.PromptRef, peerResultPrefix) {
		return x.executePeerResult(ctx, st, p)
	}
	e := x.e
	g := e.deps.Git
	c, err := e.loadChain(ctx, p)
	if err != nil {
		return StageResult{}, err
	}
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Project)
	if err != nil {
		return StageResult{}, err
	}
	repo, name := c.proj.RepoPath, effortName(p.Effort)
	branch, intWT, err := e.ensureIntegration(ctx, c.proj, p.Effort)
	if err != nil {
		return StageResult{}, err
	}
	before, err := g.Head(ctx, intWT)
	if err != nil {
		return StageResult{}, err
	}
	if err := e.recordPreMerge(st.ID, p, before.Commit, branch); err != nil {
		return StageResult{}, err
	}
	merged, err := g.Merge(ctx, repo, intWT, branch, gitsvc.TaskBranch(name, taskName(c.task)))
	var conflict *gitsvc.ConflictError
	if errors.As(err, &conflict) {
		return mergeResult(OutcomeRepair, conflict.Error(), mergeReport{Kind: "conflict", Files: conflict.Files})
	}
	var dropped *gitsvc.DroppedLinesError
	if errors.As(err, &dropped) {
		if rerr := g.ResetIntegration(context.WithoutCancel(ctx), repo, intWT, branch, before.Commit); rerr != nil {
			return StageResult{}, errors.Join(err, fmt.Errorf("reset integration branch after dropped lines: %w", rerr))
		}
		reason := dropped.Error()
		if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, reason); err != nil {
			return StageResult{}, err
		}
		if err := e.deps.Store.SetNeedsRepair(ctx, c.task.ID, reason); err != nil {
			return StageResult{}, err
		}
		return mergeResult(OutcomeRepair, reason, mergeReport{Kind: "dropped", Files: []string{dropped.File}})
	}
	if err != nil {
		return StageResult{}, err
	}

	// Regenerate web artifacts after a merge that touches web sources. The
	// build runs before verify, and its output (or the regenerated commit)
	// decides whether the merge proceeds.
	changed, err := g.ChangedFiles(ctx, repo, before.Commit, merged)
	if err != nil {
		return StageResult{}, err
	}
	// Resolve the generated artifact paths once so a changed file that is itself
	// a build output does not count as a source change. Artifacts are rebuilt,
	// not merged textually.
	artifacts, err := g.ArtifactPaths(ctx, repo)
	if err != nil {
		return StageResult{}, err
	}
	artifactSet := map[string]bool{}
	for _, a := range artifacts {
		artifactSet[a] = true
	}
	webChanged := false
	for _, f := range changed {
		if f == "scripts/descriptors.mjs" {
			webChanged = true
			break
		}
		if strings.HasPrefix(f, "web/") && !artifactSet[f] {
			webChanged = true
			break
		}
	}
	if webChanged {
		cmd := exec.CommandContext(ctx, "npm", "run", "build")
		cmd.Dir = intWT
		cmd.Env = os.Environ()
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		if berr := cmd.Run(); berr != nil {
			out := buf.String()
			if strings.TrimSpace(out) == "" {
				out = berr.Error()
			}
			if rerr := g.ResetIntegration(context.WithoutCancel(ctx), repo, intWT, branch, before.Commit); rerr != nil {
				return StageResult{}, errors.Join(fmt.Errorf("npm run build: %w", berr), fmt.Errorf("reset integration branch after failed build: %w", rerr))
			}
			return mergeResult(OutcomeRepair, out, mergeReport{Kind: "build"})
		}
		commit, err := g.CommitAll(ctx, repo, intWT, "regenerate web artifacts", gitsvc.Trailers{Task: taskName(c.task), Attempt: c.att.N})
		if err != nil && !errors.Is(err, gitsvc.ErrNothingToCommit) {
			return StageResult{}, err
		}
		if err == nil {
			merged = commit
		}
	}

	rep, results, err := x.verifyMerged(ctx, rc, c, st, intWT, set, before.Commit)
	if err == nil && reportOK(rep) {
		if err := e.saveBaseline(ctx, p.Effort, baselineFrom(merged, results)); err != nil {
			return StageResult{}, err
		}
		return mergeResult(OutcomePass, "merged "+merged, mergeReport{Kind: "merged", Commit: merged, Report: &rep})
	}
	// Anything short of a green integrated tree undoes the merge; the user
	// never sees an unverified integration commit.
	if rerr := g.ResetIntegration(context.WithoutCancel(ctx), repo, intWT, branch, before.Commit); rerr != nil {
		return StageResult{}, errors.Join(err, fmt.Errorf("reset integration branch after failed merge: %w", rerr))
	}
	if err != nil {
		return StageResult{}, err
	}
	return mergeResult(OutcomeRepair, "post-merge verify failed: "+failingChecks(rep), mergeReport{Kind: "verify", Report: &rep})
}

// preMerge is what a merge stage writes into its stage directory before it
// touches the integration branch, so reconcile can undo a merge whose stage
// was lost to a crash.
type preMerge struct {
	Project string `json:"project"`
	Effort  int64  `json:"effort"`
	Commit  string `json:"commit"`
	Branch  string `json:"branch,omitempty"`
}

func (e *Engine) preMergeFile(stage int64) string {
	return filepath.Join(e.StageDir(stage), "pre_merge.json")
}

func (e *Engine) recordPreMerge(stage int64, p StagePayload, commit, branch string) error {
	b, err := json.Marshal(preMerge{Project: p.Project, Effort: p.Effort, Commit: commit, Branch: branch})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(e.StageDir(stage), 0o700); err != nil {
		return err
	}
	return os.WriteFile(e.preMergeFile(stage), b, 0o600)
}

// undoLostMerge resets the integration branch to the commit recorded before a
// merge stage that was closed infra:lost, so an unverified (or unrecorded)
// merge commit does not stay on it. A stage that never started its merge has
// no record and nothing to undo.
func (e *Engine) undoLostMerge(ctx context.Context, stage int64) error {
	g := e.deps.Git
	if g == nil {
		return nil
	}
	b, err := os.ReadFile(e.preMergeFile(stage))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var pm preMerge
	if err := json.Unmarshal(b, &pm); err != nil {
		return err
	}
	proj, err := e.deps.Store.GetProject(ctx, pm.Project)
	if err != nil {
		return err
	}
	ef, err := e.deps.Store.GetEffort(ctx, pm.Effort)
	if err != nil {
		return err
	}
	intWT, err := g.IntegrationPath(proj.Slug, effortName(ef.ID))
	if err != nil {
		return err
	}
	if _, err := os.Stat(intWT); err != nil {
		return nil // effort already cleaned up
	}
	branch := pm.Branch
	if branch == "" {
		branch = ef.IntegrationBranch
	}
	if err := g.ResetIntegration(ctx, proj.RepoPath, intWT, branch, pm.Commit); err != nil {
		return fmt.Errorf("reset integration after lost merge stage %d: %w", stage, err)
	}
	return os.Remove(e.preMergeFile(stage))
}

// verifyMerged runs the feedback commands on the integrated tree against the
// baseline, with verify_timeout.
func (x mergeExecutor) verifyMerged(ctx context.Context, rc golane.RunContext, c *chain, st model.Stage, intWT string, set store.Settings, baseCommit string) (verify.VerifyReport, []verify.CommandResult, error) {
	e := x.e
	ctx, cancel := withTimeout(ctx, set.VerifyTimeout)
	defer cancel()
	admin, err := e.deps.Git.AdminGitDir(ctx, c.proj.RepoPath, intWT)
	if err != nil {
		return verify.VerifyReport{}, nil, err
	}
	rep := verify.VerifyReport{Checks: []verify.Check{}, Warnings: []string{}, NewFailures: []string{}, BaselineFailures: []string{}}
	toolchains := model.MergeToolchains(c.proj.Toolchains, model.TaskToolchains(c.task.TaskDef))
	dotnet := model.HasToolchain(c.task.TaskDef, model.ToolchainDotnet)
	results, err := e.feedback(ctx, c, &rep, intWT, admin, filepath.Join(e.StageDir(st.ID), "home"), st.ID, set, c.touchedFiles(), toolchains, dotnet)
	// Carry diff-lint findings on the merged tree into the report, with file,
	// line and rule, so a post-merge repair prompt names them. Honour the
	// worktree's exceptions list and lint_mode the same way task verify does.
	lintCheck, lintWarnings, ran := verify.LintCheck(ctx, intWT, admin, baseCommit, c.touchedFiles(), set.LintMode)
	if ran {
		rep.Checks = append(rep.Checks, lintCheck)
		rep.Warnings = append(rep.Warnings, lintWarnings...)
	}
	rep.Finalize()
	return rep, results, err
}

// keptDirty reports whether err is gitsvc refusing to remove a worktree that
// still holds uncommitted work. That work is left in place for the owner, the
// flow carries on, and the refusal is logged so it can be found.
func keptDirty(err error) bool {
	if !errors.Is(err, gitsvc.ErrDirtyWorktree) {
		return false
	}
	log.Printf("agentflow: kept worktree with uncommitted work: %v", err)
	return true
}

// completeAttempt runs once a merge stage passed: the attempt is passed, its
// worktree and branch are removed (ST4), dependents become ready (derived) and
// the effort completes when every task is passed or overridden (AT8). The
// baseline was refreshed by the merge stage itself (V5). Every step tolerates
// having run before, so a restart between steps repeats safely.
func (e *Engine) completeAttempt(ctx context.Context, c *chain) error {
	g := e.deps.Git
	name := effortName(c.eff.ID)
	if e.debugMode(ctx) {
		keptForDebug("the worktree, branch and base commit of task " + c.task.Key)
	} else {
		if err := g.RemoveWorktree(ctx, c.proj.RepoPath, c.att.Worktree); err != nil &&
			!errors.Is(err, gitsvc.ErrNotRegistered) && !keptDirty(err) {
			return fmt.Errorf("remove task worktree: %w", err)
		}
		// Already merged, so the branch only clutters the user's repo. A re-run
		// finds it gone.
		_ = g.DeleteBranch(ctx, c.proj.RepoPath, gitsvc.TaskBranch(name, taskName(c.task)))
		if err := os.RemoveAll(filepath.Dir(e.baseCommitFile(c.task.ID))); err != nil {
			return err
		}
	}
	if err := e.appendProgress(ctx, c, "passed"); err != nil {
		return err
	}
	if err := e.deps.Store.FinishAttempt(ctx, c.att.ID, model.OutcomePassed, "", c.reviewerModel()); err != nil && !errors.Is(err, store.ErrConflict) {
		return err
	}
	return nil
}

// completeEffort marks the effort complete when every task is passed or
// overridden (AT8), the acceptance loop has finished and any configured
// release has landed. The integration branch retains the effort's history.
// Advance calls it for every active effort, so a restart between the last
// task's finish and this point still completes the effort.
func (e *Engine) completeEffort(ctx context.Context, proj store.Project, ef model.Effort) error {
	set, err := e.deps.Store.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return err
	}
	status, err := e.deps.Store.TaskStatuses(ctx, ef.ID, e.limitsFor(set))
	if err != nil {
		return err
	}
	if !model.AllDone(status) {
		return e.judgePass(ctx, proj, ef, status)
	}
	if proj.ReleaseBranch != "" {
		if ok, err := e.releaseAllowed(ctx, proj.Slug); err != nil || !ok {
			return err
		}
	}
	if ok, err := e.acceptance(ctx, proj, ef); err != nil || !ok {
		return err
	}
	e.dropPlanFolder(ctx, proj, ef.ID) // a question during the build makes a new one
	if proj.ReleaseBranch != "" {
		if ok, err := e.completeRelease(ctx, proj, ef, status); err != nil || !ok {
			return err
		}
		// The release finalization pass (finishRelease) has already published,
		// marked the effort complete and run the full cleanup pass.
		return nil
	}
	intWT, err := e.deps.Git.IntegrationPath(proj.Slug, effortName(ef.ID))
	if err != nil {
		return err
	}
	if e.debugMode(ctx) {
		keptForDebug("the integration worktree and baselines of effort " + strconv.FormatInt(ef.ID, 10))
	} else {
		if err := e.deps.Git.RemoveWorktree(ctx, proj.RepoPath, intWT); err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) && !keptDirty(err) {
			return fmt.Errorf("remove integration worktree: %w", err)
		}
		if err := os.RemoveAll(filepath.Join(e.deps.DataDir, "baselines", strconv.FormatInt(ef.ID, 10))); err != nil {
			return err
		}
	}
	done := model.EffortComplete
	if _, err = e.deps.Store.UpdateEffort(ctx, SystemActor, ef.ID, store.EffortPatch{Status: &done}); err != nil {
		return err
	}
	return e.runs.finish(ctx, proj.Slug, ef)
}
