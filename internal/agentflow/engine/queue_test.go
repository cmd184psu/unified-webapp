package engine

import (
	"context"
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// QA2: a queue a person put in is approved by the hash that was shown; editing it makes that hash stale.
func TestQueueApprovalIsPinnedToTheHash(t *testing.T) {
	f := newPlanFix(t, false)
	ctx := context.Background()
	f.startEngine()
	draft := model.EffortQueueDraft
	if _, err := f.st.UpdateEffort(ctx, "t", f.effort, store.EffortPatch{Status: &draft}); err != nil {
		t.Fatal(err)
	}
	def := model.TaskDef{Key: "T1", Title: "t", Prompt: "p", Acceptance: []string{"a"}, FilesTouched: []string{"a.txt"}}
	q, err := f.st.SaveQueue(ctx, "alice", f.effort, []model.TaskDef{def})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.ApproveQueue(ctx, "alice", f.effort, "stale"); store.HTTPStatus(err) != http.StatusConflict {
		t.Fatalf("a stale hash = %v, want a conflict", err)
	}
	if got, err := f.eng.ApproveQueue(ctx, "alice", f.effort, q.Hash); err != nil || got.Status != model.QueueApproved || f.status() != model.EffortQueueAppr {
		t.Fatalf("approval = %+v (%v), effort %s", got, err, f.status())
	}
	def.Prompt = "p2"
	edited, err := f.eng.EditTask(ctx, "alice", f.effort, def)
	if err != nil || edited.Hash == q.Hash || f.status() != model.EffortQueueDraft {
		t.Fatalf("edit = %+v (%v), effort %s, want a new draft", edited, err, f.status())
	}
	if _, err := f.eng.ApproveQueue(ctx, "alice", f.effort, q.Hash); store.HTTPStatus(err) != http.StatusConflict {
		t.Fatalf("the old hash = %v, want a conflict", err)
	}
	if st := f.eng.Runs().State(f.slug); st != model.RunStopped {
		t.Errorf("run state = %s: a queue a person approves is started by them", st)
	}
}
