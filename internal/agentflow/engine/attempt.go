package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
	"cmd184psu/unified-webapp/internal/taskmaster/golane"
)

// Engine-owned stages record these as their backend; the names are reserved
// (no backend may use them).
const (
	verifyBackend = "verify"
	mergeBackend  = "merge"
)

// effortName is the effort's name in branch and worktree paths.
func effortName(id int64) string { return "effort-" + strconv.FormatInt(id, 10) }

var gitNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// taskName is the task's name in branch and worktree paths: its key when git
// accepts it, else a name made from its id.
func taskName(t model.Task) string {
	k := t.Key
	if gitNameRE.MatchString(k) && !strings.Contains(k, "..") && !strings.HasSuffix(k, ".lock") && !strings.HasSuffix(k, ".") {
		return k
	}
	return "task-" + strconv.FormatInt(t.ID, 10)
}

// worktreeRoot is where every task and integration worktree lives (PX2).
func (e *Engine) worktreeRoot() string {
	if e.deps.Git != nil {
		return e.deps.Git.WorktreeRoot()
	}
	return filepath.Join(e.deps.DataDir, "worktrees")
}

// taskWorktreePath is the planned worktree of a task.
func (e *Engine) taskWorktreePath(project string, effort int64, t model.Task) string {
	return filepath.Join(e.worktreeRoot(), project, effortName(effort), taskName(t))
}

// baseCommitFile records the integration commit a task's worktree was forked
// from; verify diffs against it. It lives outside the worktree.
func (e *Engine) baseCommitFile(task int64) string {
	return filepath.Join(e.deps.DataDir, "tasks", strconv.FormatInt(task, 10), "base_commit")
}

// chain is everything one attempt's step needs.
type chain struct {
	proj   store.Project
	eff    model.Effort
	task   model.Task
	att    model.Attempt
	stages []model.Stage
}

func (c *chain) payload(queueHash string) StagePayload {
	return StagePayload{Project: c.proj.Slug, Effort: c.eff.ID, Task: c.task.ID, Attempt: c.att.ID, QueueHash: queueHash}
}

// reviewerModel is the model of the attempt's newest review stage, or "".
func (c *chain) reviewerModel() string {
	for i := len(c.stages) - 1; i >= 0; i-- {
		if c.stages[i].Role == "reviewer" {
			return c.stages[i].Model
		}
	}
	return ""
}

// workerModel is the model of the attempt's newest worker stage (a retried
// worker stage may have moved to another model), else the attempt's own.
func (c *chain) workerModel() string {
	for i := len(c.stages) - 1; i >= 0; i-- {
		if c.stages[i].Role == "worker" {
			return c.stages[i].Model
		}
	}
	return c.att.WorkerModel
}

// workerBackend is the backend of the attempt's newest worker stage, or "" when
// no worker stage (and thus no backend) is known yet.
func (c *chain) workerBackend() string {
	for i := len(c.stages) - 1; i >= 0; i-- {
		if c.stages[i].Role == "worker" {
			return c.stages[i].Backend
		}
	}
	return ""
}

// workerOut is the parsed output of the attempt's newest worker stage.
func (c *chain) workerOut() (schema.WorkerOut, bool) {
	for i := len(c.stages) - 1; i >= 0; i-- {
		if c.stages[i].Role == "worker" && len(c.stages[i].Parsed) > 0 {
			w, err := schema.Parse[schema.WorkerOut](c.stages[i].Parsed)
			return w, err == nil
		}
	}
	return schema.WorkerOut{}, false
}

// noChangesReason is what the attempt's newest worker stage declared when it
// found nothing to change, or "".
func (c *chain) noChangesReason() string {
	w, ok := c.workerOut()
	if !ok {
		return ""
	}
	return strings.TrimSpace(w.NoChangesReason)
}

// FailureKind says why an attempt's chain stopped short of a pass.
type FailureKind string

const (
	FailVerify    FailureKind = "verify"           // structural or feedback verify failed (V6)
	FailReview    FailureKind = "review_repair"    // the reviewer asked for a repair
	FailBlocked   FailureKind = "blocked"          // the worker or reviewer needs a human
	FailTimeout   FailureKind = "worker_timeout"   // the worker ran out of time (AT7)
	FailViolation FailureKind = "policy_violation" // a model stage broke the git policy
	FailMerge     FailureKind = "merge"            // merge conflict or post-merge verify failed (PX3)
	FailCommit    FailureKind = "commit"           // the worktree could not be committed
	// FailUnparseable: a worker's replies could not be read. It is the model's
	// fault, so the attempt fails (and the model is passed over), and the
	// infrastructure budget is left for real infrastructure failures (H14).
	FailUnparseable FailureKind = "unparseable"
)

// Failure is a non-passing end of an attempt's chain.
type Failure struct {
	Kind  FailureKind
	Stage model.Stage
}

