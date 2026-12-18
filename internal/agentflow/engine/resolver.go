package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The resolver (AF-13 3b, the owner's idea). Overnight coord-fs3 unstuck each exhausted task by
// hand: it read the evidence and amended the task. A task that halts (stuck: the same failure
// twice; exhausted; or a worker that is blocked or needs files) now goes to a resolver first: a
// reviewer-role stage of the effort (prompt "resolver") that reads the task, its requirement,
// the last attempts and the kept worktree, and decides one way through. The engine applies the
// decision and retries the task in the same worktree; verify and a reviewer still have to pass
// it. One resolver run per failure streak: a second streak after a decision goes to the owner.
//
// The resolver's candidates are the role "resolver" (per project like any role); without any,
// a reviewer candidate running DefaultResolverModel serves; without that the resolver is off and
// a halted task goes to the owner as before.

// DefaultResolverModel is the model a resolver runs on when the project lists no resolver.
const DefaultResolverModel = "claude-sonnet-5-5"

const (
	resolverRef         = "resolver:"
	eventTaskResolved   = "task.resolved"
	eventTaskDeferred   = "task.deferred"
	resolverInfraStrike = 2
)

func isResolver(st model.Stage) bool {
	return st.Role == "reviewer" && strings.HasPrefix(st.PromptRef, resolverRef)
}

// resolverTarget reads "resolver:<task key>:<last attempt id>".
func resolverTarget(ref string) (key string, after int64) {
	rest := strings.TrimPrefix(ref, resolverRef)
	i := strings.LastIndexByte(rest, ':')
	if i < 0 {
		return rest, 0
	}
	after, _ = strconv.ParseInt(rest[i+1:], 10, 64)
	return rest[:i], after
}

func parseResolver(final string) (json.RawMessage, string, error) {
	raw, err := schema.ExtractFinal(final)
	if err != nil {
		return nil, "", err
	}
	if _, err := schema.Parse[schema.ResolverOut](raw); err != nil {
		return nil, "", err
	}
	return raw, OutcomePass, nil
}

// resolverPick is the backend and model a resolver runs on, avoiding the model of the task's
// last reviewer where another is eligible; ok false when no resolver is configured.
func (e *Engine) resolverPick(ctx context.Context, p store.Project, lastReviewer string) (Pick, string, bool, error) {
	v, err := e.newView(ctx)
	if err != nil {
		return Pick{}, "", false, err
	}
	others := map[string]string{}
	if lastReviewer != "" {
		others["the task's reviewer"] = lastReviewer
	}
	if len(v.candidates("resolver", p.Slug)) > 0 {
		pk, _, reason, err := e.pickEffortStage(ctx, p, "resolver", others, "")
		return pk, reason, true, err
	}
	var avoid []string
	has := false
	for _, c := range v.candidates("reviewer", p.Slug) {
		if c.Model == DefaultResolverModel {
			has = true
		} else {
			avoid = append(avoid, avoidKey(c.Backend, c.Model))
		}
	}
	if !has {
		return Pick{}, "", false, nil
	}
	pk, _, reason, err := e.pickEffortStage(ctx, p, "reviewer", others, strings.Join(avoid, "\x01"))
	return pk, reason, true, err
}

// resolverMode is the project's resolver_mode (off, advise, auto).
func (e *Engine) resolverMode(ctx context.Context, p store.Project) string {
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Slug)
	if err != nil {
		return store.ResolverOff
	}
	return set.ResolverMode
}

// resolverOn reports whether the project has a resolver and its mode is not off.
func (e *Engine) resolverOn(ctx context.Context, p store.Project) bool {
	if e.resolverMode(ctx, p) == store.ResolverOff {
		return false
	}
	_, _, ok, err := e.resolverPick(ctx, p, "")
	return err == nil && ok
}

