package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/rulings"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/taskmaster/golane"
)

const promptMessage = "Follow the instructions in the prompt."

// StageDir is the stage's private directory: prompt.md, the frozen runner
// config, events.jsonl and the agent's home.
func (e *Engine) StageDir(stage int64) string {
	return filepath.Join(e.deps.DataDir, "stages", strconv.FormatInt(stage, 10))
}

// runStage is the body of every agentflow kind. The stage's outcome is written
// to the agentflow DB before it returns (DBS5), so a lane job that ends in any
// state has an outcome behind it, and a panic is recorded as infra:panic even
// though taskmaster's own recover would also catch it (SV4).
func (e *Engine) runStage(ctx context.Context, rc golane.RunContext, p StagePayload) (any, error) {
	res := e.guarded(ctx, rc, p)
	if res.skip {
		return map[string]int64{"stage": p.Stage}, nil
	}
	if res.Outcome == OutcomeDetached {
		// A seat that keeps working outside the process: no outcome, the stage stays open and
		// the next process adopts it (reconcile.go).
		fmt.Fprintf(rc.Log(), "seat detached: %v\n", res.cause)
		return nil, fmt.Errorf("stage %d: seat detached: %w", p.Stage, res.cause)
	}
	if res.Outcome == OutcomeInfraCrash && ctx.Err() != nil {
		// Cancelled (stop, brake, shutdown) while still setting up: the store
		// calls failed on the dead context, which is a cancel, not a crash.
		res.Outcome = OutcomeInfraCancel
	}
	if res.Outcome == OutcomeInfraCancel && errors.Is(context.Cause(ctx), golane.ErrShutdown) {
		// A restart cut it off, nobody stopped it: a check, review or merge is repeated instead of
		// the finished work being written again (handleInfra).
		res.Outcome = OutcomeInfraLost
	}
	if !IsInfra(res.Outcome) && res.Outcome != OutcomeDiscarded {
		if stale, _ := e.stale(ctx, p); stale {
			res.Outcome = OutcomeDiscarded
		}
	}
	// Usage lands before the outcome: the dispatcher is kicked after the
	// outcome and must see it when it checks the effort's budget.
	if res.Tokens > 0 {
		if err := e.deps.Store.RecordStageTokens(context.WithoutCancel(ctx), p.Stage, res.Tokens); err != nil {
			fmt.Fprintf(rc.Log(), "record token usage: %v\n", err)
		}
	}
	// Stage completion makes a retry eligible. Commit an explicit provider cooldown
	// in the same transaction, even if the runner's context has ended.
	finishCtx := context.WithoutCancel(ctx)
	var finishErr error
	if res.Outcome == OutcomeInfraCrash && res.modelUnavailable {
		finishErr = e.deps.Store.FinishUnavailableStage(finishCtx, p.Stage, res.Outcome, res.Raw, res.Parsed, stallRestBase, stallRestMax, e.deps.Clock())
	} else {
		finishErr = e.deps.Store.FinishStage(finishCtx, p.Stage, res.Outcome, res.Raw, res.Parsed)
	}
	if errors.Is(finishErr, store.ErrConflict) {
		return map[string]int64{"stage": p.Stage}, nil
	}
	if finishErr != nil {
		return nil, fmt.Errorf("stage %d: write outcome %s: %w", p.Stage, res.Outcome, finishErr)
	}
	if res.Outcome == OutcomeInfraUnreachable {
		if err := e.markUnreachable(context.WithoutCancel(ctx), p.Stage); err != nil {
			fmt.Fprintf(rc.Log(), "mark backend down: %v\n", err)
		}
	}
	if err := e.noteRest(context.WithoutCancel(ctx), p.Stage, res.Outcome); err != nil {
		fmt.Fprintf(rc.Log(), "rest model: %v\n", err)
	}
	// AF-15b: drop the stage's home directory once it is decided, when the
	// keep window is zero; larger windows are swept by the retention pruner.
	e.pruneAfterStage(context.WithoutCancel(ctx), p.Stage)
	if e.deps.Kick != nil {
		e.deps.Kick()
	}
	if p.Attempt == 0 {
		// A planning-loop or compile stage: the next step follows from its
		// outcome. A failure here is picked up again by the next tick.
		if err := e.AdvancePlans(context.WithoutCancel(ctx)); err != nil {
			fmt.Fprintf(rc.Log(), "advance plans: %v\n", err)
		}
	}
	if e.deps.Git != nil {
		// The outcome is durable; chain the next stage from it. A failure
		// here is picked up again by the next Advance (tick or completion).
		if err := e.Advance(context.WithoutCancel(ctx)); err != nil {
			fmt.Fprintf(rc.Log(), "advance: %v\n", err)
		}
	}
	if IsInfra(res.Outcome) || res.Outcome == OutcomeTimeout {
		if res.cause == nil {
			return nil, fmt.Errorf("stage %d: %s", p.Stage, res.Outcome)
		}
		return nil, fmt.Errorf("stage %d: %s: %w", p.Stage, res.Outcome, res.cause)
	}
	return map[string]any{"stage": p.Stage, "outcome": res.Outcome}, nil
}