// Advance moves every open attempt of every active effort one step along the
// chain: work, verify, review, commit, merge. It is driven by stage
// completion, the reconcile tick and Start, and is idempotent: a step is
// taken only when the attempt's newest stage is done and its successor does
// not exist yet, so running it twice, or after a restart, does nothing extra.
func (e *Engine) Advance(ctx context.Context) error {
	if e.deps.Git == nil {
		return nil
	}
	recheckErr := e.recheckVerifierInputs(ctx)
	e.advMu.Lock()
	defer e.advMu.Unlock()
	s := e.deps.Store
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return err
	}
	changed, peerErr := e.advancePeerResults(ctx)
	dryErr := e.advanceDryReviews(ctx)
	errs := []error{recheckErr, peerErr, dryErr}
	for _, p := range projects {
		ef, err := s.ActiveEffort(ctx, p.Slug)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		tasks, err := s.ListTasks(ctx, ef.ID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, t := range tasks {
			atts, err := s.ListAttempts(ctx, t.ID)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			for _, a := range atts {
				if a.Outcome != "" {
					continue
				}
				c := &chain{proj: p, eff: ef, task: t, att: a}
				did, err := e.advanceAttempt(ctx, c)
				changed = changed || did
				if err != nil {
					errs = append(errs, fmt.Errorf("task %s attempt %d: %w", t.Key, a.N, err))
				}
			}
		}
		if err := e.completeEffort(ctx, p, ef); err != nil {
			errs = append(errs, fmt.Errorf("effort %d: %w", ef.ID, err))
			e.blockFailedRelease(ctx, p, ef, err)
		}
	}
	if changed && e.deps.Kick != nil {
		e.deps.Kick()
	}
	return errors.Join(errs...)
}

// advanceAttempt takes the next step of one open attempt. It reports whether
// it changed anything.
func (e *Engine) advanceAttempt(ctx context.Context, c *chain) (bool, error) {
	stages, err := e.deps.Store.ListAttemptStages(ctx, c.att.ID)
	if err != nil || len(stages) == 0 {
		return false, err
	}
	for _, st := range stages {
		if st.State != model.StageDone {
			return false, nil // in flight
		}
	}
	c.stages = stages
	// A stopped project submits nothing (RC1): what a stop or a restart left
	// between stages is abandoned. Pausing and paused projects keep draining.
	// Stop waits for advMu after it flips the state, so no step that read
	// "running" is still submitting once Stop takes its snapshot.
	if e.runs.State(c.proj.Slug) == model.RunStopped {
		if e.seatResultWaits(ctx, stages[len(stages)-1]) {
			return false, nil
		}
		// An explicitly delivered attempt (override with deliver) must be
		// allowed to finish through its merge stage even when the project is
		// stopped: abandoning it here would discard a merge that already
		// landed and leave the dependency unsatisfied. The merge stage is
		// terminal for the attempt, so processing it dispatches no new tasks.
		// Scope this exemption to merges explicitly queued by Override with
		// deliver (see overrideDeliveryAttempts); an ordinary merge on a
		// stopped project keeps the original abandon behaviour.
		isDelivery := isOverrideDelivery(e, c.att.ID)
		if !(isDelivery && stages[len(stages)-1].Role == "merge") {
			return true, e.finishAttempt(ctx, c, model.OutcomeAbandoned)
		}
	}
	last := stages[len(stages)-1]
	if last.Outcome == OutcomeDiscarded {
		return true, e.finishAttempt(ctx, c, model.OutcomeAbandoned)
	}
	if cleanupDropsOn(c, last) {
		if last.Role == "verify" {
			return e.afterCleanupVerify(ctx, c, last)
		}
		return e.afterCleanup(ctx, c, last)
	}
	if last.Outcome == model.StageVerifyEnvironment {
		if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, last.RawOutput); err != nil {
			return false, err
		}
		return true, e.finishAttempt(ctx, c, model.OutcomeAbandoned)
	}
	if last.Outcome == OutcomeInfraUnparseable && (last.Role == "worker" || last.Role == "cleanup") {
		return true, e.fail(ctx, c, Failure{Kind: FailUnparseable, Stage: last})
	}
	// A risky task's reviewer that ended without a verdict does not get its
	// stage retried as if nothing happened: the panel has not agreed, so the
	// work goes back to the worker (AF-26). A rate limit, an unreachable host or
	// a cancelled run is not the reviewer's word on the work and keeps the
	// ordinary infrastructure retry.
	if IsInfra(last.Outcome) && last.Role == "reviewer" && c.task.Risk == model.RiskRisky && reviewerUnanswered(last.Outcome) {
		return true, e.fail(ctx, c, Failure{Kind: FailReview, Stage: last})
	}
	if IsInfra(last.Outcome) {
		handled, err := e.handleInfra(ctx, c, last)
		return handled, err
	}
	// A merge conflict goes to a merger model when the project has one
	// (AF-18); without one it fails as before.
	if last.Role == "merge" && len(mergeConflictFiles(c)) > 0 {
		if handled, err := e.handleMergeConflict(ctx, c, last); handled || err != nil {
			return handled, err
		}
	}
	if isMergeReview(last) && last.Outcome == OutcomeRepair {
		return true, e.retryMerger(ctx, c, last, "the merge reviewer asked for repair")
	}
	if last.Outcome == OutcomeRepair && last.Role == "reviewer" && !isMergeReview(last) {
		if waived, err := e.waiveReviewRepair(ctx, c, last); err != nil || waived {
			return true, err
		}
	}
	// A critique that listed findings is a repair prompt fed to the review, not
	// a failed attempt: only non-repair, non-pass outcomes (including blocked
	// and infra) close the attempt here.
	if last.Outcome != OutcomePass && !(last.Role == "critique" && last.Outcome == OutcomeRepair) {
		return true, e.fail(ctx, c, failureOf(last))
	}
	switch last.Role {
	case "worker":
		if _, requested := e.unconfinedProfile(c.proj.Slug, c.eff.ID, c.task.Key); requested {
			_, eligible, err := e.unconfinedWorker(ctx, c, last.QueueHash)
			if err != nil {
				return false, err
			}
			if !eligible {
				if c.task.WaitingReason == unconfinedVerificationWait {
					return false, nil
				}
				return false, e.deps.Store.SetWaitingReason(ctx, c.task.ID, unconfinedVerificationWait)
			}
			if c.task.WaitingReason == unconfinedVerificationWait {
				if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, ""); err != nil {
					return false, err
				}
			}
		}
		if e.regressionProofMissing(c, last) {
			return true, e.reaskRegression(ctx, c, last)
		}
		return true, e.submitVerify(ctx, c, last)
	case "cleanup":
		return e.afterCleanup(ctx, c, last)
	case "verify":
		if e.shouldCritique(ctx, c) {
			return e.submitCritique(ctx, c, last)
		}
		return e.submitReviewAfterCritique(ctx, c, last)
	case "reviewer":
		if isMergeReview(last) {
			return true, e.afterMergeReview(ctx, c, last)
		}
		return e.afterReview(ctx, c, last)
	case "merge":
		return true, e.completeAttempt(ctx, c)
	case "merger":
		return e.afterMerger(ctx, c, last)
	case "critique":
		return e.afterCritique(ctx, c, last)
	}
	return false, fmt.Errorf("stage %d: unexpected role %q in an attempt", last.ID, last.Role)
}

