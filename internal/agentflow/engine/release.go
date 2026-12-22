package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const (
	eventReleasePrepared          = "release.prepared"
	eventReleaseVerifying         = "release.verifying"
	eventReleaseReviewing         = "release.reviewing"
	eventReleaseBlocked           = "release.blocked"
	eventReleaseMerged            = "release.merged"
	eventReleaseResumed           = "release.resumed"
	eventReleaseGaps              = "release.gaps"
	eventReleaseOverridesAccepted = "release.overrides_accepted"
	releaseVerifyPrefix           = "release-verify:"
	releaseReviewPrefix           = "release-review:"
	releaseStrikes                = 2
)

// ReleaseView describes delivery to the project's local release branch.
type ReleaseView struct {
	// Published is true once the release branch has been pushed to the project's publish remote.
	Published bool                     `json:"published,omitempty"`
	State     string                   `json:"state"`
	Branch    string                   `json:"branch"`
	Candidate *gitsvc.ReleaseCandidate `json:"candidate,omitempty"`
	Reason    string                   `json:"reason,omitempty"`
}

type releasePlan struct {
	Branch        string                  `json:"branch"`
	Repo          string                  `json:"repo"`
	SourceBranch  string                  `json:"source_branch"`
	Candidate     gitsvc.ReleaseCandidate `json:"candidate"`
	QueueHash     string                  `json:"queue_hash"`
	FRDRevision   int                     `json:"frd_revision"`
	RunStart      int64                   `json:"run_start"`
	ProjectUpdate int64                   `json:"project_update"`
}

// releaseOverridesDetail is the audit event and acceptance record of the operator's
// confirmation that overridden tasks may be released.
type releaseOverridesDetail struct {
	Tasks  []string `json:"tasks"`
	Reason string   `json:"reason"`
}

// AcceptReleaseOverrides records the operator's confirmation that the effort's
// overridden tasks may be released. A task overridden after this event is not
// in its task list, so the release blocks again until it is confirmed too.
func (e *Engine) AcceptReleaseOverrides(ctx context.Context, actor string, effort int64, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return store.Invalid("reason", "a reason is required")
	}
	s := e.deps.Store
	ef, err := s.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	proj, err := s.GetProject(ctx, ef.Project)
	if err != nil {
		return err
	}
	if ef.Status == model.EffortComplete || ef.Status == model.EffortAbandoned {
		return fmt.Errorf("effort %d is %s: %w", effort, ef.Status, store.ErrConflict)
	}
	set, err := s.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return err
	}
	statuses, err := s.TaskStatuses(ctx, effort, e.limitsFor(set))
	if err != nil {
		return err
	}
	var tasks []string
	for key, st := range statuses {
		if st == model.StatusOverridden {
			tasks = append(tasks, key)
		}
	}
	if len(tasks) == 0 {
		return fmt.Errorf("effort %d has no overridden task: %w", effort, store.ErrConflict)
	}
	sort.Strings(tasks)
	if err := e.noteEffort(ctx, actor, eventReleaseOverridesAccepted, effort, releaseOverridesDetail{Tasks: tasks, Reason: reason}); err != nil {
		return err
	}
	e.changed()
	return nil
}

func isReleaseVerify(st model.Stage) bool {
	return st.Attempt == 0 && st.Role == "verify" && strings.HasPrefix(st.PromptRef, releaseVerifyPrefix)
}

func isReleaseReview(st model.Stage) bool {
	return st.Attempt == 0 && st.Role == "reviewer" && strings.HasPrefix(st.PromptRef, releaseReviewPrefix)
}

