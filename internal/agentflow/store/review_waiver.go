package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

const ActionReviewWaived = "attempt.review_waived"

// WaiveAttemptReview records a human waiver of an attempt's review. The reason
// is required (trimmed); a finished attempt cannot be waived.
func (s *Store) WaiveAttemptReview(ctx context.Context, actor string, attemptID int64, reason string) error {
	trimmed := strings.TrimSpace(reason)
	if trimmed == "" {
		return Invalid("reason", "a reason is required")
	}
	attempt, err := s.GetAttempt(ctx, attemptID)
	if err != nil {
		return err
	}
	if attempt.Outcome != "" {
		return fmt.Errorf("attempt %d is already finished: %w", attemptID, ErrConflict)
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := AppendEvent(tx, actor, ActionReviewWaived, "attempt", fmt.Sprint(attemptID), map[string]any{
			"reason": trimmed,
			"task":   attempt.Task,
		})
		return err
	})
}

// AttemptReviewWaiver returns the newest waiver reason recorded for an attempt.
func (s *Store) AttemptReviewWaiver(ctx context.Context, attemptID int64) (string, bool, error) {
	evs, err := s.ListLatestEvents(ctx, "attempt", fmt.Sprint(attemptID), 50)
	if err != nil {
		return "", false, err
	}
	for _, ev := range evs {
		if ev.Action != ActionReviewWaived {
			continue
		}
		var detail map[string]any
		if err := json.Unmarshal([]byte(ev.DetailJSON), &detail); err != nil {
			return "", false, err
		}
		reason, _ := detail["reason"].(string)
		return reason, true, nil
	}
	return "", false, nil
}