// failureOf maps a closed stage that did not pass to the chain failure.
func failureOf(st model.Stage) Failure {
	f := Failure{Stage: st}
	switch {
	case st.Outcome == OutcomeBlocked:
		f.Kind = FailBlocked
	case st.Outcome == OutcomeTimeout:
		f.Kind = FailTimeout
	case st.Outcome == OutcomePolicyViolation:
		f.Kind = FailViolation
	case st.Role == "verify":
		f.Kind = FailVerify
	case st.Role == "merge":
		f.Kind = FailMerge
	default:
		f.Kind = FailReview
	}
	return f
}

// fail ends the chain at f: the attempt is closed by the failure policy
// (failure.go) and no later stage is called.
func (e *Engine) fail(ctx context.Context, c *chain, f Failure) error {
	return e.failAttempt(ctx, c, f)
}

// finishAttempt closes the attempt, tolerating one that is already closed.
func (e *Engine) finishAttempt(ctx context.Context, c *chain, outcome string) error {
	err := e.deps.Store.FinishAttempt(ctx, c.att.ID, outcome, "", c.reviewerModel())
	if errors.Is(err, store.ErrConflict) {
		return nil
	}
	return err
}

// submit queues a chain stage on a lane.
func (e *Engine) submit(ctx context.Context, c *chain, lane, role, backend, mdl, hash string) error {
	_, _, err := e.Submit(ctx, lane,
		store.StageSpec{Attempt: c.att.ID, Role: role, Backend: backend, Model: mdl, QueueHash: hash},
		c.payload(hash))
	return err
}

func (e *Engine) submitVerify(ctx context.Context, c *chain, last model.Stage) error {
	_, _, err := e.Submit(ctx, VerifyLane,
		store.StageSpec{Attempt: c.att.ID, Role: "verify", Backend: verifyBackend, QueueHash: last.QueueHash, Relaxations: verifyRelaxations(c.task, c.proj)},
		c.payload(last.QueueHash))
	return err
}

