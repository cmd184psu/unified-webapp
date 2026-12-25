package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (a *API) registerTasks(mux muxer) {
	const e = "/api/projects/{slug}/efforts/{id}"
	mux.HandleFunc("GET "+e+"/tasks", a.listTasks)
	mux.HandleFunc("GET "+e+"/tasks/{key}", a.getTask)
	mux.HandleFunc("PUT "+e+"/tasks/{key}", a.editTask)
	mux.HandleFunc("POST "+e+"/tasks/{key}/retry", a.retryTask)
	mux.HandleFunc("POST "+e+"/tasks/{key}/allow-files", a.allowTaskFiles)
	mux.HandleFunc("POST "+e+"/tasks/{key}/override", a.overrideTask)
	mux.HandleFunc("POST "+e+"/tasks/{key}/accept-without-review", a.acceptWithoutReview)
	mux.HandleFunc("POST "+e+"/release/accept-overrides", a.acceptReleaseOverrides)
	mux.HandleFunc("POST "+e+"/release/check-again", a.checkReleaseAgain)
	mux.HandleFunc("POST "+e+"/abandon", a.abandonEffort)
	mux.HandleFunc("POST "+e+"/adopt-branch", a.adoptBranch)
	mux.HandleFunc("GET "+e+"/git-commands", a.gitCommands)
	mux.HandleFunc("POST "+e+"/yolo", a.setYOLO)
	mux.HandleFunc("GET /api/yolo/invariants", a.yoloInvariants)
}

// TaskView is a task with its derived status (never stored) and where it is.
type TaskView struct {
	model.Task
	Status   model.Status `json:"status"`
	Halted   bool         `json:"halted"`
	Attempts int          `json:"attempts"`
	Current  *WorkItem    `json:"current"`
	// NeedsRepair is set while the task is parked in needs repair (FR6, D9):
	// no seat may run against that half state. The reason is Task.NeedsRepairReason.
	NeedsRepair bool `json:"needs_repair"`
}

// AttemptView is an attempt with its stages.
type AttemptView struct {
	model.Attempt
	Stages []model.Stage `json:"stages"`
}

// TaskDetail is the board's detail pane: the task, its attempts with their
// stages (VerifyReport and review issues are in the stages' parsed output) and
// its progress log.
type TaskDetail struct {
	TaskView
	AttemptList []AttemptView `json:"attempt_list"`
	Progress    []string      `json:"progress"`
	// Resolutions are the decisions made on the task when it kept failing (T5), oldest first.
	Resolutions []engine.Resolution `json:"resolutions"`
}

