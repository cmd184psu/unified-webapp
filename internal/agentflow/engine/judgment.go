package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A task that keeps failing goes back to the planner (T5), which has three answers: rewrite the task,
// split it, or overrule the finding. Code gathers the evidence, checks the lines the answer relies on
// (judgment_check.go) and applies it (judgment_apply.go). The planner gets one turn for each failure.
// When that does not help the task is held (T6): the rest of the effort carries on, and the reason is
// on the task. Nobody is asked anything.

const (
	judgeRef = "judge:"

	judgeRewritten = "rewrite"
	judgeSplit     = "split"
	judgeOverruled = "overrule"
	judgeHold      = "hold"

	// eventTaskJudged has the name older efforts used, so their history still shows.
	eventTaskJudged = "task.resolved"

	// judgeAnswers is how many answers the planner may give for one failure: the first, and one more
	// when code refuses it.
	judgeAnswers = 2
	// judgeStrikes is how many times the model may fail to answer at all.
	judgeStrikes = 3
)

type judgmentEvent struct {
	Task         string `json:"task"`
	Decision     string `json:"decision"`
	Reason       string `json:"reason"`
	Finding      string `json:"finding,omitempty"`
	Failure      string `json:"failure,omitempty"`
	Stage        int64  `json:"stage,omitempty"`
	AfterAttempt int64  `json:"after_attempt"`
	Model        string `json:"model,omitempty"`
	Backend      string `json:"backend,omitempty"`
}

// judgmentsOf are the decisions made on one task, oldest first.
func judgmentsOf(events []store.Event, key string) []judgmentEvent {
	var out []judgmentEvent
	for _, ev := range events {
		var d judgmentEvent
		if json.Unmarshal([]byte(ev.DetailJSON), &d) == nil && d.Task == key {
			out = append(out, d)
		}
	}
	return out
}

func isJudge(st model.Stage) bool {
	return st.Role == "reviewer" && strings.HasPrefix(st.PromptRef, judgeRef)
}

func judgeRefFor(key string, attempt int64) string {
	return judgeRef + key + ":" + strconv.FormatInt(attempt, 10)
}

// judgeTarget reads the task key and the last attempt out of a judge stage's reference.
func judgeTarget(ref string) (key string, attempt int64) {
	rest := strings.TrimPrefix(ref, judgeRef)
	i := strings.LastIndexByte(rest, ':')
	if i < 0 {
		return rest, 0
	}
	attempt, _ = strconv.ParseInt(rest[i+1:], 10, 64)
	return rest[:i], attempt
}

func parseJudge(final string) (json.RawMessage, string, error) {
	raw, err := schema.ExtractFinal(final)
	if err != nil {
		return nil, "", err
	}
	if _, err := schema.Parse[schema.JudgeOut](raw); err != nil {
		return nil, "", err
	}
	return raw, OutcomePass, nil
}

// stoppedByFailure are the statuses of a task whose tries are over.
func stoppedByFailure(s model.Status) bool {
	return s == model.StatusStuck || s == model.StatusExhausted || s == model.StatusNeedsInput
}

// judgePass moves every task of a running effort whose tries are over one step on.
func (e *Engine) judgePass(ctx context.Context, proj store.Project, ef model.Effort, status map[string]model.Status) error {
	if ef.Status == model.EffortPaused {
		return nil // a paused effort starts nothing; the pass runs again when it resumes
	}
	var stopped []string
	for key, st := range status {
		if stoppedByFailure(st) {
			stopped = append(stopped, key)
		}
	}
	if len(stopped) == 0 {
		return nil
	}
	tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
	if err != nil {
		return err
	}
	stages, err := e.deps.Store.ListEffortStages(ctx, ef.ID)
	if err != nil {
		return err
	}
	events, err := e.effortEvents(ctx, ef.ID, eventTaskJudged)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if !slices.Contains(stopped, t.Key) {
			continue
		}
		j := &judgment{proj: proj, eff: ef, task: t, past: judgmentsOf(events, t.Key)}
		if err := e.judgeTask(ctx, j, stages); err != nil {
			return err
		}
	}
	return nil
}

// judgment is one task whose tries are over, with what has been decided about it before.
type judgment struct {
	proj store.Project
	eff  model.Effort
	task model.Task
	last model.Attempt
	past []judgmentEvent
}

