package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
	"cmd184psu/unified-webapp/internal/taskmaster/golane"
)

// verifyExecutor is the engine-owned verify stage (V1 to V6): the structural
// checks, then the project's feedback commands compared with the baseline.
type verifyExecutor struct{ e *Engine }

// loadChain gathers the project, effort, task, attempt and stages a payload
// names.
func (e *Engine) loadChain(ctx context.Context, p StagePayload) (*chain, error) {
	s := e.deps.Store
	c := &chain{}
	var err error
	if c.proj, err = s.GetProject(ctx, p.Project); err != nil {
		return nil, err
	}
	if c.eff, err = s.GetEffort(ctx, p.Effort); err != nil {
		return nil, err
	}
	if c.att, err = s.GetAttempt(ctx, p.Attempt); err != nil {
		return nil, err
	}
	if c.task, err = s.GetTask(ctx, c.att.Task); err != nil {
		return nil, err
	}
	c.stages, err = s.ListAttemptStages(ctx, c.att.ID)
	return c, err
}

// Execute implements Executor. A failing verify is the stage outcome repair
// with the report attached; the report is also the reviewer's evidence.
func (x verifyExecutor) Execute(ctx context.Context, rc golane.RunContext, st model.Stage, p StagePayload) (StageResult, error) {
	e := x.e
	if isReleaseVerify(st) {
		return e.verifyRelease(ctx, st, p)
	}
	c, err := e.loadChain(ctx, p)
	if err != nil {
		return StageResult{}, err
	}
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Project)
	if err != nil {
		return StageResult{}, err
	}
	ctx, cancel := withTimeout(ctx, set.VerifyTimeout)
	defer cancel()
	admin, err := e.deps.Git.AdminGitDir(ctx, c.proj.RepoPath, c.att.Worktree)
	if err != nil {
		return StageResult{}, err
	}
	// Refresh a task whose base is behind the effort tip before verify: merge
	// the effort tip into the task branch and rewrite the base commit. A
	// conflict on a file the task touches leaves the merge in progress with
	// markers for the model to resolve by editing files only; the engine
	// completes the merge on the next verify once no marker remains. A refresh
	// that only touches files the task does not touch merges cleanly and keeps
	// the attempt.
	if e.deps.Git != nil {
		branch := c.eff.IntegrationBranch
		if branch == "" {
			if b, _, err := e.ensureIntegration(ctx, c.proj, p.Effort); err == nil {
				branch = b
			}
		}
		if branch != "" {
			if tip, err := e.deps.Git.HeadOfBranch(ctx, c.proj.RepoPath, branch); err == nil && tip != "" {
				if baseBytes, berr := os.ReadFile(e.baseCommitFile(c.task.ID)); berr == nil {
					base := strings.TrimSpace(string(baseBytes))
					if base != "" && base != tip {
						mb, merr := e.deps.Git.MergeBase(ctx, c.proj.RepoPath, base, tip)
						if merr == nil && mb == base {
							if mergeInProgress(admin) {
								// A previous refresh left a conflicted merge for
								// the model. Finish it once the markers are gone.
								if marked := conflictMarkers(c.att.Worktree, c.touchedFiles()); len(marked) > 0 {
									reason := "task base refresh conflict: " + strings.Join(marked, ", ")
									if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, reason); err != nil {
										return StageResult{}, err
									}
									return StageResult{Outcome: OutcomeRepair, Raw: reason}, nil
								}
								if res, err := e.completeBaseRefresh(ctx, c, tip); err != nil {
									return StageResult{}, err
								} else if res != nil {
									return *res, nil
								}
							} else {
								// Commit pending worker edits first so the tip
								// merge does not refuse with "local changes would
								// be overwritten by merge" (which reports no
								// conflicted path). Errors (incl. nothing to
								// commit) are harmless here.
								_, _ = e.deps.Git.CommitAll(ctx, c.proj.RepoPath, c.att.Worktree, c.task.Key+": pending work before base refresh", gitsvc.Trailers{Task: taskName(c.task), Attempt: c.att.N})
								conflicts, merr := e.deps.Git.PrepareConflictRepair(ctx, c.proj.RepoPath, c.att.Worktree, branch)
								if len(conflicts) > 0 {
									// Leave the merge in progress with markers: the
									// model edits only these files, and the engine
									// completes the merge once no marker remains.
									reason := "task base refresh conflict: " + strings.Join(conflicts, ", ")
									if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, reason); err != nil {
										return StageResult{}, err
									}
									return StageResult{Outcome: OutcomeRepair, Raw: reason}, nil
								}
								if merr != nil {
									_ = e.deps.Git.AbortMerge(ctx, c.proj.RepoPath, c.att.Worktree)
									reason := "task base refresh failed: " + merr.Error()
									if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, reason); err != nil {
										return StageResult{}, err
									}
									return StageResult{Outcome: OutcomeRepair, Raw: reason}, nil
								}
								if res, err := e.completeBaseRefresh(ctx, c, tip); err != nil {
									return StageResult{}, err
								} else if res != nil {
									return *res, nil
								}
							}
							// The refresh changed the worktree after the stage's input
							// hash was recorded; record the hash of the tree this
							// stage actually verifies so the post-stage staleness
							// check does not discard it.
							if ih, herr := e.stageInputHash(ctx, p.Project, st); herr == nil {
								if err := e.deps.Store.SetStageInputHash(ctx, st.ID, ih); err != nil {
									return StageResult{}, err
								}
							}
						}
					}
				}
			}
		}
	}
	base, err := os.ReadFile(e.baseCommitFile(c.task.ID))
	if err != nil {
		return StageResult{}, fmt.Errorf("task base commit: %w", err)
	}
	others, err := e.ownedByOthers(ctx, c, e.limitsFor(set))
	if err != nil {
		return StageResult{}, err
	}
	rep, err := verify.Structural(ctx, verify.Input{
		Worktree: c.att.Worktree, GitDir: admin, BaseCommit: strings.TrimSpace(string(base)), FilesTouched: c.task.FilesTouched,
		OwnedByOthers: others, NoChangesReason: c.noChangesReason(), LintMode: set.LintMode,
	})
	if err != nil {
		return StageResult{}, err
	}
	unchanged := rep.Pass && len(rep.Checks) == 1 && rep.Checks[0].Name == verify.CheckNoChanges
	toolchains := model.MergeToolchains(c.proj.Toolchains, model.TaskToolchains(c.task.TaskDef))
	dotnet := model.HasToolchain(c.task.TaskDef, model.ToolchainDotnet)
	var hostOutput sandbox.UnconfinedResult
	profile, requested := e.unconfinedProfile(c.proj.Slug, c.eff.ID, c.task.Key)
	if rep.Pass && requested {
		check, output, err := e.verifyOnHost(ctx, c, st, profile)
		if err != nil {
			return StageResult{}, err
		}
		rep.Checks = append(rep.Checks, check)
		rep.Pass = check.Pass
		hostOutput = output
	}
	if rep.Pass {
		if _, err := e.feedback(ctx, c, &rep, c.att.Worktree, admin, filepath.Join(e.StageDir(st.ID), "home"), st.ID, set, c.touchedFiles(), toolchains, dotnet); err != nil {
			return StageResult{}, err
		}
	}
	if rep.Pass && model.RequiresGoRegression(c.task.Prompt, c.task.Acceptance, c.task.FilesTouched) {
		check := e.regressionCheck(ctx, c, st.ID, strings.TrimSpace(string(base)), unchanged, set, toolchains)
		rep.Checks = append(rep.Checks, check)
		rep.Finalize()
	}
	rep.Finalize()
	return e.reportResult(ctx, p, rep, requested, hostOutput)
}