func (a *API) taskViews(ctx context.Context, ef model.Effort) ([]TaskView, error) {
	statuses, err := a.deps.Engine.TaskStatuses(ctx, ef.Project, ef.ID)
	if err != nil {
		return nil, err
	}
	tasks, err := a.deps.Store.ListTasks(ctx, ef.ID)
	if err != nil {
		return nil, err
	}
	work, err := a.currentWork(ctx, ef.ID, statuses)
	if err != nil {
		return nil, err
	}
	pending, err := a.deps.Store.PendingPeerDependencies(ctx, ef.ID)
	if err != nil {
		return nil, err
	}
	out := make([]TaskView, 0, len(tasks))
	for _, t := range tasks {
		atts, err := a.deps.Store.ListAttempts(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		v := TaskView{Task: t, Status: statuses[t.Key], Halted: statuses[t.Key].Halted(), Attempts: len(atts)}
		v.NeedsRepair = t.NeedsRepairReason != ""
		if v.Status == model.StatusBlocked && len(pending[t.Key]) > 0 {
			var deps []string
			for _, d := range pending[t.Key] {
				deps = append(deps, fmt.Sprintf("%s/%s effort %d", d.Peer, d.Project, d.Effort))
			}
			v.WaitingReason = strings.TrimSpace(v.WaitingReason + " Waiting for peer result from " + strings.Join(deps, ", ") + ".")
		}
		for i := range work {
			if work[i].Task == t.Key {
				v.Current = &work[i]
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (a *API) listTasks(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	out, err := a.taskViews(r.Context(), ef)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// taskByKey finds the task of the effort's queue named by {key}.
func (a *API) taskByKey(w http.ResponseWriter, r *http.Request, ef model.Effort) (model.Task, bool) {
	t, err := a.taskNamed(r.Context(), ef.ID, r.PathValue("key"))
	if err != nil {
		writeErr(w, err)
		return t, false
	}
	return t, true
}

func (a *API) taskNamed(ctx context.Context, effort int64, key string) (model.Task, error) {
	tasks, err := a.deps.Store.ListTasks(ctx, effort)
	if err != nil {
		return model.Task{}, err
	}
	for _, t := range tasks {
		if t.Key == key {
			return t, nil
		}
	}
	return model.Task{}, fmt.Errorf("task %q in effort %d: %w", key, effort, store.ErrNotFound)
}

func (a *API) getTask(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var d TaskDetail
	there, err := a.askBuilder(r.Context(), ef.ID, "build/task", taskAsked{Task: r.PathValue("key")}, &d)
	if err == nil && !there {
		d, err = a.taskDetail(r.Context(), ef, r.PathValue("key"))
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// taskDetail is everything about one task of a build that this node does.
func (a *API) taskDetail(ctx context.Context, ef model.Effort, key string) (TaskDetail, error) {
	d := TaskDetail{}
	t, err := a.taskNamed(ctx, ef.ID, key)
	if err != nil {
		return d, err
	}
	views, err := a.taskViews(ctx, ef)
	if err != nil {
		return d, err
	}
	for _, v := range views {
		if v.ID == t.ID {
			d.TaskView = v
		}
	}
	if d.AttemptList, err = a.attemptViews(ctx, t.ID); err != nil {
		return d, err
	}
	if d.Progress, err = a.deps.Store.ListProgress(ctx, t.ID, 200); err != nil {
		return d, err
	}
	if d.Progress == nil {
		d.Progress = []string{}
	}
	d.Resolutions, err = a.deps.Engine.Resolutions(ctx, ef.ID, t.Key)
	return d, err
}

// attemptViews are the tries of a task with their stages.
func (a *API) attemptViews(ctx context.Context, task int64) ([]AttemptView, error) {
	out := []AttemptView{}
	famMap, err := a.deps.Store.LoadFamilies(ctx)
	if err != nil {
		return out, err
	}
	families := model.NewFamilies(famMap)
	atts, err := a.deps.Store.ListAttempts(ctx, task)
	if err != nil {
		return out, err
	}
	for _, at := range atts {
		stages, err := a.deps.Store.ListAttemptStages(ctx, at.ID)
		if err != nil {
			return out, err
		}
		if stages == nil {
			stages = []model.Stage{}
		}
		// The badge must agree with the labels, so recompute from the
		// attempt's worker/reviewer stages (which carry backend+model),
		// falling back to the name table only when stage backends are unknown.
		at.ReviewIndependence = reviewIndependenceForStages(families, at, stages)
		out = append(out, AttemptView{Attempt: at, Stages: stages})
	}
	return out, nil
}

// editTask replaces one task's definition; the queue returns to draft (AT9,
// QA2) unless ?approve=true, which re-approves a queue that was approved and
// restarts a run that was going. The key comes from the path.
func (a *API) editTask(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var def model.TaskDef
	if !decodeBody(w, r, &def, false) {
		return
	}
	if def.Key != "" && def.Key != r.PathValue("key") {
		badRequest(w, "key", "a task's key cannot be changed")
		return
	}
	def.Key = r.PathValue("key")
	edit := a.deps.Engine.EditTask
	if r.URL.Query().Get("approve") == "true" {
		edit = a.deps.Engine.EditTaskAndResume // an approved queue stays approved and a run goes on
	}
	if _, err := edit(r.Context(), actorOf(r), ef.ID, def); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("task.update", map[string]any{"project": ef.Project, "effort": ef.ID, "task": def.Key})
	a.respondQueue(w, r, ef)
}

func (a *API) respondQueue(w http.ResponseWriter, r *http.Request, ef model.Effort) {
	v, err := a.deps.Engine.QueueView(r.Context(), ef.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// retryTask resets a halted task's counters; clean also drops its worktree.
func (a *API) retryTask(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		Clean bool `json:"clean"`
	}
	if !decodeBody(w, r, &body, true) {
		return
	}
	key := r.PathValue("key")
	there, err := a.askBuilder(r.Context(), ef.ID, "build/retry", taskAsked{Task: key, Clean: body.Clean}, &struct{}{})
	if err == nil && !there {
		err = a.retryHere(r, ef.ID, key, body.Clean)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	a.taskChanged(w, r, ef, key)
}

func (a *API) retryHere(r *http.Request, effort int64, key string, clean bool) error {
	t, err := a.taskNamed(r.Context(), effort, key)
	if err != nil {
		return err
	}
	return a.deps.Engine.Retry(r.Context(), actorOf(r), t.ID, clean)
}

// allowTaskFiles is POST .../tasks/{key}/allow-files {"files": [...]}: a task stopped because
// its worker needs files outside its list (AF-13) gets them added to files_touched and is retried
// in the same worktree. No files (or no body) allows every file it asked for.
func (a *API) allowTaskFiles(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		Files []string `json:"files"`
	}
	if !decodeBody(w, r, &body, true) {
		return
	}
	t, ok := a.taskByKey(w, r, ef)
	if !ok {
		return
	}
	if _, err := a.deps.Engine.AllowFiles(r.Context(), actorOf(r), t.ID, body.Files); err != nil {
		writeErr(w, err)
		return
	}
	a.taskChanged(w, r, ef, t.Key)
}

// acceptWithoutReview merges a task that waits for a reviewer, on the operator's say-so.
func (a *API) acceptWithoutReview(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	t, ok := a.taskByKey(w, r, ef)
	if !ok {
		return
	}
	if err := a.deps.Engine.AcceptWithoutReview(r.Context(), actorOf(r), t.ID, body.Reason); err != nil {
		writeErr(w, err)
		return
	}
	a.taskChanged(w, r, ef, t.Key)
}

// overrideTask marks a halted task passed by the operator, with a reason.
func (a *API) overrideTask(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
		Action string `json:"action"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	t, ok := a.taskByKey(w, r, ef)
	if !ok {
		return
	}
	if err := a.deps.Engine.Override(r.Context(), actorOf(r), t.ID, body.Reason, body.Action); err != nil {
		writeErr(w, err)
		return
	}
	a.taskChanged(w, r, ef, t.Key)
}

// taskChanged publishes the change and answers with the task's new detail.
func (a *API) taskChanged(w http.ResponseWriter, r *http.Request, ef model.Effort, key string) {
	a.emit("task.update", map[string]any{"project": ef.Project, "effort": ef.ID, "task": key})
	a.getTask(w, r)
}

// adoptBranch makes an existing feature branch the effort's own, so agentflow resumes it instead of starting a new branch.
func (a *API) adoptBranch(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		Branch string `json:"branch"`
		Remote string `json:"remote"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	branch := strings.TrimSpace(body.Branch)
	if branch == "" {
		badRequest(w, "branch", "required")
		return
	}
	if _, err := a.deps.Engine.AdoptBranch(r.Context(), actorOf(r), ef.ID, branch, strings.TrimSpace(body.Remote)); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("effort.update", map[string]any{"project": ef.Project, "effort": ef.ID})
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}

// acceptReleaseOverrides records the operator's confirmation that the effort's
// overridden tasks may be released, with a reason.
func (a *API) acceptReleaseOverrides(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if err := a.deps.Engine.AcceptReleaseOverrides(r.Context(), actorOf(r), ef.ID, body.Reason); err != nil {
		writeErr(w, err)
		return
	}
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}

func (a *API) checkReleaseAgain(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	if err := a.deps.Engine.CheckReleaseAgain(r.Context(), actorOf(r), ef.ID); err != nil {
		writeErr(w, err)
		return
	}
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}

func (a *API) abandonEffort(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	if err := a.deps.Engine.AbandonEffort(r.Context(), actorOf(r), ef.ID); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("effort.update", map[string]any{"project": ef.Project, "effort": ef.ID})
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}

// setYOLO turns YOLO on (needs confirm) or off (YO1, YO3).
func (a *API) setYOLO(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		On      bool `json:"on"`
		Confirm bool `json:"confirm"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if err := a.deps.Engine.SetYOLO(r.Context(), actorOf(r), ef.ID, body.On, body.Confirm); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("effort.update", map[string]any{"project": ef.Project, "effort": ef.ID})
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}

// reviewIndependenceForStages recomputes an attempt's review independence using
// the label-aware resolver. Worker and reviewer backends come from the attempt's
// stages (which carry backend+model); when a stage backend is unknown the
// model is resolved through Families.Of with an empty backend.
func reviewIndependenceForStages(families model.Families, at model.Attempt, stages []model.Stage) string {
	workerBackend, workerModel := "", at.WorkerModel
	reviewerBackend, reviewerModel := "", at.ReviewerModel
	for i := len(stages) - 1; i >= 0; i-- {
		if stages[i].Role == "worker" {
			if stages[i].Backend != "" {
				workerBackend = stages[i].Backend
			}
			if stages[i].Model != "" {
				workerModel = stages[i].Model
			}
			break
		}
	}
	for i := len(stages) - 1; i >= 0; i-- {
		if stages[i].Role == "reviewer" {
			if stages[i].Backend != "" {
				reviewerBackend = stages[i].Backend
			}
			if stages[i].Model != "" {
				reviewerModel = stages[i].Model
			}
			break
		}
	}
	if workerModel == "" || reviewerModel == "" {
		// No stage carried the model, so fall back to the attempt's model names;
		// they have no backend, so they resolve through Families.Of("", model).
		workerBackend, workerModel = "", at.WorkerModel
		reviewerBackend, reviewerModel = "", at.ReviewerModel
		if workerModel == "" || reviewerModel == "" {
			return ""
		}
	}
	samePair := false
	if workerBackend != "" && reviewerBackend != "" {
		samePair = workerBackend == reviewerBackend && workerModel == reviewerModel
	} else if workerBackend == "" && reviewerBackend == "" {
		samePair = workerModel == reviewerModel
	}
	if samePair {
		return model.IndependenceSameModel
	}
	if families.Of(workerBackend, workerModel) == families.Of(reviewerBackend, reviewerModel) {
		return model.IndependenceModel
	}
	return model.IndependenceFamily
}

// yoloInvariants lists what stays enforced under YOLO.
func (a *API) yoloInvariants(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, engine.EnforcedInvariants())
}

// gitCommands lists the commands a human runs to merge and push a completed
// effort's integration branch (GIT4), with the branch, base, commits, diffstat
// and file count behind them. Agentflow runs none of the commands; an effort
// that is not complete answers 409.
func (a *API) gitCommands(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	release, err := a.deps.Engine.ReleaseStatus(r.Context(), ef.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	if release != nil && ef.Status != model.EffortComplete {
		writeJSON(w, http.StatusOK, map[string]any{"commands": []string{}, "branch": ef.IntegrationBranch, "release": release})
		return
	}
	cmds, err := a.deps.Engine.PushInstructions(r.Context(), ef.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	// The commands are the answer; the summary is extra, so a branch that is
	// gone (merged and deleted) still gets its commands.
	sum, err := a.deps.Engine.Completion(r.Context(), ef.ID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"commands": cmds, "branch": ef.IntegrationBranch, "commits": []any{}, "diffstat": "", "files": 0, "release": release})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"commands": cmds, "branch": ef.IntegrationBranch, "base": sum.Base,
		"commits": sum.Commits, "diffstat": sum.Diffstat, "files": sum.Files, "release": release,
	})
}
