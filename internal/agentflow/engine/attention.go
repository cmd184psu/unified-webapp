package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/rulings"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// taskAddedDiffLines counts the lines task t added, from its worktree's diff
// against the base commit it was forked from. The worktree is the task's last
// attempt worktree, falling back to its task worktree path. It returns 0 when
// the figure cannot be computed (no git service, no base commit, diff error).
func (e *Engine) taskAddedDiffLines(ctx context.Context, project string, effort int64, t model.Task) int {
	if e.deps.Git == nil {
		return 0
	}
	baseBytes, err := os.ReadFile(e.baseCommitFile(t.ID))
	base := strings.TrimSpace(string(baseBytes))
	if err != nil || base == "" {
		base = ""
		if f, ferr := e.deps.Store.GetEffort(ctx, effort); ferr == nil {
			base = f.BaseCommit
		}
	}
	if base == "" {
		return 0
	}
	proj, err := e.deps.Store.GetProject(ctx, project)
	if err != nil {
		return 0
	}
	var worktree string
	if atts, aerr := e.deps.Store.ListAttempts(ctx, t.ID); aerr == nil && len(atts) > 0 {
		worktree = atts[len(atts)-1].Worktree
	}
	if worktree == "" {
		worktree = e.taskWorktreePath(project, effort, t)
	}
	diff, err := e.deps.Git.Diff(ctx, proj.RepoPath, worktree, base, 0)
	if err != nil {
		return 0
	}
	var n int
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			n++
		}
	}
	return n
}

// AttentionItem is one thing that has stopped on its own and needs the owner:
// a draft, plan or compile that gave up, a task that exhausted its attempts, a
// task no model can take. Nothing else tells the owner; a halted planning gate
// once sat for eight hours.
type AttentionItem struct {
	Project string `json:"project"`
	Effort  int64  `json:"effort"`
	// Task is the task key, empty for an item about the whole effort.
	Task string `json:"task,omitempty"`
	// Backend is the backend an item is about (a metered cap), empty for an effort item.
	Backend string `json:"backend,omitempty"`
	// Kind is started_from_backlog, budget_cap, stalled, draft_failed, plan_halted, compile_halted, task_halted,
	// task_needs_files, task_resolved, task_unassignable, seat_question, seat_in_use, seat_silent, service_hold,
	// orphan_worktrees or metered_cap (Project and Effort are then zero).
	Kind    string `json:"kind"`
	Message string `json:"message"`
	// Since is when it happened (Unix ms) when the engine knows; 0 otherwise.
	Since int64 `json:"since"`
	// Stage is the stage the item is about, for a seat stage waiting on the owner.
	Stage int64 `json:"stage,omitempty"`
	// NeedsFiles are the files a task_needs_files item asks the owner to allow (AF-13), with
	// the worker's reasons; POST .../tasks/{key}/allow-files allows them.
	NeedsFiles []schema.NeededFile `json:"needs_files,omitempty"`
}

