package verify

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

func TestFeedbackInputProbeRedactsLauncherErrors(t *testing.T) {
	secret := "/private/synthetic-fixture"
	cfg := FeedbackConfig{Spec: sandbox.Spec{Env: map[string]string{"FIXTURE": secret}}}
	for _, launch := range []func(context.Context, sandbox.Spec, []string) (*exec.Cmd, error){
		func(context.Context, sandbox.Spec, []string) (*exec.Cmd, error) {
			return nil, errors.New("sandbox setup error at " + secret)
		},
		func(ctx context.Context, _ sandbox.Spec, _ []string) (*exec.Cmd, error) {
			return exec.CommandContext(ctx, "/bin/sh", "-c", `printf '%s\n' "$1"; printf '%s\n' "$1" >&2; exit 78`, "probe", secret), nil
		},
	} {
		err := checkFeedbackInputs(t.Context(), cfg, []string{"FIXTURE"}, launch)
		if !errors.Is(err, ErrFeedbackEnvironment) || strings.Contains(err.Error(), secret) {
			t.Fatalf("want redacted environment failure, got %v", err)
		}
	}
}