// ReleaseStatus reads the latest durable release milestone.
func (e *Engine) ReleaseStatus(ctx context.Context, effort int64) (*ReleaseView, error) {
	// ReleaseStatus covers every release stage, including intermediate
	// verifying/reviewing milestones and resumed, so scan each release action
	// rather than relying on LatestReleaseEvent's narrower filter.
	var ev store.Event
	for _, action := range []string{
		eventReleasePrepared, eventReleaseVerifying, eventReleaseReviewing,
		eventReleaseBlocked, eventReleaseMerged, eventReleaseResumed,
	} {
		got, err := e.deps.Store.LatestEffortEvent(ctx, effort, action)
		if err != nil {
			return nil, err
		}
		if got.ID > ev.ID {
			ev = got
		}
	}
	if ev.ID == 0 {
		return nil, nil
	}
	// A block that waited on the acceptance check is over once a later round took the findings up.
	if ev.Action == eventReleaseBlocked {
		for _, a := range []string{eventAcceptanceFound, eventAcceptancePassed} {
			if got, err := e.deps.Store.LatestEffortEvent(ctx, effort, a); err != nil {
				return nil, err
			} else if got.ID > ev.ID {
				return nil, nil
			}
		}
	}
	var out ReleaseView
	if err := json.Unmarshal([]byte(ev.DetailJSON), &out); err != nil {
		return nil, err
	}
	out.State = strings.TrimPrefix(ev.Action, "release.")
	switch ev.Action {
	case eventReleaseResumed:
		out.State = "prepared"
	case eventReleaseVerifying:
		out.State = "verifying"
	case eventReleaseReviewing:
		out.State = "reviewing"
	}
	if pub, err := e.deps.Store.LatestEffortEvent(ctx, effort, eventReleasePublished); err == nil && pub.ID != 0 {
		out.Published = true
	}
	return &out, nil
}

func (e *Engine) releaseBlocked(ctx context.Context, effort int64, branch, reason string) (bool, error) {
	status, err := e.ReleaseStatus(ctx, effort)
	if err != nil {
		return false, err
	}
	if status != nil && status.State == "blocked" && status.Branch == branch && status.Reason == reason {
		return false, nil
	}
	err = e.noteEffort(ctx, SystemActor, eventReleaseBlocked, effort, ReleaseView{Branch: branch, Reason: reason})
	if err == nil {
		e.changed()
	}
	return false, err
}

func (e *Engine) releaseAllowed(ctx context.Context, project string) (bool, error) {
	hold, err := e.deps.Store.ServiceHold(ctx)
	return err == nil && !hold.Active && !e.DiskLow(ctx) && e.runs.State(project) == model.RunRunning, err
}

