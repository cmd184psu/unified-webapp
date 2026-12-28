package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// RunReview runs one review: a detached checkout of the branch, the project's
// feedback commands under the same sandbox as verify, and one reviewer model
// from the project's reviewer candidates whose family differs from the
// author's. The verdict is stored before the method returns.
func (e *Engine) RunReview(ctx context.Context, id int64) (model.Review, error) {
	rev, err := e.deps.Store.GetReview(ctx, id)
	if err != nil {
		return rev, err
	}
	if rev.State != "queued" && rev.State != "dry" {
		return rev, fmt.Errorf("review %d is %s: %w", id, rev.State, store.ErrConflict)
	}
	defer dropPrivateHomes(filepath.Join(e.deps.DataDir, "reviews", strconv.FormatInt(id, 10)))
	running := "running"
	if rev, err = e.deps.Store.UpdateReview(ctx, id, store.ReviewPatch{State: &running}); err != nil {
		return rev, err
	}
	fail := func(cause error) (model.Review, error) {
		msg := cause.Error()
		state, done := "failed", time.Now().UnixMilli()
		out, uerr := e.deps.Store.UpdateReview(context.WithoutCancel(ctx), id, store.ReviewPatch{State: &state, Error: &msg, Finished: &done})
		if uerr != nil {
			return out, errors.Join(cause, uerr)
		}
		return out, cause
	}
	p, err := e.deps.Store.GetProject(ctx, rev.Project)
	if err != nil {
		return fail(err)
	}
	repo := rev.RepoPath
	if repo == "" {
		repo = p.RepoPath
	}
	if e.deps.Git == nil {
		return fail(errors.New("review: the git service is not configured"))
	}
	wt, err := e.deps.Git.AddReviewWorktree(ctx, repo, p.Slug, "review-"+strconv.FormatInt(id, 10), rev.Branch)
	if err != nil {
		return fail(fmt.Errorf("review checkout: %w", err))
	}
	defer func() { _ = e.deps.Git.RemoveReviewWorktree(context.WithoutCancel(ctx), repo, wt.Path) }()
	commit := wt.Commit
	if rev, err = e.deps.Store.UpdateReview(ctx, id, store.ReviewPatch{Commit: &commit}); err != nil {
		return fail(err)
	}
	base := strings.TrimSpace(rev.Base)
	if base == "" {
		base = commit
	}
	diff, err := e.deps.Git.Diff(ctx, repo, wt.Path, base, 2<<20)
	if err != nil {
		return fail(fmt.Errorf("review diff: %w", err))
	}

	set, err := e.deps.Store.EffectiveSettings(ctx, p.Slug)
	if err != nil {
		return fail(err)
	}
	rep, results, err := e.reviewVerify(ctx, p, wt.Path, id, set, true)
	if err != nil {
		return fail(err)
	}
	vj := json.RawMessage(mustJSON(rep))
	if rev, err = e.deps.Store.UpdateReview(ctx, id, store.ReviewPatch{Verify: &vj}); err != nil {
		return fail(err)
	}
	if !rep.Pass {
		verdict, findings := "CHANGES-REQUESTED", reviewFindings(rep, results)
		done, state := time.Now().UnixMilli(), "done"
		return e.deps.Store.UpdateReview(ctx, id, store.ReviewPatch{Verdict: &verdict, Findings: &findings, State: &state, Finished: &done})
	}

	dir := filepath.Join(e.deps.DataDir, "reviews", strconv.FormatInt(id, 10))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fail(err)
	}
	prompt := reviewPrompt(rev, diff, rep)
	promptPath := filepath.Join(dir, "prompt.md")
	if err := os.WriteFile(promptPath, []byte(prompt), 0o600); err != nil {
		return fail(err)
	}
	rejected := map[string]bool{}
	allowSame := p.AllowSameFamilyReview || rev.ContinueReview
	// Resolve the author family from the store's backend model labels so a seat
	// labeled only via the GUI/store is not mistaken for its callsign family
	// (FR-2/D5). The client-supplied rev.AuthorFamily is the fallback.
	authorFamily := strings.TrimSpace(rev.AuthorFamily)
	authorName := strings.TrimSpace(rev.AuthorModel)
	if authorName == "" {
		authorName = authorFamily
	}
	if e.deps.Store != nil && authorName != "" {
		if fams, err := e.deps.Store.LoadFamilies(ctx); err == nil && fams != nil {
			if resolved := resolveAuthorFamilyFromStoreMap(fams, authorName); resolved != "" {
				authorFamily = resolved
			}
		}
	}
	for {
		v, verr := e.newView(ctx)
		if verr != nil {
			return fail(verr)
		}
		// Try an independent reviewer first. When none exists and the project
		// (or this review) allows a weaker same-family review, use one. Otherwise
		// enter the dry spell: hold, warn, and wait for another family.
		strictP := p
		strictP.AllowSameFamilyReview = false
		backend, reviewer, err := e.pickReviewer(ctx, v, strictP, rev.AuthorModel, authorFamily, rejected)
		weaker := false
		if err != nil {
			if allowSame {
				looseP := p
				looseP.AllowSameFamilyReview = true
				backend, reviewer, err = e.pickReviewer(ctx, v, looseP, rev.AuthorModel, authorFamily, rejected)
				if err != nil {
					return fail(err)
				}
				weaker = true
			} else {
				now := e.deps.Clock().UnixMilli()
				dry := store.ReviewDrySpell{State: "dry", Family: authorFamily, WaitStarted: now}
				stateDry := "dry"
				rv, uerr := e.deps.Store.UpdateReview(ctx, id, store.ReviewPatch{State: &stateDry, Dry: &dry})
				if uerr != nil {
					return fail(uerr)
				}
				e.setEffortDrySpell(ctx, rev.Project, authorFamily, rev.TaskID)
				return rv, nil
			}
		}
		callDir := dir
		if len(rejected) > 0 {
			callDir = filepath.Join(dir, fmt.Sprintf("retry-%d", len(rejected)))
			if err := os.MkdirAll(callDir, 0700); err != nil {
				return fail(err)
			}
		}
		res, err := e.runReviewModel(ctx, p, rev.TaskID, backend, reviewer, wt.Path, callDir, promptPath, set.ReviewTimeout)
		if classifyRun(ctx, "reviewer", err) == OutcomeInfraCredential {
			rejected[backend.Name] = true
			continue
		}
		if err != nil {
			return fail(fmt.Errorf("reviewer %s/%s: %w", backend.Name, reviewer, err))
		}
		verdict, findings, err := parseReviewReply(res.Final)
		if err != nil {
			return fail(err)
		}
		chosen, done, state := backend.Name, time.Now().UnixMilli(), "done"
		wr := weaker
		clearCont := false
		clearDry := store.ReviewDrySpell{}
		e.clearEffortDrySpell(ctx, rev.Project)
		return e.deps.Store.UpdateReview(ctx, id, store.ReviewPatch{
			Verdict: &verdict, Findings: &findings, ReviewerBackend: &chosen,
			ReviewerModel: &reviewer, State: &state, Finished: &done,
			WeakerReview: &wr, ContinueReview: &clearCont, Dry: &clearDry,
		})
	}
}