// Attention lists everything that needs the owner, newest first. It is derived
// from the audit log and task state, not stored, so it is right after a restart
// and clears itself when the owner acts.
//
// Rule for this path: every loop over history is bounded. An effort's events
// are read newest-first with an explicit cap (100000), a task's progress notes
// at most attentionNotesPerTask, and their pairwise check is quadratic within
// that task alone (at most 45 pairs for 10 notes), so the notes scan is linear
// in the tasks of an effort and never quadratic in the history's length. The
// task list is read once per effort and reused by every scan below.
// TestScale_ReadRoutesStayUnderTwoSeconds enforces the 2 s budget at production
// size; keep new scans bounded rather than raising that budget.
func (e *Engine) computeAttention(ctx context.Context) ([]AttentionItem, error) {
	s := e.deps.Store
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := []AttentionItem{}
	if h, err := s.ServiceHold(ctx); err != nil {
		return nil, err
	} else if h.Active {
		// A held service starts nothing anywhere: one item, not one per project.
		out = append(out, AttentionItem{Kind: "service_hold", Message: "The service is held: " + h.Reason, Since: h.Since})
	}
	now := e.deps.Clock()
	backends, err := s.ListBackends(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range backends {
		if b.Retired || !b.Metered {
			continue
		}
		u, err := s.BackendUsage(ctx, b.Name, now)
		if err != nil {
			return nil, err
		}
		if atCap, until, why := u.AtCap(b.DailyTokenCap, b.MonthlyTokenCap); atCap {
			since := u.DayStart
			if why == "monthly" || why == "daily and monthly" {
				since = u.MonthStart
			}
			out = append(out, AttentionItem{Backend: b.Name, Kind: "metered_cap", Since: since,
				Message: fmt.Sprintf("Backend %s reached its %s token cap; it rests until %s", b.Name, why, time.UnixMilli(until).UTC().Format("2006-01-02 15:04 MST"))})
		}
	}
	// Models resting because they do not exist (or the account lacks access)
	// raise one item per backend, like a metered cap.
	rests, err := s.ModelRests(ctx)
	if err != nil {
		return nil, err
	}
	byBackend := map[string]struct {
		models []string
		since  int64
	}{}
	for _, r := range rests {
		if r.Reason != "model does not exist" || !time.UnixMilli(r.Until).After(now) {
			continue
		}
		m := byBackend[r.Backend]
		m.models = append(m.models, r.Model)
		if m.since == 0 || r.Since < m.since {
			m.since = r.Since
		}
		byBackend[r.Backend] = m
	}
	for name, m := range byBackend {
		sort.Strings(m.models)
		msg := fmt.Sprintf("Backend %s: model %s does not exist or you lack access; it is resting", name, m.models[0])
		if len(m.models) > 1 {
			msg = fmt.Sprintf("Backend %s: models %s do not exist or you lack access; they are resting", name, strings.Join(m.models, ", "))
		}
		out = append(out, AttentionItem{Backend: name, Kind: "model_missing", Message: msg, Since: m.since})
	}
	// Seats resting because they are in use elsewhere raise one item per
	// non-expired seat_rest row whose reason starts with "in use".
	seatRests, err := s.SeatRests(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range seatRests {
		if !strings.HasPrefix(r.Reason, "in use") {
			continue
		}
		if !time.UnixMilli(r.Until).After(now) {
			continue
		}
		login := strings.TrimSpace(strings.TrimPrefix(r.Reason, "in use"))
		login = strings.TrimLeft(login, ": ")
		login = strings.TrimSpace(login)
		if login == "" {
			if b, err := s.GetBackend(ctx, r.Backend); err == nil {
				if acc := strings.TrimSpace(b.Account); acc != "" {
					login = acc
				}
			}
		}
		if login == "" {
			login = r.Backend
		}
		msg := fmt.Sprintf("Seat %s is in use by %s", r.Backend, login)
		out = append(out, AttentionItem{Backend: r.Backend, Kind: "seat_in_use", Message: msg, Since: r.Since})
	}
	orphans, err := e.OrphanWorktrees(ctx)
	if err != nil {
		return nil, err
	}
	orphansByProject := map[string][]OrphanWorktree{}
	for _, o := range orphans {
		orphansByProject[o.Project] = append(orphansByProject[o.Project], o)
	}
	for _, p := range projects {
		if list := orphansByProject[p.Slug]; len(list) > 0 {
			out = append(out, AttentionItem{Project: p.Slug, Kind: "orphan_worktrees", Message: orphanWorktreesMessage(list)})
		}
		efforts, err := s.ListEfforts(ctx, p.Slug)
		if err != nil {
			return nil, err
		}
		set, err := s.EffectiveSettings(ctx, p.Slug)
		if err != nil {
			return nil, err
		}
		for _, ef := range efforts {
			if ef.Status == model.EffortComplete || ef.Status == model.EffortAbandoned {
				continue
			}
			items, err := e.effortAttention(ctx, p.Slug, ef, e.limitsFor(set))
			if err != nil {
				return nil, err
			}
			out = append(out, items...)
		}
	}
	out = append(out, e.seatAttention(ctx)...)
	out = append(out, e.peerAttention(ctx)...)
	blockers, err := s.PeerResultBlockers(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range blockers {
		out = append(out, AttentionItem{Project: b.Project, Effort: b.Effort, Kind: "peer_result_blocked",
			Message: peerResultBlockerMessage(b.Code), Since: b.At})
	}
	out = append(out, e.diskLowAttention()...)
	out = append(out, e.coordinatorAttention(ctx)...)
	out = append(out, e.unconfinedAttention(ctx)...)
	out = capConflictingGuidance(out)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Since > out[j].Since })
	return out, nil
}

// orphanWorktreesMessage describes a project's leftover worktrees: how many
// there are, how many hold uncommitted files, and up to five paths. AF never
// removes them; the message says the owner must.
func orphanWorktreesMessage(list []OrphanWorktree) string {
	dirty := 0
	for _, o := range list {
		if o.Dirty > 0 {
			dirty++
		}
	}
	paths := make([]string, 0, 5)
	for i := 0; i < len(list) && i < 5; i++ {
		paths = append(paths, list[i].Path)
	}
	msg := fmt.Sprintf("%d leftover worktree(s), %d with uncommitted files: %s", len(list), dirty, strings.Join(paths, ", "))
	if len(list) > len(paths) {
		msg += fmt.Sprintf(" (and %d more)", len(list)-len(paths))
	}
	return msg + "; AF removes nothing, so remove them by hand or with a sweep"
}

// capConflictingGuidance enforces the owner-banner budget: at most
// attentionMaxConflicts conflicting_guidance items are returned, plus a single
// summary item ("N more conflicting-guidance items hidden") when more were
// found. Note-vs-ruling items (guidance.conflict events, one per effort at
// most) count toward the same budget.
func capConflictingGuidance(out []AttentionItem) []AttentionItem {
	total := 0
	for _, it := range out {
		if it.Kind == "conflicting_guidance" {
			total++
		}
	}
	if total <= attentionMaxConflicts {
		return out
	}
	kept := make([]AttentionItem, 0, len(out))
	seen := 0
	for _, it := range out {
		if it.Kind == "conflicting_guidance" {
			seen++
			if seen > attentionMaxConflicts {
				continue
			}
		}
		kept = append(kept, it)
	}
	return append(kept, AttentionItem{
		Kind:    attentionConflictSummaryKind,
		Message: fmt.Sprintf("%d more conflicting-guidance items hidden", total-attentionMaxConflicts),
	})
}

// attentionCacheWindow is how long Attention's result is reused before it is
// recomputed. It is a constant, not a stored setting.
const attentionCacheWindow = 3 * time.Second

// attentionNotesPerTask bounds the conflicting-notes scan: the newest this
// many progress entries of each task take part in the pairwise comparison,
// within the task only (never across tasks). They are read for the whole effort
// in one query (store.RecentProgressByTask), never one query per task: the
// per-task read is what put /api/attention over the scale test's budget.
const attentionNotesPerTask = 10

// attentionMaxConflicts caps the conflicting_guidance items returned: at most
// this many are listed, plus a single summary item ("N more
// conflicting-guidance items hidden") when more were found.
const attentionMaxConflicts = 10

// attentionConflictSummaryKind is the kind of the single overflow summary item
// appended when more than attentionMaxConflicts conflicts are found. It is
// distinct from conflicting_guidance so the banner budget ("at most 10
// conflicting_guidance items") stays exact.
const attentionConflictSummaryKind = "conflicting_guidance_summary"

func (e *Engine) effortAttention(ctx context.Context, project string, ef model.Effort, lim model.Limits) ([]AttentionItem, error) {
	evs, err := e.deps.Store.ListEvents(ctx, "effort", strconv.FormatInt(ef.ID, 10), 100000)
	if err != nil {
		return nil, err
	}
	// the newest event of each kind, to tell "halted after it started" from "started again"
	last := map[string]store.Event{}
	for _, ev := range evs {
		last[ev.Action] = ev
	}
	reasonOf := func(ev store.Event) string {
		var d struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal([]byte(ev.DetailJSON), &d)
		return d.Reason
	}
	later := func(a, b string) bool { return last[a].ID > last[b].ID } // a happened after b (b may never have)
	var out []AttentionItem
	var status map[string]model.Status
	// stageCandidates collects the effort's queued/running stages (effort-level
	// plus attempt-level) for the stage-stall scan. Free of e.mu.
	var stageCandidates []model.Stage
	if es, err := e.deps.Store.ListEffortStages(ctx, ef.ID); err == nil {
		stageCandidates = append(stageCandidates, es...)
	}
	add := func(kind, task, msg string, at time.Time) {
		var since int64
		if !at.IsZero() {
			since = at.UnixMilli()
		}
		out = append(out, AttentionItem{Project: project, Effort: ef.ID, Task: task, Kind: kind, Message: msg, Since: since})
	}
	if blockedEv, ok := last[eventReleaseBlocked]; ok && blockedEv.ID != 0 &&
		later(eventReleaseBlocked, eventReleasePrepared) && later(eventReleaseBlocked, eventReleaseMerged) && later(eventReleaseBlocked, eventReleaseResumed) &&
		later(eventReleaseBlocked, eventAcceptanceFound) && later(eventReleaseBlocked, eventAcceptancePassed) {
		add("release_blocked", "", reasonOf(blockedEv), blockedEv.TS)
	}
	if ss, err := e.stallSettingsFor(ctx, project); err == nil {
		if at, reasons, err := e.IdleStall(ctx, project, ef, ss); err == nil && !at.IsZero() {
			msg := fmt.Sprintf("Nothing has moved for %d minutes", int(e.deps.Clock().Sub(at)/stallUnit))
			if len(reasons) > 0 {
				msg += ": " + strings.Join(reasons, "; ")
			}
			add("stalled", "", msg, at)
		}
	}
	if ev, ok := last[eventBacklogStart]; ok && ef.Status == model.EffortRunning {
		// AF-15: say plainly that this run was not asked for by a person.
		add("started_from_backlog", "", "started from backlog", ev.TS)
	}
	switch ef.Status {
	case model.EffortDraft:
		if later(eventDraftFailed, eventDraftStart) && later(eventDraftFailed, eventDraftDone) {
			add("draft_failed", "", "The FRD draft failed: "+reasonOf(last[eventDraftFailed]), last[eventDraftFailed].TS)
		}
		// a halted plan drops the effort back to draft, so it is reported here too
		if later(eventPlanHalted, eventPlanStart) {
			add("plan_halted", "", "Planning halted: "+reasonOf(last[eventPlanHalted]), last[eventPlanHalted].TS)
		}
	case model.EffortPlanning:
		if later(eventPlanHalted, eventPlanStart) {
			add("plan_halted", "", "Planning halted: "+reasonOf(last[eventPlanHalted]), last[eventPlanHalted].TS)
		}
	case model.EffortPlanApproved, model.EffortCompiling, model.EffortQueueDraft:
		if later(eventCompileHalted, eventCompileStart) {
			add("compile_halted", "", "Compiling the task queue halted: "+reasonOf(last[eventCompileHalted]), last[eventCompileHalted].TS)
		}
	case model.EffortRunning, model.EffortPaused:
		status, err = e.deps.Store.TaskStatuses(ctx, ef.ID, lim)
		if err != nil {
			return nil, err
		}
		tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
		if err != nil {
			return nil, err
		}
		// Collect this effort's attempt stages for the stage-stall scan below.
		// Also remember failed attempts whose fingerprint begins with v: so
		// the shared-fingerprint scan below does not re-read attempts.
		type failedVerifyAttempt struct {
			task    model.Task
			attempt model.Attempt
		}
		var sharedVerifyAttempts []failedVerifyAttempt
		attemptStages := map[int64][]model.Stage{}
		// One query for all attempts and one for all attempt stages of the
		// effort, not one pair per task: the per-task reads were thousands of
		// queries and locks on production-size data.
		attsByTask, err := e.deps.Store.EffortAttempts(ctx, ef.ID)
		if err != nil {
			return nil, err
		}
		stsByAttempt, err := e.deps.Store.EffortAttemptStages(ctx, ef.ID)
		if err != nil {
			return nil, err
		}
		for _, t := range tasks {
			for _, a := range attsByTask[t.ID] {
				sts := stsByAttempt[a.ID]
				stageCandidates = append(stageCandidates, sts...)
				attemptStages[a.ID] = sts
				if a.Outcome == model.OutcomeFailed && strings.HasPrefix(a.Fingerprint, "v:") {
					sharedVerifyAttempts = append(sharedVerifyAttempts, failedVerifyAttempt{task: t, attempt: a})
				}
			}
		}
		resolved, err := e.effortEvents(ctx, ef.ID, eventTaskResolved)
		if err != nil {
			return nil, err
		}
		for _, t := range tasks {
			st := status[t.Key]
			switch {
			case st.Halted():
				// Resolver history stays in task details when a retry clears the halt.
				if rs := readResolved(resolved, t.Key); len(rs) > 0 {
					r := rs[len(rs)-1]
					by := "the resolver"
					if r.Model != "" {
						by = r.Model + " on " + r.Backend
					}
					what := "resolved by"
					if r.Advised && !r.Applied {
						what = "has advice waiting to be applied from" // resolver_mode advise
					}
					add("task_resolved", t.Key, fmt.Sprintf("%s %q %s %s: %s: %s", t.Key, t.Title, what, by, r.Decision, r.Reason), time.Time{})
				}
				if nf, err := e.PendingNeededFiles(ctx, t); err == nil && len(nf) > 0 {
					add("task_needs_files", t.Key, fmt.Sprintf("%s %q %s", t.Key, t.Title, needsFilesReason(nf)), time.Time{})
					out[len(out)-1].NeedsFiles = nf
					continue
				}
				message := fmt.Sprintf("%s %q is %s", t.Key, t.Title, st)
				if st == model.StatusNeedsAttention && strings.HasPrefix(t.WaitingReason, verify.ErrFeedbackEnvironment.Error()+": ") {
					message += ": " + t.WaitingReason
				}
				add("task_halted", t.Key, message, time.Time{})
			case !st.Done() && strings.HasPrefix(t.WaitingReason, "no eligible backend"):
				add("task_unassignable", t.Key, fmt.Sprintf("%s %q is waiting: %s", t.Key, t.Title, t.WaitingReason), time.Time{})
			}
		}
		if ev, ok := last["auto_replan"]; ok {
			var d struct {
				Quote string `json:"quote"`
			}
			_ = json.Unmarshal([]byte(ev.DetailJSON), &d)
			msg := "FRD contradiction"
			if d.Quote != "" {
				msg += ": " + d.Quote
			}
			add("frd_contradiction", "", msg, ev.TS)
		}
		// Two progress notes that contradict each other also raise
		// conflicting_guidance (notes-vs-notes path via ContradictIssues), but
		// only when the two notes belong to the SAME task. Notes of two
		// different tasks never conflict, even when they mention the same
		// rule: pairing them is what spammed the banner with false positives.
		// The pairwise scan is bounded: the newest attentionNotesPerTask
		// current entries of each task are compared within the task (at most 45 pairs
		// per task), so the work is linear in the task count, never quadratic
		// across tasks or over the whole history. The global item budget is
		// enforced in Attention via capConflictingGuidance.
		{
			// One bounded read for the whole effort: the newest
			// attentionNotesPerTask entries of each task. One query per task cost
			// seconds at production size and is what broke the 2 s budget. The
			// task list is the one read above for the status scan, not a second
			// read: one request on one connection, so consistent, and worth
			// keeping rather than "fixing" back into a duplicate query.
			recent, tverr := e.deps.Store.RecentProgressByTask(ctx, ef.ID, attentionNotesPerTask)
			if tverr == nil {
				for _, t := range tasks {
					if status[t.Key].Done() {
						continue
					}
					entries := recent[t.Key]
					if len(entries) < 2 {
						continue
					}
					// Every fetched entry (oldest first), so two notes on one
					// task can clash with each other. One alert per task is
					// enough: the first clash found stops the scan of that task.
				notePairs:
					for i := 0; i < len(entries); i++ {
						for j := i + 1; j < len(entries); j++ {
							ra := rulings.Issues{Issues: []rulings.SchemaIssue{{Description: entries[i]}}}
							rb := rulings.Issues{Issues: []rulings.SchemaIssue{{Description: entries[j]}}}
							if rulings.ContradictIssues(ra, rb) {
								add("conflicting_guidance", t.Key, fmt.Sprintf("conflicting guidance between notes for %s", t.Key), time.Time{})
								break notePairs
							}
						}
					}
				}
			}
		}
		// Shared verify fingerprint: failed attempts whose Fingerprint begins
		// with v: raised by two or more different tasks of this effort. One
		// attention item per shared fingerprint, naming the fingerprint, both
		// task keys and the first failing check from one verify report.
		{
			type failedAttempt struct {
				task    model.Task
				attempt model.Attempt
			}
			byFP := map[string][]failedAttempt{}
			for _, sva := range sharedVerifyAttempts {
				byFP[sva.attempt.Fingerprint] = append(byFP[sva.attempt.Fingerprint], failedAttempt{task: sva.task, attempt: sva.attempt})
			}
			for fp, attempts := range byFP {
				taskSet := map[int64]model.Task{}
				for _, fa := range attempts {
					taskSet[fa.task.ID] = fa.task
				}
				if len(taskSet) < 2 {
					continue
				}
				// First failing check from one verify report.
				checkName := ""
				for _, fa := range attempts {
					sts := attemptStages[fa.attempt.ID]
					if len(sts) == 0 {
						sts, _ = e.deps.Store.ListAttemptStages(ctx, fa.attempt.ID)
					}
					for i := len(sts) - 1; i >= 0; i-- {
						if sts[i].Role != "verify" || len(sts[i].Parsed) == 0 {
							continue
						}
						var rep verify.VerifyReport
						if err := json.Unmarshal(sts[i].Parsed, &rep); err == nil {
							for _, ch := range rep.Checks {
								if !ch.Pass {
									checkName = ch.Name
									break
								}
							}
						}
						if checkName == "" {
							var mrep model.VerifyReport
							if err := json.Unmarshal(sts[i].Parsed, &mrep); err == nil {
								for _, ch := range mrep.Checks {
									if !ch.Pass {
										checkName = ch.Name
										break
									}
								}
							}
						}
						break
					}
					if checkName != "" {
						break
					}
				}
				keys := make([]string, 0, len(taskSet))
				for _, t := range taskSet {
					keys = append(keys, t.Key)
				}
				sort.Strings(keys)
				msg := fmt.Sprintf("shared verify fingerprint %s: %s", fp, strings.Join(keys, ", "))
				if checkName != "" {
					msg += ": " + checkName
				}
				add("stalled", "", msg, time.Time{})
			}
		}
		// Size outlier: a task whose added diff lines exceed three times the median of
		// the effort's tasks and at least 150 lines raises one attention item.
		{
			addedLinesFromDiff := func(t model.Task) int {
				return e.taskAddedDiffLines(ctx, project, ef.ID, t)
			}
			vals := make([]int, 0, len(tasks))
			for _, t := range tasks {
				vals = append(vals, addedLinesFromDiff(t))
			}
			sort.Ints(vals)
			median := 0
			if n := len(vals); n > 0 {
				if n%2 == 1 {
					median = vals[n/2]
				} else {
					median = (vals[n/2-1] + vals[n/2]) / 2
				}
			}
			if median > 0 {
				for _, t := range tasks {
					al := addedLinesFromDiff(t)
					if al >= 150 && al > 3*median {
						add("size_outlier", t.Key, fmt.Sprintf("%s %q is %d added lines, over 3x the median (%d)", t.Key, t.Title, al, median), time.Time{})
					}
				}
			}
		}
	}
	// Stage stall: a queued or running stage whose effort has had no activity
	// for stall_minutes raises one attention item per such stage. Distinct from
	// the effort-wide idle stall above (no Stage field) and from the later
	// shared verify fingerprint stall. Free of e.mu: no engine lock is taken.
	if ss, err := e.stallSettingsFor(ctx, project); err == nil && ss.minutes > 0 {
		if last, err := e.deps.Store.EffortLastActivity(ctx, ef.ID); err == nil && last > 0 {
			at := time.UnixMilli(last)
			if e.deps.Clock().Sub(at) >= time.Duration(ss.minutes)*stallUnit {
				n := int(e.deps.Clock().Sub(at) / stallUnit)
				for _, stg := range stageCandidates {
					if stg.State != model.StageQueued && stg.State != model.StageRunning {
						continue
					}
					// A stage whose model is still writing output is alive, however long it has run
					// (UNIFIED-203): only silence counts as a stall.
					if stg.State == model.StageRunning && e.stageWroteWithin(stg.ID, time.Duration(ss.minutes)*stallUnit) {
						continue
					}
					add("stalled", "", fmt.Sprintf("stage %d (%s) %s for %d minutes", stg.ID, stg.Role, stg.State, n), at)
					if len(out) > 0 {
						out[len(out)-1].Stage = stg.ID
					}
				}
			}
		}
	}
	// guidance.conflict is checked for all non-terminal effort statuses, not
	// just running/paused, because a contradiction can be raised at any time.
	if ef.Status != model.EffortComplete && ef.Status != model.EffortAbandoned {
		if ev, ok := last["guidance.conflict"]; ok {
			var d struct {
				Task string `json:"task"`
				Note string `json:"note"`
			}
			_ = json.Unmarshal([]byte(ev.DetailJSON), &d)
			if d.Task != "" {
				if status == nil {
					status, err = e.deps.Store.TaskStatuses(ctx, ef.ID, lim)
					if err != nil {
						return nil, err
					}
				}
				if st, current := status[d.Task]; current && !st.Done() {
					for i, item := range out {
						if item.Kind == "conflicting_guidance" && item.Task == d.Task {
							out = append(out[:i], out[i+1:]...)
							break
						}
					}
					add("conflicting_guidance", d.Task, d.Note, ev.TS)
				}
			}
		}
	}
	// A budget at 90 percent stops dispatch quietly. Say which effort, how
	// much of the budget is used and which setting raises it. The item is
	// derived, so it clears when the budget is raised or the effort ends.
	if b, err := e.EffortBudget(ctx, ef); err == nil && b.NoNewTasks() {
		var parts, settings []string
		if b.TokenLimit > 0 && b.Tokens*100 >= b.TokenLimit*90 {
			parts = append(parts, fmt.Sprintf("token budget at %d%% (%d of %d tokens used)", b.Tokens*100/b.TokenLimit, b.Tokens, b.TokenLimit))
			settings = append(settings, "budget_tokens")
		}
		if b.SecondsLimit > 0 && b.Seconds*100 >= b.SecondsLimit*90 {
			parts = append(parts, fmt.Sprintf("time budget at %d%% (%d of %d seconds used)", b.Seconds*100/b.SecondsLimit, b.Seconds, b.SecondsLimit))
			settings = append(settings, "budget_seconds")
		}
		if len(parts) == 0 {
			parts = append(parts, "budget at 90%")
			settings = append(settings, "budget_tokens", "budget_seconds")
		}
		add("budget_cap", "", fmt.Sprintf("Effort %d %q: %s; no new tasks start at 90%%; raise %s via PATCH /api/projects/%s/efforts/%d", ef.ID, ef.Title, strings.Join(parts, " and "), strings.Join(settings, " or "), project, ef.ID), time.Time{})
	}
	return out, nil
}

func (e *Engine) peerAttention(ctx context.Context) []AttentionItem {
	var out []AttentionItem
	peers, err := e.deps.Store.ListPeers(ctx)
	if err != nil {
		return out
	}
	now := time.Now().Unix()
	for _, p := range peers {
		if !p.Enabled {
			continue
		}
		if p.LastOK > 0 && now-p.LastOK > 600 {
			out = append(out, AttentionItem{Kind: "peer_unreachable", Message: "peer " + p.Name + " unreachable", Since: p.LastOK * 1000})
		}
	}
	return out
}

func peerResultBlockerMessage(code string) string {
	switch code {
	case store.PeerResultEvidence:
		return "Peer result evidence is missing. Check the execution node's approved task and merge reports."
	case store.PeerResultConflict:
		return "Peer result conflicts with local integration. Resolve the conflicting changes, then retry the saved result."
	case store.PeerResultVerify:
		return "Local verification rejected the peer result. Check the native merge verification report before retrying."
	default:
		return "Project policy blocked the peer result. Check the project grant, approved queue and verification requirements."
	}
}

// attentionCacheEntry holds one engine's cached Attention result. computing is
// non-nil while one caller is recomputing it; other callers (for example the
// background notification watcher and an API request at the same time) wait
// for that computation instead of running a second one against the store.
type attentionCacheEntry struct {
	mu           sync.Mutex
	at           time.Time
	signature    int64
	items        []AttentionItem
	err          error
	valid        bool
	computations int
	computing    chan struct{}
}

var attentionCacheStore sync.Map

func (e *Engine) attentionCacheEntry() *attentionCacheEntry {
	if c, ok := attentionCacheStore.Load(e); ok {
		return c.(*attentionCacheEntry)
	}
	c := &attentionCacheEntry{}
	actual, _ := attentionCacheStore.LoadOrStore(e, c)
	return actual.(*attentionCacheEntry)
}

func (c *attentionCacheEntry) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = time.Time{}
	c.signature = 0
	c.items = nil
	c.err = nil
	c.valid = false
}