func (e *Engine) completeRelease(ctx context.Context, p store.Project, ef model.Effort, statuses map[string]model.Status) (bool, error) {
	block := func(reason string) (bool, error) {
		return e.releaseBlocked(ctx, ef.ID, p.ReleaseBranch, reason)
	}
	s, g := e.deps.Store, e.deps.Git
	if ev, err := s.LatestReleaseEvent(ctx, ef.ID, eventReleaseMerged); err != nil || ev.ID != 0 {
		if err != nil {
			return false, err
		}
		return e.finishRelease(ctx, p, ef)
	}
	if ok, err := e.releaseAllowed(ctx, p.Slug); err != nil || !ok {
		return false, err
	}
	var overridden []string
	for key, st := range statuses {
		if st == model.StatusOverridden {
			overridden = append(overridden, key)
		}
	}
	sort.Strings(overridden)
	if len(overridden) > 0 {
		accepted := map[string]bool{}
		if ev, err := s.LatestEffortEvent(ctx, ef.ID, eventReleaseOverridesAccepted); err != nil {
			return false, err
		} else if ev.ID != 0 {
			var detail releaseOverridesDetail
			if err := json.Unmarshal([]byte(ev.DetailJSON), &detail); err != nil {
				return false, err
			}
			for _, key := range detail.Tasks {
				accepted[key] = true
			}
		}
		covered := true
		for _, key := range overridden {
			if !accepted[key] {
				covered = false
				break
			}
		}
		if !covered {
			return block(fmt.Sprintf("Release requires every task to pass verification and review, including overridden tasks: %s. Confirm release with overridden tasks (POST /api/projects/%s/efforts/%d/release/accept-overrides with a reason) to accept the missing work.", strings.Join(overridden, ","), p.Slug, ef.ID))
		}
	}
	if left, err := s.LatestEffortEvent(ctx, ef.ID, eventAcceptanceLeft); err != nil {
		return false, err
	} else if left.ID != 0 {
		// Findings that a later round took up, or that later passed, no longer block.
		newer := false
		for _, a := range []string{eventAcceptanceFound, eventAcceptancePassed} {
			if ev, err := s.LatestEffortEvent(ctx, ef.ID, a); err != nil {
				return false, err
			} else if ev.ID > left.ID {
				newer = true
			}
		}
		if !newer {
			return block("The effort has unresolved final acceptance findings.")
		}
	}
	// A skipped or disabled effort check has no findings to carry forward.
	// The exact release candidate still needs its own passing FRD review.
	frd, err := s.ApprovedRevision(ctx, ef.ID, model.DocFRD)
	if errors.Is(err, store.ErrNotFound) {
		return block("Release requires an approved FRD.")
	}
	if err != nil {
		return false, err
	}
	hash, err := s.ApprovedQueueHash(ctx, ef.ID)
	if err != nil {
		return false, err
	}
	run, err := s.LatestEffortEvent(ctx, ef.ID, "run.start")
	if err != nil {
		return false, err
	}
	plan := releasePlan{
		Branch: p.ReleaseBranch, Repo: p.RepoPath, SourceBranch: ef.IntegrationBranch,
		QueueHash: hash, FRDRevision: frd.Revision, RunStart: run.ID, ProjectUpdate: p.Updated.UnixMilli(),
	}
	if plan.SourceBranch == "" {
		return block("The effort has no integration branch to release.")
	}

	if ok, _, err := e.syncRelease(ctx, p, ef.ID, false); err != nil || !ok {
		return false, err
	}
	prepared, err := s.LatestReleaseEvent(ctx, ef.ID, eventReleasePrepared)
	if err != nil {
		return false, err
	}
	base, err := g.HeadOfBranch(ctx, p.RepoPath, plan.Branch)
	if err != nil {
		return block("The configured local release branch is unavailable: " + plan.Branch)
	}
	source, err := g.HeadOfBranch(ctx, p.RepoPath, plan.SourceBranch)
	if err != nil {
		return block("The effort integration branch is unavailable: " + plan.SourceBranch)
	}
	if prepared.ID != 0 {
		var previous releasePlan
		if err := json.Unmarshal([]byte(prepared.DetailJSON), &previous); err != nil {
			return false, err
		}
		plan.Candidate = previous.Candidate
		if plan == previous && source == previous.Candidate.Source &&
			(base == previous.Candidate.Base || base == previous.Candidate.Commit) {
			return e.advancePreparedRelease(ctx, p, ef, plan, prepared.ID)
		}
	}

	// Let a superseded stage finish and clean its checkout before scheduling
	// against a new snapshot.
	stages, err := s.ListEffortStages(ctx, ef.ID)
	if err != nil {
		return false, err
	}
	for _, st := range stages {
		if (isReleaseVerify(st) || isReleaseReview(st)) && st.State != model.StageDone {
			return false, nil
		}
	}
	// Release notes (D11) travel with the code: write them to the integration
	// branch before the candidate is prepared, so they are part of the merged
	// tree and are present for release review.
	if err := e.writeReleaseNotes(ctx, p, ef); err != nil {
		return false, err
	}
	plan.Candidate, err = g.PrepareRelease(ctx, p.RepoPath, plan.Branch, plan.SourceBranch)
	switch {
	case errors.Is(err, gitsvc.ErrReleaseConflict):
		return block("The effort conflicts with the current release branch. Reconcile the two branches before release.")
	case err != nil:
		return block("Could not prepare a release candidate: " + clip(err.Error(), 400))
	}
	if err := e.noteEffort(ctx, SystemActor, eventReleasePrepared, ef.ID, plan); err != nil {
		return false, err
	}
	e.changed()
	prepared, err = s.LatestReleaseEvent(ctx, ef.ID, eventReleasePrepared)
	if err != nil {
		return false, err
	}
	return e.advancePreparedRelease(ctx, p, ef, plan, prepared.ID)
}