func (e *Engine) judgeTask(ctx context.Context, j *judgment, stages []model.Stage) error {
	atts, err := e.deps.Store.ListAttempts(ctx, j.task.ID)
	if err != nil || len(atts) == 0 {
		return err
	}
	j.last = atts[len(atts)-1]
	if decidedAfter(j.past, j.last.ID) {
		return nil
	}
	asked := judgeStages(stages, judgeRefFor(j.task.Key, j.last.ID))
	if len(asked) == 0 {
		if why, err := e.noTurnLeft(ctx, j); err != nil || why != "" {
			return e.holdUnless(ctx, j, why, err)
		}
		return e.askJudge(ctx, j, "")
	}
	newest := asked[len(asked)-1]
	if newest.State != model.StageDone {
		return nil
	}
	if newest.Outcome != OutcomePass {
		return e.judgeFailed(ctx, j, asked, newest)
	}
	return e.useAnswer(ctx, j, asked, newest)
}

func decidedAfter(past []judgmentEvent, attempt int64) bool {
	for _, d := range past {
		if d.AfterAttempt == attempt {
			return true
		}
	}
	return false
}

// heldNow says whether the task is held after its last try, given its attempts.
func heldNow(events []store.Event, t model.Task, atts []model.Attempt) bool {
	if len(atts) == 0 {
		return false
	}
	return decidedAfter(judgmentsOf(events, t.Key), atts[len(atts)-1].ID)
}

func judgeStages(stages []model.Stage, ref string) []model.Stage {
	var out []model.Stage
	for _, st := range stages {
		if isJudge(st) && st.PromptRef == ref {
			out = append(out, st)
		}
	}
	return out
}

func (e *Engine) holdUnless(ctx context.Context, j *judgment, why string, err error) error {
	if err != nil {
		return err
	}
	return e.hold(ctx, j, why)
}

// noTurnLeft says why the planner is not asked again, or nothing when it may be.
func (e *Engine) noTurnLeft(ctx context.Context, j *judgment) (string, error) {
	turns := 0
	for _, d := range j.past {
		if d.Decision == judgeHold {
			continue
		}
		turns++
		if d.Failure != "" && d.Failure == j.last.Fingerprint {
			return fmt.Sprintf("the planner chose to %s, and it failed the same way again", d.Decision), nil
		}
	}
	set, err := e.deps.Store.EffectiveSettings(ctx, j.proj.Slug)
	if err != nil {
		return "", err
	}
	if limit := set.Tuned(store.TuneJudgments); turns >= limit {
		return fmt.Sprintf("the planner has had its %d turns", limit), nil
	}
	return "", nil
}

// askJudge gives the task to the planner. With no planner set up the task is held; with one that is
// busy or used up it waits.
func (e *Engine) askJudge(ctx context.Context, j *judgment, avoid string) error {
	v, err := e.newView(ctx)
	if err != nil {
		return err
	}
	if len(v.candidates("planner", j.proj.Slug)) == 0 {
		return e.hold(ctx, j, "there is no planner to ask")
	}
	pk, _, wait, err := e.pickEffortStage(ctx, j.proj, "planner", nil, avoid)
	if err == nil && wait != "" && avoid != "" {
		// No other planner is free: the one that just failed may try again.
		pk, _, wait, err = e.pickEffortStage(ctx, j.proj, "planner", nil, "")
	}
	if err != nil {
		return err
	}
	if wait != "" {
		return e.deps.Store.SetWaitingReason(ctx, j.task.ID, "waiting for the planner: "+wait)
	}
	_, _, err = e.Submit(ctx, BackendLane(pk.Backend),
		store.StageSpec{Effort: j.eff.ID, Role: "reviewer", Backend: pk.Backend, Model: pk.Model, PromptRef: judgeRefFor(j.task.Key, j.last.ID)},
		StagePayload{Project: j.proj.Slug, Effort: j.eff.ID})
	if err != nil {
		return err
	}
	return e.deps.Store.SetWaitingReason(ctx, j.task.ID, fmt.Sprintf("its tries failed (%d); the planner (%s) is working out another way", j.last.N, pk.Model))
}

// nobodysFault are the outcomes of a stage the model never got to answer: it is asked again, as often
// as it takes, once the model or another one is free.
func nobodysFault(outcome string) bool {
	switch outcome {
	case OutcomeInfraSeatBusy, OutcomeInfraSeatInUse, OutcomeInfraRateLimit, OutcomeInfraUsageTapped,
		OutcomeInfraUnreachable, OutcomeInfraCredential, OutcomeInfraCancel, OutcomeInfraLost, OutcomeInfraRerouted:
		return true
	}
	return false
}