// attentionStateSignature is a cheap fingerprint of the state Attention depends
// on; it changes when events, stages or tasks change, so the cache can drop
// stale results without waiting for the window to expire.
func (e *Engine) attentionStateSignature(ctx context.Context) (int64, bool) {
	var sig int64
	row := e.deps.Store.DB().QueryRowContext(ctx, `
		SELECT
		  COALESCE((SELECT MAX(id) FROM events), 0) * 1000000000000 +
		  COALESCE((SELECT MAX(id) FROM stages), 0) * 1000000000 +
		  COALESCE((SELECT MAX(started) FROM stages), 0) +
		  COALESCE((SELECT MAX(finished) FROM stages), 0) +
		  COALESCE((SELECT SUM(tokens) FROM stages), 0) +
		  COALESCE((SELECT COUNT(*) FROM tasks), 0) * 1000000 +
		  COALESCE((SELECT SUM(LENGTH(waiting_reason) + LENGTH(needs_repair_reason)) FROM tasks), 0) +
		  COALESCE((SELECT MAX(id) FROM attempts), 0) * 1000000 +
		  COALESCE((SELECT MAX(started) FROM attempts), 0) +
		  COALESCE((SELECT MAX(finished) FROM attempts), 0) +
		  COALESCE((SELECT SUM(LENGTH(outcome) + LENGTH(fingerprint)) FROM attempts), 0) +
		  COALESCE((SELECT COUNT(*) FROM attempts WHERE outcome <> ''), 0) * 1000 +
		  COALESCE((SELECT MAX(id) FROM progress_log), 0) * 1000000 +
		  COALESCE((SELECT MAX(id) FROM task_resets), 0) * 1000000 +
		  COALESCE((SELECT MAX(at) FROM overrides), 0) +
		  COALESCE((SELECT COUNT(*) FROM overrides), 0) +
		  COALESCE((SELECT MAX(id) FROM efforts), 0) * 1000000 +
		  COALESCE((SELECT MAX(updated) FROM efforts), 0) +
		  COALESCE((SELECT SUM(budget_tokens + budget_seconds) FROM efforts), 0) +
		  COALESCE((SELECT MAX(updated) FROM projects), 0) +
		  COALESCE((SELECT MAX(updated) FROM backends), 0) +
		  COALESCE((SELECT MAX(updated) FROM seats), 0) +
		  COALESCE((SELECT COUNT(*) FROM seat_rest), 0) * 1000 +
		  COALESCE((SELECT MAX(since) FROM seat_rest), 0) +
		  COALESCE((SELECT MAX(until) FROM seat_rest), 0) +
		  COALESCE((SELECT MAX(since) FROM service_hold), 0) +
		  COALESCE((SELECT MAX(last_ok) FROM peers), 0) +
		  COALESCE((SELECT MAX(updated) FROM peer_results), 0) +
		  COALESCE((SELECT MAX(observed) FROM peer_result_mirrors), 0) +
		  COALESCE((SELECT MAX(id) FROM baselines), 0) * 1000000 +
		  COALESCE((SELECT MAX(id) FROM infra_retries), 0) * 1000000 +
		  COALESCE((SELECT COUNT(*) FROM model_rest), 0) * 1000 +
		  COALESCE((SELECT MAX(since) FROM model_rest), 0) +
		  COALESCE((SELECT MAX(until) FROM model_rest), 0)`)
	if err := row.Scan(&sig); err != nil {
		return 0, false
	}
	return sig, true
}