// resolvePass sends each halted task of a running effort to the resolver, applies finished
// decisions, and hands a task to the owner after a second streak.
func (e *Engine) resolvePass(ctx context.Context, proj store.Project, ef model.Effort, status map[string]model.Status) error {
	if ef.Status == model.EffortPaused {
		return nil // a paused effort starts nothing; the pass runs again when it resumes
	}
	var halted []string
	for k, st := range status {
		if st == model.StatusStuck || st == model.StatusExhausted || st == model.StatusNeedsInput {
			halted = append(halted, k)
		}
	}
	if len(halted) == 0 || !e.resolverOn(ctx, proj) {
		return nil
	}
	tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
	if err != nil {
		return err
	}
	byKey := map[string]model.Task{}
	for _, t := range tasks {
		byKey[t.Key] = t
	}
	stages, err := e.deps.Store.ListEffortStages(ctx, ef.ID)
	if err != nil {
		return err
	}
	decided, err := e.effortEvents(ctx, ef.ID, eventTaskResolved)
	if err != nil {
		return err
	}
	for _, key := range halted {
		t, ok := byKey[key]
		if !ok {
			continue
		}
		if err := e.resolveTask(ctx, proj, ef, t, stages, decided); err != nil {
			return err
		}
	}
	return nil
}

type resolvedEvent struct {
	Task         string `json:"task"`
	Decision     string `json:"decision"`
	Reason       string `json:"reason"`
	Stage        int64  `json:"stage"`
	AfterAttempt int64  `json:"after_attempt"`
	Model        string `json:"model,omitempty"`
	Backend      string `json:"backend,omitempty"`
	Auto         bool   `json:"auto,omitempty"`
	// Advised: resolver_mode advise recorded the decision for the owner; Applied: it was
	// carried out (at once in auto mode, or when the owner applied the advice).
	Advised bool `json:"advised,omitempty"`
	Applied bool `json:"applied,omitempty"`
}

func readResolved(evs []store.Event, key string) []resolvedEvent {
	var out []resolvedEvent
	for _, ev := range evs {
		var d resolvedEvent
		if json.Unmarshal([]byte(ev.DetailJSON), &d) == nil && d.Task == key {
			out = append(out, d)
		}
	}
	return out
}