// guarded runs the stage and turns a panic into infra:panic.
func (e *Engine) guarded(ctx context.Context, rc golane.RunContext, p StagePayload) (res StageResult) {
	defer e.useStageHome(p.Stage)()
	defer e.dropBuildCaches(p.Stage)
	defer func() {
		if r := recover(); r != nil {
			msg := fmt.Sprintf("panic: %v", r)
			res = StageResult{Outcome: OutcomeInfraPanic, Raw: msg + "\n" + string(debug.Stack()), cause: errors.New(msg)}
		}
	}()
	return e.execute(ctx, rc, p)
}

// stale reports whether the stage's queue hash is no longer the approved one
// (QA2). Stages without a hash (effort stages) are never stale.
func (e *Engine) stale(ctx context.Context, p StagePayload) (bool, error) {
	st, err := e.deps.Store.GetStage(ctx, p.Stage)
	if err != nil || st.QueueHash == "" {
		return false, err
	}
	if st.InputHash != "" {
		cur, err := e.stageInputHash(ctx, p.Project, st)
		if err != nil {
			return false, err
		}
		return cur != st.InputHash, nil
	}
	cur, err := e.deps.Store.ApprovedQueueHash(ctx, p.Effort)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	return err == nil && cur != st.QueueHash, err
}

func (e *Engine) execute(ctx context.Context, rc golane.RunContext, p StagePayload) StageResult {
	fail := func(err error) StageResult {
		return StageResult{Outcome: OutcomeInfraCrash, Raw: err.Error(), cause: err}
	}
	st, err := e.deps.Store.GetStage(ctx, p.Stage)
	if err != nil {
		return fail(err)
	}
	if st.State == model.StageDone {
		return StageResult{skip: true}
	}
	if st.State == model.StageQueued {
		if err := e.deps.Store.StartStage(ctx, st.ID, rc.JobID()); err != nil && !errors.Is(err, store.ErrConflict) {
			return fail(err)
		}
	}
	// Every relaxation is written to the stage log as well as the stage row,
	// so the run is auditable from either place (AF-6b).
	if len(st.Relaxations) > 0 {
		fmt.Fprintf(rc.Log(), "relaxations for this stage: %s\n", strings.Join(st.Relaxations, ", "))
	}
	if stale, err := e.stale(ctx, p); err != nil {
		return fail(err)
	} else if stale {
		return StageResult{Outcome: OutcomeDiscarded}
	}
	if isReleaseVerify(st) || isReleaseReview(st) {
		defer func() {
			if err := e.removeReleaseWorktree(context.WithoutCancel(ctx), st, p.Project); err != nil {
				fmt.Fprintf(rc.Log(), "clean release checkout: %v\n", err)
			}
		}()
	}
	switch st.Role {
	case "verify", "merge":
		return e.engineStage(ctx, rc, st, p)
	}
	if e.deps.Git != nil && st.Attempt != 0 {
		return e.policedStage(ctx, rc, st, p)
	}
	return e.modelStage(ctx, rc, st, p)
}