func (e *Engine) advancePreparedRelease(ctx context.Context, p store.Project, ef model.Effort, plan releasePlan, id int64) (bool, error) {
	s := e.deps.Store
	verifyRef := releaseVerifyPrefix + strconv.FormatInt(id, 10)
	reviewRef := releaseReviewPrefix + strconv.FormatInt(id, 10)
	stages, err := s.ListEffortStages(ctx, ef.ID)
	if err != nil {
		return false, err
	}
	var verifications, reviews []model.Stage
	for _, st := range stages {
		switch {
		case isReleaseVerify(st) && st.PromptRef == verifyRef:
			verifications = append(verifications, st)
		case isReleaseReview(st) && st.PromptRef == reviewRef:
			reviews = append(reviews, st)
		}
	}
	block := func(reason string) (bool, error) {
		return e.releaseBlocked(ctx, ef.ID, p.ReleaseBranch, reason)
	}
	if n := len(reviews); n > 0 {
		reviews[n-1] = reparsedReview(reviews[n-1])
	}
	for _, group := range [][]model.Stage{verifications, reviews} {
		for _, st := range group {
			if st.State != model.StageDone {
				return false, nil
			}
		}
	}
	verifyRetry := func(stages []model.Stage) bool {
		return len(stages) == 0 || IsInfra(stages[len(stages)-1].Outcome) && infraRun(stages) < releaseStrikes
	}
	reviewRetry := func(stages []model.Stage) bool {
		if len(stages) == 0 {
			return true
		}
		last := stages[len(stages)-1].Outcome
		return IsInfra(last) && last != OutcomeInfraCredential
	}
	if verifyRetry(verifications) {
		if _, _, err := e.Submit(ctx, VerifyLane, store.StageSpec{Effort: ef.ID, Role: "verify", Backend: "verify", PromptRef: verifyRef, QueueHash: plan.QueueHash},
			StagePayload{Project: p.Slug, Effort: ef.ID, QueueHash: plan.QueueHash}); err != nil {
			return false, err
		}
		if err := e.noteEffort(ctx, SystemActor, eventReleaseVerifying, ef.ID, ReleaseView{Branch: plan.Branch, Candidate: &plan.Candidate}); err != nil {
			return false, err
		}
		e.changed()
		return false, nil
	}
	verified := verifications[len(verifications)-1]
	var check mergeReport
	if verified.Outcome != OutcomePass || json.Unmarshal(verified.Parsed, &check) != nil ||
		check.Kind != "release_verify" || check.Report == nil || !reportOK(*check.Report) {
		return block("Release verification did not pass. See stage " + strconv.FormatInt(verified.ID, 10) + " for details.")
	}
	if reviewRetry(reviews) {
		// Release notes (D11) must be committed before the review stage is
		// submitted, and never after cleanup removed the branch.
		if err := e.writeReleaseNotes(ctx, p, ef); err != nil {
			return false, err
		}
		pick, availableLater, err := e.pickReleaseReviewer(ctx, p, ef.ID, avoidTried(reviews))
		if err != nil {
			return false, err
		}
		if pick.Model == "" {
			if availableLater {
				return false, nil
			}
			if len(reviews) > 0 && IsInfra(reviews[len(reviews)-1].Outcome) {
				pairs := make([]string, len(reviews))
				for i, st := range reviews {
					pairs[i] = st.Backend + " " + st.Outcome
				}
				return block("No eligible release reviewer left: " + strings.Join(pairs, ", ") + ".")
			}
			return block("Release needs an eligible reviewer.")
		}
		status, err := e.ReleaseStatus(ctx, ef.ID)
		if err != nil {
			return false, err
		}
		if status != nil && status.State == "blocked" {
			if err := e.noteEffort(ctx, SystemActor, eventReleaseResumed, ef.ID, plan); err != nil {
				return false, err
			}
			e.changed()
		}
		if _, _, err = e.Submit(ctx, BackendLane(pick.Backend), store.StageSpec{
			Effort: ef.ID, Role: "reviewer", Backend: pick.Backend, Model: pick.Model,
			PromptRef: reviewRef, QueueHash: plan.QueueHash,
		}, StagePayload{Project: p.Slug, Effort: ef.ID, QueueHash: plan.QueueHash}); err != nil {
			return false, err
		}
		if err := e.noteEffort(ctx, SystemActor, eventReleaseReviewing, ef.ID, ReleaseView{Branch: plan.Branch, Candidate: &plan.Candidate}); err != nil {
			return false, err
		}
		if pick.Note != "" {
			if err := e.noteEffort(ctx, SystemActor, "release.reviewer_fallback", ef.ID, map[string]string{"backend": pick.Backend, "model": pick.Model, "note": pick.Note}); err != nil {
				return false, err
			}
		}
		e.changed()
		return false, nil
	}
	reviewed := reviews[len(reviews)-1]
	out, parseErr := schema.Parse[schema.AcceptanceOut](reviewed.Parsed)
	if reviewed.Outcome == OutcomePass && parseErr == nil && out.Verdict != "pass" && len(out.Gaps) > 0 {
		// Gaps found by the release review become repair tasks, as acceptance gaps
		// do, and the changed branch gets a fresh candidate, verify and review.
		// After the rounds are used up the release is blocked for a person.
		if made, err := e.releaseGapRepairs(ctx, p, ef, reviewed, out.Gaps); err != nil || made {
			return false, err
		}
	}
	if reviewed.Outcome != OutcomePass || parseErr != nil || out.Verdict != "pass" || len(out.Gaps) != 0 {
		return block("Release review did not pass. See stage " + strconv.FormatInt(reviewed.ID, 10) + " for details.")
	}
	// A configuration edit during a slow verification or review invalidates
	// both verdicts. A change to either Git ref is caught atomically by Git.
	fresh, err := s.GetProject(ctx, p.Slug)
	if err != nil {
		return false, err
	}
	if fresh.ReleaseBranch != plan.Branch || fresh.Updated.UnixMilli() != plan.ProjectUpdate {
		return false, nil
	}
	if ok, err := e.releaseAllowed(ctx, p.Slug); err != nil || !ok {
		return false, err
	}
	// The remote may have moved while the candidate was verified and reviewed. If syncing changed the release branch, the
	// candidate is stale: the next pass prepares it again against the new tip.
	if ok, moved, err := e.syncRelease(ctx, p, ef.ID, true); err != nil || !ok || moved {
		return false, err
	}
	err = e.deps.Git.AdvanceRelease(ctx, p.RepoPath, plan.Branch, plan.SourceBranch, plan.Candidate)
	switch {
	case errors.Is(err, gitsvc.ErrReleaseCheckedOut):
		return block("Release branch is checked out or busy: " + plan.Branch + releaseWhy(err))
	case errors.Is(err, gitsvc.ErrReleaseStale):
		return block("Release branch or candidate moved. The current tips must be verified and reviewed.")
	case err != nil:
		return block("Could not advance the release branch: " + clip(err.Error(), 400))
	}
	if status, serr := e.ReleaseStatus(ctx, ef.ID); serr == nil && status != nil && status.State == "blocked" {
		if rerr := e.noteEffort(ctx, SystemActor, eventReleaseResumed, ef.ID, plan); rerr != nil {
			return false, rerr
		}
		e.changed()
	}
	if err := e.noteEffort(ctx, SystemActor, eventReleaseMerged, ef.ID, struct {
		ReleaseView
		Verification int64 `json:"verification_stage"`
		Review       int64 `json:"review_stage"`
	}{ReleaseView: ReleaseView{Branch: plan.Branch, Candidate: &plan.Candidate}, Verification: verified.ID, Review: reviewed.ID}); err != nil {
		return false, err
	}
	return e.finishRelease(ctx, p, ef)
}

