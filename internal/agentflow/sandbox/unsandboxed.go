package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// unsandboxedCommand runs spec.Argv directly on the host: the working directory is the worktree and the
// environment is the usual allowlist with the sandbox paths mapped to the real stage home and binds, but
// nothing confines the process. It is chosen per project by the owner (sandbox "none").
func unsandboxedCommand(ctx context.Context, spec Spec) (*exec.Cmd, error) {
	switch {
	case len(spec.Argv) == 0:
		return nil, errors.New("sandbox: no command")
	case spec.Worktree == "" || spec.StageHome == "":
		return nil, errors.New("sandbox: an unsandboxed command needs a worktree and a stage home")
	}
	tmp := filepath.Join(spec.StageHome, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, fmt.Errorf("sandbox: stage TMPDIR: %w", err)
	}
	pairs := [][2]string{{SandboxHome, spec.StageHome}}
	for _, b := range spec.ExtraROBinds {
		src, err := filepath.EvalSymlinks(b.Src)
		if err != nil {
			return nil, fmt.Errorf("sandbox: ExtraROBinds source: %w", err)
		}
		pairs = append(pairs, [2]string{b.Dst, src})
	}
	path := os.Getenv("PATH")
	for _, d := range spec.PathDirs {
		path += ":" + d
	}
	env := baseEnv(path)
	env["TMPDIR"] = tmp
	for k, v := range spec.Env {
		env[k] = v
	}
	list := make([]string, 0, len(env))
	for k, v := range env {
		list = append(list, k+"="+rewritePaths(v, pairs))
	}
	argv := make([]string, len(spec.Argv))
	for i, a := range spec.Argv {
		argv[i] = rewritePaths(a, pairs)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = list
	cmd.Dir = spec.Worktree
	setupProcessGroup(cmd)
	return cmd, nil
}

// rewritePaths maps each element of a colon-separated value that equals a sandbox path, or lies under one, to
// the host path it stands for.
func rewritePaths(v string, pairs [][2]string) string {
	parts := strings.Split(v, ":")
	for i, p := range parts {
		for _, m := range pairs {
			if p == m[0] {
				parts[i] = m[1]
				break
			}
			if strings.HasPrefix(p, m[0]+"/") {
				parts[i] = m[1] + p[len(m[0]):]
				break
			}
		}
	}
	return strings.Join(parts, ":")
}