func (e *Engine) runReviewModel(ctx context.Context, p store.Project, task string, backend store.Backend, reviewer, worktree, dir, promptPath string, timeout time.Duration) (runner.Result, error) {
	return e.runReviewModelAs(ctx, "reviewer", 0, p, task, backend, reviewer, worktree, dir, promptPath, timeout)
}

// runReviewModelAs is runReviewModel for any role: a standalone review plays reviewer, a job plays worker or reviewer.
// stage is zero for a review and a job stage id (jobStageBase and up) for a job, which a seat needs.
func (e *Engine) runReviewModelAs(ctx context.Context, role string, stage int64, p store.Project, task string, backend store.Backend, reviewer, worktree, dir, promptPath string, timeout time.Duration) (runner.Result, error) {
	be := runner.Backend{Name: backend.Name, Host: backend.Host, APIType: backend.APIType, CLIPath: backend.CLIPath, Slots: backend.Slots}
	if e.deps.FreezeConfig != nil {
		fb := FrozenBackend{Backend: be, Plugins: p.Plugins}
		for _, m := range backend.Models {
			fb.Models = append(fb.Models, m.Model)
		}
		if _, err := e.deps.FreezeConfig(fb, dir); err != nil {
			return runner.Result{}, fmt.Errorf("review runner config: %w", err)
		}
	}
	places, err := e.localFiles(ctx, p, worktree)
	if err != nil {
		return runner.Result{}, err
	}
	req := runner.Request{
		Role: role, Backend: be, Model: reviewer, Workdir: worktree, StageDir: dir,
		PromptPath: promptPath, Message: promptMessage, Plugins: p.Plugins, Barred: p.Research.Barred, Read: slices.Concat(p.Research.Read, places),
		Job: runner.Job{Project: p.Slug, Task: task, Stage: stage},
	}

	callCtx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	return e.runBackend(callCtx, req)
}