// Release review is a fresh session, and a release is always reviewed when any reviewer can serve:
// a pool of only the families that wrote the work still reviews it (UNIFIED-201). Among the eligible
// reviewers the pick is, in order:
//  1. a family that authored none of the effort's tasks, first in list order;
//  2. else the family that authored the fewest tasks, with the pick noted on the release
//     ("reviewed by a family that also authored N of M tasks");
//  3. within a family, a model that did not author before one that did.
//
// It returns no pick only when no reviewer is available at all (availableLater says one may be soon).
func (e *Engine) pickReleaseReviewer(ctx context.Context, p store.Project, effort int64, avoid string) (Pick, bool, error) {
	v, err := e.newView(ctx)
	if err != nil {
		return Pick{}, false, err
	}
	tasks, err := e.deps.Store.ListTasks(ctx, effort)
	if err != nil {
		return Pick{}, false, err
	}
	authors := map[string]bool{}
	familyTasks := map[string]int{} // family -> tasks it authored (a task counts once per family)
	fams := v.families
	if fams == nil {
		empty := model.Families{}
		fams = &empty
	}
	for _, t := range tasks {
		attempts, err := e.deps.Store.ListAttempts(ctx, t.ID)
		if err != nil {
			return Pick{}, false, err
		}
		taskFamilies := map[string]bool{}
		for _, a := range attempts {
			stages, err := e.deps.Store.ListAttemptStages(ctx, a.ID)
			if err != nil {
				return Pick{}, false, err
			}
			for _, st := range stages {
				if st.Outcome != OutcomePass {
					continue
				}
				if st.Role == "worker" || st.Role == "cleanup" || st.Role == "merger" {
					authors[st.Model] = true
					taskFamilies[fams.Of(st.Backend, st.Model)] = true
				}
			}
		}
		for f := range taskFamilies {
			familyTasks[f]++
		}
	}
	var best Pick
	bestFamilyTasks, bestAuthor := 0, false
	availableLater := false
	for _, c := range v.candidates("reviewer", p.Slug) {
		if skipReason(v, p, c, false) != "" || avoided(avoid, avoidKey(c.Backend, c.Model)) {
			continue
		}
		if r := skipReason(v, p, c, true); r != "" {
			availableLater = true
			continue
		}
		n, isAuthor := familyTasks[fams.Of(c.Backend, c.Model)], authors[c.Model]
		if best.Model == "" || n < bestFamilyTasks || (n == bestFamilyTasks && bestAuthor && !isAuthor) {
			best, bestFamilyTasks, bestAuthor = Pick{Backend: c.Backend, Model: c.Model}, n, isAuthor
		}
	}
	if best.Model != "" && bestFamilyTasks > 0 {
		best.Note = fmt.Sprintf("reviewed by a family that also authored %d of %d tasks", bestFamilyTasks, len(tasks))
	}
	return best, availableLater, nil
}

