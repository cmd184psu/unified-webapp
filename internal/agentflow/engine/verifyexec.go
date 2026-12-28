package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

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
		return e.verifyRelease(ctx, stageLog(rc), st, p)
	}
	c, err := e.loadChain(ctx, p)
	if err != nil {
		return StageResult{}, err
	}
	c.log = stageLog(rc)
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Project)
	if err != nil {
		return StageResult{}, err
	}
	if c.task.ChecksOnBranch() {
		return e.checkGroup(ctx, c, st, p, set)
	}
	// Every command has the time limit of its own (RunFeedback): waiting for room counts for nobody.
	admin, err := e.deps.Git.AdminGitDir(ctx, c.proj.RepoPath, c.att.Worktree)
	if err != nil {
		return StageResult{}, err
	}
	leftOut, err := e.setAsideUnnamed(ctx, c, filepath.Join(e.StageDir(st.ID), "left-out"))
	if err != nil {
		return StageResult{}, err
	}
	if len(leftOut) > 0 {
		if err := e.recordTree(ctx, p.Project, st); err != nil {
			return StageResult{}, err
		}
	}
	if !c.task.WritesOnBranch() { // a writer needs nothing of the others (C6)
		if res, err := e.refreshBase(ctx, c, st, p, admin); err != nil {
			return StageResult{}, err
		} else if res != nil {
			return *res, nil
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
		OwnedByOthers: others, NoChangesReason: c.noChangesReason(), Elsewhere: e.onBuildBranch(ctx, c), LintMode: set.LintMode,
	})
	if err != nil {
		return StageResult{}, err
	}
	release, err := e.releaseToBringIn(ctx, c.eff.ID, c.task.Key)
	if err != nil {
		return StageResult{}, err
	}
	if release != "" {
		rep.Warnings = withoutScopeWarnings(rep.Warnings)
	}
	rep.Warnings = append(rep.Warnings, leftOutWarnings(leftOut)...)
	if c.task.IsResearch() {
		if rep.Pass {
			if err := e.verifyNote(ctx, c, st, set, admin, &rep); err != nil {
				return StageResult{}, err
			}
		}
		rep.Finalize()
		return e.reportResult(ctx, p, rep, false, sandbox.UnconfinedResult{})
	}
	if mends(c.task) && allowNoChange(&rep, nothingToCorrect) {
		return e.reportResult(ctx, p, rep, false, sandbox.UnconfinedResult{})
	}
	// A finished group whose work is on the build branch already is checked and reviewed there like any other.
	landed := c.task.ClosesCluster() && allowNoChange(&rep, "the work of this group is on the build branch already")
	unchanged := !landed && rep.Pass && len(rep.Checks) == 1 && rep.Checks[0].Name == verify.CheckNoChanges
	if rep.Pass && !unchanged && release == "" {
		if err := e.addKeptTestsCheck(ctx, c, &rep, strings.TrimSpace(string(base))); err != nil {
			return StageResult{}, err
		}
	}
	if c.task.WritesOnBranch() {
		if rep.Pass {
			if err := e.addPlannedTestsCheck(ctx, c, &rep); err != nil {
				return StageResult{}, err
			}
			rep.Checks = append(rep.Checks, readsAsItsLanguage(c.att.Worktree, model.WritableFiles(c.task.TaskDef)))
			if err := e.commitForChecks(ctx, c, st); err != nil {
				return StageResult{}, err
			}
		}
		rep.Finalize()
		return e.reportResult(ctx, p, rep, false, sandbox.UnconfinedResult{})
	}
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
	settled, err := e.checkedBefore(ctx, c, unchanged)
	if err != nil {
		return StageResult{}, err
	}
	if rep.Pass && !settled {
		if err := e.commitForChecks(ctx, c, st); err != nil {
			return StageResult{}, err
		}
		if _, err := e.feedback(ctx, c, &rep, c.att.Worktree, admin, filepath.Join(e.StageDir(st.ID), "home"), st.ID, set, c.touchedFiles(), toolchains, dotnet); err != nil {
			return StageResult{}, err
		}
	}
	if rep.Pass {
		if err := e.addPlannedTestsCheck(ctx, c, &rep); err != nil {
			return StageResult{}, err
		}
	}
	if rep.Pass && needsRegression(c.task) {
		check := e.regressionCheck(ctx, c, st.ID, strings.TrimSpace(string(base)), unchanged || landed, set, toolchains)
		rep.Checks = append(rep.Checks, check)
		rep.Finalize()
	}
	if rep.Pass && !unchanged && !landed && needsRedCheck(c.task) {
		rep.Checks = append(rep.Checks, e.redCheck(ctx, c, st.ID, strings.TrimSpace(string(base)), set, toolchains))
	}
	rep.Finalize()
	return e.reportResult(ctx, p, rep, requested, hostOutput)
}