// reviewVerify runs the project's feedback commands on wt exactly as verify
// does, but with no baseline: a review of a branch has no earlier run to
// compare with, so every failure is new. detect chooses the commands the
// worktree's toolchain files imply when the project configures none: a review
// uses them, a verify job runs only the configured commands, so a project
// with no feedback commands passes at once.
func (e *Engine) reviewVerify(ctx context.Context, p store.Project, wt string, id int64, set store.Settings, detect bool) (verify.VerifyReport, []verify.CommandResult, error) {
	cmds, err := reviewFeedbackCommands(p.FeedbackCmds, wt, detect)
	if err != nil {
		return verify.VerifyReport{}, nil, err
	}
	cmds = verify.ForToolchains(cmds, p.Toolchains)
	if len(cmds) == 0 && len(p.RequiredFeedbackEnv) == 0 {
		return verify.VerifyReport{Pass: true}, nil, nil
	}
	admin, err := e.deps.Git.AdminGitDir(ctx, p.RepoPath, wt)
	if err != nil {
		return verify.VerifyReport{}, nil, err
	}
	home := filepath.Join(e.deps.DataDir, "reviews", strconv.FormatInt(id, 10), "home")
	spec, _, err := e.checkSpec(ctx, p, wt, admin, home, p.Toolchains)
	if err != nil {
		return verify.VerifyReport{}, nil, err
	}
	runWT, writable, err := verifyWorktree(p, wt, home, false)
	if err != nil {
		return verify.VerifyReport{}, nil, err
	}
	spec.ReadOnlyWorktree = !writable
	if runWT != wt {
		spec.Worktree = runWT
	}
	if err := e.dockerSpec(ctx, p, sandbox.ContainerName(p.Slug, 0, 0, "review-"+strconv.FormatInt(id, 10)), &spec); err != nil {
		return verify.VerifyReport{}, nil, err
	}
	if spec.Docker != nil {
		defer e.deps.Containers.Release()
	}
	cfg := verify.FeedbackConfig{Spec: spec, Timeout: set.VerifyTimeout, WritableWorktree: writable, Room: e.room.place(p.Slug, "A change for review")}
	if err := e.checkFeedbackInputs(ctx, cfg, p); err != nil {
		return verify.VerifyReport{}, nil, err
	}
	results, err := verify.RunFeedback(ctx, cfg, cmds)
	if err != nil {
		return verify.VerifyReport{}, nil, err
	}
	if err := verify.RunAgain(ctx, cfg, results, verify.Baseline{}, nil, set.Tuned(store.TuneCheckAgain)); err != nil {
		return verify.VerifyReport{}, nil, err
	}
	rep := verify.VerifyReport{}
	verify.Compare(&rep, results, verify.Baseline{}, nil)
	return rep, results, nil
}

// reviewFeedbackCommands resolves the commands of a review or verify job:
// when detect is set, a project with no configured commands gets the ones the
// worktree's toolchain files imply; otherwise only the configured commands
// run.
func reviewFeedbackCommands(stored []string, wt string, detect bool) ([]verify.Argv, error) {
	if detect {
		return verify.Commands(stored, wt)
	}
	cmds := make([]verify.Argv, 0, len(stored))
	for _, s := range stored {
		a, err := verify.ParseArgv(s)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, a)
	}
	return cmds, nil
}