// engineStage delegates verify and merge to their executors.
func (e *Engine) engineStage(ctx context.Context, rc golane.RunContext, st model.Stage, p StagePayload) StageResult {
	ex := e.deps.Verify
	if st.Role == "merge" {
		ex = e.deps.Merge
	}
	if ex == nil {
		return StageResult{Outcome: OutcomeInfraCrash, Raw: errNoExecutor.Error(), cause: errNoExecutor}
	}
	res, err := ex.Execute(ctx, rc, st, p)
	if err != nil {
		out := classifyRun(ctx, st.Role, err)
		return StageResult{Outcome: out, Raw: err.Error(), cause: err}
	}
	if res.Outcome == "" {
		err := errors.New("executor returned no outcome")
		return StageResult{Outcome: OutcomeInfraCrash, Raw: err.Error(), cause: err}
	}
	return res
}

// changed tells event stream subscribers that an effort's status just moved,
// after the status is written: the notice sent when a stage's outcome is
// stored comes earlier, so a view that refetches on it still sees the old
// status.
func (e *Engine) changed() {
	if e.deps.Kick != nil {
		e.deps.Kick()
	}
}

func (e *Engine) rulingHeader(ctx context.Context, st model.Stage, project string, files []string) string {
	set, err := e.deps.Store.EffectiveSettings(ctx, project)
	if err != nil {
		return ""
	}
	wd, err := e.workdir(ctx, st, project)
	if err != nil {
		return ""
	}
	return rulings.Header(wd, set.RulingsFile, files, rulings.ParseAreaMap(set.RulingsFileAreaMap))
}

func (e *Engine) effortRulingHeader(ctx context.Context, st model.Stage, project string) string {
	// effortRulingHeader is called only from the buildPrompt path for effort
	// stages (attempt == 0). The project slug is passed in by the caller.
	// The header is the effort-level ruling header: files=nil, so only preamble + process.
	return e.rulingHeader(ctx, st, project, nil)
}

func roleTimeout(set store.Settings, role string) time.Duration {
	switch role {
	case "worker", "cleanup":
		return set.WorkerTimeout
	case "reviewer":
		return set.ReviewTimeout
	case "verify":
		return set.VerifyTimeout
	case "merger":
		return set.MergerTimeout
	case "coordinator":
		return set.CoordinatorTimeout
	}
	return set.PlanTimeout
}

func (e *Engine) buildPrompt(ctx context.Context, st model.Stage, project string) (string, error) {
	return e.buildStagePrompt(ctx, st, project, false)
}

// answerForm names the form of a stage's answer when it is not its role's own: some stages read as a reviewer does but
// do not give a verdict on a task. It must fit how the stage's answer is read (parse, in modelCall).
func answerForm(st model.Stage) string {
	switch {
	case isJudge(st):
		return "judge"
	case isAcceptance(st), isReleaseReview(st):
		return "final check"
	}
	return ""
}

// workdir is the attempt's worktree, or the project repo for effort stages;
// an acceptance check reads the effort's merged result, in the integration
// worktree.
func (e *Engine) workdir(ctx context.Context, st model.Stage, project string) (string, error) {
	if isReleaseReview(st) {
		return e.releaseWorktreePath(project, st.ID), nil
	}
	if isAcceptance(st) && e.deps.Git != nil {
		if dir, err := e.deps.Git.IntegrationPath(project, effortName(st.Effort)); err == nil {
			if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
				return dir, nil
			}
		}
	}
	if isJudge(st) {
		// The planner reads the failing task's own copy: its last try is on disk.
		if _, after := judgeTarget(st.PromptRef); after > 0 {
			if att, err := e.deps.Store.GetAttempt(ctx, after); err == nil && att.Worktree != "" {
				if fi, err := os.Stat(att.Worktree); err == nil && fi.IsDir() {
					return att.Worktree, nil
				}
			}
		}
	}
	if st.Attempt != 0 {
		att, err := e.deps.Store.GetAttempt(ctx, st.Attempt)
		if err != nil {
			return "", err
		}
		if att.Worktree == "" {
			return "", fmt.Errorf("attempt %d has no worktree", att.ID)
		}
		return att.Worktree, nil
	}
	pr, err := e.deps.Store.GetProject(ctx, project)
	if err != nil {
		return "", err
	}
	if st.Role == rolePlanner || st.Role == rolePlanReviewer {
		return e.planFolder(ctx, pr, st.Effort)
	}
	return pr.RepoPath, nil
}

