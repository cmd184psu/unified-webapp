package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Checks are the heavy part of a build, so they go to another node that has room (M34). A check that passes there
// counts. One that fails there runs again at home, and that result counts: the other node may be a machine of
// another kind, and its faults are not the task's.

// AwayCheck is what another node is asked to check.
type AwayCheck struct {
	Project    string        `json:"project"`
	Commit     string        `json:"commit"` // holds the work; no branch has it
	Commands   []verify.Argv `json:"commands"`
	Toolchains []string      `json:"toolchains,omitempty"`
	Name       string        `json:"name"`          // what is checked, for the pages
	For        string        `json:"for,omitempty"` // the node that asks, by its own name
}

// ErrNoOtherNode says that there is no node to send checks to.
var ErrNoOtherNode = errors.New("there is no other node")

// awayAsk is how often a waiting check asks the other nodes again.
const awayAsk = 2 * time.Second

// runChecks runs the commands on the work in tree, away as far as possible, and gives the results in their order.
func (e *Engine) runChecks(ctx context.Context, c *chain, cfg verify.FeedbackConfig, tree string, cmds []verify.Argv, base verify.Baseline, toolchains []string) ([]verify.CommandResult, error) {
	results := make([]verify.CommandResult, len(cmds))
	if e.mayCheckAway(c, cfg) {
		e.checkAway(ctx, c, tree, AwayCheck{Project: c.proj.Slug, Name: checkName(c.task), Commands: cmds, Toolchains: toolchains}, base, results)
	}
	for _, r := range results {
		if r.Argv != nil && cfg.Log != nil {
			fmt.Fprintln(cfg.Log, verify.DescribeResult(r)+"\n")
		}
	}
	places := leftToCheck(results, cfg.WritableWorktree)
	if len(places) == 0 {
		return results, nil
	}
	left := make([]verify.Argv, len(places))
	for i, place := range places {
		left[i] = cmds[place]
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

// leftToCheck are the places of the results that are still missing. In a copy that the commands write to, the first
// command makes what the others need, so it runs again before them.
func leftToCheck(results []verify.CommandResult, inCopy bool) []int {
	var places []int
	for i, r := range results {
		if r.Argv == nil {
			places = append(places, i)
		}
	}
	if inCopy && len(places) > 0 && places[0] != 0 {
		places = append([]int{0}, places...)
	}
	return places
}

// mayCheckAway leaves at home what another node cannot judge: tests that have to fail first, and checks that need
// more of this machine than the project's files. A project's local files are only here, and tests may skip without
// them. So its work is checked away at most before it is merged; the merge is always checked here.
func (e *Engine) mayCheckAway(c *chain, cfg verify.FeedbackConfig) bool {
	if e.deps.CheckAway == nil || c.writesTestsFirst() || cfg.Spec.Docker != nil || c.proj.Unsandboxed {
		return false
	}
	return !c.merging || len(c.proj.LocalFiles) == 0
}

// checkAway fills in the results of the commands that passed on another node. The others stay empty. While the other
// nodes are full it waits for whichever has room first, one of them or this one.
func (e *Engine) checkAway(ctx context.Context, c *chain, tree string, order AwayCheck, base verify.Baseline, results []verify.CommandResult) {
	commit, err := e.deps.Git.CommitAside(ctx, c.proj.RepoPath, tree)
	if err != nil {
		log.Printf("agentflow: checks of %s stay here: %v", c.proj.Slug, err)
		return
	}
	defer e.deps.Git.DropAside(context.WithoutCancel(ctx), c.proj.RepoPath, commit)
	order.Commit = commit
	got, err := e.deps.CheckAway(ctx, order)
	for err != nil && !errors.Is(err, ErrNoOtherNode) && !e.room.free(ctx) && pauseFor(ctx, awayAsk) == nil {
		got, err = e.deps.CheckAway(ctx, order)
	}
	if err != nil {
		if !errors.Is(err, ErrNoOtherNode) && ctx.Err() == nil {
			log.Printf("agentflow: checks of %s run here: %v", c.proj.Slug, err)
		}
		return
	}
	for i := range min(len(got), len(results)) {
		if got[i].Argv != nil && base.Accepts(got[i]) {
			results[i] = got[i]
		}
	}
}

// CheckForAnother runs the checks another node asked for, on this node's copy of the project. A command this node
// cannot run gets an empty result.
func (e *Engine) CheckForAnother(ctx context.Context, order AwayCheck) ([]verify.CommandResult, error) {
	proj, err := e.deps.Store.GetProject(ctx, order.Project)
	if err != nil {
		return nil, err
	}
	results := make([]verify.CommandResult, len(order.Commands))
	var cmds []verify.Argv
	var places []int
	for i, cmd := range order.Commands {
		if canRunHere(cmd) {
			cmds, places = append(cmds, cmd), append(places, i)
		}
	}
	if len(cmds) == 0 {
		return results, nil
	}
	got, err := e.checkCommit(ctx, proj, order, cmds)
	if err != nil {
		return nil, err
	}
	for i, r := range got {
		results[places[i]] = r
	}
	return results, nil
}

// canRunHere says whether every file that the command names by its whole path is on this machine.
func canRunHere(cmd verify.Argv) bool {
	for _, word := range cmd {
		if !filepath.IsAbs(word) || strings.ContainsAny(word, " \n") {
			continue
		}
		if _, err := os.Stat(word); err != nil {
			return false
		}
	}
	return len(cmd) > 0
}

// checkCommit runs commands on a copy of the project at a commit.
func (e *Engine) checkCommit(ctx context.Context, proj store.Project, order AwayCheck, cmds []verify.Argv) ([]verify.CommandResult, error) {
	set, err := e.deps.Store.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return nil, err
	}
	name := "check-" + order.Commit
	tree, err := e.deps.Git.ReadingCopy(ctx, proj.RepoPath, proj.Slug, name, order.Commit)
	if err != nil {
		return nil, err
	}
	defer e.dropReadingCopy(context.WithoutCancel(ctx), proj, name)
	admin, err := e.deps.Git.AdminGitDir(ctx, proj.RepoPath, tree.Path)
	if err != nil {
		return nil, err
	}
	home := filepath.Join(e.deps.DataDir, "checks", order.Commit)
	defer removeCleanPath(home, nil)
	wt, writable, err := verifyWorktree(proj, tree.Path, home, false)
	if err != nil {
		return nil, err
	}
	spec, fault, err := e.checkSpec(ctx, proj, wt, admin, home, order.Toolchains)
	if err != nil {
		return nil, err
	}
	if fault != "" {
		return nil, errors.New(fault)
	}
	place := e.room.place(proj.Slug, order.Name)
	place.what.For = cmp.Or(order.For, "another node")
	return verify.RunFeedback(ctx, verify.FeedbackConfig{Spec: spec, Timeout: set.VerifyTimeout, WritableWorktree: writable, Room: place}, cmds)
}
