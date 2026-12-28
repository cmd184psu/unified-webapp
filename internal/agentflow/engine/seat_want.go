package engine

import (
	"context"
	"slices"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A node that has work for a seat, and no free seat of its own, takes a home that is idle on another node (M41). Here
// it finds out that it does; the cluster's round takes the home.

// seatWantLasts is how long a need counts. Work that still waits for a seat says so again within one dispatch tick.
const seatWantLasts = 2 * time.Minute

// noteSeatWant remembers that work of a role finds no free seat on this node.
func (e *Engine) noteSeatWant(v *view, p store.Project, role string) {
	if v.lacksOwnSeat(p, role) {
		e.SeatWanted()
	}
}

// SeatWanted remembers that this node needs one more seat now.
func (e *Engine) SeatWanted() { e.seatWanted.Store(e.deps.Clock().UnixMilli()) }

// lacksOwnSeat says that a role takes its seats from the pool and that this node has none free for it.
func (v *view) lacksOwnSeat(p store.Project, role string) bool {
	if v.hold || v.shut || p.ModelScope == "local" || !slices.Contains(v.snap.ProjectSources(role, p.Slug), store.SeatPool) {
		return false
	}
	for _, ref := range v.snap.Serving(store.SeatPool) {
		seat := store.Candidate{Role: role, Backend: ref.Backend, Model: ref.Model}
		if v.elsewhere[ref.Backend] == "" && skipReason(v, store.Project{}, seat, true) == "" {
			return false
		}
	}
	return true
}

// WantsSeat says whether work here lately found no free seat of this node.
func (e *Engine) WantsSeat() bool {
	at := e.seatWanted.Load()
	return at > 0 && e.deps.Clock().Sub(time.UnixMilli(at)) < seatWantLasts
}

// SeatHasWork are the seats that have a job or are about to get one, for this node or another.
func (e *Engine) SeatHasWork(ctx context.Context) (map[string]bool, error) {
	open, err := e.deps.Store.OpenStages(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, st := range open {
		out[st.Backend] = true
	}
	for seat := range e.lent.all() {
		out[seat] = true
	}
	return out, nil
}