// submitMerge queues the merge stage, which also verifies the integrated tree;
// it records the same relaxations its post-merge feedback run uses.
func (e *Engine) submitMerge(ctx context.Context, c *chain, last model.Stage) error {
	_, _, err := e.Submit(ctx, MergeLane,
		store.StageSpec{Attempt: c.att.ID, Role: "merge", Backend: mergeBackend, QueueHash: last.QueueHash, Relaxations: verifyRelaxations(c.task, c.proj)},
		c.payload(last.QueueHash))
	return err
}

// shouldCritique reports whether the task's diff is large enough to earn a
// critique stage: more than 40 added lines.
func (e *Engine) shouldCritique(ctx context.Context, c *chain) bool {
	if e.deps.Git == nil {
		return false
	}
	base, err := os.ReadFile(e.baseCommitFile(c.att.Task))
	if err != nil {
		return false
	}
	diff, err := e.deps.Git.Diff(ctx, c.proj.RepoPath, c.att.Worktree, strings.TrimSpace(string(base)), 0)
	if err != nil {
		return false
	}
	added := 0
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			added++
		}
	}
	return added > 40
}

// submitCritique queues a critique stage between verify and review for tasks
// large enough to earn one. Only a green verify gets here.
func (e *Engine) submitCritique(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	if !verifyPassed(last) {
		return true, e.fail(ctx, c, Failure{Kind: FailVerify, Stage: last})
	}
	if done, err := e.acceptGapDone(ctx, c, last); err != nil || done {
		return done, err
	}
	pk, reason, err := e.pickBackend(ctx, "critique", c.task, c.proj, c.workerBackend(), c.workerModel())
	if err != nil || reason != "" {
		return false, err
	}
	if err := e.submit(ctx, c, BackendLane(pk.Backend), "critique", pk.Backend, pk.Model, last.QueueHash); err != nil {
		return false, err
	}
	if c.task.WaitingReason != "" {
		return true, e.deps.Store.SetWaitingReason(ctx, c.task.ID, "")
	}
	return true, nil
}

// submitCritiqueRepair ends the attempt so the dispatcher opens a repair
// attempt whose worker carries the critique repair prompt (D8: the critique's
// findings go to the worker for one repair before the reviewer sees the work).
// A repair attempt reuses the worktree, exactly as a reviewer repair does.
func (e *Engine) submitCritiqueRepair(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	return true, e.fail(ctx, c, Failure{Kind: FailReview, Stage: last})
}

// submitReviewAfterCritique submits the reviewer now that any required
// critique has passed (or was not required). Only a green verify gets here.
// When no reviewer is eligible the reason is on the task and the next Advance
// tries again.
func (e *Engine) submitReviewAfterCritique(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	if !verifyPassed(last) {
		return true, e.fail(ctx, c, Failure{Kind: FailVerify, Stage: last})
	}
	if done, err := e.acceptGapDone(ctx, c, last); err != nil || done {
		return done, err
	}
	pk, reason, err := e.pickBackend(ctx, "reviewer", c.task, c.proj, c.workerBackend(), c.workerModel())
	if err != nil || reason != "" {
		return false, err
	}
	if err := e.submit(ctx, c, BackendLane(pk.Backend), "reviewer", pk.Backend, pk.Model, last.QueueHash); err != nil {
		return false, err
	}
	if c.task.WaitingReason != "" {
		return true, e.deps.Store.SetWaitingReason(ctx, c.task.ID, "")
	}
	return true, nil
}

// submitReviewer queues the reviewer stage for an attempt whose verify (and, when
// applicable, critique) has already passed. It does not re-check verify, since
// the caller has already established that.
func (e *Engine) submitReviewer(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	if handled, ok, err := e.waivedReview(ctx, c, last); handled {
		return ok, err
	}
	pk, reason, err := e.pickBackend(ctx, "reviewer", c.task, c.proj, c.workerBackend(), c.workerModel())
	if err != nil || reason != "" {
		return false, err
	}
	if err := e.submit(ctx, c, BackendLane(pk.Backend), "reviewer", pk.Backend, pk.Model, last.QueueHash); err != nil {
		return false, err
	}
	if c.task.WaitingReason != "" {
		return true, e.deps.Store.SetWaitingReason(ctx, c.task.ID, "")
	}
	return true, nil
}

// acceptGapDone reports whether a passing verify on a no-changes acceptance
// gap task means the task is complete without a reviewer.
func (e *Engine) acceptGapDone(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	if c.task.Phase != acceptancePhase || c.noChangesReason() == "" {
		return false, nil
	}
	none, err := e.deps.Git.CleanAt(ctx, c.proj.RepoPath, c.att.Worktree, c.eff.IntegrationBranch)
	if err != nil {
		return false, err
	}
	if !none {
		return false, nil
	}
	return true, e.completeNoChanges(ctx, c, c.noChangesReason())
}

