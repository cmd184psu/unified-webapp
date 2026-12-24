package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

const peerResultPrefix = "peer-result:"

func peerResultPrompt(r store.PeerResult) string {
	return fmt.Sprintf("%s%s:%d", peerResultPrefix, r.Delegation, r.Generation)
}

// advancePeerResults runs even when ownership masks the source effort from
// ActiveEffort. The stage reference is durable, so a restart can finish a
// successful merge or replay a lost stage without creating a second result.
func (e *Engine) advancePeerResults(ctx context.Context) (bool, error) {
	rows, err := e.deps.Store.PendingPeerResults(ctx, 24)
	if err != nil {
		return false, err
	}
	var changed bool
	var errs []error
	if len(rows) > 0 {
		canStart, err := e.mayStartPeerWork(ctx)
		if err != nil {
			return false, err
		}
		for _, r := range rows {
			did, err := e.advancePeerResult(ctx, r, canStart)
			changed = changed || did
			errs = append(errs, err)
		}
	}
	home, err := e.takeEffortsHome(ctx)
	return changed || home, errors.Join(append(errs, err)...)
}

func (e *Engine) mayStartPeerWork(ctx context.Context) (bool, error) {
	hold, err := e.deps.Store.ServiceHold(ctx)
	return err == nil && !hold.Active && !e.DiskLow(ctx), err
}

// takeEffortsHome ends the moves whose result is merged here.
func (e *Engine) takeEffortsHome(ctx context.Context) (bool, error) {
	returning, err := e.deps.Store.ReturningEfforts(ctx)
	if err != nil || len(returning) == 0 {
		return false, err
	}
	if ok, err := e.mayStartPeerWork(ctx); err != nil || !ok {
		return false, err
	}
	var errs []error
	for _, d := range returning {
		errs = append(errs, e.takeHome(ctx, d))
	}
	return true, errors.Join(errs...)
}

// takeHome makes an effort that another node has built this node's own again and starts it, so that it gets
// its final check and its release here (M14).
func (e *Engine) takeHome(ctx context.Context, d store.Delegation) error {
	proj, err := e.deps.Store.GetProject(ctx, d.Project)
	if err != nil {
		return err
	}
	if err := e.deps.Store.TakeHome(ctx, d); err != nil {
		return err
	}
	if _, _, err := e.ensureIntegration(ctx, proj, d.Effort); err != nil {
		return err
	}
	return e.runs.Start(ctx, SystemActor, d.Project)
}

