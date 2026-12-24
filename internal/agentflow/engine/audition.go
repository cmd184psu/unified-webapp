package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// This file is how an audition reaches a model: the case's files in a repository of their own, and one
// call that any kind of backend accepts, a seat included.

// evalCall runs the reviewer role on a model over a scratch repository holding files and returns its
// final message.
func (e *Engine) evalCall(ctx context.Context, b store.Backend, mdl string, files []evalFile, prompt string) (string, error) {
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, set.ReviewTimeout)
	defer cancel()
	for {
		req, err := e.auditionRequest(cctx, b, mdl, files, prompt)
		if err != nil {
			return "", err
		}
		final, err := e.auditionCall(cctx, req, set.StallMinutes)
		if !seatTaken(err) {
			return final, err
		}
		if err := waitBeforeRetry(cctx, jobRetryEvery); err != nil {
			return "", fmt.Errorf("the seat stayed busy: %w", err)
		}
	}
}

// auditionRequest puts the case into an empty folder and makes the call for it.
func (e *Engine) auditionRequest(ctx context.Context, b store.Backend, mdl string, files []evalFile, prompt string) (runner.Request, error) {
	dir := filepath.Join(e.deps.DataDir, "evals", b.Name, strings.NewReplacer("/", "_", ":", "_").Replace(mdl))
	_, _ = removeCleanPath(dir, nil)
	if err := ctx.Err(); err != nil {
		return runner.Request{}, err
	}
	work := filepath.Join(dir, "work")
	if err := caseRepository(ctx, work, files); err != nil {
		return runner.Request{}, err
	}
	promptPath := filepath.Join(dir, "prompt.md")
	if err := os.WriteFile(promptPath, []byte(prompt), 0o600); err != nil {
		return runner.Request{}, err
	}
	be := runner.Backend{Name: b.Name, Host: b.Host, APIType: b.APIType, CLIPath: b.CLIPath}
	if e.deps.FreezeConfig != nil {
		fb := FrozenBackend{Backend: be}
		for _, m := range b.Models {
			fb.Models = append(fb.Models, m.Model)
		}
		if _, err := e.deps.FreezeConfig(fb, dir); err != nil {
			return runner.Request{}, fmt.Errorf("freeze runner config: %w", err)
		}
	}
	return runner.Request{Role: "reviewer", Backend: be, Model: mdl, Workdir: work, StageDir: dir, PromptPath: promptPath, Message: promptMessage}, nil
}

// caseRepository writes the case's files into a new repository and commits them.
func caseRepository(ctx context.Context, work string, files []evalFile) error {
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(work, f.Path), []byte(f.Content), 0o600); err != nil {
			return err
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=agentflow", "-c", "user.email=agentflow@localhost", "commit", "-q", "-m", "case"}} {
		if out, err := exec.CommandContext(ctx, "git", append([]string{"-C", work}, args...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// auditionCall makes one call under a stage number of its own, which a seat needs. A model that goes
// silent is cut off as a stage's would be (H30), so one hung call does not hold up the rest of the run.
func (e *Engine) auditionCall(ctx context.Context, req runner.Request, stallMinutes int) (string, error) {
	key := "audition-" + req.Backend.Name
	req.Job = runner.Job{Task: key, Stage: e.openCallNumber(key)}
	defer e.closeCallNumber(key)
	var lastSeen atomic.Int64
	lastSeen.Store(e.deps.Clock().UnixNano())
	req.OnEvent = func(runner.Event) { lastSeen.Store(e.deps.Clock().UnixNano()) }
	res, err := e.runWatched(ctx, req, stallMinutes, &lastSeen)
	if err != nil {
		return "", err
	}
	return res.Final, nil
}

// openCallNumber gives a call outside every effort a stage number no real stage has, and keeps it on
// the list of open ones until closeCallNumber, so the seat sweep leaves its session alone.
func (e *Engine) openCallNumber(key string) int64 {
	number := jobStageBase + e.deps.Clock().UnixMilli()*16 + e.jobs.serial.Add(1)%16
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	if e.jobs.stage == nil {
		e.jobs.stage = map[string]int64{}
	}
	e.jobs.stage[key] = number
	return number
}

func (e *Engine) closeCallNumber(key string) {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	delete(e.jobs.stage, key)
}

// seatTaken says the seat was busy with other work, so the call was never made.
func seatTaken(err error) bool {
	var re *runner.Error
	return errors.As(err, &re) && (re.Class == runner.ErrSeatBusy || re.Class == runner.ErrSeatInUse)
}

// waitBeforeRetry waits, or returns the context's error when that ends first.
func waitBeforeRetry(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