func (e *Engine) resolveTask(ctx context.Context, proj store.Project, ef model.Effort, t model.Task, stages []model.Stage, evs []store.Event) error {
	atts, err := e.deps.Store.ListAttempts(ctx, t.ID)
	if err != nil || len(atts) == 0 {
		return err
	}
	last := atts[len(atts)-1]
	ref := fmt.Sprintf("%s%s:%d", resolverRef, t.Key, last.ID)
	past := readResolved(evs, t.Key)
	for _, d := range past {
		if d.AfterAttempt == last.ID {
			return nil // this streak is decided (an escalation stays with the owner)
		}
	}
	var mine []model.Stage
	for _, st := range stages {
		if isResolver(st) && st.PromptRef == ref {
			mine = append(mine, st)
		}
	}
	for _, st := range mine {
		if st.State != model.StageDone {
			return nil // in flight
		}
	}
	escalate := func(reason string) error {
		if err := e.deps.Store.SetWaitingReason(ctx, t.ID, "needs a human (resolver): "+reason); err != nil {
			return err
		}
		return e.noteEffort(ctx, SystemActor, eventTaskResolved, ef.ID, resolvedEvent{Task: t.Key, Decision: "escalate", Reason: reason, AfterAttempt: last.ID, Auto: true})
	}
	if len(mine) == 0 {
		for _, d := range past {
			if d.Decision != "escalate" && d.Applied {
				return escalate(fmt.Sprintf("it failed again after the resolver's %s decision (%s)", d.Decision, clip(d.Reason, 200)))
			}
		}
		return e.startResolver(ctx, proj, ef, t, last, ref, "")
	}
	st := mine[len(mine)-1]
	if IsInfra(st.Outcome) {
		if infraRun(mine) >= resolverInfraStrike {
			return escalate("the resolver could not run: " + st.Outcome + " on " + st.Backend)
		}
		return e.startResolver(ctx, proj, ef, t, last, ref, avoidKey(st.Backend, st.Model))
	}
	if st.Outcome != OutcomePass {
		return escalate("the resolver's reply could not be used (" + st.Outcome + ")")
	}
	out, err := schema.Parse[schema.ResolverOut](st.Parsed)
	if err != nil {
		return escalate("the resolver's reply could not be read: " + err.Error())
	}
	autoApplyAllow := out.Decision == "allow_files" && e.autoAllowFiles(ctx, proj.Slug)
	auto := e.resolverMode(ctx, proj) == store.ResolverAuto
	// Widening a task's file list changes what it may touch, so even in auto
	// mode it waits unless auto_allow_files says the project accepts that or the
	// request is small and free of other tasks' files.
	// A small request for files no other task owns is safe: it only fills a gap
	// in the plan, which the engine cannot do any other way, and cannot collide.
	holdAllow := out.Decision == "allow_files" && auto && !autoApplyAllow && !e.allowFilesIsFree(ctx, ef, t, out)
	if out.Decision != "escalate" && ((!auto && !autoApplyAllow) || holdAllow) {
		// An allow_files ruling for a file another task that has not passed lists never
		// widens this task: the finding is parked on the task that owns the file (FR4, AC4).
		// A task that depends on this one cannot finish first, so its file is allowed
		// automatically (R4).
		if out.Decision == "allow_files" {
			owner, file, dependent, err := e.fileOwnerForAllow(ctx, ef, t, out.Files)
			if err != nil {
				return err
			}
			if owner.ID != 0 {
				if err := e.deferAllowFiles(ctx, ef, t, owner, file, st, out); err != nil {
					return err
				}
				return e.noteEffort(ctx, SystemActor, eventTaskResolved, ef.ID, resolvedEvent{Task: t.Key, Decision: out.Decision, Reason: out.Reason, Stage: st.ID,
					AfterAttempt: last.ID, Model: st.Model, Backend: st.Backend, Advised: true})
			}
			if dependent {
				return e.applyResolution(ctx, ef, t, last, st, out)
			}
		}
		// advise (the default): record the decision for the owner; the task stays halted
		// until it is applied (POST .../tasks/{key}/resolution/apply).
		by := st.Model + " on " + st.Backend
		if err := e.deps.Store.SetWaitingReason(ctx, t.ID, fmt.Sprintf("the resolver (%s) advises %s: %s. Apply it from the task page.", by, out.Decision, out.Reason)); err != nil {
			return err
		}
		return e.noteEffort(ctx, SystemActor, eventTaskResolved, ef.ID, resolvedEvent{Task: t.Key, Decision: out.Decision, Reason: out.Reason, Stage: st.ID,
			AfterAttempt: last.ID, Model: st.Model, Backend: st.Backend, Advised: true})
	}
	return e.applyResolution(ctx, ef, t, last, st, out)
}

// ApplyResolution carries out the resolver's advice on a halted task (resolver_mode advise):
// the newest decision recorded for its current failure streak, not applied yet.
func (e *Engine) ApplyResolution(ctx context.Context, actor string, task int64) (Resolution, error) {
	_, ef, t, err := e.locateTask(ctx, task)
	if err != nil {
		return Resolution{}, err
	}
	atts, err := e.deps.Store.ListAttempts(ctx, t.ID)
	if err != nil {
		return Resolution{}, err
	}
	if len(atts) == 0 {
		return Resolution{}, fmt.Errorf("task %s has no resolver advice: %w", t.Key, store.ErrConflict)
	}
	last := atts[len(atts)-1]
	evs, err := e.effortEvents(ctx, ef.ID, eventTaskResolved)
	if err != nil {
		return Resolution{}, err
	}
	var adv *resolvedEvent
	for _, d := range readResolved(evs, t.Key) {
		d := d
		if d.AfterAttempt != last.ID {
			continue
		}
		if d.Applied {
			adv = nil
			continue
		}
		if d.Advised {
			adv = &d
		}
	}
	if adv == nil {
		return Resolution{}, fmt.Errorf("task %s has no resolver advice waiting to be applied: %w", t.Key, store.ErrConflict)
	}
	st, err := e.deps.Store.GetStage(ctx, adv.Stage)
	if err != nil {
		return Resolution{}, err
	}
	out, err := schema.Parse[schema.ResolverOut](st.Parsed)
	if err != nil {
		return Resolution{}, err
	}
	if err := e.applyResolution(ctx, ef, t, last, st, out); err != nil {
		return Resolution{}, err
	}
	return Resolution{Decision: out.Decision, Reason: out.Reason, Model: st.Model, Backend: st.Backend, Stage: st.ID, Applied: true}, nil
}

