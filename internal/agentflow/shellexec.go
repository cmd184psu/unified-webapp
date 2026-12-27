package agentflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/openaiapi"
	"cmd184psu/unified-webapp/internal/agentflow/runner/opencode"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

// shellWaitDelay is how long a command's output pipes may stay open after the command itself has
// exited (a background child inherited them). The command's output so far is returned with
// exec.ErrWaitDelay, which the native runner passes on to the model; no running command is cut short.
var shellWaitDelay = 5 * time.Second

// shellCommandKind is the kind a direct-API stage's shell command is tracked under.
const shellCommandKind = "shell"

// trackShellCommand starts watching one shell command for memory use. The engine cancels it with the
// MemoryStopped cause, which shellExec returns to the worker.
func trackShellCommand(eng *engine.Engine, cancel context.CancelCauseFunc, req runner.Request, command string, pid int) {
	if eng == nil {
		return
	}
	eng.TrackCommand(engine.TrackedCommand{
		PID:     pid,
		Kind:    shellCommandKind,
		Project: req.Job.Project,
		Task:    req.Job.Task,
		Role:    req.Role,
		Command: command,
		Started: time.Now(),
		Cancel:  cancel,
	})
}

// shellExec runs the shell commands of a direct-API stage in the same sandbox
// opencode stages run in: the worktree is read-write only for the roles that
// edit it, the git directories are read-only, the stage home is HOME, and no
// API key is in the environment (the runner keeps it).
func shellExec(eng *engine.Engine, gd opencode.GitDirs, df opencode.DockerFor) openaiapi.ExecFunc {
	return func(ctx context.Context, req runner.Request, command string) (string, int, error) {
		repo, wt, err := gd(req)
		if err != nil {
			return "", 0, err
		}
		home := opencode.HomeDir(req.StageDir)
		if err := os.MkdirAll(home, 0o755); err != nil {
			return "", 0, err
		}
		spec := sandbox.Spec{
			Worktree:         req.Workdir,
			ReadOnlyWorktree: !runner.WritesWorktree(req.Role),
			RepoGitDir:       repo,
			WorktreeGitDir:   wt,
			StageHome:        home,
			Net:              true,
			HideDirs:         req.Barred,
			ReadDirs:         req.Read,
			Argv:             []string{"/bin/sh", "-c", command},
		}
		if df != nil {
			d, err := df(req)
			if err != nil {
				return "", 0, err
			}
			spec.Docker = d
		}
		runCtx, cancel := context.WithCancelCause(ctx)
		defer cancel(context.Canceled)
		cmd, err := sandbox.Command(runCtx, spec)
		if err != nil {
			return "", 0, fmt.Errorf("sandbox: %w", err)
		}
		cmd.WaitDelay = shellWaitDelay
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			return "", 0, fmt.Errorf("sandbox: %w", err)
		}
		trackShellCommand(eng, cancel, req, command, cmd.Process.Pid)
		err = cmd.Wait()
		if eng != nil {
			eng.UntrackCommand(cmd.Process.Pid)
		}
		cause := context.Cause(runCtx)
		sandbox.EndLeftovers(cmd)
		sandbox.EndHome(home)
		var ee *exec.ExitError
		switch {
		case cause != nil:
			return out.String(), 0, cause // stopped, whatever exit status that left
		case err == nil:
			return out.String(), 0, nil
		case errors.As(err, &ee):
			return out.String(), ee.ExitCode(), nil
		}
		return out.String(), 0, err
	}
}
