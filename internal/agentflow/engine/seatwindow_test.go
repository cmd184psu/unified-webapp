package engine

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// A seat's program looks after its own context. AF must not call a task too big for it, nor pass it over.
func TestASeatIsNeverTooSmallForATask(t *testing.T) {
	c := newSeatChain(t, newFakeSeats(), nil)
	ctx := context.Background()
	v, err := c.eng.newView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	big := model.TaskDef{Key: "T1", FilesTouched: []string{"a.html", "b.html", "c.html", "d.html", "e.html", "f.html"}}
	if found := QueueContextProblems([]model.TaskDef{big}, workerWindows(v, p)); len(found) != 0 {
		t.Errorf("the plan was called too big for a seat: %q", found)
	}
}