func (e *Engine) startResolver(ctx context.Context, proj store.Project, ef model.Effort, t model.Task, last model.Attempt, ref, avoid string) error {
	pk, reason, ok, err := e.resolverPick(ctx, proj, last.ReviewerModel)
	if err != nil || !ok {
		return err
	}
	if reason != "" && avoid == "" {
		return e.deps.Store.SetWaitingReason(ctx, t.ID, "waiting for a resolver: "+reason)
	}
	_, _, err = e.Submit(ctx, BackendLane(pk.Backend),
		store.StageSpec{Effort: ef.ID, Role: "reviewer", Backend: pk.Backend, Model: pk.Model, PromptRef: ref},
		StagePayload{Project: proj.Slug, Effort: ef.ID})
	return err
}

// applyResolution carries out one decision and, unless it escalates, retries the task in its
// worktree.
func (e *Engine) applyResolution(ctx context.Context, ef model.Effort, t model.Task, last model.Attempt, st model.Stage, out schema.ResolverOut) error {
	s := e.deps.Store
	by := st.Model + " on " + st.Backend
	if out.Decision == "allow_files" {
		// A file another task that has not passed lists is that task's work: this ruling
		// can not widen its task to it. The finding is parked on the task that owns the
		// file, and the decision stays advice, so applying it again refuses the same way.
		// A task that depends on this one cannot finish first, so its file is allowed (R4).
		owner, file, _, err := e.fileOwnerForAllow(ctx, ef, t, out.Files)
		if err != nil {
			return err
		}
		if owner.ID != 0 {
			if err := e.deferAllowFiles(ctx, ef, t, owner, file, st, out); err != nil {
				return err
			}
			return e.noteEffort(ctx, SystemActor, eventTaskResolved, ef.ID, resolvedEvent{Task: t.Key, Decision: out.Decision, Reason: out.Reason, Stage: st.ID,
				AfterAttempt: last.ID, Model: st.Model, Backend: st.Backend, Advised: true})
		}
	}
	ev := resolvedEvent{Task: t.Key, Decision: out.Decision, Reason: out.Reason, Stage: st.ID, AfterAttempt: last.ID, Model: st.Model, Backend: st.Backend, Applied: out.Decision != "escalate"}
	evidence := strings.Join(out.Evidence, ", ")
	var err error
	switch out.Decision {
	case "clarify":
		err = s.AmendTaskPrompt(ctx, SystemActor, t.ID, fmt.Sprintf("Clarification (resolver %s, evidence %s): %s", by, evidence, out.Clarification))
	case "override_finding":
		err = s.AmendTaskPrompt(ctx, SystemActor, t.ID, fmt.Sprintf("Out of scope for this task (resolver %s, evidence %s): the review finding %q. %s A reviewer must not fail this task on it.", by, evidence, out.Finding, out.Reason))
	case "allow_files":
		err = s.AllowTaskFiles(ctx, SystemActor, t.ID, resolverFiles(out))
	case "split":
		defs := make([]model.TaskDef, 0, len(out.Tasks))
		for i, nt := range out.Tasks {
			key := nt.ID
			if key == "" || key == t.Key {
				key = fmt.Sprintf("%s-S%d", t.Key, i+1)
			}
			defs = append(defs, model.TaskDef{Key: key, Phase: t.Phase, Title: nt.Title, Prompt: nt.Prompt, Acceptance: nt.Acceptance, FilesTouched: nt.FilesTouched, Toolchains: nt.Toolchains})
		}
		if err = s.AddTasks(ctx, SystemActor, ef.ID, e.AutoRiskTasks(ctx, defs), "queue.split", map[string]any{"task": t.Key, "stage": st.ID}); err == nil {
			var keys []string
			for _, d := range defs {
				keys = append(keys, d.Key)
			}
			err = s.AmendTaskPrompt(ctx, SystemActor, t.ID, fmt.Sprintf("Split (resolver %s): tasks %s now do the rest; this task does only what its acceptance names.", by, strings.Join(keys, ", ")))
		}
	case "escalate":
		if err := s.SetWaitingReason(ctx, t.ID, "needs a human (resolver "+by+"): "+out.Reason); err != nil {
			return err
		}
		return e.noteEffort(ctx, SystemActor, eventTaskResolved, ef.ID, ev)
	}
	if err != nil {
		// A decision the store refuses (a split whose tasks do not validate) is the owner's.
		ev.Decision, ev.Reason, ev.Auto, ev.Applied = "escalate", fmt.Sprintf("the resolver's %s decision could not be applied: %v", out.Decision, err), true, false
		if err := s.SetWaitingReason(ctx, t.ID, "needs a human (resolver): "+ev.Reason); err != nil {
			return err
		}
		return e.noteEffort(ctx, SystemActor, eventTaskResolved, ef.ID, ev)
	}
	if err := e.noteEffort(ctx, SystemActor, eventTaskResolved, ef.ID, ev); err != nil {
		return err
	}
	if err := s.AppendProgress(ctx, t.ID, last.ID, fmt.Sprintf("Resolved by %s: %s. %s", by, out.Decision, out.Reason)); err != nil {
		return err
	}
	return e.Retry(ctx, SystemActor, t.ID, false)
}

