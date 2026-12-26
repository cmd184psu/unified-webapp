package engine

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

const goRegressionCheck = "go_regression"

func (e *Engine) regressionCheck(ctx context.Context, c *chain, stage int64, base string, unchanged bool, set store.Settings, toolchains []string) verify.Check {
	w, ok := c.workerOut()
	if unchanged && w.Regression == nil {
		return verify.Check{Name: goRegressionCheck, Pass: true, Details: []string{"nothing was changed, so there is nothing to prove; the work reviewer judges whether the task is met"}}
	}
	if !ok || w.Regression == nil {
		return verify.Check{Name: goRegressionCheck, Details: []string{"runner-owned red/base and green/head proof requires a named Go test; worker supplied no regression selector"}}
	}
	proof := *w.Regression
	if err := proof.Validate(); err != nil {
		return verify.Check{Name: goRegressionCheck, Details: []string{err.Error()}}
	}
	if !slices.Contains(c.task.FilesTouched, proof.File) {
		return verify.Check{Name: goRegressionCheck, Details: []string{"regression file must be listed in files_touched: " + proof.File}}
	}
	details, err := e.runRegression(ctx, c, stage, base, unchanged, set, toolchains, proof)
	if err != nil {
		return verify.Check{Name: goRegressionCheck, Details: []string{err.Error()}}
	}
	return verify.Check{Name: goRegressionCheck, Pass: true, Details: details}
}

func (e *Engine) runRegression(ctx context.Context, c *chain, stage int64, base string, unchanged bool, set store.Settings, toolchains []string, proof model.RegressionProof) ([]string, error) {
	test, err := regressionSource(c.att.Worktree, proof)
	if err != nil {
		return nil, fmt.Errorf("regression source: %w", err)
	}
	run := goTestRun{stage: stage, side: "head", args: verify.GoRegressionArgs(proof), set: set, toolchains: toolchains}
	result, err := e.runGoTests(ctx, c, c.att.Worktree, run)
	if err == nil {
		err = verify.CheckGoRegression(result, proof, false)
	}
	if err != nil {
		return nil, fmt.Errorf("green/head proof unavailable: %w", err)
	}
	if unchanged {
		return []string{proof.Test + " passed on the unchanged tree (red/base inapplicable)"}, nil
	}
	run.side = "base"
	result, commit, err := e.runOnOldCode(ctx, c, base, map[string][]byte{proof.File: test}, run)
	if err == nil {
		err = verify.CheckGoRegression(result, proof, true)
	}
	if err != nil {
		return nil, fmt.Errorf("red/base proof unavailable: %w", err)
	}
	baseDetail := proof.Test + " failed on " + commit
	if proof.Failure != "" {
		baseDetail += ": " + proof.Failure
	}
	return []string{proof.Test + " passed on head", baseDetail}, nil
}

// goTestRun is one run of chosen Go tests for a check. Its side, "head" or "base", names its folder.
type goTestRun struct {
	stage      int64
	side       string
	args       verify.Argv
	set        store.Settings
	toolchains []string
}

// runGoTests runs chosen Go tests in a worktree, with the limits of the project's checks.
func (e *Engine) runGoTests(ctx context.Context, c *chain, wt string, r goTestRun) (verify.CommandResult, error) {
	var none verify.CommandResult
	admin, err := e.deps.Git.AdminGitDir(ctx, c.proj.RepoPath, wt)
	if err != nil {
		return none, err
	}
	home := filepath.Join(e.StageDir(r.stage), "regression-"+r.side)
	wt, writable, err := verifyWorktree(c.proj, wt, home, false)
	if err != nil {
		return none, err
	}
	spec, _, err := e.checkSpec(ctx, c.proj, wt, admin, home, r.toolchains)
	if err != nil {
		return none, err
	}
	name := strconv.FormatInt(r.stage, 10) + "-regression-" + r.side
	if err := e.dockerSpec(ctx, c.proj, sandbox.ContainerName(c.proj.Slug, c.eff.ID, c.task.ID, name), &spec); err != nil {
		return none, err
	}
	if spec.Docker != nil {
		defer e.deps.Containers.Release()
	}
	cfg := verify.FeedbackConfig{Spec: spec, Timeout: r.set.VerifyTimeout, WritableWorktree: writable, Room: e.room.place(c.proj.Slug, checkName(c.task))}
	feedback := e.regressionFeedback
	if feedback == nil {
		feedback = verify.RunFeedback
	}
	results, err := feedback(ctx, cfg, []verify.Argv{r.args})
	if err != nil {
		return none, err
	}
	if len(results) != 1 {
		return none, fmt.Errorf("expected one regression test result, got %d", len(results))
	}
	return results[0], nil
}

// runOnOldCode runs chosen Go tests on an older commit, with the task's test files put into it. It also returns the
// commit in full.
func (e *Engine) runOnOldCode(ctx context.Context, c *chain, commit string, tests map[string][]byte, r goTestRun) (verify.CommandResult, string, error) {
	var result verify.CommandResult
	worktree, err := e.deps.Git.AddReviewWorktree(ctx, c.proj.RepoPath, c.proj.Slug, "regression-"+strconv.FormatInt(r.stage, 10), commit)
	if err != nil {
		return result, "", fmt.Errorf("worktree of the old code: %w", err)
	}
	for file, data := range tests {
		err = errors.Join(err, writeRegressionSource(worktree.Path, file, data))
	}
	if err == nil {
		result, err = e.runGoTests(ctx, c, worktree.Path, r)
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if gone := e.deps.Git.RemoveReviewWorktree(cleanupCtx, c.proj.RepoPath, worktree.Path); gone != nil {
		err = errors.Join(err, fmt.Errorf("remove regression worktree: %w", gone))
	}
	return result, worktree.Commit, err
}

// regressionSource is the test file of a proof. It must hold the named test.
func regressionSource(worktree string, proof model.RegressionProof) ([]byte, error) {
	data, err := readTestFile(worktree, proof.File)
	if err != nil {
		return nil, err
	}
	file, err := parser.ParseFile(token.NewFileSet(), proof.File, data, 0)
	if err != nil {
		return nil, err
	}
	for _, decl := range file.Decls {
		if f, ok := decl.(*ast.FuncDecl); ok && f.Recv == nil && f.Name.Name == proof.Test {
			return data, nil
		}
	}
	return nil, fmt.Errorf("%s does not declare %s", proof.File, proof.Test)
}

// readTestFile reads a file of the task that is put into the old code. It never leaves the worktree.
func readTestFile(worktree, name string) ([]byte, error) {
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	fi, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular test file", name)
	}
	src, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	const maxTestBytes = 2 << 20
	data, err := io.ReadAll(io.LimitReader(src, maxTestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxTestBytes {
		return nil, fmt.Errorf("%s exceeds the regression source size limit", name)
	}
	return data, nil
}

func writeRegressionSource(worktree, file string, data []byte) error {
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return err
	}
	defer root.Close()
	for dir := filepath.Dir(file); dir != "."; dir = filepath.Dir(dir) {
		fi, err := root.Lstat(dir)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a directory in the base checkout", dir)
		}
	}
	if fi, err := root.Lstat(file); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file in the base checkout", file)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return root.WriteFile(file, data, 0o600)
}
