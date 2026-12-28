package engine

import (
	"cmp"
	"context"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Who gets a free seat first (Q2, U13): the build that started first, and then the owner's Up next list.
// The list is in the order the requirements arrived until the owner drags it, which sets priorities.

// seatClaim is what decides an effort's place.
type seatClaim struct {
	project  store.Project
	effort   int64
	started  int64 // its first attempt (Unix ms), 0 when nothing has started
	priority int64
}

// upNext compares two efforts on the owner's list.
func upNext(a, b seatClaim) int {
	return cmp.Or(cmp.Compare(b.priority, a.priority), cmp.Compare(a.effort, b.effort))
}

// inSeatOrder puts the build that started first in front and the others in the order of the list.
func inSeatOrder(claims []seatClaim) []seatClaim {
	out := slices.Clone(claims)
	slices.SortFunc(out, upNext)
	first := -1
	for i, c := range out {
		if c.started > 0 && (first < 0 || c.started < out[first].started) {
			first = i
		}
	}
	if first > 0 {
		leader := out[first]
		out = slices.Insert(slices.Delete(out, first, first+1), 0, leader)
	}
	return out
}

func (e *Engine) claimOf(ctx context.Context, ef model.Effort) (seatClaim, error) {
	started, _, err := e.deps.Store.EffortSpan(ctx, ef.ID)
	return seatClaim{effort: ef.ID, started: started, priority: ef.Priority}, err
}

// projectsInSeatOrder orders the running projects by their active efforts.
func (e *Engine) projectsInSeatOrder(ctx context.Context, running []store.Project) ([]store.Project, error) {
	var claims []seatClaim
	for _, p := range running {
		efforts, err := e.deps.Store.ActiveEfforts(ctx, p.Slug)
		if err != nil {
			return nil, err
		}
		for _, ef := range efforts {
			claim, err := e.claimOf(ctx, ef)
			if err != nil {
				return nil, err
			}
			claim.project = p
			claims = append(claims, claim)
		}
	}
	var out []store.Project
	placed := map[string]bool{}
	for _, c := range inSeatOrder(claims) { // a project stands where its first build stands
		if !placed[c.project.Slug] {
			placed[c.project.Slug] = true
			out = append(out, c.project)
		}
	}
	return out, nil
}

// SetUpNext saves the owner's order: the first effort of the list gets the highest priority.
func (e *Engine) SetUpNext(ctx context.Context, actor string, efforts []int64) error {
	for i, id := range efforts {
		ef, err := e.deps.Store.GetEffort(ctx, id)
		if err != nil {
			return err
		}
		place := int64(len(efforts) - i)
		if !model.IsActiveEffortStatus(ef.Status) || ef.Priority == place {
			continue
		}
		if _, err := e.deps.Store.UpdateEffort(ctx, actor, id, store.EffortPatch{Priority: &place}); err != nil {
			return err
		}
	}
	e.runs.kick()
	return nil
}
