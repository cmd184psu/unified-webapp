package engine

import (
	"context"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strconv"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// verifyRelease verifies the pinned release candidate with the project's
// explicit feedback commands. Attempt baselines and host verification grants
// do not transfer to a release: what counts is the branch it goes into.
func (e *Engine) verifyRelease(ctx context.Context, log io.Writer, st model.Stage, p StagePayload) (StageResult, error) {
	proj, err := e.deps.Store.GetProject(ctx, p.Project)
	if err != nil {
		return StageResult{}, err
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
	if slices.ContainsFunc(proj.FeedbackCmds, isHostToolCommand) {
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
	cmds, reason := releaseCommands(proj, wt)
	if reason != "" {
		return releaseVerificationFailure(reason)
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
	cfg := verify.FeedbackConfig{Spec: spec, Timeout: set.VerifyTimeout, WritableWorktree: writable, Room: e.room.place(proj.Slug, "The finished build"), Log: log}
	results, err := verify.RunFeedback(ctx, cfg, cmds)
	if err == nil {
		err = verify.RunAgain(ctx, cfg, results, verify.Baseline{}, nil, set.Tuned(store.TuneCheckAgain))
	}
	if ctx.Err() != nil {
		return StageResult{}, ctx.Err()
	}
	if missing := noCommand(err); missing != nil { // every task passed with it, so it went missing since
		e.noteMissing(proj, p.Effort, missing, cmds)
		return StageResult{}, err
	}
	e.forgetMissing(p.Effort)
	if err != nil {
		return releaseVerificationFailure(err.Error())
	}
	before, err := e.beforeRelease(ctx, st, proj, results, chains)
	if err != nil {
		return StageResult{}, err
	}
	return releaseFeedbackResult(results, before)
}

// beforeRelease runs the checks that failed on the branch the work goes into. What fails there already does not hold
// the work up.
func (e *Engine) beforeRelease(ctx context.Context, st model.Stage, proj store.Project, results []verify.CommandResult, toolchains []string) (verify.Baseline, error) {
	var failed []verify.Argv
	for _, r := range results {
		if len(r.Failures) > 0 {
			failed = append(failed, r.Argv)
		}
	}
	if len(failed) == 0 {
		return verify.Baseline{}, nil
	}
	plan, err := e.releasePlanForStage(ctx, st)
	if err != nil {
		return verify.Baseline{}, err
	}
	name := "before-" + releaseWorktreeName(st.ID)
	wt, err := e.deps.Git.ReadingCopy(ctx, plan.Repo, proj.Slug, name, plan.Candidate.Base)
	if err != nil {
		return verify.Baseline{}, err
	}
	defer e.dropReadingCopy(ctx, proj, name)
	return e.recordBefore(ctx, proj, st.Effort, wt, failed, toolchains)
}

// isHostToolCommand is isHostToolFeedback for a check as the project states it.
func isHostToolCommand(check string) bool {
	command, err := verify.ParseArgv(check)
	return err == nil && isHostToolFeedback(command)
}

// releaseCommands are the checks a release has to pass: the project's own, else the ones its files call for,
// which every task was checked with. Without any there is a reason why the release cannot be checked.
func releaseCommands(proj store.Project, wt string) ([]verify.Argv, string) {
	cmds, err := verify.Commands(proj.FeedbackCmds, wt)
	if err != nil {
		return nil, err.Error()
	}
	if len(cmds) == 0 {
		return nil, "there are no checks to run: the project names none, and AF found no go.mod, pyproject.toml, package.json with a test script or *.test.js"
	}
	return cmds, ""
}

func releaseFeedbackResult(results []verify.CommandResult, before verify.Baseline) (StageResult, error) {
	if len(results) == 0 {
		return releaseVerificationFailure("no project feedback command ran")
	}
	var rep verify.VerifyReport
	verify.Compare(&rep, results, before, nil)
	return releaseVerificationResult(rep)
}

// releaseNotChecked names the only entry of a report when the checks could not run.
const releaseNotChecked = "release verification"

func releaseVerificationFailure(reason string) (StageResult, error) {
	return releaseVerificationResult(verify.VerifyReport{Checks: []verify.Check{{Name: releaseNotChecked, Details: []string{reason}}}})
}

func releaseVerificationResult(rep verify.VerifyReport) (StageResult, error) {
	m := mergeReport{Kind: "release_verify", Report: &rep}
	if !rep.Pass {
		return mergeResult(OutcomeRepair, "release verification failed: "+failingChecks(rep), m)
	}
	return mergeResult(OutcomePass, "release verification passed", m)
}