// judgeFailed asks again after a try that gave no answer, up to a limit for tries that were the model's fault.
func (e *Engine) judgeFailed(ctx context.Context, j *judgment, asked []model.Stage, newest model.Stage) error {
	if wait := time.UnixMilli(newest.Finished).Add(seatBusyRepickAfter).Sub(e.deps.Clock()); wait > 0 {
		e.advanceAfter(newest.ID, wait)
		return nil
	}
	if nobodysFault(newest.Outcome) {
		return e.askJudge(ctx, j, "")
	}
	strikes := 0
	for _, st := range asked {
		if st.Outcome != OutcomePass && !nobodysFault(st.Outcome) {
			strikes++
		}
	}
	if strikes >= judgeStrikes {
		return e.hold(ctx, j, fmt.Sprintf("the planner gave no usable answer (%s on %s)", newest.Outcome, newest.Backend))
	}
	return e.askJudge(ctx, j, avoidKey(newest.Backend, newest.Model))
}

// useAnswer applies an answer that stands up. One that does not is sent back once with the reason.
func (e *Engine) useAnswer(ctx context.Context, j *judgment, asked []model.Stage, st model.Stage) error {
	out, err := schema.Parse[schema.JudgeOut](st.Parsed)
	if err == nil {
		err = e.checkJudgment(ctx, j, out)
	}
	if err == nil {
		return e.applyJudgment(ctx, j, st, out)
	}
	answers := 0
	for _, a := range asked {
		if a.Outcome == OutcomePass {
			answers++
		}
	}
	if answers >= judgeAnswers {
		return e.hold(ctx, j, "the planner's answer could not be used: "+err.Error())
	}
	return e.askJudge(ctx, j, "")
}

// hold leaves the task as it is and says why (T6). Everything that does not wait on it carries on.
func (e *Engine) hold(ctx context.Context, j *judgment, why string) error {
	what, err := e.failureInWords(ctx, j.last)
	if err != nil {
		return err
	}
	reason := fmt.Sprintf("Held after %d tries: %s. Last failure: %s", j.last.N, why, what)
	if held, err := e.deps.Store.HoldTask(ctx, j.task.ID, j.last.ID, reason); err != nil || !held {
		return err
	}
	return e.noteEffort(ctx, SystemActor, eventTaskJudged, j.eff.ID, judgmentEvent{
		Task: j.task.Key, Decision: judgeHold, Reason: reason, Failure: j.last.Fingerprint, AfterAttempt: j.last.ID})
}

// failureInWords is what went wrong in an attempt, from the last stage that ended it.
func (e *Engine) failureInWords(ctx context.Context, a model.Attempt) (string, error) {
	stages, err := e.deps.Store.ListAttemptStages(ctx, a.ID)
	if err != nil || len(stages) == 0 {
		return "the try left no record", err
	}
	st := stages[len(stages)-1]
	if st.Outcome == OutcomeBlocked {
		return clip(blockedReason(st), maxEntryDetail), nil
	}
	if r, err := schema.Parse[schema.ReviewOut](st.Parsed); st.Role == "reviewer" && err == nil && len(r.Issues) > 0 {
		return clip(issueText(r.Issues[0]), maxEntryDetail), nil
	}
	return clip(st.RawOutput, maxEntryDetail), nil
}

func issueText(is schema.Issue) string {
	if is.File == "" {
		return is.Description
	}
	return is.File + ": " + is.Description
}

// Resolution is one decision on a task, for its page.
type Resolution struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Finding  string `json:"finding,omitempty"`
	Model    string `json:"model,omitempty"`
	Backend  string `json:"backend,omitempty"`
	Stage    int64  `json:"stage,omitempty"`
}

// Resolutions lists the decisions on a task, oldest first.
func (e *Engine) Resolutions(ctx context.Context, effort int64, key string) ([]Resolution, error) {
	events, err := e.effortEvents(ctx, effort, eventTaskJudged)
	if err != nil {
		return nil, err
	}
	out := []Resolution{}
	for _, d := range judgmentsOf(events, key) {
		out = append(out, Resolution{Decision: d.Decision, Reason: d.Reason, Finding: d.Finding, Model: d.Model, Backend: d.Backend, Stage: d.Stage})
	}
	return out, nil
}
