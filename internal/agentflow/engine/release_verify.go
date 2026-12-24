package engine

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strconv"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// verifyRelease verifies the pinned release candidate with the project's
// explicit feedback commands. Attempt baselines and host verification grants
// do not transfer to a release.
func (e *Engine) verifyRelease(ctx context.Context, st model.Stage, p StagePayload) (StageResult, error) {
	proj, err := e.deps.Store.GetProject(ctx, p.Project)
	if err != nil {
		return StageResult{}, err
	}
	if len(proj.FeedbackCmds) == 0 {
		return releaseVerificationFailure("no project feedback commands configured")
	}
	tasks, err := e.deps.Store.ListTasks(ctx, p.Effort)
	if err != nil {
		return StageResult{}, err
	}
	chains := proj.Toolchains
	for _, task := range tasks {
		chains = model.MergeToolchains(chains, model.TaskToolchains(task.TaskDef))
	}
	if slices.Contains(chains, model.ToolchainDotnet) {
		return releaseVerificationFailure("this release requires a qualified host verifier for .NET")
	}
	cmds, err := verify.Commands(proj.FeedbackCmds, "")
	if err != nil {
		return releaseVerificationFailure(err.Error())
	}
	if slices.ContainsFunc(cmds, isHostToolFeedback) {
		return releaseVerificationFailure("C# and Godot release checks require a qualified host verifier")
	}
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Project)
	if err != nil {
		return StageResult{}, err
	}
	wt, err := e.releaseCandidateWorktree(ctx, st, p.Project)
	if err != nil {
		return StageResult{}, err
	}
	admin, err := e.deps.Git.AdminGitDir(ctx, proj.RepoPath, wt)
	if err != nil {
		return StageResult{}, err
	}
	home := filepath.Join(e.StageDir(st.ID), "home")
	work, writable, err := verifyWorktree(proj, wt, home, false)
	if err != nil {
		return StageResult{}, err
	}
	spec, _, err := e.checkSpec(ctx, proj, work, admin, home, chains)
	if err != nil {
		return StageResult{}, err
	}
	// Protect checks that inspect Git from object substitution as well.
	env := make(map[string]string, len(spec.Env)+1)
	maps.Copy(env, spec.Env)
	env["GIT_NO_REPLACE_OBJECTS"] = "1"
	spec.Env = env
	name := sandbox.ContainerName(proj.Slug, p.Effort, 0, strconv.FormatInt(st.ID, 10))
	if err := e.dockerSpec(ctx, proj, name, &spec); err != nil {
		return StageResult{}, err
	}
	if spec.Docker != nil {
		defer e.deps.Containers.Release()
	}
	// RunFeedback enforces the configured timeout per concurrent command and
	// fingerprints each timeout. A second identical outer timeout would race
	// that evidence and turn a failed check into a generic cancellation.
	results, err := verify.RunFeedback(ctx, verify.FeedbackConfig{Spec: spec, Timeout: set.VerifyTimeout, WritableWorktree: writable}, cmds)
	if ctx.Err() != nil {
		return StageResult{}, ctx.Err()
	}
	if err != nil {
		return releaseVerificationFailure(err.Error())
	}
	return releaseFeedbackResult(results)
}

func releaseFeedbackResult(results []verify.CommandResult) (StageResult, error) {
	if len(results) == 0 {
		return releaseVerificationFailure("no project feedback command ran")
	}
	var rep verify.VerifyReport
	verify.Compare(&rep, results, verify.Baseline{}, nil)
	return releaseVerificationResult(rep)
}

func releaseVerificationFailure(reason string) (StageResult, error) {
	return releaseVerificationResult(verify.VerifyReport{Checks: []verify.Check{{Name: "release verification", Details: []string{reason}}}})
}

func releaseVerificationResult(rep verify.VerifyReport) (StageResult, error) {
	m := mergeReport{Kind: "release_verify", Report: &rep}
	if !rep.Pass {
		return mergeResult(OutcomeRepair, "release verification failed: "+failingChecks(rep), m)
	}
	return mergeResult(OutcomePass, "release verification passed", m)
}
