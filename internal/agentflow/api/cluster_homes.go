package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A home that belongs on another node is closed here: its seats get no work, and its terminals end. It is opened
// when the master gives it to this node.

// homeSeat is a Freebuff seat of this node with its home.
type homeSeat struct {
	store.Seat
	home string
	away store.SeatState // empty while the seat may be used here
}

// homeSeats lists the Freebuff seats of this node.
func (a *API) homeSeats(ctx context.Context) ([]homeSeat, error) {
	sm := a.managedSeatManager()
	if sm == nil {
		return nil, nil
	}
	seats, err := a.deps.Store.ListSeats(ctx)
	if err != nil {
		return nil, err
	}
	away, err := a.deps.Store.SeatsAway(ctx)
	if err != nil {
		return nil, err
	}
	var out []homeSeat
	for _, s := range seats {
		if isFreebuffSeat(s) {
			out = append(out, homeSeat{Seat: s, home: sm.homeFor(ctx, s.Callsign), away: away[s.Backend]})
		}
	}
	return out, nil
}

// followOrders closes and opens homes. It says whether a home was closed or opened for good.
func (a *API) followOrders(ctx context.Context, self cluster.Self, orders cluster.Orders) (bool, error) {
	seats, err := a.homeSeats(ctx)
	if err != nil {
		return false, err
	}
	acted, errs := false, []error{}
	for _, name := range orders.GiveUp {
		home, _ := cluster.HomeNamed(self.Homes, name)
		errs = append(errs, a.keepAccount(ctx, name, seatsOf(seats, name)), a.leaveHome(ctx, seatsOf(seats, name), self.Lost || home.Now))
	}
	for _, h := range self.Homes {
		mine := h.Node == self.Name && h.Holder == self.Name && !self.Lost
		if slices.Contains(orders.Take, h.Name) || mine && anyLeaving(seatsOf(seats, h.Name)) {
			errs = append(errs, a.openHome(ctx, h.Name, seatsOf(seats, h.Name)))
			acted = true
		}
	}
	closed, err := a.closeIdleSeats(ctx)
	return acted || closed, errors.Join(append(errs, err)...)
}

func seatsOf(seats []homeSeat, home string) []homeSeat {
	var out []homeSeat
	for _, s := range seats {
		if s.home == home {
			out = append(out, s)
		}
	}
	return out
}

func anyLeaving(seats []homeSeat) bool {
	for _, s := range seats {
		if s.away == store.SeatLeaving {
			return true
		}
	}
	return false
}

// leaveHome stops giving a home's seats work. Its running jobs finish, or are stopped and done again elsewhere.
func (a *API) leaveHome(ctx context.Context, seats []homeSeat, stopNow bool) error {
	jobs, err := a.deps.Engine.SeatJobs(ctx)
	if err != nil {
		return err
	}
	for _, s := range seats {
		if s.away == store.SeatAway {
			continue
		}
		if err := a.deps.Store.SeatLeaves(ctx, s.Backend); err != nil {
			return err
		}
		b, err := a.deps.Store.GetBackend(ctx, s.Backend)
		if err != nil {
			return err
		}
		if _, busy := jobs[s.Backend]; b.Retired && !(busy && stopNow) {
			continue
		}
		if _, err := a.deps.Engine.RetireBackend(ctx, "system", s.Backend, engine.RetireOptions{CancelRunning: stopNow}); err != nil {
			return err
		}
	}
	return nil
}

// closeIdleSeats ends the terminals of the leaving seats whose last job is over.
func (a *API) closeIdleSeats(ctx context.Context) (bool, error) {
	seats, err := a.homeSeats(ctx)
	if err != nil {
		return false, err
	}
	jobs, err := a.deps.Engine.SeatJobs(ctx)
	if err != nil {
		return false, err
	}
	closed := false
	for _, s := range seats {
		if _, busy := jobs[s.Backend]; busy || s.away != store.SeatLeaving {
			continue
		}
		if err := a.managedSeatManager().closeTerminal(ctx, s.Seat); err != nil {
			return closed, err
		}
		if err := a.deps.Store.SeatIsAway(ctx, s.Backend); err != nil {
			return closed, err
		}
		closed = true
	}
	return closed, nil
}

// closeAwaySeats ends the terminals that a long stop has left open (CloseHomesAfterLongStop).
func (a *API) closeAwaySeats(ctx context.Context) error {
	seats, err := a.homeSeats(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, s := range seats {
		if s.away == store.SeatAway {
			errs = append(errs, a.managedSeatManager().closeTerminal(ctx, s.Seat))
		}
	}
	return errors.Join(errs...)
}

// openHome lets a home's seats work here again. A home this node has never had gets its seats first.
func (a *API) openHome(ctx context.Context, home string, seats []homeSeat) error {
	if len(seats) == 0 {
		if err := a.createHome(ctx, home); err != nil {
			return err
		}
		return a.AddModelSeats(ctx)
	}
	for _, s := range seats {
		if err := a.deps.Store.SeatReturns(ctx, s.Backend); err != nil {
			return err
		}
	}
	if err := a.addModelSeats(ctx, home, seats); err != nil {
		return err
	}
	return a.deps.Engine.SyncLanes(ctx)
}

// createHome makes the seats of a home as the other nodes know them.
func (a *API) createHome(ctx context.Context, home string) error {
	nodes, err := a.deps.Store.ClusterNodes(ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if len(n.Seats[home]) > 0 {
			return a.managedSeatManager().createHome(ctx, home, n.Seats[home])
		}
	}
	return fmt.Errorf("home %s: no node knows its seats", home)
}

// CloseHomesAfterLongStop closes every home before any work starts, when this node was off for so long that
// another may have been given them (M6). The first round opens those that are still this node's.
func CloseHomesAfterLongStop(ctx context.Context, s *store.Store, now time.Time) error {
	set, err := s.GetSettings(ctx)
	if err != nil || !set.PeersEnabled {
		return err
	}
	_, last, err := s.ClusterSelf(ctx)
	if err != nil || last.IsZero() || now.Sub(last) < set.ClusterWaits.Grace {
		return err
	}
	seats, err := s.ListSeats(ctx)
	if err != nil {
		return err
	}
	for _, seat := range seats {
		if !isFreebuffSeat(seat) {
			continue
		}
		if err := closeSeatHere(ctx, s, seat); err != nil {
			return err
		}
	}
	return nil
}