// resolverPrompt fills the resolver prompt for the task its ref names.
func (e *Engine) resolverPrompt(ctx context.Context, st model.Stage) (string, error) {
	text, err := prompts.Load("resolver")
	if err != nil {
		return "", err
	}
	key, _ := resolverTarget(st.PromptRef)
	tasks, err := e.deps.Store.ListTasks(ctx, st.Effort)
	if err != nil {
		return "", err
	}
	var t model.Task
	for _, x := range tasks {
		if x.Key == key {
			t = x
		}
	}
	if t.ID == 0 {
		return "", fmt.Errorf("resolver stage %d: task %s not found", st.ID, key)
	}
	tj, _ := json.Marshal(t.TaskDef)
	atts, err := e.deps.Store.ListAttempts(ctx, t.ID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	from := len(atts) - 3
	if from < 0 {
		from = 0
	}
	for _, a := range atts[from:] {
		fmt.Fprintf(&b, "### Attempt %d (%s): %s %s\n\n", a.N, a.WorkerModel, a.Outcome, a.Fingerprint)
		stages, err := e.deps.Store.ListAttemptStages(ctx, a.ID)
		if err != nil {
			return "", err
		}
		for _, s := range stages {
			if len(s.Parsed) == 0 {
				continue
			}
			fmt.Fprintf(&b, "%s (%s, %s):\n```json\n%s\n```\n\n", s.Role, s.Model, s.Outcome, clip(string(s.Parsed), 6000))
		}
	}
	diff := "(no kept worktree)"
	refs := "(none listed)"
	if ef, err := e.deps.Store.GetEffort(ctx, st.Effort); err == nil {
		if proj, err := e.deps.Store.GetProject(ctx, ef.Project); err == nil {
			if len(atts) > 0 && e.deps.Git != nil {
				if base, err := os.ReadFile(e.baseCommitFile(t.ID)); err == nil {
					if d, err := e.deps.Git.Diff(ctx, proj.RepoPath, atts[len(atts)-1].Worktree, strings.TrimSpace(string(base)), maxRepairDiff); err == nil {
						diff = "```diff\n" + d + "\n```"
					}
				}
			}
			if r := referenceTrees(proj); r != "" {
				refs = r
			}
		}
	}
	rep := strings.NewReplacer("{{TASK_JSON}}", string(tj), "{{FRD_SECTION}}", e.frdSection(ctx, t), "{{ATTEMPTS}}", b.String(), "{{DIFF}}", diff, "{{REFERENCES}}", refs)
	return rep.Replace(text), nil
}

// referenceTrees are the read-only trees the project lists: its read-only docker_mounts (for
// fs3 the OpenCiv3 source and ~/work/re).
func referenceTrees(p store.Project) string {
	var lines []string
	for _, m := range p.DockerMounts {
		parts := strings.Split(m, ":")
		if len(parts) >= 2 && (len(parts) == 2 || parts[2] != "rw") {
			lines = append(lines, "- `"+parts[0]+"`")
		}
	}
	return strings.Join(lines, "\n")
}

// Resolution is one resolver decision on a task, for its detail pane.
type Resolution struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Model    string `json:"model,omitempty"`
	Backend  string `json:"backend,omitempty"`
	Stage    int64  `json:"stage,omitempty"`
	Auto     bool   `json:"auto,omitempty"`
	// Pending: advice waiting for the owner to apply it; Applied: carried out.
	Pending bool `json:"pending,omitempty"`
	Applied bool `json:"applied,omitempty"`
}

