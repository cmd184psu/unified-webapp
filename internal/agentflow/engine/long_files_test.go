package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestThePlannerHearsWhichFilesAreLong(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	f := h.dispProject("proj", "any", indep(1))
	p, err := h.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	for name, lines := range map[string]int{"long.go": 950, "short.go": 20, "notes.md": 5000} {
		if err := os.WriteFile(filepath.Join(p.RepoPath, name), []byte(strings.Repeat("// x\n", lines)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(p.RepoPath, ".git")); err != nil { // the empty folder of the fixture
		t.Fatal(err)
	}
	gitT(t, p.RepoPath, "init", "-q")
	gitT(t, p.RepoPath, "add", "-A")
	gitT(t, p.RepoPath, "commit", "-qm", "files")
	text, err := h.eng.longFilesText(ctx, model.Effort{Project: f.slug, BaseCommit: strings.TrimSpace(gitT(t, p.RepoPath, "rev-parse", "HEAD"))})
	if err != nil || !strings.Contains(text, "- long.go: 950 lines") {
		t.Errorf("the long file is not named: %q, %v", text, err)
	}
	if strings.Contains(text, "short.go") || strings.Contains(text, "notes.md") {
		t.Errorf("files that may stay as they are are named: %q", text)
	}
}
