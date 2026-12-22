package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// The critic and the compiler are told which commands the verifier runs, so a plan whose
// tests fall outside them is caught while it is still a plan (effort 147).
func TestPlanPromptsCarryTheVerifierScope(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	ctx := context.Background()
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.FeedbackCmds = []string{"go test ./internal/agentflow/api/..."}
	if err := f.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	f.startEngine()
	if err := f.eng.GeneratePlan(ctx, "owner", f.effort); err != nil {
		t.Fatal(err)
	}
	text, err := f.eng.EffortPrompt(ctx, model.Stage{Role: "critic", Effort: f.effort})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "- `go test ./internal/agentflow/api/...`") || strings.Contains(text, "{{CHECK_SCOPE}}") {
		t.Fatalf("critic prompt does not carry the verifier scope:\n%s", text)
	}
}