// Resolutions lists the resolver's decisions on a task, oldest first.
func (e *Engine) Resolutions(ctx context.Context, effort int64, key string) ([]Resolution, error) {
	evs, err := e.effortEvents(ctx, effort, eventTaskResolved)
	if err != nil {
		return nil, err
	}
	out := []Resolution{}
	at := map[int64]int{} // stage -> index: an application replaces the advice it applied
	for _, r := range readResolved(evs, key) {
		res := Resolution{Decision: r.Decision, Reason: r.Reason, Model: r.Model, Backend: r.Backend, Stage: r.Stage, Auto: r.Auto, Pending: r.Advised && !r.Applied, Applied: r.Applied}
		if i, ok := at[r.Stage]; ok && r.Stage != 0 {
			out[i] = res
			continue
		}
		if r.Stage != 0 {
			at[r.Stage] = len(out)
		}
		out = append(out, res)
	}
	return out, nil
}

// maxFreeAllowFiles is the most files an auto-applied allow_files ruling may add.
const maxFreeAllowFiles = 3

// allowFilesIsFree reports whether an allow_files ruling asks for few files, all
// inside the repository, none of which another task of the effort that has not
// passed lists. A passed task's files are settled work, so they do not block it.
func (e *Engine) allowFilesIsFree(ctx context.Context, ef model.Effort, t model.Task, out schema.ResolverOut) bool {
	if len(out.Files) == 0 || len(out.Files) > maxFreeAllowFiles {
		return false
	}
	for _, f := range resolverFiles(out) {
		if f == "" || strings.HasPrefix(f, "/") || strings.HasPrefix(f, "../") || strings.Contains(f, "/../") {
			return false
		}
	}
	owner, _, err := e.unpassedFileOwner(ctx, ef, t, out.Files)
	return err == nil && owner.ID == 0
}

// resolverFiles is the paths an allow_files ruling asks for, cleaned the way the
// store keeps files_touched.
func resolverFiles(out schema.ResolverOut) []string {
	files := make([]string, 0, len(out.Files))
	for _, f := range out.Files {
		files = append(files, strings.TrimPrefix(strings.TrimSpace(f.Path), "./"))
	}
	return files
}

// fileOwner is an unpassed task other than t that lists one of the needed files.
type fileOwner struct {
	task      model.Task
	file      string
	dependent bool // task depends on t, directly or through others
}

// unpassedFileOwners lists the tasks other than t that have not passed and list
// one of files, each with the file it lists (FR4, AC4).
func (e *Engine) unpassedFileOwners(ctx context.Context, ef model.Effort, t model.Task, files []schema.NeededFile) ([]fileOwner, error) {
	paths := map[string]bool{}
	for _, f := range files {
		if p := strings.TrimPrefix(strings.TrimSpace(f.Path), "./"); p != "" {
			paths[p] = true
		}
	}
	if len(paths) == 0 {
		return nil, nil
	}
	tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
	if err != nil {
		return nil, err
	}
	status, err := e.TaskStatuses(ctx, ef.Project, ef.ID)
	if err != nil {
		return nil, err
	}
	deps := map[string][]string{}
	for _, o := range tasks {
		deps[o.Key] = o.DependsOn
	}
	var out []fileOwner
	for _, o := range tasks {
		if o.ID == t.ID || status[o.Key] == model.StatusPassed {
			continue
		}
		for _, f := range o.FilesTouched {
			if p := strings.TrimPrefix(strings.TrimSpace(f), "./"); paths[p] {
				out = append(out, fileOwner{task: o, file: p, dependent: reaches(deps, o.Key, t.Key)})
				break
			}
		}
	}
	return out, nil
}

