package openaiapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// TestRealHostReviewer calls a real OpenAI-compatible host with the reviewer
// role: the model has to read a file in the worktree through the read tool and
// answer with a verdict. It is opt-in (it spends tokens); run it with
//
//	AGENTFLOW_REAL_API_HOST=https://api.reflection.ai/openai/v1 AGENTFLOW_REAL_API_MODEL=Beam-1.0-501B-A23B AGENTFLOW_REAL_API_KEY=... go test -run TestRealHostReviewer ./internal/agentflow/runner/openaiapi
func TestRealHostReviewer(t *testing.T) {
	host, model, key := os.Getenv("AGENTFLOW_REAL_API_HOST"), os.Getenv("AGENTFLOW_REAL_API_MODEL"), os.Getenv("AGENTFLOW_REAL_API_KEY")
	if host == "" || model == "" || key == "" {
		t.Skip("AGENTFLOW_REAL_API_HOST, _MODEL and _KEY not set (opt-in)")
	}
	dir := t.TempDir()
	wt, stage := filepath.Join(dir, "wt"), filepath.Join(dir, "stage")
	for _, d := range []string{wt, stage} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(wt, "change.txt"), []byte("Renamed foo to bar in util.go and updated its one caller. All tests pass.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pp := filepath.Join(stage, "prompt.md")
	prompt := "Read change.txt with the read tool, then judge the change. Your final message must be exactly one line: VERDICT: approve or VERDICT: reject, then one short sentence of reason."
	if err := os.WriteFile(pp, []byte(prompt), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &Adapter{
		KeyEnv: func(string) string { return "AGENTFLOW_KEY_REAL" },
		Prompt: func(role string) (string, float64, error) {
			return "You are the agentflow reviewer. You cannot edit files.", 0.2, nil
		},
	}
	var used []string
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	res, err := a.Run(ctx, runner.Request{
		Role: "reviewer", Model: model, Workdir: wt, StageDir: stage, PromptPath: pp,
		Backend: runner.Backend{Name: "real", Host: host, APIType: APIType},
		Env:     []string{"AGENTFLOW_KEY_REAL=" + key},
		OnEvent: func(e runner.Event) {
			if e.Type == "tool_use" {
				used = append(used, string(e.Raw))
			}
		},
	})
	if err != nil {
		t.Fatalf("Run: %v (%+v)", err, res)
	}
	t.Logf("final: %q usage: %+v tool calls: %d turns' events: %d", res.Final, res.Usage, len(used), len(res.Events))
	if !strings.Contains(res.Final, "VERDICT:") {
		t.Errorf("no verdict in %q", res.Final)
	}
	if len(used) == 0 {
		t.Error("the model never used the read tool")
	}
	log, _ := os.ReadFile(filepath.Join(stage, "events.jsonl"))
	if strings.Contains(string(log), key) {
		t.Error("API key in events.jsonl")
	}
}
