package verify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

// ErrFeedbackEnvironment is an unavailable verifier input or probe sandbox.
// It is never a feedback result or a baseline failure signature.
var ErrFeedbackEnvironment = errors.New("verifier environment")

// CheckFeedbackInputs uses the same filesystem and environment as feedback.
// Each declared variable must identify a readable regular file or directory.
// Failure messages contain variable names only, even if the launcher prints
// paths or environment values in its own diagnostics.
func CheckFeedbackInputs(ctx context.Context, cfg FeedbackConfig, names []string) error {
	return checkFeedbackInputs(ctx, cfg, names, sandbox.ReadableInputsCommand)
}

func checkFeedbackInputs(ctx context.Context, cfg FeedbackConfig, names []string, command func(context.Context, sandbox.Spec, []string) (*exec.Cmd, error)) error {
	if len(names) == 0 {
		return nil
	}
	spec := cfg.Spec
	spec.ReadOnlyWorktree = !cfg.WritableWorktree
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, err := command(probeCtx, spec, names)
	if err != nil {
		return feedbackProbeFailure(ctx)
	}
	out := &limitedBuffer{max: maxOutputBytes}
	cmd.Stdout, cmd.Stderr = out, io.Discard
	err = cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if probeCtx.Err() != nil {
		return fmt.Errorf("%w: required-input check timed out inside the verifier sandbox", ErrFeedbackEnvironment)
	}
	if err == nil {
		return nil
	}
	var exit *exec.ExitError
	name := strings.TrimSpace(out.String())
	if errors.As(err, &exit) && exit.ExitCode() == sandbox.UnreadableInputExit && slices.Contains(names, name) {
		return fmt.Errorf("%w: required feedback variable %s must point to a readable file or directory inside the verifier sandbox; correct the project input and retry", ErrFeedbackEnvironment, name)
	}
	return feedbackProbeFailure(ctx)
}

func feedbackProbeFailure(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("%w: could not check required inputs inside the verifier sandbox; check the sandbox runtime and retry", ErrFeedbackEnvironment)
}