// unpassedFileOwner is the first task other than t that has not passed and lists
// one of files, with the file it lists (FR4, AC4). The zero task means no other
// task of the effort has not passed with that file.
func (e *Engine) unpassedFileOwner(ctx context.Context, ef model.Effort, t model.Task, files []schema.NeededFile) (model.Task, string, error) {
	owners, err := e.unpassedFileOwners(ctx, ef, t, files)
	if err != nil || len(owners) == 0 {
		return model.Task{}, "", err
	}
	return owners[0].task, owners[0].file, nil
}

// fileOwnerForAllow finds the unpassed file owner that blocks an allow_files
// ruling for t: the first that does not depend on t. When every owner depends on
// t (directly or through others), the zero task and dependent true are returned:
// such an owner cannot finish first, so its file is allowed to t automatically.
func (e *Engine) fileOwnerForAllow(ctx context.Context, ef model.Effort, t model.Task, files []schema.NeededFile) (model.Task, string, bool, error) {
	owners, err := e.unpassedFileOwners(ctx, ef, t, files)
	if err != nil {
		return model.Task{}, "", false, err
	}
	dependent := false
	for _, o := range owners {
		if !o.dependent {
			return o.task, o.file, false, nil
		}
		dependent = true
	}
	return model.Task{}, "", dependent, nil
}

// deferredFinding is one reviewer finding parked on another task: the task it was
// raised on needed a file that task lists, and the task that owns the file has not
// passed, so the finding is that task's work.
type deferredFinding struct {
	Task    string `json:"task"`
	Owner   string `json:"owner"`
	File    string `json:"file"`
	Finding string `json:"finding,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Stage   int64  `json:"stage,omitempty"`
	Model   string `json:"model,omitempty"`
	Backend string `json:"backend,omitempty"`
}

// deferAllowFiles refuses an allow_files ruling for a file another unpassed task
// lists: the finding goes onto that task's prompt and the deferral is recorded on
// the effort, naming it (FR4).
func (e *Engine) deferAllowFiles(ctx context.Context, ef model.Effort, t model.Task, owner model.Task, file string, st model.Stage, out schema.ResolverOut) error {
	s := e.deps.Store
	by := st.Model + " on " + st.Backend
	finding := out.Finding
	if finding == "" {
		finding = out.Reason
	}
	reason := fmt.Sprintf("the resolver (%s) advises allow_files for %s, which %s lists and has not passed: the finding is parked on %s.", by, file, owner.Key, owner.Key)
	evs, err := e.effortEvents(ctx, ef.ID, eventTaskDeferred)
	if err != nil {
		return err
	}
	for _, ev := range evs {
		var d deferredFinding
		if json.Unmarshal([]byte(ev.DetailJSON), &d) == nil && d.Task == t.Key && d.Owner == owner.Key && d.File == file {
			return s.SetWaitingReason(ctx, t.ID, reason) // already parked on that task
		}
	}
	if err := s.AmendTaskPrompt(ctx, SystemActor, owner.ID, fmt.Sprintf("Deferred from %s (resolver %s, evidence %s): the finding %q needs %s, which this task lists. This task does that work; %s does not widen to it.",
		t.Key, by, strings.Join(out.Evidence, ", "), finding, file, t.Key)); err != nil {
		return err
	}
	if err := e.noteEffort(ctx, SystemActor, eventTaskDeferred, ef.ID, deferredFinding{Task: t.Key, Owner: owner.Key, File: file,
		Finding: finding, Reason: out.Reason, Stage: st.ID, Model: st.Model, Backend: st.Backend}); err != nil {
		return err
	}
	return s.SetWaitingReason(ctx, t.ID, reason)
}