func (e *Engine) releasePlanForStage(ctx context.Context, st model.Stage) (releasePlan, error) {
	var plan releasePlan
	ev, err := e.deps.Store.LatestReleaseEvent(ctx, st.Effort, eventReleasePrepared)
	if err != nil {
		return plan, err
	}
	id := strconv.FormatInt(ev.ID, 10)
	if ev.ID == 0 || st.PromptRef != releaseVerifyPrefix+id && st.PromptRef != releaseReviewPrefix+id {
		return plan, fmt.Errorf("release stage %d has no current candidate", st.ID)
	}
	err = json.Unmarshal([]byte(ev.DetailJSON), &plan)
	return plan, err
}

func releaseWorktreeName(stage int64) string {
	return "release-" + strconv.FormatInt(stage, 10)
}

func (e *Engine) releaseWorktreePath(project string, stage int64) string {
	return filepath.Join(e.deps.Git.WorktreeRoot(), project, "_reviews", releaseWorktreeName(stage))
}

func (e *Engine) releaseCandidateWorktree(ctx context.Context, st model.Stage, project string) (string, error) {
	plan, err := e.releasePlanForStage(ctx, st)
	if err != nil {
		return "", err
	}
	p, err := e.deps.Store.GetProject(ctx, project)
	if err != nil {
		return "", err
	}
	if p.ReleaseBranch != plan.Branch || p.Updated.UnixMilli() != plan.ProjectUpdate {
		return "", errors.New("release configuration changed")
	}
	wt, err := e.deps.Git.AddReleaseWorktree(ctx, plan.Repo, p.Slug, releaseWorktreeName(st.ID), plan.Candidate.Commit)
	return wt.Path, err
}

func (e *Engine) removeReleaseWorktree(ctx context.Context, st model.Stage, project string) error {
	plan, err := e.releasePlanForStage(ctx, st)
	if err != nil {
		return err
	}
	dir := e.releaseWorktreePath(project, st.ID)
	err = e.deps.Git.RemoveWorktree(ctx, plan.Repo, dir)
	if errors.Is(err, gitsvc.ErrNotRegistered) {
		return nil
	}
	return err
}

func (e *Engine) releaseReviewPrompt(ctx context.Context, st model.Stage) (string, error) {
	plan, err := e.releasePlanForStage(ctx, st)
	if err != nil {
		return "", err
	}
	doc, err := e.deps.Store.GetDoc(ctx, st.Effort, model.DocFRD, plan.FRDRevision)
	if err != nil {
		return "", err
	}
	text, err := prompts.Load(acceptanceRef)
	if err != nil {
		return "", err
	}
	checks := "The configured release verifications passed on the exact candidate. The release can proceed only when the FRD is met and the combined tree has no blocking regression."
	text = strings.ReplaceAll(text, "{{ENGINE_CHECKS}}", checks)
	text = strings.ReplaceAll(text, "{{FRD_JSON}}", compactJSON(doc.JSON))
	standards, err := prompts.Load("standards")
	if err != nil {
		return "", err
	}
	text = strings.ReplaceAll(text, "{{STANDARDS}}", standards)
	summary := "Diff summary unavailable."
	if s, err := e.releaseDiffSummary(ctx, plan); err == nil && strings.TrimSpace(s) != "" {
		summary = s
	}
	prefix := fmt.Sprintf("Review release candidate %s for local branch %s. The destination previously pointed to %s; the effort tip is %s. Check the combined tree for integration regressions.\n\n", plan.Candidate.Commit, plan.Branch, plan.Candidate.Base, plan.Candidate.Source)
	return prefix + "## One-page diff summary\n\n" + summary + "\n\n" + text, nil
}