// pickReviewer chooses one reviewer candidate whose model family differs from
// the author's. A review request may name the author's model instead of its
// family; the family is derived from the model then. The view snapshot carries
// the cached family resolver; when it is not supplied one is loaded.
//
// Families of reviewers that have already touched the work may be passed in as
// extra arguments (strings, string slices, maps, or stages); they are forwarded
// to chooseReviewer so a later review comes from a fresh family.
func (e *Engine) pickReviewer(ctx context.Context, args ...any) (store.Backend, string, error) {
	var v *view
	var p store.Project
	var authorModel, authorFamily string
	var rejected map[string]bool
	var reviewedStages []model.Stage
	var reviewedFamilies []string
	strCount := 0
	for _, a := range args {
		if vv, ok := a.(*view); ok {
			v = vv
			continue
		}
		if f := reviewFamiliesFrom(a); f != nil {
			// A bare families value is wrapped into an ad-hoc view so the
			// rest of the logic can stay view-based.
			if v == nil {
				v = &view{families: f, Families: f}
			}
			continue
		}
		switch val := a.(type) {
		case store.Project:
			p = val
		case string:
			if strCount == 0 {
				authorModel = val
			} else {
				authorFamily = val
			}
			strCount++
		case map[string]bool:
			rejected = val
		case []string:
			reviewedFamilies = append(reviewedFamilies, val...)
		case model.Stage:
			reviewedStages = append(reviewedStages, val)
		case []model.Stage:
			reviewedStages = append(reviewedStages, val...)
		}
	}
	if rejected == nil {
		rejected = map[string]bool{}
	}
	if authorFamily == "" {
		authorFamily = model.Families{}.Of("", authorModel)
	}
	if v == nil {
		nv, err := e.newView(ctx)
		if err != nil {
			return store.Backend{}, "", err
		}
		v = nv
	}
	fams := v.families
	if fams == nil {
		fams = v.Families
	}
	if fams == nil {
		empty := model.Families{}
		fams = &empty
		v.families = fams
		v.Families = fams
	}
	for _, st := range reviewedStages {
		reviewedFamilies = append(reviewedFamilies, fams.Of(st.Backend, st.Model))
	}
	var available []store.Candidate
	for _, c := range v.candidates("reviewer", p.Slug) {
		if !rejected[c.Backend] && !v.down[c.Backend] && restTime(v, c).IsZero() && skipReason(v, p, c, false) == "" {
			available = append(available, c)
		}
	}
	crArgs := []any{v, available, authorModel, authorFamily}
	if len(reviewedFamilies) > 0 {
		crArgs = append(crArgs, reviewedFamilies)
	}
	crArgs = append(crArgs, p.AllowSameFamilyReview)
	c, err := chooseReviewer(crArgs...)
	if err != nil {
		return store.Backend{}, "", err
	}
	b, err := e.deps.Store.GetBackend(ctx, c.Backend)
	if err != nil {
		return store.Backend{}, "", err
	}
	if b.Retired {
		return store.Backend{}, "", fmt.Errorf("review: reviewer backend %s is retired", c.Backend)
	}
	return b, c.Model, nil
}

