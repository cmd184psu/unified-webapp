package store

import (
	"errors"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestWaiveAttemptReview(t *testing.T) {
	s, _, ids := queueFixture(t)
	taskID := ids["A"]

	// empty reason
	a, err := s.StartAttempt(ctx, taskID, model.AttemptNormal, "wt", "worker-m")
	if err != nil {
		t.Fatal(err)
	}
	wantField(t, s.WaiveAttemptReview(ctx, "tester", a.ID, ""), "reason")
	wantField(t, s.WaiveAttemptReview(ctx, "tester", a.ID, "   "), "reason")

	// finished attempt returns ErrConflict
	if err := s.FinishAttempt(ctx, a.ID, model.OutcomePassed, "fp", "rev-m"); err != nil {
		t.Fatal(err)
	}
	if err := s.WaiveAttemptReview(ctx, "tester", a.ID, "reason"); !errors.Is(err, ErrConflict) {
		t.Fatalf("finished attempt: %v, want ErrConflict", err)
	}

	// open attempt returns nil and waiver is visible
	a2, err := s.StartAttempt(ctx, taskID, model.AttemptNormal, "wt", "worker-m")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WaiveAttemptReview(ctx, "tester", a2.ID, "  trimmed reason  "); err != nil {
		t.Fatalf("open attempt: %v", err)
	}
	reason, ok, err := s.AttemptReviewWaiver(ctx, a2.ID)
	if err != nil || !ok || reason != "trimmed reason" {
		t.Fatalf("waiver = %q, %v, %v; want trimmed reason, true, nil", reason, ok, err)
	}

	// never-waived attempt returns "" and false
	if err := s.FinishAttempt(ctx, a2.ID, model.OutcomePassed, "fp", "rev-m"); err != nil {
		t.Fatal(err)
	}
	a3, err := s.StartAttempt(ctx, taskID, model.AttemptNormal, "wt", "worker-m")
	if err != nil {
		t.Fatal(err)
	}
	r, ok, err := s.AttemptReviewWaiver(ctx, a3.ID)
	if err != nil || ok || r != "" {
		t.Fatalf("never-waived = %q, %v, %v; want \"\", false, nil", r, ok, err)
	}

	// waiver on one attempt is not visible on another attempt of the same task
	r2, ok2, err := s.AttemptReviewWaiver(ctx, a3.ID)
	if err != nil || ok2 || r2 != "" {
		t.Fatalf("cross-attempt leakage: %q, %v", r2, ok2)
	}
	// and the original waiver still present
	r3, ok3, _ := s.AttemptReviewWaiver(ctx, a2.ID)
	if !ok3 || r3 != "trimmed reason" {
		t.Fatalf("original waiver lost: %q, %v", r3, ok3)
	}
}
