package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// The baseline of a build is what its checks said before any work began (V5). A failure in it is not blamed on
// the work.

func (e *Engine) loadBaseline(ctx context.Context, effort int64) (verify.Baseline, error) {
	_, js, err := e.deps.Store.LatestBaseline(ctx, effort)
	if errors.Is(err, store.ErrNotFound) {
		return verify.Baseline{}, nil
	}
	if err != nil {
		return verify.Baseline{}, err
	}
	var b verify.Baseline
	return b, json.Unmarshal([]byte(js), &b)
}

func (e *Engine) saveBaseline(ctx context.Context, effort int64, b verify.Baseline) error {
	js, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return e.deps.Store.SaveBaseline(ctx, effort, b.Commit, string(js))
}

// ensureBaseline records the baseline on the integration worktree if the effort has none. It runs before the first
// work stage touches anything, so it is the base commit as the user left it.
func (e *Engine) ensureBaseline(ctx context.Context, proj store.Project, effort int64, intWT string) error {
	if _, _, err := e.deps.Store.LatestBaseline(ctx, effort); err == nil {
		return nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	head, err := e.deps.Git.Head(ctx, intWT)
	if err != nil {
		return err
	}
	cmds, err := e.feedbackCommands(proj, effort, intWT)
	if err != nil {
		return err
	}
	base := verify.Baseline{Commit: head.Commit, Failures: []verify.Failure{}}
	cmds = append(cmds, webChecks(intWT)...)
	if len(cmds) > 0 || len(proj.RequiredFeedbackEnv) > 0 {
		if base, err = e.recordBefore(ctx, proj, effort, gitsvc.Worktree{Path: intWT, Commit: head.Commit}, cmds, proj.Toolchains); err != nil {
			return err
		}
	}
	return e.saveBaseline(ctx, effort, base)
}

// baselineFor is the effort's baseline for these checks. A check the owner added or changed while the build runs is
// not in it yet: it runs once on the commit of the baseline, and what fails there is added.
func (e *Engine) baselineFor(ctx context.Context, c *chain, cmds []verify.Argv, toolchains []string) (verify.Baseline, error) {
	base, err := e.loadBaseline(ctx, c.eff.ID)
	if err != nil || base.Commit == "" || len(base.Unknown(cmds)) == 0 {
		return base, err
	}
	e.baselineMu.Lock()
	defer e.baselineMu.Unlock()
	if base, err = e.loadBaseline(ctx, c.eff.ID); err != nil { // another task may have added it meanwhile
		return base, err
	}
	unknown := base.Unknown(cmds)
	if len(unknown) == 0 {
		return base, nil
	}
	name := "baseline-" + effortName(c.eff.ID)
	wt, err := e.deps.Git.ReadingCopy(ctx, c.proj.RepoPath, c.proj.Slug, name, base.Commit)
	if err != nil {
		return base, err
	}
	defer e.dropReadingCopy(ctx, c.proj, name)
	added, err := e.recordBefore(ctx, c.proj, c.eff.ID, wt, unknown, toolchains)
	if err != nil {
		return base, err
	}
	base.Join(added)
	return base, e.saveBaseline(ctx, c.eff.ID, base)
}

// recordBefore runs checks on a tree that holds the code as it was before the work.
func (e *Engine) recordBefore(ctx context.Context, proj store.Project, effort int64, tree gitsvc.Worktree, cmds []verify.Argv, toolchains []string) (verify.Baseline, error) {
	none := verify.BaselineFrom(tree.Commit, nil)
	set, err := e.deps.Store.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return none, err
	}
	admin, err := e.deps.Git.AdminGitDir(ctx, proj.RepoPath, tree.Path)
	if err != nil {
		return none, err
	}
	home := filepath.Join(e.deps.DataDir, "baselines", strconv.FormatInt(effort, 10))
	wt, writable, err := verifyWorktree(proj, tree.Path, home, false)
	if err != nil {
		return none, err
	}
	spec, _, err := e.checkSpec(ctx, proj, wt, admin, home, toolchains)
	if err != nil {
		return none, err
	}
	if err = e.dockerSpec(ctx, proj, sandbox.ContainerName(proj.Slug, effort, 0, "baseline"), &spec); err != nil {
		return none, err
	}
	if spec.Docker != nil {
		defer e.deps.Containers.Release()
	}
	spec.ReadOnlyWorktree = !writable
	cfg := verify.FeedbackConfig{Spec: spec, Timeout: set.VerifyTimeout, WritableWorktree: writable, Room: e.room.place(proj.Slug, "The code before the work")}
	if err := e.checkFeedbackInputs(ctx, cfg, proj); err != nil {
		return none, err
	}
	if len(cmds) == 0 {
		return none, nil
	}
	bctx, cancel := withTimeout(ctx, set.VerifyTimeout)
	defer cancel()
	before, err := verify.RecordBaseline(bctx, cfg, cmds, tree.Commit)
	if err != nil {
		return none, fmt.Errorf("record baseline: %w", err)
	}
	return before, nil
}
