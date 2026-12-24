package engine

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// The owner sees each line once, however often the model quoted it, and never one that does not exist.
func TestAQuestionShowsEachLineOnce(t *testing.T) {
	f := model.FRD{Requirements: []model.FRDRequirement{{ID: "7.3", Description: "Members have names."}, {ID: "7.4", Description: "Members leave."}}}
	got := standingLines(f, []model.QuotedLine{{Requirement: "7.3", Text: "names"}, {Requirement: "7.3", Text: "Members"}, {Requirement: "9.9"}, {Requirement: "7.4"}})
	if len(got) != 2 || got[0].Requirement != "7.3" || got[1].Requirement != "7.4" {
		t.Errorf("lines = %+v, want 7.3 and 7.4 once each", got)
	}
}