// releaseWhy adds the reason a release checkout was refused, when there is one a person can act on.
func releaseWhy(err error) string {
	if errors.Is(err, gitsvc.ErrReleaseCheckoutUnclean) {
		return " (" + clip(strings.TrimPrefix(err.Error(), gitsvc.ErrReleaseCheckedOut.Error()+": "), 300) + "). Commit or stash the changes; the release resumes by itself."
	}
	return ""
}

// reparsedReview reads an unparseable review's stored answer again with the
// current parser: a seat's task-review-shaped answer is a valid release review.
func reparsedReview(st model.Stage) model.Stage {
	if st.Outcome != OutcomeInfraUnparseable || st.State != model.StageDone {
		return st
	}
	raw, outcome, err := parseAcceptance(st.RawOutput)
	if err != nil {
		return st
	}
	st.Parsed = raw
	st.Outcome = outcome
	return st
}

// releaseDiffSummary builds a one-page summary of the release candidate's diff:
// files with lines added and removed per file, new exported names, new routes
// and new controls per view. The reviewer compares it with the FRD.
func (e *Engine) releaseDiffSummary(ctx context.Context, plan releasePlan) (string, error) {
	if e.deps.Git == nil {
		return "", fmt.Errorf("no git service")
	}
	diff, err := e.deps.Git.DiffRefs(ctx, plan.Repo, plan.Candidate.Base, plan.Candidate.Commit, 200000)
	if err != nil {
		return "", err
	}
	files := parseReleaseDiff(diff)
	var b strings.Builder
	fmt.Fprintf(&b, "Diff summary (base %s -> candidate %s)\n", shortSHA(plan.Candidate.Base), shortSHA(plan.Candidate.Commit))
	fmt.Fprintf(&b, "Files changed: %d\n", len(files))
	fmt.Fprintln(&b, "Lines added and removed per file:")
	totalAdded, totalRemoved := 0, 0
	for _, f := range files {
		totalAdded += f.added
		totalRemoved += f.removed
		fmt.Fprintf(&b, "- %s: +%d -%d\n", f.path, f.added, f.removed)
	}
	fmt.Fprintf(&b, "Lines: +%d -%d\n\n", totalAdded, totalRemoved)

	exports := collectNewExports(files)
	fmt.Fprintln(&b, "New exported names:")
	if len(exports) == 0 {
		fmt.Fprintln(&b, "(none)")
	} else {
		for _, n := range exports {
			fmt.Fprintf(&b, "- %s\n", n)
		}
	}
	fmt.Fprintln(&b)

	routes := collectNewRoutes(files)
	fmt.Fprintln(&b, "New routes:")
	if len(routes) == 0 {
		fmt.Fprintln(&b, "(none)")
	} else {
		for _, r := range routes {
			fmt.Fprintf(&b, "- %s\n", r)
		}
	}
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "New controls per view:")
	controls := collectNewControls(files)
	if len(controls) == 0 {
		fmt.Fprintln(&b, "(none)")
	} else {
		for _, c := range controls {
			fmt.Fprintf(&b, "- %s\n", c)
		}
	}
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Compare this summary with the FRD.")
	return strings.TrimSpace(b.String()), nil
}

type releaseDiffFile struct {
	path       string
	added      int
	removed    int
	addedLines []string
}

