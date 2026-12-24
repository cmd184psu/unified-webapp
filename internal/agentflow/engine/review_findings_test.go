package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// The temporary save_critic_findings option keeps a work review's issues, once per stage, only while on.
func TestSaveReviewFindingsOptionKeepsIssuesOncePerStage(t *testing.T) {
	h := newHarness(t)
	h.start()
	dir := t.TempDir()
	h.eng.deps.DataDir = dir
	ctx := context.Background()
	st := model.Stage{ID: 7, Backend: "b", Model: "m", Parsed: []byte(`{"verdict":"pass","issues":[{"description":"nit","severity":"minor","file":"a.go","line":2}]}`)}
	path := filepath.Join(dir, reviewFindingsFile)

	h.eng.saveReviewFindings(ctx, "T1", st)
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the option is off by default: nothing may be written")
	}
	if err := h.st.UpdateSettings(ctx, "owner", map[string]string{"save_critic_findings": "on"}); err != nil {
		t.Fatal(err)
	}
	h.eng.saveReviewFindings(ctx, "T1", st)
	h.eng.saveReviewFindings(ctx, "T1", st) // the chain advanced again: still one line
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "\n"); n != 1 || !strings.Contains(string(b), `"description":"nit"`) || !strings.Contains(string(b), `"task":"T1"`) {
		t.Fatalf("saved %d line(s): %s", n, b)
	}
	st.ID = 8
	h.eng.saveReviewFindings(ctx, "T2", st)
	if b, _ = os.ReadFile(path); strings.Count(string(b), "\n") != 2 {
		t.Fatalf("a second stage must add a line: %s", b)
	}
	if err := h.st.UpdateSettings(ctx, "owner", map[string]string{"save_critic_findings": "maybe"}); err == nil {
		t.Fatal("an invalid value must be refused")
	}
}