// chooseReviewer picks the first candidate that is neither the author's model
// nor in the author's family. Retired backends are filtered by the caller's
// snapshot; this function keeps the family rule pure and testable. The view
// snapshot (or a families resolver) supplies the candidate families; an
// unlabeled model falls back to the name table.
func chooseReviewer(args ...any) (store.Candidate, error) {
	var fams *model.Families
	var cands []store.Candidate
	var authorModel, authorFamily string
	allowSame := false
	strCount := 0
	// Families of reviewers that have already touched the work: any of these
	// (plus the author's own family) must be avoided for a later review so it
	// comes from a third, fresh family.
	var reviewedFamilies []string
	var reviewedStages []model.Stage
	var reviewedCandidates []store.Candidate
	for _, a := range args {
		if f := reviewFamiliesFrom(a); f != nil {
			fams = f
			continue
		}
		switch v := a.(type) {
		case *view:
			if v != nil {
				if v.families != nil {
					fams = v.families
				} else if v.Families != nil {
					fams = v.Families
				}
			}
		case []store.Candidate:
			// A slice of candidates is normally the candidate pool, but when
			// it arrives alongside an explicit pool we treat it as already-
			// reviewed candidates whose families must be avoided.
			if cands == nil {
				cands = v
			} else {
				reviewedCandidates = append(reviewedCandidates, v...)
			}
		case store.Candidate:
			// Ambiguous: a lone candidate is part of the pool (existing
			// behavior). Reviewed candidates are passed as slices/stages.
			cands = append(cands, v)
		case string:
			// First string is the author's model, second the author's family;
			// any further strings are families (or models) of reviewers that
			// have already touched the work.
			if strCount == 0 {
				authorModel = v
			} else if strCount == 1 {
				authorFamily = v
			} else {
				reviewedFamilies = append(reviewedFamilies, v)
			}
			strCount++
		case bool:
			allowSame = v
		case []string:
			reviewedFamilies = append(reviewedFamilies, v...)
		case map[string]bool:
			for k := range v {
				reviewedFamilies = append(reviewedFamilies, k)
			}
		case model.Stage:
			reviewedStages = append(reviewedStages, v)
		case []model.Stage:
			reviewedStages = append(reviewedStages, v...)
		}
	}
	fams = reviewEnsureFamilies(fams)
	if authorFamily == "" {
		authorFamily = model.Families{}.Of("", authorModel)
	}
	// Resolve reviewed stages/candidates into families.
	for _, st := range reviewedStages {
		reviewedFamilies = append(reviewedFamilies, fams.Of(st.Backend, st.Model))
	}
	for _, c := range reviewedCandidates {
		reviewedFamilies = append(reviewedFamilies, fams.Of(c.Backend, c.Model))
	}
	// Reviewed strings that name a known model are also resolved to that
	// model's family, so callers may pass either a family or a model name.
	for _, rf := range append([]string(nil), reviewedFamilies...) {
		for _, c := range cands {
			if c.Model == rf {
				reviewedFamilies = append(reviewedFamilies, fams.Of(c.Backend, c.Model))
			}
		}
		if authorModel == rf && authorFamily != "" {
			reviewedFamilies = append(reviewedFamilies, authorFamily)
		}
	}
	excluded := map[string]bool{}
	if authorFamily != "" {
		excluded[authorFamily] = true
	}
	for _, rf := range reviewedFamilies {
		rf = strings.TrimSpace(rf)
		if rf != "" {
			excluded[rf] = true
		}
	}
	var reasons []string
	for _, c := range cands {
		if c.Model == authorModel {
			reasons = append(reasons, c.Model+" is the author's model")
			continue
		}
		fam := fams.Of(c.Backend, c.Model)
		if excluded[fam] {
			if fam == authorFamily {
				reasons = append(reasons, c.Model+" is in the author's family")
			} else {
				reasons = append(reasons, c.Model+" is in a family already used")
			}
			continue
		}
		return c, nil
	}
	if allowSame {
		// The project accepts a weaker check: another model of the author's
		// family first, then the author's own model.
		for _, c := range cands {
			if c.Model != authorModel {
				return c, nil
			}
		}
		if len(cands) > 0 {
			return cands[0], nil
		}
	}
	if len(reasons) == 0 {
		return store.Candidate{}, errors.New("review: the project has no reviewer candidates")
	}
	return store.Candidate{}, fmt.Errorf("review: no independent reviewer (no third family available) for author %q: %s", authorModel, strings.Join(reasons, "; "))
}

// reviewPrompt asks for one JSON verdict. The diff and verify report are in
// the prompt because a reviewer model must be able to decide without tools.
func reviewPrompt(rev model.Review, diff string, rep verify.VerifyReport) string {
	var b strings.Builder
	b.WriteString("You are an independent code reviewer. Review the branch in this working directory against the task below. Do not modify files, commit, push or run the project's tests again; verify has already done that.\n\n")
	fmt.Fprintf(&b, "## Task %s\n\nTitle: %s\n\nObjective:\n%s\n\nAcceptance:\n%s\n\nExclusions:\n%s\n\n", rev.TaskID, rev.Title, rev.Objective, rev.Acceptance, rev.Exclusions)
	fmt.Fprintf(&b, "## Branch\n\n%s at %s (base %s)\n\n", rev.Branch, rev.Commit, rev.Base)
	if strings.TrimSpace(diff) != "" {
		b.WriteString("## Diff\n\n```diff\n")
		b.WriteString(diff)
		b.WriteString("\n```\n\n")
	} else {
		b.WriteString("## Diff\n\n(no diff against the base)\n\n")
	}
	if vj, err := json.MarshalIndent(rep, "", " "); err == nil {
		fmt.Fprintf(&b, "## Verify report\n\n```json\n%s\n```\n\n", vj)
	}
	b.WriteString("Judge correctness, scope and the acceptance criteria. Request changes only for real defects, not style. Your final message must be exactly one JSON object:\n")
	b.WriteString(`{"verdict":"pass","summary":"one sentence","issues":[]}`)
	b.WriteString("\n\nUse verdict \"repair\" and put each defect in issues with description, file and line when the work must change. Use verdict \"pass\" when it meets the task.\n")
	return b.String()
}

