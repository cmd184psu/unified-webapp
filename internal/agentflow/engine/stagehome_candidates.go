package engine

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// StageHomeSource is the stage and attempt rows the prune selector reads.
// *store.Store implements it. The selector does not delete anything.
type StageHomeSource interface {
	ListStages(ctx context.Context) ([]model.Stage, error)
	GetAttempt(ctx context.Context, id int64) (model.Attempt, error)
}

// StageHomeCandidates returns the stages whose homes may be reclaimed, oldest
// finished timestamp first and then stage ID. A stage is a candidate only when
// it is done, its completion timestamp is known, and its owner is a closed
// attempt or an effort with no attempt. An open attempt (review still pending,
// or a retry still to run), a missing attempt row, unknown ownership, an
// unknown stage state, or a missing timestamp leaves the home out. A lookup
// error returns no candidates: the home stays.
func StageHomeCandidates(ctx context.Context, src StageHomeSource) ([]int64, error) {
	stages, err := src.ListStages(ctx)
	if err != nil {
		return nil, err
	}
	var picked []model.Stage
	for _, st := range stages {
		ok, err := stageHomeEligible(ctx, src, st)
		if err != nil {
			return nil, err
		}
		if ok {
			picked = append(picked, st)
		}
	}
	slices.SortFunc(picked, func(a, b model.Stage) int {
		if c := cmp.Compare(a.Finished, b.Finished); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	ids := make([]int64, len(picked))
	for i, st := range picked {
		ids[i] = st.ID
	}
	return ids, nil
}

// stageHomeEligible reports whether one stage's home may be reclaimed.
// A non-NotFound attempt error is returned so the caller reclaims nothing.
func stageHomeEligible(ctx context.Context, src StageHomeSource, st model.Stage) (bool, error) {
	if st.State != model.StageDone || st.Finished <= 0 {
		return false, nil
	}
	switch {
	case st.Attempt > 0 && st.Effort == 0:
		a, err := src.GetAttempt(ctx, st.Attempt)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return a.Outcome != "", nil
	case st.Attempt == 0 && st.Effort > 0:
		return true, nil
	default:
		return false, nil
	}
}