func (e *Engine) advancePeerResult(ctx context.Context, r store.PeerResult, canStart bool) (bool, error) {
	s := e.deps.Store
	ref := peerResultPrompt(r)
	stage, err := s.LatestPeerResultStage(ctx, r.Effort, ref)
	if err == nil {
		if stage.State != model.StageDone {
			return false, nil
		}
		if stage.Outcome == OutcomePass {
			var merged mergeReport
			if json.Unmarshal(stage.Parsed, &merged) != nil || merged.Kind != "merged" || merged.Report == nil ||
				!reportOK(*merged.Report) || !store.ValidPeerCommit(merged.Commit) {
				return true, s.BlockPeerResult(ctx, r.Delegation, store.PeerResultEvidence, e.deps.Clock())
			}
			p, err := s.GetProject(ctx, r.Project)
			if err != nil {
				return false, err
			}
			ef, err := s.GetEffort(ctx, r.Effort)
			if err != nil {
				return false, err
			}
			head, err := e.deps.Git.HeadOfBranch(ctx, p.RepoPath, gitsvc.IntegrationBranch(effortName(ef.ID), ef.IntegrationBranch))
			if err != nil {
				return false, err
			}
			if err := e.deps.Git.PeerResultIntegrated(ctx, p.RepoPath, merged.Commit, head); err != nil {
				return true, s.BlockPeerResult(ctx, r.Delegation, store.PeerResultConflict, e.deps.Clock())
			}
			return true, s.CompletePeerResult(ctx, r.Delegation, merged.Commit, e.deps.Clock())
		}
		if stage.Outcome == OutcomeDiscarded {
			if err := e.undoLostMerge(ctx, stage.ID); err != nil {
				return false, err
			}
		}
		if stage.Outcome != OutcomeInfraLost {
			var report mergeReport
			_ = json.Unmarshal(stage.Parsed, &report)
			reason := store.PeerResultVerify
			switch report.Kind {
			case "conflict":
				reason = store.PeerResultConflict
			case store.PeerResultEvidence:
				reason = store.PeerResultEvidence
			case store.PeerResultPolicy:
				reason = store.PeerResultPolicy
			}
			if stage.Outcome == OutcomeDiscarded {
				reason = store.PeerResultPolicy
			}
			return true, s.BlockPeerResult(ctx, r.Delegation, reason, e.deps.Clock())
		}
		// Reconcile normally undoes a lost merge on startup. Also cover
		// a lane job that vanished while this process was running.
		if err := e.undoLostMerge(ctx, stage.ID); err != nil {
			return false, err
		}
		lost, err := s.LostPeerResultStages(ctx, r.Effort, ref)
		if err != nil {
			return false, err
		}
		if lost >= 3 {
			return true, s.BlockPeerResult(ctx, r.Delegation, store.PeerResultVerify, e.deps.Clock())
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if !canStart {
		return false, nil
	}
	allowed, err := s.PeerResultAuthorized(ctx, r.PeerResultBinding)
	if err != nil {
		return false, err
	}
	hash, err := s.ApprovedQueueHash(ctx, r.Effort)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if !allowed || hash != r.QueueHash {
		return true, s.BlockPeerResult(ctx, r.Delegation, store.PeerResultPolicy, e.deps.Clock())
	}
	_, _, err = e.Submit(ctx, MergeLane, store.StageSpec{
		Effort: r.Effort, Role: "merge", Backend: "merge", QueueHash: r.QueueHash, PromptRef: ref,
	}, StagePayload{Project: r.Project, Effort: r.Effort, QueueHash: r.QueueHash})
	return err == nil, err
}

func (x mergeExecutor) executePeerResult(ctx context.Context, st model.Stage, p StagePayload) (out StageResult, resultErr error) {
	e, s := x.e, x.e.deps.Store
	id, _, ok := strings.Cut(strings.TrimPrefix(st.PromptRef, peerResultPrefix), ":")
	if !ok || !store.ValidPeerResultID(id) || st.Attempt != 0 {
		return StageResult{}, store.ErrConflict
	}
	r, err := s.GetPeerResult(ctx, id)
	if err != nil {
		return StageResult{}, err
	}
	if peerResultPrompt(r) != st.PromptRef || r.State != store.PeerResultReceived ||
		r.Effort != p.Effort || r.Project != p.Project || r.QueueHash != st.QueueHash {
		return StageResult{}, store.ErrConflict
	}
	block := func(code string) (StageResult, error) {
		return mergeResult(OutcomeRepair, code, mergeReport{Kind: code})
	}
	allowed, err := s.PeerResultAuthorized(ctx, r.PeerResultBinding)
	if err != nil {
		return StageResult{}, err
	}
	if !allowed {
		return block(store.PeerResultPolicy)
	}
	proj, err := s.GetProject(ctx, r.Project)
	if err != nil {
		return StageResult{}, err
	}
	ef, err := s.GetEffort(ctx, r.Effort)
	if err != nil {
		return StageResult{}, err
	}
	ids, err := s.PeerResultAssignedTasks(ctx, r.Delegation)
	if err != nil || len(ids) == 0 {
		return block(store.PeerResultEvidence)
	}
	permitted := map[string]bool{}
	toolchains := proj.Toolchains
	var dotnet bool
	for _, id := range ids {
		t, err := s.GetTask(ctx, id)
		if err != nil {
			return StageResult{}, err
		}
		if _, required := e.unconfinedProfile(proj.Slug, ef.ID, t.Key); required {
			return block(store.PeerResultPolicy)
		}
		for _, f := range t.FilesTouched {
			permitted[f] = true
		}
		toolchains = model.MergeToolchains(toolchains, model.TaskToolchains(t.TaskDef))
		dotnet = dotnet || model.HasToolchain(t.TaskDef, model.ToolchainDotnet)
	}
	paths, err := e.deps.Git.PeerResultPaths(ctx, proj.RepoPath, r.Delegation, r.BaseCommit, r.Commit)
	if err != nil {
		return block(store.PeerResultEvidence)
	}
	for _, f := range paths {
		if !permitted[f] {
			return block(store.PeerResultPolicy)
		}
	}
	set, err := s.EffectiveSettings(ctx, r.Project)
	if err != nil {
		return StageResult{}, err
	}
	branch, wt, err := e.ensurePeerResultIntegration(ctx, proj, ef, r)
	if err != nil {
		return StageResult{}, err
	}
	g := e.deps.Git
	before, err := g.Head(ctx, wt)
	if err != nil {
		return StageResult{}, err
	}
	if err := e.recordPreMerge(st.ID, preMerge{Project: p.Project, Effort: p.Effort, Commit: before.Commit, Branch: branch}); err != nil {
		return StageResult{}, err
	}
	e.startJoin(proj.RepoPath, branch, before.Commit)
	defer e.endJoin(proj.RepoPath, branch)
	merged, err := g.MergePeerResult(ctx, proj.RepoPath, wt, branch, r.Delegation, r.Commit)
	if errors.Is(err, gitsvc.ErrConflict) {
		return block("conflict")
	}
	if err != nil {
		return StageResult{}, err
	}
	keep := false
	defer func() {
		// If the stage is interrupted after this reset, the ordinary
		// journal recovery repeats it when it reconciles the stage.
		if !keep {
			if err := g.ResetIntegration(context.WithoutCancel(ctx), proj.RepoPath, wt, branch, before.Commit); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("restore integration after peer verification: %w", err))
			}
		}
	}()
	ctx, cancel := withTimeout(ctx, set.VerifyTimeout)
	defer cancel()
	admin, err := g.AdminGitDir(ctx, proj.RepoPath, wt)
	if err != nil {
		return StageResult{}, err
	}
	rep := verify.VerifyReport{Checks: []verify.Check{}, Warnings: []string{}, NewFailures: []string{}, BaselineFailures: []string{}}
	_, err = e.feedback(ctx, &chain{proj: proj, eff: ef}, &rep, wt, admin,
		filepath.Join(e.StageDir(st.ID), "home"), st.ID, set, paths, toolchains, dotnet)
	if err != nil {
		return StageResult{}, err
	}
	if !reportOK(rep) {
		return mergeResult(OutcomeRepair, "post-merge verification rejected the peer result", mergeReport{Kind: "verify", Report: &rep})
	}
	if stale, err := e.stale(ctx, p); err != nil {
		return StageResult{}, err
	} else if stale {
		return StageResult{Outcome: OutcomeDiscarded}, nil
	}
	allowed, err = s.PeerResultAuthorized(ctx, r.PeerResultBinding)
	if err != nil {
		return StageResult{}, err
	}
	if !allowed {
		return block(store.PeerResultPolicy)
	}
	result, err := mergeResult(OutcomePass, "verified peer result "+merged, mergeReport{Kind: "merged", Commit: merged, Report: &rep})
	keep = err == nil
	return result, err
}

func (e *Engine) ensurePeerResultIntegration(ctx context.Context, proj store.Project, ef model.Effort, r store.PeerResult) (string, string, error) {
	g := e.deps.Git
	name := effortName(ef.ID)
	override := ef.IntegrationBranch
	if override == gitsvc.IntegrationBranch(name, "") {
		override = ""
	}
	base := ef.BaseCommit
	if base == "" {
		base = r.BaseCommit
	}
	branch, err := g.EnsureIntegrationBranch(ctx, proj.RepoPath, name, base, override)
	if err != nil {
		return "", "", err
	}
	wt, err := g.AddIntegrationWorktree(ctx, proj.RepoPath, proj.Slug, name, branch)
	return branch, wt.Path, err
}