// parseReviewReply reads the reviewer's JSON and turns it into the review
// verdict and numbered findings.
func parseReviewReply(final string) (string, string, error) {
	raw, err := schema.ExtractFinal(final)
	if err != nil {
		return "", "", fmt.Errorf("reviewer returned no JSON verdict: %w", err)
	}
	var out struct {
		Verdict string `json:"verdict"`
		Summary string `json:"summary"`
		Issues  []struct {
			Description string `json:"description"`
			File        string `json:"file"`
			Line        int    `json:"line"`
		} `json:"issues"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", "", fmt.Errorf("reviewer verdict: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(out.Verdict)) {
	case "pass", "passed":
		text := "1. No findings."
		if out.Summary != "" {
			text = "1. " + out.Summary
		}
		return "PASS", text, nil
	case "repair", "changes-requested", "changes_requested", "fail":
		if len(out.Issues) == 0 {
			text := "1. " + strings.TrimSpace(out.Summary)
			if text == "1. " {
				text = "1. The reviewer asked for changes without naming an issue."
			}
			return "CHANGES-REQUESTED", text, nil
		}
		var lines []string
		for i, is := range out.Issues {
			where := is.File
			if is.Line > 0 {
				where = fmt.Sprintf("%s:%d", where, is.Line)
			}
			if where != "" {
				lines = append(lines, fmt.Sprintf("%d. %s (%s)", i+1, is.Description, where))
			} else {
				lines = append(lines, fmt.Sprintf("%d. %s", i+1, is.Description))
			}
		}
		return "CHANGES-REQUESTED", strings.Join(lines, "\n"), nil
	}
	return "", "", fmt.Errorf("reviewer returned unknown verdict %q", out.Verdict)
}

// reviewFindings turns a failed verify report into numbered findings with the
// failing output, trimmed so a queue file stays readable.
func reviewFindings(rep verify.VerifyReport, results []verify.CommandResult) string {
	var lines []string
	seen := map[string]bool{}
	for _, f := range rep.NewFailures {
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		lines = append(lines, f)
	}
	var out []string
	for i, line := range lines {
		out = append(out, fmt.Sprintf("%d. %s", i+1, line))
	}
	for _, ev := range rep.Evidence {
		text := strings.TrimSpace(ev.Text)
		if text != "" {
			out = append(out, "   "+clipReviewText(text, 3000))
			break
		}
	}
	if len(out) == 0 {
		for _, r := range results {
			if r.Failed() {
				out = append(out, fmt.Sprintf("1. %s exited %d", r.Argv.String(), r.ExitCode))
				if text := strings.TrimSpace(r.Output); text != "" {
					out = append(out, "   "+clipReviewText(text, 3000))
				}
				break
			}
		}
	}
	if len(out) == 0 {
		out = []string{"1. Verify failed without a named check."}
	}
	return strings.Join(out, "\n")
}

// reviewPanelSeats returns one reviewer stage per reviewer seat: the seat's
// latest stage. The merge reviewer, the acceptance check and the resolver
// review judge something other than the task's work and are left out. Seats
// are keyed by model, so a reviewer that timed out and was replaced counts as
// its replacement.
func reviewPanelSeats(stages []model.Stage) []model.Stage {
	last := map[string]int{}
	var order []string
	for i, st := range stages {
		if st.Role != "reviewer" || isMergeReview(st) || isAcceptance(st) || isJudge(st) {
			continue
		}
		key := st.Model
		if key == "" {
			key = st.Backend
		}
		if _, ok := last[key]; !ok {
			order = append(order, key)
		}
		last[key] = i
	}
	out := make([]model.Stage, 0, len(order))
	for _, key := range order {
		out = append(out, stages[last[key]])
	}
	return out
}

// panelSeatName labels a panel member by its reviewer family, with the model
// beside it so two members of one family stay distinct. The view snapshot (or
// a families resolver) supplies the family; an unlabeled model falls back to
// the name table.
func panelSeatName(args ...any) string {
	var fams *model.Families
	var st model.Stage
	for _, a := range args {
		if f := reviewFamiliesFrom(a); f != nil {
			fams = f
			continue
		}
		if vv, ok := a.(*view); ok && vv != nil {
			if vv.families != nil {
				fams = vv.families
			} else if vv.Families != nil {
				fams = vv.Families
			}
			continue
		}
		if s, ok := a.(model.Stage); ok {
			st = s
		}
	}
	fams = reviewEnsureFamilies(fams)
	family := fams.Of(st.Backend, st.Model)
	if st.Model == "" || family == st.Model {
		return family
	}
	return family + "/" + st.Model
}

// reviewerUnanswered reports whether a reviewer stage ended without a verdict of
// its own: a stalled model or a reply that carried no readable verdict.
func reviewerUnanswered(outcome string) bool {
	return outcome == OutcomeInfraTimeout || outcome == OutcomeInfraUnparseable
}

// panelUnanimous is the verdict rule of a risky task's review panel: the task
// passes only when EVERY seat passed. One CHANGES-REQUESTED from any member is
// enough to send the work back, and a seat that ended without a verdict (a
// timeout, an unreadable reply) never counts as a pass; there is no majority
// vote. width is the project's risky_review_panel: the number of distinct
// reviewer families that must have passed. It returns the reason when the
// panel is not unanimous.
func panelUnanimous(args ...any) (bool, string) {
	var fams *model.Families
	var stages []model.Stage
	width := 0
	widthSet := false
	for _, a := range args {
		if f := reviewFamiliesFrom(a); f != nil {
			fams = f
			continue
		}
		if vv, ok := a.(*view); ok && vv != nil {
			if vv.families != nil {
				fams = vv.families
			} else if vv.Families != nil {
				fams = vv.Families
			}
			continue
		}
		switch v := a.(type) {
		case []model.Stage:
			stages = v
		case model.Stage:
			stages = append(stages, v)
		case int:
			width = v
			widthSet = true
		case int64:
			width = int(v)
			widthSet = true
		case float64:
			width = int(v)
			widthSet = true
		}
	}
	_ = widthSet
	fams = reviewEnsureFamilies(fams)
	seats := reviewPanelSeats(stages)
	if len(seats) == 0 {
		return false, "no reviewer has judged the work"
	}
	seatName := func(st model.Stage) string { return panelSeatName(fams, st) }
	sort.SliceStable(seats, func(i, j int) bool { return seatName(seats[i]) < seatName(seats[j]) })
	families := map[string]bool{}
	var dissent []string
	for _, st := range seats {
		if st.Outcome != OutcomePass {
			dissent = append(dissent, fmt.Sprintf("%s ended %s", seatName(st), st.Outcome))
			continue
		}
		families[fams.Of(st.Backend, st.Model)] = true
	}
	if len(dissent) > 0 {
		return false, strings.Join(dissent, "; ")
	}
	if width > 1 && len(families) < width {
		word := "families"
		if len(families) == 1 {
			word = "family"
		}
		return false, fmt.Sprintf("only %d reviewer %s passed; a risky task needs %d different ones", len(families), word, width)
	}
	return true, ""
}

// panelVerdictLabel is what a panel member said, in one word for the merged
// list: a seat that was not asked to change anything passed, and a seat that
// ended without a verdict is named by its stage outcome.
func panelVerdictLabel(st model.Stage) string {
	switch st.Outcome {
	case OutcomePass:
		return "PASS"
	case OutcomeRepair:
		return "CHANGES-REQUESTED"
	case OutcomeBlocked:
		return "BLOCKED"
	}
	return strings.ToUpper(st.Outcome)
}

// writePanelFindings merges every panel member's verdict and findings into ONE
// list, so a rework gets a single instruction instead of one per reviewer. The
// members are ordered by family and then model, and every line names the
// reviewer's family, so two runs produce the same prompt (AF-26).
func writePanelFindings(b *strings.Builder, stages []model.Stage) {
	seats := reviewPanelSeats(stages)
	sort.SliceStable(seats, func(i, j int) bool { return panelSeatName(seats[i]) < panelSeatName(seats[j]) })
	b.WriteString("\n### Review panel: every verdict and finding\n\n")
	b.WriteString("A risky task merges only when every panel member passes, so every finding below has to be fixed.\n\n")
	for _, st := range seats {
		label := fmt.Sprintf("[%s] %s", panelSeatName(st), panelVerdictLabel(st))
		if st.Outcome == OutcomePass || st.Outcome == OutcomeRepair {
			if r, err := schema.Parse[schema.ReviewOut](st.Parsed); err == nil {
				if s := strings.TrimSpace(r.Summary); s != "" {
					fmt.Fprintf(b, "- %s: %s\n", label, s)
				} else {
					fmt.Fprintf(b, "- %s\n", label)
				}
				for _, is := range r.Issues {
					where := is.File
					if is.File != "" && is.Line > 0 {
						where = fmt.Sprintf("%s:%d", is.File, is.Line)
					}
					if where != "" {
						fmt.Fprintf(b, "  - %s (%s)\n", is.Description, where)
					} else {
						fmt.Fprintf(b, "  - %s\n", is.Description)
					}
				}
				continue
			}
		}
		fmt.Fprintf(b, "- %s: no verdict from this reviewer (%s)\n", label, st.Outcome)
	}
	var prompts []string
	for _, st := range seats {
		if r, err := schema.Parse[schema.ReviewOut](st.Parsed); err == nil && strings.TrimSpace(r.RepairPrompt) != "" {
			prompts = append(prompts, fmt.Sprintf("#### %s\n\n%s\n", panelSeatName(st), strings.TrimSpace(r.RepairPrompt)))
		}
	}
	if len(prompts) > 0 {
		b.WriteString("\n### Reviewer repair instructions\n\n" + strings.Join(prompts, "\n"))
	}
}

// reviewFamiliesFrom extracts a *model.Families from a view or families value.
func reviewFamiliesFrom(x any) *model.Families {
	switch v := x.(type) {
	case *view:
		if v == nil {
			return nil
		}
		if v.families != nil {
			return v.families
		}
		if v.Families != nil {
			return v.Families
		}
	case *model.Families:
		return v
	case model.Families:
		f := v
		return &f
	}
	return nil
}

// reviewEnsureFamilies returns f or a non-nil empty resolver.
func reviewEnsureFamilies(f *model.Families) *model.Families {
	if f == nil {
		empty := model.Families{}
		return &empty
	}
	return f
}

// setEffortDrySpell records the dry-spell warning on the effort
// of the reviewed task so the UI can show it. The warning text is "only <family> is available for
// review of task X", where X is the task key from the review.
func (e *Engine) setEffortDrySpell(ctx context.Context, project, family, taskKey string) {
	_, ef, err := e.coordinatorTask(ctx, project, taskKey)
	if err != nil {
		if ef, err = e.deps.Store.ActiveEffort(ctx, project); err != nil {
			return
		}
	}
	warn := "only " + family + " is available for review of task " + taskKey
	w := warn
	_, _ = e.deps.Store.UpdateEffort(ctx, SystemActor, ef.ID, store.EffortPatch{ReviewDrySpell: &w})
}

// clearEffortDrySpell clears the dry-spell warning on the project's active efforts.
func (e *Engine) clearEffortDrySpell(ctx context.Context, project string) {
	efforts, err := e.deps.Store.ActiveEfforts(ctx, project)
	if err != nil {
		return
	}
	empty := ""
	for _, ef := range efforts {
		if ef.ReviewDrySpell != "" {
			_, _ = e.deps.Store.UpdateEffort(ctx, SystemActor, ef.ID, store.EffortPatch{ReviewDrySpell: &empty})
		}
	}
}

// advanceDryReviews resumes any review currently in a dry spell: it runs the
// review now, which succeeds once a reviewer from another family is available
// (Hold) or uses a same-family reviewer when Continue was chosen.
func (e *Engine) advanceDryReviews(ctx context.Context) error {
	projects, err := e.deps.Store.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, p := range projects {
		revs, err := e.deps.Store.ListReviews(ctx, p.Slug)
		if err != nil {
			continue
		}
		for _, rev := range revs {
			if rev.Dry.State != "dry" {
				continue
			}
			if _, err := e.RunReview(ctx, rev.ID); err != nil {
				// Leave the dry spell in place; the next pass tries again.
				continue
			}
		}
	}
	return nil
}

// resolveAuthorFamilyFromStoreMap scans the store's backend model labels for a
// model/seat named name (same scan api/coord.go externalSeats uses) and
// returns the label when one is present, else "".
func resolveAuthorFamilyFromStoreMap(fams map[string]map[string]string, name string) string {
	name = strings.TrimSpace(name)
	if name == "" || fams == nil {
		return ""
	}
	if m, ok := fams[name]; ok {
		if f := strings.TrimSpace(m[name]); f != "" {
			return f
		}
	}
	backends := make([]string, 0, len(fams))
	for b := range fams {
		backends = append(backends, b)
	}
	sort.Strings(backends)
	for _, b := range backends {
		if b == name {
			continue
		}
		if m := fams[b]; m != nil {
			if f := strings.TrimSpace(m[name]); f != "" {
				return f
			}
		}
	}
	return ""
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func clipReviewText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n[truncated]"
}
