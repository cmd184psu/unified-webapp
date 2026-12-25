package agentflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/openaiapi"
	"cmd184psu/unified-webapp/internal/agentflow/runner/opencode"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

// shellWaitDelay is how long a command's output pipes may stay open after the command itself has
// exited (a background child inherited them). The command's output so far is returned with
// exec.ErrWaitDelay, which the native runner passes on to the model; no running command is cut short.
var shellWaitDelay = 5 * time.Second

// shellExec runs the shell commands of a direct-API stage in the same sandbox
// opencode stages run in: the worktree is read-write only for the roles that
// edit it, the git directories are read-only, the stage home is HOME, and no
// API key is in the environment (the runner keeps it).
func shellExec(gd opencode.GitDirs, df opencode.DockerFor) openaiapi.ExecFunc {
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
		cmd, err := sandbox.Command(ctx, spec)
		if err != nil {
			return "", 0, fmt.Errorf("sandbox: %w", err)
		}
		cmd.WaitDelay = shellWaitDelay
		out, err := cmd.CombinedOutput()
		sandbox.EndLeftovers(cmd)
		sandbox.EndHome(home)
		var ee *exec.ExitError
		switch {
		case ctx.Err() != nil:
			return string(out), 0, ctx.Err() // stopped, whatever exit status that left
		case err == nil:
			return string(out), 0, nil
		case errors.As(err, &ee):
			return string(out), ee.ExitCode(), nil
		}
		return string(out), 0, err
	}
}
