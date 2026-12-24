package engine

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// T29: a folder the project bars is closed to AF's own checks, and every worker and reviewer is told so.
func TestNoTaskReadsABarredFolder(t *testing.T) {
	c, _ := newResearchRun(t)
	barred := t.TempDir()
	writeFile(t, filepath.Join(barred, "secret"), "the secret")
	p, err := c.st.GetProject(context.Background(), c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.Research.Barred = []string{barred}
	p.Research.Tools[0].Show = `echo "=== 0x10"; cat "` + barred + `/secret" 2>/dev/null || echo "the folder is closed"`
	if err := c.st.UpdateProject(context.Background(), "t", p); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", writeNote(priceNote))
	c.fake.Script("reviewer", reviewOf(`{"line":3,"mark":"confirmed","why":"Yes."},{"line":4,"mark":"confirmed","why":"Yes."}`))
	c.run()
	c.waitComplete()

	for _, role := range []string{"worker", "reviewer"} {
		checkBarred(t, c.fake.CallsFor(role)[0], barred)
	}
	if seen := c.fake.CallsFor("reviewer")[0].Prompt; strings.Contains(seen, "the secret") || !strings.Contains(seen, "the folder is closed") {
		t.Error("the project's tool could read the barred folder")
	}
}

func checkBarred(t *testing.T, call runner.Call, folder string) {
	t.Helper()
	if !slices.Equal(call.Request.Barred, []string{folder}) {
		t.Errorf("%s: barred folders of the call = %v", call.Request.Role, call.Request.Barred)
	}
	if !strings.Contains(call.Prompt, "never read") || !strings.Contains(call.Prompt, folder) {
		t.Errorf("%s is not told about the barred folder", call.Request.Role)
	}
}