// mergeInProgress reports whether wt's git dir carries an in-progress merge.
func mergeInProgress(admin string) bool {
	_, err := os.Stat(filepath.Join(admin, "MERGE_HEAD"))
	return err == nil
}

// abortStaleBaseRefresh ends an engine-owned base-refresh merge left in a
// halted task's worktree while the task's recorded base is still behind the
// integration tip. retryClean calls it before rebuilding the worktree; an
// arbitrary merge marker with no pending base refresh is left alone so
// retryClean keeps refusing it.
func (e *Engine) abortStaleBaseRefresh(ctx context.Context, proj store.Project, taskID int64, wt, tip string) error {
	admin, err := e.deps.Git.AdminGitDir(ctx, proj.RepoPath, wt)
	if err != nil || !mergeInProgress(admin) {
		return nil
	}
	b, err := os.ReadFile(e.baseCommitFile(taskID))
	if err != nil {
		return nil
	}
	base := strings.TrimSpace(string(b))
	if base == "" || base == tip {
		return nil
	}
	mb, err := e.deps.Git.MergeBase(ctx, proj.RepoPath, base, tip)
	if err != nil || mb != base {
		return nil
	}
	return e.deps.Git.AbortMerge(ctx, proj.RepoPath, wt)
}

// completeBaseRefresh finishes a prepared merge (clean, or resolved by the
// model in a previous repair attempt) and refreshes the task's base commit.
// It returns a stage result to return when the merge could not be completed,
// and a real error only for a storage failure.
func (e *Engine) completeBaseRefresh(ctx context.Context, c *chain, tip string) (*StageResult, error) {
	if err := e.deps.Git.CompleteMerge(ctx, c.proj.RepoPath, c.att.Worktree); err != nil {
		_ = e.deps.Git.AbortMerge(ctx, c.proj.RepoPath, c.att.Worktree)
		reason := "task base refresh failed: " + err.Error()
		if serr := e.deps.Store.SetWaitingReason(ctx, c.task.ID, reason); serr != nil {
			return nil, serr
		}
		res := StageResult{Outcome: OutcomeRepair, Raw: reason}
		return &res, nil
	}
	if err := e.writeBaseCommit(c.task.ID, tip); err != nil {
		return nil, err
	}
	// The conflict (if any) is resolved now; drop any stale waiting reason.
	_ = e.deps.Store.SetWaitingReason(ctx, c.task.ID, "")
	return nil, nil
}