func parseReleaseDiff(diff string) []releaseDiffFile {
	var files []releaseDiffFile
	var cur *releaseDiffFile
	flush := func() {
		if cur != nil && cur.path != "" {
			files = append(files, *cur)
		}
	}
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			flush()
			cur = &releaseDiffFile{}
			continue
		}
		if cur == nil {
			continue
		}
		if strings.HasPrefix(line, "+++ ") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
			p = strings.TrimPrefix(p, "b/")
			if p != "/dev/null" && p != "" {
				cur.path = p
			}
			continue
		}
		if strings.HasPrefix(line, "--- ") {
			if cur.path == "" {
				p := strings.TrimSpace(strings.TrimPrefix(line, "--- "))
				p = strings.TrimPrefix(p, "a/")
				if p != "/dev/null" && p != "" {
					cur.path = p
				}
			}
			continue
		}
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			cur.added++
			cur.addedLines = append(cur.addedLines, strings.TrimPrefix(line, "+"))
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			cur.removed++
		}
	}
	flush()
	return files
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func collectNewExports(files []releaseDiffFile) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		for _, line := range f.addedLines {
			for _, name := range exportedNamesFromLine(line) {
				if name == "" || seen[name] {
					continue
				}
				seen[name] = true
				out = append(out, name)
				if len(out) >= 40 {
					return out
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func exportedNamesFromLine(line string) []string {
	s := strings.TrimSpace(line)
	var out []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name != "" {
			out = append(out, name)
		}
	}
	for _, kw := range []string{"func ", "type ", "var ", "const "} {
		if strings.HasPrefix(s, kw) {
			rest := strings.TrimPrefix(s, kw)
			if kw == "func " && strings.HasPrefix(rest, "(") {
				if i := strings.Index(rest, ")"); i >= 0 {
					rest = strings.TrimSpace(rest[i+1:])
				}
			}
			name := leadingIdent(rest)
			if name != "" && isUpperASCII(name[:1]) {
				add(name)
			}
		}
	}
	if strings.HasPrefix(s, "export ") {
		rest := strings.TrimSpace(strings.TrimPrefix(s, "export "))
		rest = strings.TrimSpace(strings.TrimPrefix(rest, "default "))
		for _, kw := range []string{"function ", "const ", "let ", "var ", "class ", "interface ", "type ", "enum "} {
			if strings.HasPrefix(rest, kw) {
				name := leadingIdent(strings.TrimPrefix(rest, kw))
				if name != "" {
					add(name)
				}
			}
		}
		if i := strings.Index(rest, "{"); i >= 0 {
			if j := strings.Index(rest, "}"); j > i {
				for _, part := range strings.Split(rest[i+1:j], ",") {
					part = strings.TrimSpace(part)
					if part == "" {
						continue
					}
					if idx := strings.Index(strings.ToLower(part), " as "); idx >= 0 {
						part = strings.TrimSpace(part[idx+4:])
					}
					name := leadingIdent(part)
					if name != "" {
						add(name)
					}
				}
			}
		}
	}
	return out
}

func leadingIdent(s string) string {
	s = strings.TrimLeft(s, " \t*")
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if i == 0 {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_') {
				return b.String()
			}
		} else {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_') {
				break
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isUpperASCII(s string) bool {
	if s == "" {
		return false
	}
	r := s[0]
	return r >= 'A' && r <= 'Z'
}

func collectNewRoutes(files []releaseDiffFile) []string {
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	routeish := func(line string) bool {
		l := strings.ToLower(line)
		return strings.Contains(l, "handlefunc") ||
			strings.Contains(l, "handle(") ||
			strings.Contains(l, "route(") ||
			strings.Contains(l, "router.") ||
			strings.Contains(l, ".get(") ||
			strings.Contains(l, ".post(") ||
			strings.Contains(l, ".put(") ||
			strings.Contains(l, ".delete(") ||
			strings.Contains(l, ".patch(")
	}
	for _, f := range files {
		for _, line := range f.addedLines {
			if !routeish(line) {
				continue
			}
			for _, q := range quotedStrings(line) {
				if strings.Contains(q, "/") {
					add(q)
				}
			}
		}
	}
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

func quotedStrings(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		c := s[i]
		if c != '"' && c != '\'' && c != '`' {
			i++
			continue
		}
		quote := c
		i++
		var b strings.Builder
		for i < len(s) && s[i] != quote {
			b.WriteByte(s[i])
			i++
		}
		if i < len(s) {
			i++
		}
		out = append(out, b.String())
	}
	return out
}

func collectNewControls(files []releaseDiffFile) []string {
	controlish := func(line string) bool {
		l := strings.ToLower(line)
		return strings.Contains(l, "<button") ||
			strings.Contains(l, "<input") ||
			strings.Contains(l, "<select") ||
			strings.Contains(l, "<textarea") ||
			strings.Contains(l, "role=\"button\"") ||
			strings.Contains(l, "role='button'") ||
			strings.Contains(l, "button") ||
			strings.Contains(l, "input") ||
			strings.Contains(l, "control")
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		var fileControls []string
		fileSeen := map[string]bool{}
		for _, line := range f.addedLines {
			if !controlish(line) {
				continue
			}
			snippet := strings.TrimSpace(line)
			if len(snippet) > 120 {
				snippet = snippet[:120]
			}
			if snippet == "" || fileSeen[snippet] {
				continue
			}
			fileSeen[snippet] = true
			fileControls = append(fileControls, snippet)
			if len(fileControls) >= 5 {
				break
			}
		}
		if len(fileControls) == 0 {
			continue
		}
		entry := f.path + ": " + strings.Join(fileControls, " | ")
		if seen[entry] {
			continue
		}
		seen[entry] = true
		out = append(out, entry)
		if len(out) >= 40 {
			break
		}
	}
	return out
}