// afterCritique takes the step after a critique that ran. The rule, in plain words:
//   - the critic found something serious (a blocker or major issue, or an issue with no usable
//     severity): repair it, whatever verdict word the critic wrote;
//   - the critic found nothing, or only minor things: go to review, where the reviewer is the
//     second check;
//   - the critique is unusable: fail the attempt visibly, never stall silently (UNIFIED-204).
func (e *Engine) afterCritique(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	if last.Outcome != OutcomePass && last.Outcome != OutcomeRepair {
		return true, e.fail(ctx, c, failureOf(last))
	}
	e.saveCriticFindings(ctx, c.task.Key, last)
	switch critiqueNext(last) {
	case critiqueGoReview:
		return e.submitReviewer(ctx, c, last)
	case critiqueGoRepair:
		return e.submitCritiqueRepair(ctx, c, last)
	}
	return true, e.fail(ctx, c, Failure{Kind: FailUnparseable, Stage: last})
}

type critiqueStep int

const (
	critiqueGoBad critiqueStep = iota
	critiqueGoReview
	critiqueGoRepair
)

// critiqueRead is what the engine needs from a critique: its verdict, the repair prompt the critic
// wrote, and the issues that are serious enough to repair.
type critiqueRead struct {
	verdict string
	prompt  string
	serious []string
	ok      bool
}

func readCritique(parsed []byte) critiqueRead {
	var out struct {
		Verdict      string `json:"verdict"`
		RepairPrompt string `json:"repair_prompt"`
		Issues       []struct {
			Description string `json:"description"`
			Severity    string `json:"severity"`
			File        string `json:"file"`
			Line        int    `json:"line"`
		} `json:"issues"`
	}
	if json.Unmarshal(parsed, &out) != nil {
		return critiqueRead{}
	}
	r := critiqueRead{verdict: strings.ToLower(strings.TrimSpace(out.Verdict)), prompt: strings.TrimSpace(out.RepairPrompt), ok: true}
	for _, is := range out.Issues {
		if sev := strings.ToLower(strings.TrimSpace(is.Severity)); sev != "minor" {
			loc := is.File
			if loc != "" && is.Line > 0 {
				loc = fmt.Sprintf("%s:%d", is.File, is.Line)
			}
			r.serious = append(r.serious, strings.TrimSpace(fmt.Sprintf("[%s] %s %s", sev, loc, strings.TrimSpace(is.Description))))
		}
	}
	return r
}

// critiqueNext applies the rule above to a critique stage.
func critiqueNext(last model.Stage) critiqueStep {
	r := readCritique(last.Parsed)
	if !r.ok || (r.verdict != "pass" && r.verdict != "repair") {
		return critiqueGoBad
	}
	if len(r.serious) > 0 || (r.verdict == "repair" && r.prompt != "") {
		return critiqueGoRepair
	}
	if r.verdict == "pass" {
		return critiqueGoReview
	}
	return critiqueGoBad
}

// critiqueRepairText is what the worker is told to fix: the critic's own repair prompt, or, when the
// critic listed serious issues without one, those issues.
func critiqueRepairText(parsed []byte) string {
	r := readCritique(parsed)
	if r.prompt != "" {
		return r.prompt
	}
	if len(r.serious) == 0 {
		return ""
	}
	return "Fix these findings from the critique:\n- " + strings.Join(r.serious, "\n- ")
}

// submitReview picks the reviewer now that the work stage has closed (MB6,
// AT3) and submits the review. Only a green verify gets here (V6). When no
// reviewer is eligible the reason is on the task and the next Advance tries
// again.
func (e *Engine) submitReview(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	if !verifyPassed(last) {
		return true, e.fail(ctx, c, Failure{Kind: FailVerify, Stage: last})
	}
	// AF-13: an acceptance gap task whose worker changed nothing, with a reason, and whose
	// verify passed on the unchanged head (the feedback commands ran on it) is done: the
	// acceptance check runs again over the same tree, so a reviewer adds nothing, and no
	// coordinator answer is needed.
	if c.task.Phase == acceptancePhase {
		if reason := c.noChangesReason(); reason != "" {
			if none, err := e.deps.Git.CleanAt(ctx, c.proj.RepoPath, c.att.Worktree, c.eff.IntegrationBranch); err != nil {
				return false, err
			} else if none {
				return true, e.completeNoChanges(ctx, c, reason)
			}
		}
	}
	if handled, ok, err := e.waivedReview(ctx, c, last); handled {
		return ok, err
	}
	pk, reason, err := e.pickBackend(ctx, "reviewer", c.task, c.proj, c.workerBackend(), c.workerModel())
	if err != nil || reason != "" {
		return false, err
	}
	if err := e.submit(ctx, c, BackendLane(pk.Backend), "reviewer", pk.Backend, pk.Model, last.QueueHash); err != nil {
		return false, err
	}
	if c.task.WaitingReason != "" {
		return true, e.deps.Store.SetWaitingReason(ctx, c.task.ID, "")
	}
	return true, nil
}