// withTimeout applies verify_timeout; zero means none.
func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

// reportResult turns a report into the stage result: pass when green, repair
// with the failing checks listed otherwise. The report is the parsed output.
func (e *Engine) reportResult(ctx context.Context, p StagePayload, rep verify.VerifyReport, requested bool, hostOutput sandbox.UnconfinedResult) (StageResult, error) {
	b, err := json.Marshal(rep)
	if err != nil {
		return StageResult{}, err
	}
	res := StageResult{Outcome: OutcomePass, Raw: "verify passed", Parsed: b}
	if !reportOK(rep) {
		res.Outcome = OutcomeRepair
		res.Raw = "verify failed: " + failingChecks(rep)
		return res, nil
	}
	if rep.Pass && requested {
		stale, err := e.stale(ctx, p)
		if err != nil {
			return StageResult{}, err
		}
		if stale {
			return StageResult{Outcome: OutcomeDiscarded, Raw: "verify queue changed before output publication"}, nil
		}
	}
	if err := hostOutput.Publish(ctx); err != nil {
		return StageResult{}, fmt.Errorf("publish host verification output: %w", err)
	}
	return res, nil
}

// reportOK is the report's verdict; a report with no checks at all (no
// feedback commands, nothing to compare) is green.
func reportOK(rep verify.VerifyReport) bool {
	return len(rep.Checks) == 0 || rep.Pass
}

func failingChecks(rep verify.VerifyReport) string {
	var out []string
	for _, ch := range rep.Checks {
		if !ch.Pass {
			out = append(out, ch.Name+" "+strings.Join(ch.Details, "; "))
		}
	}
	return strings.Join(out, " | ")
}

