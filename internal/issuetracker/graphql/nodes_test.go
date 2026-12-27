package graphql

import (
	"testing"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

func TestIssueNodeCarriesDatesAndCanceledState(t *testing.T) {
	issue := &models.Issue{
		ID:          "iss-1",
		Identifier:  "ENG-1",
		Title:       "Example",
		State:       models.StateCanceled,
		CompletedAt: "2026-01-02T03:04:05Z",
		CanceledAt:  "2026-02-03T04:05:06Z",
	}
	node := issueNode(issue)
	if node["completedAt"] != issue.CompletedAt {
		t.Errorf("completedAt = %v, want %q", node["completedAt"], issue.CompletedAt)
	}
	if node["canceledAt"] != issue.CanceledAt {
		t.Errorf("canceledAt = %v, want %q", node["canceledAt"], issue.CanceledAt)
	}
	if got := stateName(models.StateCanceled); got != "Canceled" {
		t.Errorf("stateName(canceled) = %q, want %q", got, "Canceled")
	}
	if got := stateType(models.StateCanceled); got != "canceled" {
		t.Errorf("stateType(canceled) = %q, want %q", got, "canceled")
	}
	if got := stateColor(models.StateCanceled); got != "#8993a4" {
		t.Errorf("stateColor(canceled) = %q, want %q", got, "#8993a4")
	}
	if got := normalizeState("canceled"); got != models.StateCanceled {
		t.Errorf("normalizeState(canceled) = %q, want %q", got, models.StateCanceled)
	}
}
