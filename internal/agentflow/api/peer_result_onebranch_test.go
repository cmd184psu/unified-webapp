package api

import (
	"encoding/json"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// On one branch a file goes onto the branch without checks of its own. That step still proves that the task is done
// when the build comes home from another node.
func TestAFileOnTheBranchIsProof(t *testing.T) {
	landed := json.RawMessage(`{"kind":"merged","commit":"abc","report":{"checks":null,"pass":false}}`)
	in := model.TaskInput{Key: "T1", Attempts: []model.Attempt{{ID: 7, Outcome: model.OutcomePassed, WorkerModel: "writer"}}, Stages: []model.Stage{
		{ID: 1, Attempt: 7, Role: "verify", Outcome: "pass"}, {ID: 2, Attempt: 7, Role: "merge", Outcome: "pass", Parsed: landed}}}
	p, built := proofOf(in)
	if !built || p.Commit != "abc" || p.Verify != 1 || p.Merge != 2 {
		t.Errorf("proof = %+v, %v", p, built)
	}
}
