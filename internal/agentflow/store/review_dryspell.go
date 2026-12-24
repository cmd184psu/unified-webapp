package store

import "context"

// ReviewDrySpell is the engine-only meta state that the review loop reads when
// it would otherwise fail for lack of an independent reviewer. It is stored
// alongside a review on the dry columns and is used here only to drive the
// dry-spell hold/continue behavior. It is not serialized into model.Review;
// model.Review.Dry is the public shape read by review.go.
type ReviewDrySpell struct {
	State        string
	Family       string
	WaitStarted  int64
	ResumeReason string
}

// SetReviewDrySpell records the dry-spell state on a review.
func (s *Store) SetReviewDrySpell(ctx context.Context, id int64, dry ReviewDrySpell) error {
	_, err := s.UpdateReview(ctx, id, ReviewPatch{Dry: &dry})
	return err
}

// ContinueReviewDrySpell marks a held dry-spell review for Continue: the next
// pass uses a same-family reviewer and records a weaker review.
func (s *Store) ContinueReviewDrySpell(ctx context.Context, id int64) error {
	v := true
	_, err := s.UpdateReview(ctx, id, ReviewPatch{ContinueReview: &v})
	return err
}

// New is a no-op kept to make the store package depend on this file.
func New() {}

func init() {
	// nothing
}
