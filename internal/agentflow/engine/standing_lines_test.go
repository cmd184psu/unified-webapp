package engine

import (
	"slices"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// The owner sees each line once, however often the model quoted it, and never one that does not exist.
func TestAQuestionShowsEachLineOnce(t *testing.T) {
	f := model.FRD{Requirements: []model.FRDRequirement{{ID: "7.3", Description: "Members have names."}, {ID: "7.4", Description: "Members leave."}}}
	got := standingLines(f, []model.QuotedLine{{Requirement: "7.3", Text: "names"}, {Requirement: "7.3", Text: "Members"}, {Requirement: "9.9"}, {Requirement: "7.4"}}, nil)
	if len(got) != 2 || got[0].Requirement != "7.3" || got[1].Requirement != "7.4" {
		t.Errorf("lines = %+v, want 7.3 and 7.4 once each", got)
	}
}

// A plan reviewer once replaced a criterion that it did not quote. The owner saw only the new text and agreed, and most
// of the old one was gone.
func TestAQuestionShowsTheOldTextOfEveryLineItWouldChange(t *testing.T) {
	f := model.FRD{
		Requirements:       []model.FRDRequirement{{ID: "R2", Description: "Enemies intercept."}},
		AcceptanceCriteria: []model.FRDAC{{ID: "AC2", Criterion: "Tests cover war, peace and barbarians."}},
	}
	got := standingLines(f, []model.QuotedLine{{Requirement: "R2"}}, []model.LineChange{{Requirement: "AC2", Text: "Tests cover war."}, {Requirement: "R9", Text: "A new line."}})
	want := []model.QuotedLine{{Requirement: "R2", Text: "Enemies intercept."}, {Requirement: "AC2", Text: "Tests cover war, peace and barbarians."}}
	if !slices.Equal(got, want) {
		t.Errorf("lines = %+v, want %+v", got, want)
	}
}

// Two answers may change the same criterion. The second must not throw the first one away.
func TestTwoAnswersToOneCriterionClash(t *testing.T) {
	asked := model.FRD{AcceptanceCriteria: []model.FRDAC{{ID: "AC2", Criterion: "Tests cover war."}}}
	now := model.FRD{AcceptanceCriteria: []model.FRDAC{{ID: "AC2", Criterion: "Tests cover war and ships."}}}
	if got := clashingLines(asked, now, []model.LineChange{{Requirement: "AC2", Text: "Tests cover war and planes."}}); !slices.Equal(got, []string{"AC2"}) {
		t.Errorf("clashing lines = %v, want AC2", got)
	}
}
