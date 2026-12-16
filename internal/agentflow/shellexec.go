package agentflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/openaiapi"
	"cmd184psu/unified-webapp/internal/agentflow/runner/opencode"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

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
		out, err := cmd.CombinedOutput()
		var ee *exec.ExitError
		switch {
		case err == nil:
			return string(out), 0, nil
		case errors.As(err, &ee):
			return string(out), ee.ExitCode(), nil
		}
		return string(out), 0, err
	}
}
