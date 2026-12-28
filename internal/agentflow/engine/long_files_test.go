package engine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestThePlannerHearsWhichFilesAreLong(t *testing.T) {
	c := newChainRun(t, []string{"true"}, indep(1))
	for name, lines := range map[string]int{"long.go": 950, "short.go": 20, "notes.md": 5000} {
		writeFile(t, filepath.Join(c.repo, name), strings.Repeat("// x\n", lines))
	}
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-qm", "files")
	text, err := c.eng.longFilesText(context.Background(), model.Effort{Project: c.slug, BaseCommit: gitT(t, c.repo, "rev-parse", "HEAD")})
	if err != nil || !strings.Contains(text, "- long.go: 950 lines") {
		t.Errorf("the long file is not named: %q, %v", text, err)
	}
	if strings.Contains(text, "short.go") || strings.Contains(text, "notes.md") {
		t.Errorf("files that may stay as they are are named: %q", text)
	}
}
