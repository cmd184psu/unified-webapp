package engine

import (
	"context"
	"log"

	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Checks are the heavy part of a build, so they go to another node that has room (M34). A check that passes there
// counts. One that fails there runs again at home, and that result counts: the other node may be a machine of
// another kind, and its faults are not the task's.

// AwayCheck is what another node is asked to check.
type AwayCheck struct {
	Project    string
	Commit     string // holds the work; no branch has it
	Commands   []verify.Argv
	Toolchains []string
}

// runChecks runs the commands on the work in tree, away as far as possible, and gives the results in their order.
func (e *Engine) runChecks(ctx context.Context, c *chain, cfg verify.FeedbackConfig, tree string, cmds []verify.Argv, base verify.Baseline, toolchains []string) ([]verify.CommandResult, error) {
	results := make([]verify.CommandResult, len(cmds))
	if e.mayCheckAway(c, cfg) {
		e.checkAway(ctx, c, tree, AwayCheck{Project: c.proj.Slug, Commands: cmds, Toolchains: toolchains}, base, results)
	}
	var left []verify.Argv
	var places []int
	for i, r := range results {
		if r.Argv == nil {
			left, places = append(left, cmds[i]), append(places, i)
		}
	}
	if len(left) == 0 {
		return results, nil
	}
	here, err := verify.RunFeedback(ctx, cfg, left)
	if err != nil {
		return nil, err
	}
	for i, r := range here {
		results[places[i]] = r
	}
	return results, nil
}

// mayCheckAway leaves at home what another node cannot judge: tests that have to fail first, and checks that need
// more of this machine than the project's files.
func (e *Engine) mayCheckAway(c *chain, cfg verify.FeedbackConfig) bool {
	return e.deps.CheckAway != nil && !c.writesTestsFirst() && cfg.Spec.Docker == nil && !c.proj.Unsandboxed && len(c.proj.LocalFiles) == 0
}

// checkAway fills in the results of the commands that passed on another node. The others stay empty.
func (e *Engine) checkAway(ctx context.Context, c *chain, tree string, order AwayCheck, base verify.Baseline, results []verify.CommandResult) {
	commit, err := e.deps.Git.CommitAside(ctx, c.proj.RepoPath, tree)
	if err != nil {
		log.Printf("agentflow: checks of %s stay here: %v", c.proj.Slug, err)
		return
	}
	defer e.deps.Git.DropAside(context.WithoutCancel(ctx), c.proj.RepoPath, commit)
	order.Commit = commit
	got, err := e.deps.CheckAway(ctx, order)
	if err != nil {
		log.Printf("agentflow: checks of %s run here: %v", c.proj.Slug, err)
		return
	}
	for i := range min(len(got), len(results)) {
		if got[i].Argv != nil && base.Accepts(got[i]) {
			results[i] = got[i]
		}
	}
}