// modelStage runs a model role and reports the tokens its runner calls used
// (AT12), whether or not the stage passed.
func (e *Engine) modelStage(ctx context.Context, rc golane.RunContext, st model.Stage, p StagePayload) StageResult {
	var tokens int64
	res := e.modelCall(ctx, rc, st, p, &tokens)
	res.Tokens = tokens
	return res
}

// modelCall runs a model role: prompt.md, frozen config, the runner with a
// role timeout, one corrective follow-up, then the stored output (SO2, SO3).
// Each runner call adds its usage to *tokens.
func (e *Engine) modelCall(ctx context.Context, rc golane.RunContext, st model.Stage, p StagePayload, tokens *int64) StageResult {
	d := e.deps
	fail := func(err error) StageResult {
		return StageResult{Outcome: OutcomeInfraCrash, Raw: err.Error(), cause: err}
	}
	b, err := d.Store.GetBackend(ctx, st.Backend)
	if err != nil {
		return fail(err)
	}
	// An older process may have already queued a now-ineligible coordinator.
	if isCoordinator(st) && !model.CoordinatorModelAllowed(b.APIType, st.Model) {
		return StageResult{Outcome: OutcomeInfraRerouted, Raw: "Claude is ineligible for the coordinator role"}
	}
	set, err := d.Store.EffectiveSettings(ctx, p.Project)
	if err != nil {
		return fail(err)
	}
	proj, err := d.Store.GetProject(ctx, p.Project)
	if err != nil {
		return fail(err)
	}
	var workdir string
	if isReleaseReview(st) {
		workdir, err = e.releaseCandidateWorktree(ctx, st, p.Project)
	} else {
		workdir, err = e.workdir(ctx, st, p.Project)
	}
	if err != nil {
		return fail(err)
	}
	deliberate := false
	if st.Role == "planner" {
		ef, err := d.Store.GetEffort(ctx, st.Effort)
		if err != nil {
			return fail(err)
		}
		deliberate = ef.Deliberate
	}
	// A terminal seat has the worktree and file tools, so its review prompt names the files.
	// The stale-result hash keeps building the pasted form, which does not depend on a backend.
	prompt, err := e.buildStagePrompt(ctx, st, p.Project, b.APIType == "freebuff_seat")
	if err != nil {
		return fail(err)
	}
	// parse reads the stage's reply; an FRD draft, polish or split is a
	// planner-role stage with its own reply shape.
	purpose := draftPurpose(st)
	parse := func(final string) (json.RawMessage, string, error) {
		if purpose != "" {
			return parseDraft(purpose, final)
		}
		if isAcceptance(st) || isReleaseReview(st) {
			return parseAcceptance(final)
		}
		if isJudge(st) {
			return parseJudge(final)
		}
		if rewordOf(st) != 0 {
			return parseReword(final)
		}
		return parseFinal(st.Role, final, deliberate)
	}
	dir := e.StageDir(st.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fail(err)
	}
	session := e.cutOffSession(ctx, st, b.APIType)
	if session != "" {
		if prompt, err = resumePrompt(); err != nil {
			return fail(err)
		}
	}
	asked, err := promptFor(dir, prompt, e.isSeatAPI(b.APIType))
	if err != nil {
		return fail(err)
	}
	be := runner.Backend{Name: b.Name, Host: b.Host, APIType: b.APIType, CLIPath: b.CLIPath, Slots: b.Slots}
	// A seat keeps its own clock: no deadline and no stall watch on the call, the role's
	// timeout goes to the runner as a budget, and a seat past it is reported as needing
	// attention instead of being failed and retried (AF-9 review finding 1).
	seat := e.isSeatAPI(b.APIType)
	if d.FreezeConfig != nil {
		fb := FrozenBackend{Backend: be, Plugins: proj.Plugins}
		for _, m := range b.Models {
			fb.Models = append(fb.Models, m.Model)
		}
		if _, err := d.FreezeConfig(fb, dir); err != nil {
			return fail(fmt.Errorf("freeze runner config: %w", err))
		}
	}

	job := runner.Job{Project: p.Project, Effort: p.Effort, Stage: p.Stage, Attempt: p.Attempt}
	if p.Task != 0 {
		if t, err := d.Store.GetTask(ctx, p.Task); err == nil {
			job.Task = t.Key
		}
	}
	timeout := roleTimeout(set, st.Role)
	var lastSeen atomic.Int64 // when the model last said anything (H30)
	lastSeen.Store(d.Clock().UnixNano())
	defer e.pulse.forget(st.ID)
	places, err := e.localFiles(ctx, proj, workdir)
	if err != nil {
		return fail(err)
	}
	req := runner.Request{
		Role: st.Role, Answer: answerForm(st), Backend: be, Model: st.Model, Family: familyIn(b.Models, st.Model),
		Workdir: workdir, StageDir: dir, PromptPath: asked.path, Message: promptMessage, Plugins: proj.Plugins, Job: job, SessionID: session,
		Barred: proj.Research.Barred, Read: slices.Concat(proj.Research.Read, places),
		OnEvent: func(ev runner.Event) {
			lastSeen.Store(d.Clock().UnixNano())
			e.pulse.beat(st.ID, d.Clock())
			if ev.Text != "" {
				fmt.Fprintln(rc.Log(), ev.Text)
			}
			rc.Progress(-1, st.Role+": "+ev.Type)
		},
	}
	if b.APIType == "freebuff_seat" {
		home := e.backendHome(ctx, st.Backend)
		fast := slices.Contains(set.FastHomes, home)
		now := d.Clock()
		active, _ := d.Store.ActiveHomeUsedUp(ctx, home, now)
		stState, _ := d.Store.GetSeatModelState(ctx, st.Backend)
		usedUp := []string{}
		for _, r := range active {
			usedUp = append(usedUp, r.Model)
		}
		allThree := true
		for _, m := range store.AllowedSeatModels(fast) {
			matched := false
			for _, r := range active {
				if store.HomeModelMatches(r.Model, m) {
					matched = true
					break
				}
			}
			if !matched {
				allThree = false
				break
			}
		}
		banner := store.BannerModelName(e.readSeatBannerForBackend(ctx, st.Backend))
		selfRefused := banner != "" && stState.RefusedModel != "" && stState.RefusedUntil > now.UnixMilli() &&
			(store.HomeModelMatches(stState.RefusedModel, banner) || store.HomeModelMatches(banner, stState.RefusedModel))
		req.SeatModel = st.Model
		req.UsedUpModels = usedUp
		req.FallbackAllowed = allThree
		if store.IsApprovedSeatModel(st.Model) {
			req.Family = store.SeatModelFamily(st.Model)
		}
		req.KeepSession = banner != "" && !stState.Reclaim && !selfRefused && store.HomeModelMatches(banner, st.Model)
	}
	limitReader(&req, set)
	if file := e.fileGuard(st.ID); readsOnly(st.Role) && d.Git != nil {
		if _, err := os.Stat(file); err == nil {
			req.Damaged = func(ctx context.Context) []string {
				guard, err := d.Git.GuardFiles(ctx, proj.RepoPath, workdir, file)
				if err != nil {
					return nil
				}
				changed, _, err := d.Git.Damage(ctx, proj.RepoPath, workdir, guard)
				if err != nil {
					return nil
				}
				return changed
			}
		}
	}
	// A worker may need files the project names in worker_env, such as an
	// oracle save (AF-14). A regular file is copied into the stage directory,
	// which the sandbox already allows, and the variable points at the copy;
	// other values pass through unchanged.
	if st.Role == "worker" {
		// Default Go parallelism caps, applied unless the project's worker_env
		// names the same variable (a project value wins).
		env := map[string]string{
			"GOFLAGS":    "-p=2 -modcacherw",
			"GOMAXPROCS": "4",
		}
		for k, v := range proj.WorkerEnv {
			if filepath.IsAbs(v) {
				if fi, err := os.Stat(v); err == nil && fi.Mode().IsRegular() {
					dst := filepath.Join(dir, "worker-env", k, filepath.Base(v))
					if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
						return fail(err)
					}
					data, err := os.ReadFile(v)
					if err != nil {
						return fail(fmt.Errorf("worker_env %s: %w", k, err))
					}
					if err := os.WriteFile(dst, data, 0o600); err != nil {
						return fail(fmt.Errorf("worker_env %s: %w", k, err))
					}
					v = dst
				}
			}
			env[k] = v
		}
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			req.Env = append(req.Env, k+"="+env[k])
		}
	}
	if seat {
		req.Budget = timeout
	}
	// Keep the role deadline separate from cancellation of the parent job.
	call := func(r runner.Request) (runner.Result, string, error) {
		cctx := ctx
		if timeout > 0 && !seat {
			var cancel context.CancelFunc
			cctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		stall := set.StallMinutes
		if seat {
			stall = 0
		}
		res, err := e.runWatched(cctx, r, stall, &lastSeen)
		*tokens += usageTokens(res.Usage)
		if res.SessionID != "" {
			if err := d.Store.RecordStageSession(context.WithoutCancel(ctx), st.ID, res.SessionID); err != nil {
				fmt.Fprintf(rc.Log(), "record session: %v\n", err)
			}
		}
		if isDetached(err) {
			return res, OutcomeDetached, err
		}
		out := classifyRun(ctx, st.Role, err)
		if out == OutcomeInfraContext {
			e.learnWindow(ctx, st, err)
		}
		return res, out, err
	}
	failed := func(res runner.Result, outcome string, err error) StageResult {
		raw := res.Final
		if raw == "" {
			raw = err.Error()
		}
		// A missing-model crash must carry the runner's error text so noteRest
		// rests the model even when the stage also produced partial output.
		if providerModelMissing(req, err) && !strings.Contains(raw, modelMissingText) {
			if raw == "" {
				raw = err.Error()
			} else {
				raw = raw + "\n" + err.Error()
			}
		}
		fmt.Fprintf(rc.Log(), "%s: %v\n", outcome, err)
		return StageResult{Outcome: outcome, Raw: raw, cause: err, modelUnavailable: providerModelUnavailable(req, err)}
	}

	res, outcome, err := call(req)
	if outcome != "" {
		return failed(res, outcome, err)
	}
	e.stageNoteSeatModel(ctx, rc, b.APIType, st, req.FallbackAllowed)
	parsed, verdict, perr := parse(res.Final)
	if perr == nil {
		// AF-22: a reviewer repair that contradicts an injected ruling is
		// invalid. Override it to pass, record a coordinator note, and raise a
		// conflicting_guidance attention item. Do not fail the attempt.
		if verdict == OutcomeRepair && st.Role == "reviewer" && p.Task != 0 {
			if t, err := d.Store.GetTask(ctx, p.Task); err == nil {
				rulingsSel := func() []rulings.Ruling {
					if set.RulingsFile == "" || !rulings.CheapExists(filepath.Join(workdir, filepath.Clean(set.RulingsFile))) {
						return nil
					}
					rf, lerr := rulings.Load(filepath.Join(workdir, filepath.Clean(set.RulingsFile)))
					if lerr != nil {
						return nil
					}
					am := rulings.ParseAreaMap(set.RulingsFileAreaMap)
					return rulings.Selected(rf, t.FilesTouched, am)
				}()
				if len(rulingsSel) > 0 && rulings.ContradictsRuling(rulings.ParseReviewIssues(parsed), rulingsSel) {
					verdict = OutcomePass
					ids := make([]string, 0, len(rulingsSel))
					for _, r := range rulingsSel {
						ids = append(ids, r.ID)
					}
					note := fmt.Sprintf("reviewer repair dropped: it contradicted an injected ruling (%s); not a repair — coordinator note", strings.Join(ids, ", "))
					_ = d.Store.AppendProgress(ctx, t.ID, st.Attempt, note)
					e.noteEffort(ctx, SystemActor, "guidance.conflict", p.Effort, map[string]string{"task": t.Key, "note": note})
				}
			}
		}
		return StageResult{Outcome: verdict, Raw: res.Final, Parsed: parsed}
	}
	// A reply with no JSON object that is also not coherent text is gibberish,
	// not a slip: the model is not doing the job, and a second run of it would
	// only cost minutes. Give up on the first try; the retry goes to another
	// model (H11). A coherent prose summary lacks only the object: that gets
	// the corrective follow-up below (H14).
	// An empty final message is not gibberish to be dropped on the first try:
	// it gets the single corrective follow-up below, then fails as
	// infra:unparseable if it is still empty or unparseable (R7). Other
	// incoherent replies (a handful of words, mostly symbols) still fail at
	// once (H11).
	if errors.Is(perr, schema.ErrNoObject) && strings.TrimSpace(res.Final) != "" && schema.Incoherent(res.Final) {
		return failed(res, OutcomeInfraUnparseable, perr)
	}

	if asked.corrects {
		return failed(res, OutcomeInfraUnparseable, perr)
	}
	// One corrective follow-up with the same model (SO2): continue the session
	// when the runner gave one, otherwise re-run with the previous reply.
	fmt.Fprintf(rc.Log(), "reply rejected, sending corrective follow-up: %v\n", perr)
	retry := req
	retry.SessionID = res.SessionID
	text, err := e.correctionPrompt(req, asked.text, res, perr)
	if err != nil {
		return fail(err)
	}
	correction, err := writePrompt(dir, correctionFile, text)
	if err != nil {
		return fail(err)
	}
	retry.PromptPath = correction.path
	res2, outcome, err := call(retry)
	if outcome != "" {
		return failed(res2, outcome, err)
	}
	e.stageNoteSeatModel(ctx, rc, b.APIType, st, retry.FallbackAllowed)
	parsed, verdict, perr2 := parse(res2.Final)
	if perr2 != nil {
		return failed(res2, OutcomeInfraUnparseable, perr2)
	}
	return StageResult{Outcome: verdict, Raw: res2.Final, Parsed: parsed}
}