// dockerSpec is the container a project's feedback commands run in, or nil for
// a host project. It checks spec's mounts first (a path the VM does not share is
// refused without booting it), then starts the runtime, so a Docker that cannot
// come up fails with the reason rather than at the first command (AF-12).
//
// The host sandbox template's extra binds and PATH dirs (the host's Go module cache, host
// toolchains) are dropped: a container has the image's toolchains, and the project's
// docker_mounts are its only extra binds. A host path there would be a Mac binary or a
// directory the VM does not share.
func (e *Engine) dockerSpec(ctx context.Context, p store.Project, name string, spec *sandbox.Spec) error {
	if p.Sandbox != "docker" {
		return nil
	}
	d, err := sandbox.NewDocker(p.DockerImage, p.DockerNetwork, p.DockerSELinux, e.deps.DockerProxy, name, sandbox.HostUser(), p.DockerMounts)
	if err != nil {
		return fmt.Errorf("project %s: %w", p.Slug, err)
	}
	if e.deps.Containers == nil {
		return fmt.Errorf("project %s: docker sandbox is not configured", p.Slug)
	}
	d.Shared = e.deps.Containers.SharedPaths()
	d.Instance = e.deps.Containers.Instance()
	spec.Docker, spec.ExtraROBinds, spec.PathDirs = d, nil, nil
	if err := sandbox.CheckDockerMounts(*spec); err != nil {
		spec.Docker = nil
		return fmt.Errorf("project %s: %w", p.Slug, err)
	}
	if err := e.deps.Containers.Ensure(ctx); err != nil {
		spec.Docker = nil
		return err
	}
	return nil
}

// feedbackSpec is the sandbox for feedback commands run on wt: the configured
// template plus this worktree, its trusted git dirs, and the project's
// toolchains and feedback environment (AF-6). The worktree is read-only unless
// the caller runs in a copy; caches go to the stage home.
func (e *Engine) feedbackSpec(p store.Project, wt, admin, home string, toolchains []string) (sandbox.Spec, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return sandbox.Spec{}, err
	}
	s := e.deps.Sandbox
	s.Env = maps.Clone(s.Env)
	s.PathDirs = slices.Clone(s.PathDirs)
	s.ExtraROBinds = slices.Clone(s.ExtraROBinds)
	s.Worktree, s.ReadOnlyWorktree = wt, true
	s.WorktreeGitDir = admin
	s.Unsandboxed = p.Unsandboxed
	s.RepoGitDir = filepath.Dir(filepath.Dir(admin))
	s.StageHome = home
	if err := sandbox.ApplyToolchains(&s, toolchains); err != nil {
		return sandbox.Spec{}, err
	}
	for k, v := range p.FeedbackEnv {
		if s.Env == nil {
			s.Env = map[string]string{}
		}
		s.Env[k] = v
	}
	return s, nil
}

// verifyWorktree is the directory feedback commands run in: wt itself, or a
// copy of it when the project sets verify_in_copy. A feedback command may not
// write to the worktree it verifies, and a toolchain such as .NET writes bin/
// and obj/ next to the sources, so that project is verified on a copy the
// stage home holds and the next run replaces (AF-6).
func verifyWorktree(p store.Project, wt, home string, forceCopy bool) (string, bool, error) {
	if !p.VerifyInCopy && !forceCopy {
		return wt, false, nil
	}
	dst := filepath.Join(home, "verify-copy")
	if err := verify.CopyWorktree(dst, wt); err != nil {
		return "", false, err
	}
	return dst, true, nil
}

func (e *Engine) checkFeedbackInputs(ctx context.Context, cfg verify.FeedbackConfig, p store.Project) error {
	if len(p.RequiredFeedbackEnv) == 0 {
		return nil
	}
	return e.feedbackInputCheck(ctx, cfg, p.RequiredFeedbackEnv)
}

