package sandbox

// Command builds the command that runs one stage, choosing the backend the
// caller asked for: a container when Spec.Docker is set (AF-12), else the
// host sandbox (bwrap on Linux and the BSDs, Seatbelt on macOS).

import (
	"context"
	"os/exec"
	"strconv"
)

// Command returns the command for spec. It validates the spec through the
// backend it selects and so also reports a misconfigured container before
// anything starts.
func Command(ctx context.Context, spec Spec) (*exec.Cmd, error) {
	if spec.Docker != nil {
		return dockerCommand(ctx, spec)
	}
	start := hostCommand
	if spec.Unsandboxed {
		start = unsandboxedCommand
	}
	cmd, err := start(ctx, spec)
	if err == nil && spec.StepBack > 0 {
		stepBack(cmd, spec.StepBack)
	}
	return cmd, err
}

// niceProgram starts another program at a lower priority, which that one's own programs inherit.
const niceProgram = "/usr/bin/nice"

func stepBack(cmd *exec.Cmd, by int) {
	cmd.Args = append([]string{niceProgram, "-n", strconv.Itoa(by), cmd.Path}, cmd.Args[1:]...)
	cmd.Path = niceProgram
}