// stageNoteSeatModel records the model a successful seat call used, so a
// refusal can later return the seat to it.
func (e *Engine) stageNoteSeatModel(ctx context.Context, rc golane.RunContext, apiType string, st model.Stage, fallbackAllowed bool) {
	if apiType != "freebuff_seat" || st.Model == "" || !(store.IsApprovedSeatModel(st.Model) || fallbackAllowed) {
		return
	}
	if err := e.deps.Store.SetSeatLastModel(context.WithoutCancel(ctx), st.Backend, st.Model); err != nil {
		fmt.Fprintf(rc.Log(), "record seat model: %v\n", err)
	}
}

// Caps on what the reviewer's prompt carries, so one large file cannot swamp it.
const (
	reviewFileCap  = 24 << 10
	reviewTotalCap = 96 << 10
)

// reviewFiles is the FILES section of the reviewer's prompt: the worker's own
// log and the current content of every file the task or the worker touched,
// read from the attempt's worktree. A reviewer model with unreliable tool use
// can then judge from the prompt alone instead of guessing about files it
// never opened. With listFiles the section names the paths instead: pasted files
// made a seat's prompt too long for its file reader to get through.
func (e *Engine) reviewFiles(ctx context.Context, att model.Attempt, task model.Task, listFiles bool) string {
	var b strings.Builder
	names := append([]string{}, task.FilesTouched...)
	// Files of the tasks this one depends on are context: code a test calls may
	// live there, and a reviewer that cannot see it reports it as missing.
	ctxNames := e.dependencyFiles(ctx, att, task)
	if stages, err := e.deps.Store.ListAttemptStages(ctx, att.ID); err == nil {
		for i := len(stages) - 1; i >= 0; i-- {
			st := stages[i]
			if st.Role != "worker" || len(st.Parsed) == 0 {
				continue
			}
			var log struct {
				Summary      string   `json:"summary"`
				FilesChanged []string `json:"files_changed"`
				Blocked      string   `json:"blocked"`
			}
			if json.Unmarshal(st.Parsed, &log) == nil {
				fmt.Fprintf(&b, "\n\n## Worker log\n\nSummary: %s\n", log.Summary)
				if log.Blocked != "" {
					fmt.Fprintf(&b, "Blocked: %s\n", log.Blocked)
				}
				names = append(names, log.FilesChanged...)
			}
			break
		}
	}
	owned := e.otherTaskFiles(ctx, task)
	if len(owned) > 0 {
		b.WriteString("\n\n## Owned by other tasks\n")
		for _, p := range owned {
			b.WriteString(p + "\n")
		}
	}
	b.WriteString("\n\n## FILES (read from the worktree after the worker finished)\n")
	if listFiles {
		b.WriteString("\nThe contents are not pasted here: this section names the files. Open each one before judging. Where the text above speaks of the FILES section, it means these files.\n")
	}
	seen, total := map[string]bool{}, 0
	for i, n := range append(names, ctxNames...) {
		if i == len(names) && len(ctxNames) > 0 {
			b.WriteString("\n## Files of the tasks this task depends on (context, not part of this task)\n")
		}
		rel := filepath.Clean(n)
		if rel == "." || filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") || seen[rel] {
			continue
		}
		seen[rel] = true
		data, err := os.ReadFile(filepath.Join(att.Worktree, rel))
		switch {
		case err != nil:
			fmt.Fprintf(&b, "\n### %s\n\nMISSING: the file does not exist in the worktree.\n", rel)
		case listFiles:
			fmt.Fprintf(&b, "\n- %s\n", filepath.Join(att.Worktree, rel))
		case total >= reviewTotalCap:
			fmt.Fprintf(&b, "\n### %s\n\n(omitted: prompt size limit; the file is %s in your working directory; read it before judging)\n", rel, rel)
		default:
			if len(data) > reviewFileCap {
				data = append(data[:reviewFileCap], []byte(fmt.Sprintf("\n... (truncated at %d of %d bytes: the whole file is %s in your working directory; read it before judging)", reviewFileCap, len(data), rel))...)
			}
			total += len(data)
			fmt.Fprintf(&b, "\n### %s\n\n```\n%s\n```\n", rel, strings.TrimRight(string(data), "\n"))
		}
	}
	return b.String()
}