// verifyPassed reads the verify stage's report: a pass outcome is not enough,
// the report itself must be green.
func verifyPassed(st model.Stage) bool {
	var r struct {
		Pass bool `json:"pass"`
	}
	return st.Outcome == OutcomePass && json.Unmarshal(st.Parsed, &r) == nil && r.Pass
}

// commitAndMerge commits the reviewed worktree as the engine (GIT3) and queues
// the serialized merge (PX3).
func (e *Engine) commitAndMerge(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	msg := c.task.Key + ": " + c.task.Title
	if w, ok := c.workerOut(); ok && strings.TrimSpace(w.Summary) != "" {
		msg += "\n\n" + strings.TrimSpace(w.Summary)
	}
	_, err := e.deps.Git.CommitAll(ctx, c.proj.RepoPath, c.att.Worktree, msg,
		gitsvc.Trailers{Task: taskName(c.task), Attempt: c.att.N})
	switch {
	case errors.Is(err, gitsvc.ErrNothingToCommit):
		// Committed by an earlier pass that died before queueing the merge.
		if reason := c.noChangesReason(); reason != "" {
			if none, err := e.deps.Git.CleanAt(ctx, c.proj.RepoPath, c.att.Worktree, c.eff.IntegrationBranch); err != nil {
				return false, err
			} else if none {
				return true, e.completeNoChanges(ctx, c, reason)
			}
		}
	case errors.Is(err, gitsvc.ErrGitlink):
		return true, e.fail(ctx, c, Failure{Kind: FailCommit, Stage: last})
	case err != nil:
		return false, err
	}
	return true, e.submitMerge(ctx, c, last)
}

// completeNoChanges ends an attempt whose worker declared nothing to change,
// the tree is unchanged and the reviewer agreed: no commit, no merge stage.
func (e *Engine) completeNoChanges(ctx context.Context, c *chain, reason string) error {
	err := e.deps.Store.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, SystemActor, "attempt.no_changes", "attempt", strconv.FormatInt(c.att.ID, 10),
			map[string]any{"task": c.task.Key, "attempt": c.att.N, "reason": reason})
		return err
	})
	if err != nil {
		return err
	}
	return e.completeAttempt(ctx, c)
}

// policedStage runs a model stage of an attempt. A worker first gets its
// worktree (and the effort's integration branch and baseline on first use).
// The worktree's git state is snapshotted around the runner call and any
// change the model made through git is reverted and recorded (GIT5 layer 2).
func (e *Engine) policedStage(ctx context.Context, rc golane.RunContext, st model.Stage, p StagePayload) StageResult {
	fail := func(err error) StageResult {
		outcome := OutcomeInfraCrash
		if errors.Is(err, verify.ErrFeedbackEnvironment) {
			outcome = classifyRun(ctx, st.Role, err)
		}
		return StageResult{Outcome: outcome, Raw: err.Error(), cause: err}
	}
	g, s := e.deps.Git, e.deps.Store
	proj, err := s.GetProject(ctx, p.Project)
	if err != nil {
		return fail(err)
	}
	att, err := s.GetAttempt(ctx, st.Attempt)
	if err != nil {
		return fail(err)
	}
	if st.Role == "worker" {
		if err := e.prepareAttempt(ctx, proj, att, p); err != nil {
			if errors.Is(err, verify.ErrFeedbackEnvironment) {
				return fail(err)
			}
			return fail(fmt.Errorf("prepare worktree: %w", err))
		}
		if err := e.preflightWorker(ctx, proj, att, p); err != nil {
			return fail(err)
		}
	}
	if isMerger(st) {
		if err := e.prepareMergerConflict(ctx, proj, att, p.Effort); err != nil {
			return fail(fmt.Errorf("prepare merger conflict: %w", err))
		}
	}
	// The engine may legitimately have a merge in progress in this worktree
	// (base refresh / conflict repair). Capture whether MERGE_HEAD existed
	// before the snapshot; that state pre-existed, so it is not a model
	// policy violation even if the model touches it.
	adminDir, aerr := g.AdminGitDir(ctx, proj.RepoPath, att.Worktree)
	if aerr != nil {
		return fail(aerr)
	}
	_, merr := os.Stat(filepath.Join(adminDir, "MERGE_HEAD"))
	mergeHeadExisted := merr == nil
	snap, err := g.Snapshot(ctx, proj.RepoPath, att.Worktree)
	if err != nil {
		return fail(err)
	}
	// A review is also held to the files themselves, which git's state does not cover.
	var guard *gitsvc.FileGuard
	if readsOnly(st.Role) {
		if err := os.MkdirAll(e.StageDir(st.ID), 0o700); err != nil {
			return fail(err)
		}
		if guard, err = g.GuardFiles(ctx, proj.RepoPath, att.Worktree, e.fileGuard(st.ID)); err != nil {
			return fail(fmt.Errorf("guard the worktree's files: %w", err))
		}
	}
	res := e.modelStage(ctx, rc, st, p)
	if res.Outcome == OutcomeDetached {
		// The seat is still working in this worktree: judging its git state now would undo
		// work in progress. The adopted stage takes a fresh snapshot.
		return res
	}
	viols, err := g.DetectAndRevert(context.WithoutCancel(ctx), snap)
	if err != nil {
		return fail(fmt.Errorf("revert policy violation: %w", err))
	}
	if mergeHeadExisted {
		filtered := make([]gitsvc.Violation, 0, len(viols))
		for _, v := range viols {
			if v.Kind == gitsvc.ViolationMerge {
				continue
			}
			filtered = append(filtered, v)
		}
		viols = filtered
	}
	if guard != nil {
		changed, err := g.RestoreFiles(context.WithoutCancel(ctx), proj.RepoPath, att.Worktree, guard, filepath.Join(e.StageDir(st.ID), "replaced"))
		if err != nil {
			return fail(fmt.Errorf("restore the worktree's files: %w", err))
		}
		if len(changed) > 0 {
			viols = append(viols, gitsvc.Violation{Kind: gitsvc.ViolationFiles, Detail: "changed or deleted, and put back: " + strings.Join(changed, ", ")})
		}
	}
	if len(viols) > 0 {
		if err := e.auditViolations(context.WithoutCancel(ctx), st, viols); err != nil {
			return fail(fmt.Errorf("audit policy violation: %w", err))
		}
	}
	if len(viols) > 0 && !IsInfra(res.Outcome) {
		var b strings.Builder
		b.WriteString(res.Raw + "\n\npolicy violation (reverted):")
		for _, v := range viols {
			fmt.Fprintf(&b, "\n- %s: %s", v.Kind, v.Detail)
		}
		fmt.Fprintln(rc.Log(), b.String())
		res.Outcome, res.Raw = OutcomePolicyViolation, b.String()
	}
	return res
}