// preflightWorker checks the task's verifier view even if the effort already
// has a baseline. Use a disposable copy when task verification would do so.
func (e *Engine) preflightWorker(ctx context.Context, p store.Project, att model.Attempt, stage StagePayload) error {
	if len(p.RequiredFeedbackEnv) == 0 {
		return nil
	}
	task, err := e.deps.Store.GetTask(ctx, att.Task)
	if err != nil {
		return err
	}
	stage.Task = att.Task
	return e.probeFeedbackView(ctx, p, att.Worktree, stage, model.MergeToolchains(p.Toolchains, model.TaskToolchains(task.TaskDef)), model.HasToolchain(task.TaskDef, model.ToolchainDotnet))
}

// probeFeedbackView uses the verifier's worktree, toolchain mounts and sandbox.
func (e *Engine) probeFeedbackView(ctx context.Context, p store.Project, root string, stage StagePayload, toolchains []string, dotnet bool) error {
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Slug)
	if err != nil {
		return err
	}
	admin, err := e.deps.Git.AdminGitDir(ctx, p.RepoPath, root)
	if err != nil {
		return err
	}
	home := filepath.Join(e.StageDir(stage.Stage), "feedback-preflight")
	defer func() { _, _ = removeCleanPath(home, nil) }()
	wt, writable, err := verifyWorktree(p, root, home, dotnet)
	if err != nil {
		return err
	}
	spec, err := e.feedbackSpec(p, wt, admin, home, toolchains)
	if err != nil {
		return err
	}
	name := sandbox.ContainerName(p.Slug, stage.Effort, stage.Task, fmt.Sprintf("%d-preflight", stage.Stage))
	if err := e.dockerSpec(ctx, p, name, &spec); err != nil {
		return err
	}
	if spec.Docker != nil {
		defer e.deps.Containers.Release()
	}
	spec.LoopbackNet = dotnet && spec.Docker == nil
	cfg := verify.FeedbackConfig{Spec: spec, Timeout: set.VerifyTimeout, WritableWorktree: writable}
	return e.checkFeedbackInputs(ctx, cfg, p)
}

// feedback runs the project's feedback commands on wt and compares them with
// the effort's baseline into rep (V5). It returns the raw results so a merge
// can refresh the baseline from them.
func (e *Engine) feedback(ctx context.Context, c *chain, rep *verify.VerifyReport, wt, admin, home string, stage int64, set store.Settings, touched []string, toolchains []string, loopback bool) ([]verify.CommandResult, error) {
	wt, writable, err := verifyWorktree(c.proj, wt, home, loopback)
	if err != nil {
		return nil, err
	}
	cmds, err := e.feedbackCommands(c.proj, c.eff.ID, wt)
	if err != nil {
		return nil, err
	}
	cmds = verify.ForToolchains(cmds, toolchains)
	if touchesWeb(touched) {
		cmds = append(cmds, verify.Argv{"npm", "run", "typecheck"}, verify.Argv{"npm", "run", "test:web"})
	}
	if len(cmds) == 0 && len(c.proj.RequiredFeedbackEnv) == 0 {
		return nil, nil
	}
	spec, err := e.feedbackSpec(c.proj, wt, admin, home, toolchains)
	if err != nil {
		return nil, err
	}
	if err = e.dockerSpec(ctx, c.proj, sandbox.ContainerName(c.proj.Slug, c.eff.ID, c.task.ID, strconv.FormatInt(stage, 10)), &spec); err != nil {
		return nil, err
	}
	if spec.Docker != nil {
		defer e.deps.Containers.Release()
	}
	spec.ReadOnlyWorktree = !writable
	// A container has its own loopback whatever its network mode, so LoopbackNet
	// (a host-sandbox rule) applies only outside docker.
	spec.LoopbackNet = loopback && spec.Docker == nil
	cfg := verify.FeedbackConfig{Spec: spec, Timeout: set.VerifyTimeout, WritableWorktree: writable}
	if err := e.checkFeedbackInputs(ctx, cfg, c.proj); err != nil {
		return nil, err
	}
	if len(cmds) == 0 {
		return nil, nil
	}
	results, err := verify.RunFeedback(ctx, cfg, cmds)
	if err != nil {
		return nil, err
	}
	base, err := e.loadBaseline(ctx, c.eff.ID)
	if err != nil {
		return nil, err
	}
	verify.Compare(rep, results, base, touched)
	return results, nil
}