// Attention returns the cached result when it is younger than
// attentionCacheWindow and the underlying state is unchanged, and recomputes
// it otherwise. Concurrent callers share one computation. The cache is cleared
// when an item is resolved.
func (e *Engine) Attention(ctx context.Context) ([]AttentionItem, error) {
	sig, ok := e.attentionStateSignature(ctx)
	c := e.attentionCacheEntry()
	if !ok {
		c.clear()
		return e.computeAttention(ctx)
	}
	for {
		now := e.deps.Clock()
		c.mu.Lock()
		if c.valid && sig == c.signature && now.Sub(c.at) < attentionCacheWindow {
			items, err := c.items, c.err
			c.mu.Unlock()
			return items, err
		}
		if ch := c.computing; ch != nil {
			c.mu.Unlock()
			<-ch
			continue
		}
		ch := make(chan struct{})
		c.computing = ch
		c.mu.Unlock()

		items, err := e.computeAttention(ctx)

		c.mu.Lock()
		c.at, c.signature, c.items, c.err, c.valid = e.deps.Clock(), sig, items, err, true
		c.computations++
		c.computing = nil
		close(ch)
		c.mu.Unlock()
		return items, err
	}
}

// clearAttentionCache drops the cached Attention result so the next call
// recomputes. Call it when an attention item is resolved.
func (e *Engine) clearAttentionCache() {
	e.attentionCacheEntry().clear()
}