// prepareAttempt gets the attempt's worktree ready: the effort's integration
// branch and worktree, the baseline (recorded once, before any attempt has
// changed anything), and the task worktree forked from the integration
// commit. It is idempotent, so a retried work stage reuses what exists.
func (e *Engine) prepareAttempt(ctx context.Context, proj store.Project, att model.Attempt, p StagePayload) error {
	e.prepMu.Lock()
	defer e.prepMu.Unlock()
	g := e.deps.Git
	task, err := e.deps.Store.GetTask(ctx, att.Task)
	if err != nil {
		return err
	}
	_, intWT, err := e.ensureIntegration(ctx, proj, p.Effort)
	if err != nil {
		return err
	}
	if err := e.ensureBaseline(ctx, proj, p.Effort, intWT); err != nil {
		return err
	}
	name, tname := effortName(p.Effort), taskName(task)
	if _, err := g.ReuseWorktree(ctx, proj.RepoPath, proj.Slug, name, tname); err == nil {
		return e.prepareConflictRepair(ctx, proj, att, task, p.Effort)
	}
	head, err := g.Head(ctx, intWT)
	if err != nil {
		return err
	}
	wt, err := g.AddTaskWorktree(ctx, proj.RepoPath, proj.Slug, name, tname, head.Commit)
	if err != nil {
		return err
	}
	if wt.Path != att.Worktree {
		return fmt.Errorf("worktree %s does not match the attempt's %s", wt.Path, att.Worktree)
	}
	f := e.baseCommitFile(task.ID)
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	return os.WriteFile(f, []byte(head.Commit), 0o600)
}

// prepareConflictRepair merges the integration branch into the worktree of a
// repair attempt whose predecessor ended in a merge conflict, so the worker
// finds the conflicting content with markers (PX3). It runs once per attempt
// (a marker file records it): a retried worker stage keeps what the worker
// already did.
func (e *Engine) prepareConflictRepair(ctx context.Context, proj store.Project, att model.Attempt, task model.Task, effort int64) error {
	if att.Kind != model.AttemptRepair {
		return nil
	}
	s := e.deps.Store
	marker := filepath.Join(filepath.Dir(e.baseCommitFile(task.ID)), "conflict_prepared_"+strconv.FormatInt(att.ID, 10))
	if _, err := os.Stat(marker); err == nil {
		return nil
	}
	atts, err := s.ListAttempts(ctx, task.ID)
	if err != nil {
		return err
	}
	var prev *model.Attempt
	for i := range atts {
		if a := atts[i]; a.N < att.N && a.Outcome != "" && a.Outcome != model.OutcomeAbandoned {
			prev = &atts[i]
		}
	}
	if prev == nil {
		return nil
	}
	stages, err := s.ListAttemptStages(ctx, prev.ID)
	if err != nil {
		return err
	}
	if len(stages) == 0 || stages[len(stages)-1].Role != "merge" {
		return nil
	}
	var m mergeReport
	if json.Unmarshal(stages[len(stages)-1].Parsed, &m) != nil || m.Kind != "conflict" {
		return nil
	}
	ef, err := s.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	if _, err := e.deps.Git.PrepareConflictRepair(ctx, proj.RepoPath, att.Worktree, ef.IntegrationBranch); err != nil {
		return err
	}
	return os.WriteFile(marker, nil, 0o600)
}