func (e *Engine) loadBaseline(ctx context.Context, effort int64) (verify.Baseline, error) {
	_, js, err := e.deps.Store.LatestBaseline(ctx, effort)
	if errors.Is(err, store.ErrNotFound) {
		return verify.Baseline{}, nil
	}
	if err != nil {
		return verify.Baseline{}, err
	}
	var b verify.Baseline
	return b, json.Unmarshal([]byte(js), &b)
}

// baselineFrom is the baseline a feedback run implies at commit: every
// failure it saw.
func baselineFrom(commit string, results []verify.CommandResult) verify.Baseline {
	b := verify.Baseline{Commit: commit, Failures: []verify.Failure{}}
	for _, r := range results {
		b.Failures = append(b.Failures, r.Failures...)
	}
	return b
}

func (e *Engine) saveBaseline(ctx context.Context, effort int64, b verify.Baseline) error {
	js, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return e.deps.Store.SaveBaseline(ctx, effort, b.Commit, string(js))
}

// ensureBaseline records the feedback baseline on the integration worktree if
// the effort has none (V5). It runs before the first work stage touches
// anything, so the baseline is the base commit as the user left it.
func (e *Engine) ensureBaseline(ctx context.Context, proj store.Project, effort int64, intWT string) error {
	if _, _, err := e.deps.Store.LatestBaseline(ctx, effort); err == nil {
		return nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	head, err := e.deps.Git.Head(ctx, intWT)
	if err != nil {
		return err
	}
	set, err := e.deps.Store.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return err
	}
	cmds, err := e.feedbackCommands(proj, effort, intWT)
	if err != nil {
		return err
	}
	if hasWebPackageJSON(intWT) {
		cmds = append(cmds, verify.Argv{"npm", "run", "typecheck"}, verify.Argv{"npm", "run", "test:web"})
	}
	base := verify.Baseline{Commit: head.Commit, Failures: []verify.Failure{}}
	if len(cmds) > 0 || len(proj.RequiredFeedbackEnv) > 0 {
		admin, err := e.deps.Git.AdminGitDir(ctx, proj.RepoPath, intWT)
		if err != nil {
			return err
		}
		home := filepath.Join(e.deps.DataDir, "baselines", strconv.FormatInt(effort, 10))
		wt, writable, err := verifyWorktree(proj, intWT, home, false)
		if err != nil {
			return err
		}
		if cmds, err = e.feedbackCommands(proj, effort, wt); err != nil {
			return err
		}
		if hasWebPackageJSON(wt) {
			cmds = append(cmds, verify.Argv{"npm", "run", "typecheck"}, verify.Argv{"npm", "run", "test:web"})
		}
		spec, err := e.feedbackSpec(proj, wt, admin, home, proj.Toolchains)
		if err != nil {
			return err
		}
		if err = e.dockerSpec(ctx, proj, sandbox.ContainerName(proj.Slug, effort, 0, "baseline"), &spec); err != nil {
			return err
		}
		if spec.Docker != nil {
			defer e.deps.Containers.Release()
		}
		spec.ReadOnlyWorktree = !writable
		cfg := verify.FeedbackConfig{Spec: spec, Timeout: set.VerifyTimeout, WritableWorktree: writable}
		if err := e.checkFeedbackInputs(ctx, cfg, proj); err != nil {
			return err
		}
		bctx, cancel := withTimeout(ctx, set.VerifyTimeout)
		defer cancel()
		if base, err = verify.RecordBaseline(bctx, cfg, cmds, head.Commit); err != nil {
			return fmt.Errorf("record baseline: %w", err)
		}
	}
	return e.saveBaseline(ctx, effort, base)
}

