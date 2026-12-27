package agentflow

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/openaiapi"
	"cmd184psu/unified-webapp/internal/agentflow/runner/opencode"
)

// An openai_compatible backend (Beam: reflection, reflection2, reflection3) is
// called through the direct chat-completions runner and never reaches the
// opencode adapter; every type without its own runner still does.
func TestOpenAICompatibleBackendsBypassOpencode(t *testing.T) {
	mux, ok := newRunner(nil, nil, &seats{}, nil, nil).(*runner.Mux)
	if !ok {
		t.Fatal("newRunner does not return a Mux")
	}
	direct, ok := mux.ByType["openai_compatible"].(*openaiapi.Adapter)
	if !ok {
		t.Fatalf("openai_compatible runs on %T, want the direct runner", mux.ByType["openai_compatible"])
	}
	if direct.KeyEnv == nil || direct.Prompt == nil || direct.Exec == nil {
		t.Errorf("direct runner is missing its hooks: key=%v prompt=%v exec=%v", direct.KeyEnv != nil, direct.Prompt != nil, direct.Exec != nil)
	}
	if got := direct.KeyEnv("reflection2"); got != opencode.KeyEnv("reflection2") {
		t.Errorf("key variable = %q, want the engine's %q", got, opencode.KeyEnv("reflection2"))
	}
	if _, isOC := mux.Default.(*opencode.Adapter); !isOC {
		t.Errorf("default runner is %T, want opencode", mux.Default)
	}
	if mux.ByType["ollama"] != runner.Runner(direct) {
		t.Errorf("ollama runs on %T, want the direct runner", mux.ByType["ollama"])
	}
	for _, typ := range []string{"opencode", "kilo", "anthropic"} {
		if _, set := mux.ByType[typ]; set {
			t.Errorf("%s has its own runner; it should use the default", typ)
		}
	}
}