// ensureIntegration creates the effort's integration branch at the project's
// current HEAD on first use (the user's branch and tree are never touched,
// GIT2) and checks it out in the effort's integration worktree. It returns the
// branch and the worktree path.
func (e *Engine) ensureIntegration(ctx context.Context, proj store.Project, effort int64) (string, string, error) {
	g := e.deps.Git
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return "", "", err
	}
	name := effortName(effort)
	override := ""
	if ef.IntegrationBranch != "" && ef.IntegrationBranch != gitsvc.IntegrationBranch(name, "") {
		override = ef.IntegrationBranch
	}
	base := ef.BaseCommit
	if base == "" {
		h, err := g.Head(ctx, proj.RepoPath)
		if err != nil {
			return "", "", err
		}
		base = h.Commit
	}
	branch, err := g.EnsureIntegrationBranch(ctx, proj.RepoPath, name, base, override)
	if err != nil {
		return "", "", err
	}
	if ef.IntegrationBranch != branch || ef.BaseCommit != base {
		if _, err := e.deps.Store.UpdateEffort(ctx, SystemActor, effort, store.EffortPatch{IntegrationBranch: &branch, BaseCommit: &base}); err != nil {
			return "", "", err
		}
	}
	wt, err := g.AddIntegrationWorktree(ctx, proj.RepoPath, proj.Slug, name, branch)
	if err != nil {
		return "", "", err
	}
	return branch, wt.Path, nil
}

// PushInstructions returns the commands a human runs to merge and push a
// completed effort's integration branch (GIT4). Agentflow runs none of them.
func (e *Engine) PushInstructions(ctx context.Context, effort int64) ([]string, error) {
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return nil, err
	}
	if ef.Status != model.EffortComplete {
		return nil, fmt.Errorf("effort %d is %s, not complete: %w", effort, ef.Status, store.ErrConflict)
	}
	proj, err := e.deps.Store.GetProject(ctx, ef.Project)
	if err != nil {
		return nil, err
	}
	release, err := e.ReleaseStatus(ctx, effort)
	if err != nil {
		return nil, err
	}
	if release != nil || proj.ReleaseBranch != "" {
		return []string{}, nil
	}
	baseBranch := "main"
	if h, err := e.deps.Git.Head(ctx, proj.RepoPath); err == nil && h.Branch != "" {
		baseBranch = h.Branch
	}
	return gitsvc.PushInstructions(proj.RepoPath, ef.IntegrationBranch, baseBranch), nil
}

// Completion summarizes a completed effort's integration branch against the
// commit it started from: commits, diffstat and changed-file count. ErrConflict
// unless the effort is complete; an effort that never ran has an empty summary.
func (e *Engine) Completion(ctx context.Context, effort int64) (gitsvc.Completion, error) {
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return gitsvc.Completion{}, err
	}
	if ef.Status != model.EffortComplete {
		return gitsvc.Completion{}, fmt.Errorf("effort %d is %s, not complete: %w", effort, ef.Status, store.ErrConflict)
	}
	if ef.BaseCommit == "" || ef.IntegrationBranch == "" {
		return gitsvc.Completion{Commits: []gitsvc.Commit{}}, nil // never ran: nothing to summarize
	}
	proj, err := e.deps.Store.GetProject(ctx, ef.Project)
	if err != nil {
		return gitsvc.Completion{}, err
	}
	return e.deps.Git.Completion(ctx, proj.RepoPath, ef.BaseCommit, ef.IntegrationBranch)
}

// touchedFiles are the files the attempt may be blamed for: the task's
// declared files and what the worker reported changing.
func (c *chain) touchedFiles() []string {
	out := slices.Clone(c.task.FilesTouched)
	if w, ok := c.workerOut(); ok {
		for _, f := range w.FilesChanged {
			if !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	return out
}

// readsOnly reports whether the role judges an attempt's work and must leave it as it is.
func readsOnly(role string) bool { return role == "reviewer" || role == "critique" }

// fileGuard is where a stage's record of the files it must not change is kept.
func (e *Engine) fileGuard(stage int64) string {
	return filepath.Join(e.StageDir(stage), "files-guard.json")
}
