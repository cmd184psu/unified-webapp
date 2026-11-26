package engine

import (
	"errors"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func TestProviderModelUnavailableUsesDispatchedRef(t *testing.T) {
	for _, tc := range []struct {
		backend, apiType, model, diagnostic string
		want                                bool
	}{
		{"opencode-free", "opencode", "inkling-2-small-free", "opencode/inkling-2-small-free", true},
		{"builder-alias", "opencode", "opencode-go/muse", "opencode-go/muse", true},
		{"builder-alias", "opencode", "opencode-go/muse", "other/muse", false},
		{"builder-alias", "opencode", "opencode-go/muse", "muse", false},
		{"opencode-free", "opencode", "inkling", "other/inkling", false},
		{"custom", "openai_compatible", "muse", "custom/muse", true},
		{"custom", "openai_compatible", "muse", "muse", false},
		{"muse", "muse", "muse-spark", "muse/muse-spark", false},
		{"custom", "openai_compatible", "muse", "other", false},
		{"kilo", "kilo", "kilo/reflection/beam", "kilo/reflection/beam", true},
		{"muse", "muse", "muse-spark", "muse-spark", true},
	} {
		req := runner.Request{Backend: runner.Backend{Name: tc.backend, APIType: tc.apiType}, Model: tc.model}
		msg := "Model unavailable: " + tc.diagnostic
		if got := providerModelUnavailable(req, &runner.Error{Class: runner.ErrCrash, Msg: msg}); got != tc.want {
			t.Errorf("backend %s model %s diagnostic %q = %v, want %v", tc.backend, tc.model, msg, got, tc.want)
		}
		if providerModelUnavailable(req, errors.New(msg)) || providerModelUnavailable(req, &runner.Error{Class: runner.ErrRateLimit, Msg: msg}) {
			t.Fatalf("accepted non-crash diagnostic %q", msg)
		}
	}
}