// otherTaskFiles lists the files that unfinished tasks of the same effort own, for the work reviewer: a
// file this task also lists stays in its scope. An error just means less context.
func (e *Engine) otherTaskFiles(ctx context.Context, task model.Task) []string {
	_, ef, t, err := e.locateTask(ctx, task.ID)
	if err != nil {
		return nil
	}
	tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
	if err != nil {
		return nil
	}
	status, err := e.TaskStatuses(ctx, ef.Project, ef.ID)
	if err != nil {
		return nil
	}
	var out []string
	for _, o := range tasks {
		if o.ID == t.ID || status[o.Key] == model.StatusPassed {
			continue
		}
		for _, f := range o.FilesTouched {
			f = path.Clean(strings.TrimSpace(f))
			if !listsFile(t, f) && !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	return out
}

// dependencyFiles lists the files the tasks this task depends on touch, for
// the reviewer's context. Errors just mean less context.
func (e *Engine) dependencyFiles(ctx context.Context, att model.Attempt, task model.Task) []string {
	if len(task.DependsOn) == 0 {
		return nil
	}
	all, err := e.deps.Store.ListQueueTasks(ctx, task.Queue)
	if err != nil {
		return nil
	}
	want := map[string]bool{}
	for _, k := range task.DependsOn {
		want[k] = true
	}
	var out []string
	for _, d := range all {
		if want[d.Key] {
			out = append(out, d.FilesTouched...)
		}
	}
	return out
}

// isDetached says the runner stopped waiting while its seat works on outside the process.
func isDetached(err error) bool {
	var re *runner.Error
	return errors.As(err, &re) && re.Class == runner.ErrDetached
}