// checkedBefore says whether the project's checks can find nothing new: the task changed nothing, and they found no
// fault in its files before the work.
func (e *Engine) checkedBefore(ctx context.Context, c *chain, unchanged bool) (bool, error) {
	if !unchanged {
		return false, nil
	}
	base, err := e.loadBaseline(ctx, c.eff.ID)
	return err == nil && base.Commit != "" && !base.Touches(c.touchedFiles()), err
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
func (e *Engine) feedbackSpec(ctx context.Context, p store.Project, wt, admin, home string, toolchains []string) (sandbox.Spec, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return sandbox.Spec{}, err
	}
	s := e.deps.Sandbox
	s.Env = maps.Clone(s.Env)
	s.PathDirs = slices.Clone(s.PathDirs)
	s.ExtraROBinds = slices.Clone(s.ExtraROBinds)
	s.HideDirs = slices.Concat(s.HideDirs, p.Research.Barred)
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return sandbox.Spec{}, err
	}
	s.StepBack = set.Tuned(store.TuneStepBack)
	places, err := e.localFiles(ctx, p, wt)
	if err != nil {
		return sandbox.Spec{}, err
	}
	s.ReadDirs = slices.Concat(p.Research.Read, places)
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
	spec, err := e.feedbackSpec(ctx, p, wt, admin, home, toolchains)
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
	tree := wt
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
		cmds = append(cmds, webChecks(wt)...)
	}
	cmds = c.checksFor(cmds)
	if len(cmds) == 0 && len(c.proj.RequiredFeedbackEnv) == 0 {
		return nil, nil
	}
	spec, fault, err := e.checkSpec(ctx, c.proj, wt, admin, home, toolchains)
	if err != nil {
		return nil, err
	}
	if fault != "" {
		rep.Checks = append(rep.Checks, verify.Check{Name: checkGoLibraries, Details: []string{fault}})
		rep.Finalize()
		return nil, nil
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
	place := e.room.place(c.proj.Slug, checkName(c.task))
	cfg := verify.FeedbackConfig{Spec: spec, Timeout: set.VerifyTimeout, WritableWorktree: writable, Room: place, Track: e.checkTracker(c, place), Log: c.log}
	if err := e.checkFeedbackInputs(ctx, cfg, c.proj); err != nil {
		return nil, err
	}
	if len(cmds) == 0 {
		return nil, nil
	}
	e.startWithBuildCache(ctx, c.proj.Slug, home)
	base, err := e.baselineWith(ctx, c.proj, c.eff.ID, cmds, toolchains)
	if err != nil {
		return nil, err
	}
	defer sandbox.EndHome(home)
	if err := e.lookForMissing(ctx, c, base.Commit, toolchains); err != nil {
		return nil, err
	}
	results, err := e.runChecks(ctx, c, cfg, tree, cmds, base, toolchains)
	if err != nil {
		return nil, e.whoseFault(ctx, c, rep, err, cmds, base.Commit, toolchains)
	}
	if !c.writesTestsFirst() { // new tests have to fail, and that is no accident
		if err := verify.RunAgain(ctx, cfg, results, base, touched, set.Tuned(store.TuneCheckAgain)); err != nil {
			return nil, err
		}
	}
	return results, e.compareResults(ctx, c, rep, results, base, touched)
}

// checkTracker watches each command of a check for memory use. A command over the per-command limit ends with the
// room's cause, so the check fails with that message and is not run again (1.1, 2.2).
func (e *Engine) checkTracker(c *chain, place *checkPlace) verify.TrackFunc {
	return func(pid int, argv verify.Argv) func() {
		e.TrackCommand(TrackedCommand{
			PID: pid, Kind: "check", Project: c.proj.Slug, Build: c.eff.Title, Task: c.task.Key, Role: "check",
			Command: argv.String(), Started: e.deps.Clock(), Place: place,
			Cancel: context.CancelCauseFunc(place.stopCheck),
		})
		return func() { e.UntrackCommand(pid) }
	}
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
// a later task that finds a defect in one of them asks for it in needs_files.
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

// stageLog is what a page shows of a running stage, nil for one that runs outside a lane.
func stageLog(rc golane.RunContext) io.Writer {
	if rc == nil {
		return nil
	}
	return rc.Log()
}
