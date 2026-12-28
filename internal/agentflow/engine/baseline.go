package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"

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

// uselessChecks are the project's commands that cannot judge the work of an effort.
func (e *Engine) uselessChecks(ctx context.Context, effort int64) []string {
	base, err := e.loadBaseline(ctx, effort)
	if err != nil {
		return nil
	}
	return base.FailedVaguely()
}

// ensureBaseline sees to it that the baseline is there before code is written. tree is where the project's checks are
// looked up.
func (e *Engine) ensureBaseline(ctx context.Context, proj store.Project, effort int64, tree string) error {
	base, err := e.loadBaseline(ctx, effort)
	if err != nil {
		return err
	}
	cmds, err := e.feedbackCommands(proj, effort, tree)
	if err != nil {
		return err
	}
	if base.Commit == "" {
		cmds = append(cmds, webChecks(tree)...)
	} else { // the merge of a note left out the tests
		cmds = verify.ForToolchains(cmds, proj.Toolchains)
	}
	_, err = e.baselineWith(ctx, proj, effort, cmds, proj.Toolchains)
	return err
}

// baselineWith is the effort's baseline with these checks in it. A check that is not in it yet runs once, on a copy of
// the commit the baseline is about, so work that is merged meanwhile does not get in. That is every check at first, and
// later one the owner added or changed while the build runs.
func (e *Engine) baselineWith(ctx context.Context, proj store.Project, effort int64, cmds []verify.Argv, toolchains []string) (verify.Baseline, error) {
	base, err := e.loadBaseline(ctx, effort)
	if err != nil || base.Commit != "" && len(base.Unknown(cmds)) == 0 {
		return base, err
	}
	turn := e.baselineTurn(effort)
	turn.Lock()
	defer turn.Unlock()
	if base, err = e.loadBaseline(ctx, effort); err != nil { // another task may have added it meanwhile
		return base, err
	}
	first := base.Commit == ""
	if first {
		ef, err := e.deps.Store.GetEffort(ctx, effort)
		if err != nil || ef.BaseCommit == "" {
			return base, err
		}
		base = verify.Baseline{Commit: ef.BaseCommit, Failures: []verify.Failure{}}
	}
	unknown := base.Unknown(cmds)
	if len(unknown) > 0 || first && len(proj.RequiredFeedbackEnv) > 0 {
		if err := e.stillMissing(ctx, proj, effort, base.Commit, toolchains); err != nil {
			return base, err
		}
		added, err := e.measureBefore(ctx, proj, effort, base.Commit, unknown, toolchains)
		if missing := noCommand(err); missing != nil {
			e.noteMissing(proj, effort, missing, unknown)
		}
		if err != nil {
			return base, err
		}
		base.Join(added)
	} else if !first {
		return base, nil
	}
	return base, e.saveBaseline(ctx, effort, base)
}

// measureBefore runs checks on a copy of a commit.
func (e *Engine) measureBefore(ctx context.Context, proj store.Project, effort int64, commit string, cmds []verify.Argv, toolchains []string) (verify.Baseline, error) {
	name := "baseline-" + effortName(effort)
	wt, err := e.deps.Git.ReadingCopy(ctx, proj.RepoPath, proj.Slug, name, commit)
	if err != nil {
		return verify.Baseline{}, err
	}
	defer e.dropReadingCopy(ctx, proj, name)
	return e.recordBefore(ctx, proj, effort, wt, cmds, toolchains)
}

// baselineTurn is the lock of one effort's baseline: one measurement at a time, and other efforts do not wait for it.
func (e *Engine) baselineTurn(effort int64) *sync.Mutex {
	e.baselineMu.Lock()
	defer e.baselineMu.Unlock()
	if e.baselineTurns == nil {
		e.baselineTurns = map[int64]*sync.Mutex{}
	}
	if e.baselineTurns[effort] == nil {
		e.baselineTurns[effort] = &sync.Mutex{}
	}
	return e.baselineTurns[effort]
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
	e.startWithBuildCache(ctx, proj.Slug, home)
	defer dropBuildCache(home)
	before, err := verify.RecordBaseline(bctx, cfg, cmds, tree.Commit)
	if err != nil {
		return none, fmt.Errorf("record baseline: %w", err)
	}
	if !isDir(e.buildCache(proj.Slug)) { // the first build of a project shares this with its checks
		e.keepBuildCache(ctx, proj, home, true)
	}
	return before, nil
}