// reviewEvidence is the section of the reviewer's prompt that carries the
// attempt's VerifyReport (V6).
func (e *Engine) reviewEvidence(ctx context.Context, attempt int64) (string, error) {
	stages, err := e.deps.Store.ListAttemptStages(ctx, attempt)
	if err != nil {
		return "", err
	}
	for i := len(stages) - 1; i >= 0; i-- {
		if st := stages[i]; st.Role == "verify" && len(st.Parsed) > 0 {
			if short, ok := passedReport(st.Parsed); ok {
				return "\n\n## Verify report (engine evidence)\n\n" + short, nil
			}
			return "\n\n## Verify report (engine evidence)\n\n```json\n" + string(st.Parsed) + "\n```\n", nil
		}
	}
	return "", nil
}

// passedReport says a verification that passed in a few lines: what was checked, the warnings
// and the failures that were there before. ok is false for any other report, which is shown whole.
func passedReport(parsed []byte) (string, bool) {
	var r model.VerifyReport
	// Strict: a report with anything more than these fields, such as the proof that a new test
	// failed before the change, is evidence the reviewer must see.
	dec := json.NewDecoder(bytes.NewReader(parsed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil || !r.Pass || len(r.NewFailures) > 0 || len(r.Checks) == 0 {
		return "", false
	}
	names := make([]string, 0, len(r.Checks))
	for _, c := range r.Checks {
		if !c.Pass || c.Detail != "" {
			return "", false
		}
		names = append(names, c.Name)
	}
	out := "Verification passed. Every one of these checks passed: " + strings.Join(names, "; ") + ".\n"
	if len(r.Warnings) > 0 {
		out += "Warnings: " + strings.Join(r.Warnings, "; ") + ".\n"
	}
	if len(r.BaselineFailures) > 0 {
		out += "Failures that were there before this task: " + strings.Join(r.BaselineFailures, "; ") + ".\n"
	}
	return out, true
}

// ownedByOthers are the files that the effort's other tasks are to write and
// that this task is not built on: every task that is neither this one nor one
// of its dependencies, direct or indirect. A dependency's files are already in
// this task's tree, so changing them cannot conflict at merge; a file of an
// unrelated task can (H11). A task already passed (merged) is no longer "to
// write" anything: its files are in the effort branch this task started from, and
// a later task that finds a defect in one of them may fix it (the reviewer sees the
// change as outside files_touched).
func (e *Engine) ownedByOthers(ctx context.Context, c *chain, lim model.Limits) ([]string, error) {
	tasks, err := e.deps.Store.ListTasks(ctx, c.eff.ID)
	if err != nil {
		return nil, err
	}
	status, err := e.deps.Store.TaskStatuses(ctx, c.eff.ID, lim)
	if err != nil {
		return nil, err
	}
	byKey := map[string]model.Task{}
	for _, t := range tasks {
		byKey[t.Key] = t
	}
	upstream := map[string]bool{c.task.Key: true}
	var walk func(key string)
	walk = func(key string) {
		for _, d := range byKey[key].DependsOn {
			if !upstream[d] {
				upstream[d] = true
				walk(d)
			}
		}
	}
	walk(c.task.Key)
	var out []string
	for _, t := range tasks {
		if !upstream[t.Key] && !status[t.Key].Done() {
			for _, f := range t.FilesTouched {
				// A test file is shared (AF-13): another task listing it does not
				// make an edit to it out of scope.
				if !model.IsTestFile(f) {
					out = append(out, f)
				}
			}
		}
	}
	return out, nil
}

// hasWebPackageJSON reports whether wt contains web/package.json.
func hasWebPackageJSON(wt string) bool {
	fi, err := os.Stat(filepath.Join(wt, "web", "package.json"))
	return err == nil && fi.Mode().IsRegular()
}

// touchesWeb reports whether any path in touched begins with web/.
func touchesWeb(touched []string) bool {
	for _, p := range touched {
		if strings.HasPrefix(p, "web/") {
			return true
		}
	}
	return false
}