// ClearAttentionCache is the exported form of clearAttentionCache.
func (e *Engine) ClearAttentionCache() { e.clearAttentionCache() }

// AttentionComputations returns how many times the cached attention result has
// been recomputed for this engine.
func (e *Engine) AttentionComputations() int {
	c := e.attentionCacheEntry()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.computations
}

// NeedsOwner is false for the advisory attention kinds that are advice for the agents and never call
// for the owner: a same-task conflicting-guidance note, and a task started from the backlog.
func NeedsOwner(kind string) bool {
	switch kind {
	case "conflicting_guidance", "conflicting_guidance_summary", "started_from_backlog":
		return false
	}
	return true
}

// EffortAttention picks the attention items about one effort that need the owner, in the order they
// are listed. Items about the whole service (effort 0) are not about any effort.
func EffortAttention(items []AttentionItem, effort int64) []AttentionItem {
	var out []AttentionItem
	for _, it := range items {
		if it.Effort == effort && effort != 0 && NeedsOwner(it.Kind) {
			out = append(out, it)
		}
	}
	return out
}

// stageWroteWithin reports whether any file in the stage's directory (events.jsonl, the raw
// output) changed within the window.
func (e *Engine) stageWroteWithin(stage int64, window time.Duration) bool {
	ents, err := os.ReadDir(e.StageDir(stage))
	if err != nil {
		return false
	}
	now := e.deps.Clock()
	for _, ent := range ents {
		if info, err := ent.Info(); err == nil && now.Sub(info.ModTime()) < window {
			return true
		}
	}
	return false
}
