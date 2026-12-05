package store

import (
	"errors"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// A stage belongs to a project through its effort, or through its attempt's task, queue and effort.
func TestStageProjectResolvesBothOwners(t *testing.T) {
	s, e, ids := queueFixture(t)
	a, err := s.StartAttempt(ctx, ids["A"], model.AttemptNormal, "wt", "m")
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.CreateStage(ctx, StageSpec{Attempt: a.ID, Role: "worker", Backend: "b", Model: "m", QueueHash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.CreateStage(ctx, StageSpec{Effort: e.ID, Role: "planner", Backend: "b", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]int64{"attempt stage": work.ID, "effort stage": plan.ID} {
		got, err := s.StageProject(ctx, id)
		if err != nil || got != e.Project {
			t.Errorf("%s: project %q, %v; want %q", name, got, err, e.Project)
		}
	}
	if _, err := s.StageProject(ctx, 987654); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing stage: %v", err)
	}
}
