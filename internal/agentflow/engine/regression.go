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
	run := func(wt, side string, red bool) error {
		admin, err := e.deps.Git.AdminGitDir(ctx, c.proj.RepoPath, wt)
		if err != nil {
			return err
		}
		home := filepath.Join(e.StageDir(stage), "regression-"+side)
		wt, writable, err := verifyWorktree(c.proj, wt, home, false)
		if err != nil {
			return err
		}
		spec, _, err := e.checkSpec(ctx, c.proj, wt, admin, home, toolchains)
		if err != nil {
			return err
		}
		name := strconv.FormatInt(stage, 10) + "-regression-" + side
		if err := e.dockerSpec(ctx, c.proj, sandbox.ContainerName(c.proj.Slug, c.eff.ID, c.task.ID, name), &spec); err != nil {
			return err
		}
		if spec.Docker != nil {
			defer e.deps.Containers.Release()
		}
		cfg := verify.FeedbackConfig{Spec: spec, Timeout: set.VerifyTimeout, WritableWorktree: writable, Room: e.room.place(c.proj.Slug, checkName(c.task))}
		feedback := e.regressionFeedback
		if feedback == nil {
			feedback = verify.RunFeedback
		}
		results, err := feedback(ctx, cfg, []verify.Argv{verify.GoRegressionArgs(proof)})
		if err != nil {
			return err
		}
		if len(results) != 1 {
			return fmt.Errorf("expected one regression test result, got %d", len(results))
		}
		return verify.CheckGoRegression(results[0], proof, red)
	}
	if err := run(c.att.Worktree, "head", false); err != nil {
		return nil, fmt.Errorf("green/head proof unavailable: %w", err)
	}
	if unchanged {
		return []string{proof.Test + " passed on the unchanged tree (red/base inapplicable)"}, nil
	}
	worktree, err := e.deps.Git.AddReviewWorktree(ctx, c.proj.RepoPath, c.proj.Slug, "regression-"+strconv.FormatInt(stage, 10), base)
	if err != nil {
		return nil, fmt.Errorf("red/base worktree: %w", err)
	}
	redErr := writeRegressionSource(worktree.Path, proof.File, test)
	if redErr == nil {
		redErr = run(worktree.Path, "base", true)
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := e.deps.Git.RemoveReviewWorktree(cleanupCtx, c.proj.RepoPath, worktree.Path); err != nil {
		redErr = errors.Join(redErr, fmt.Errorf("remove regression worktree: %w", err))
	}
	if redErr != nil {
		return nil, fmt.Errorf("red/base proof unavailable: %w", redErr)
	}
	baseDetail := proof.Test + " failed on " + worktree.Commit
	if proof.Failure != "" {
		baseDetail += ": " + proof.Failure
	}
	return []string{proof.Test + " passed on head", baseDetail}, nil
}

func regressionSource(worktree string, proof model.RegressionProof) ([]byte, error) {
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	fi, err := root.Lstat(proof.File)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular test file", proof.File)
	}
	src, err := root.Open(proof.File)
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
		return nil, fmt.Errorf("%s exceeds the regression source size limit", proof.File)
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

// writeRegressionSource changes only the selected regular file in a private
// base checkout. Refuse links so it cannot replace another base file.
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
