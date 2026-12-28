package api

import (
	"context"
	"errors"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A node that has work for a seat, and no free seat of its own, takes a Freebuff home that is idle on another node, the
// whole home (M41). It goes the way of the owner's own move: the other node closes the home before this one opens it.

// claimHome is the list of homes with the one this node takes now, or the same list.
func (a *API) claimHome(ctx context.Context, self cluster.Self, nodes []cluster.Node, now time.Time, w cluster.Waits) ([]cluster.Home, error) {
	me, _ := cluster.NodeNamed(nodes, self.Name)
	if self.Lost || me.Draining || !a.deps.Engine.WantsSeat() {
		return self.Homes, nil
	}
	view, err := a.homes(ctx)
	if err != nil {
		return self.Homes, err
	}
	var usable []string
	for _, h := range view.Homes {
		if isFreebuffHome(h) && h.State == HomeAway && h.SignedIn != "" && h.SignedIn == h.Account {
			usable = append(usable, h.Name)
		}
	}
	home := cluster.Claim(self.Name, self.Homes, nodes, usable, now, w)
	homes, _ := cluster.Move(self.Homes, home, self.Name, cluster.Moving{}, now)
	return homes, nil
}

func isFreebuffHome(h Home) bool { return h.Provider == "" || h.Provider == "freebuff" }

// sayHomes adds to this node's report which of its homes are switched on, and which another node may take.
func (a *API) sayHomes(ctx context.Context, n *cluster.Node) error {
	view, err := a.homes(ctx)
	if err != nil {
		return err
	}
	busy, err := a.deps.Engine.SeatHasWork(ctx)
	if err != nil {
		return err
	}
	n.On = map[string]bool{}
	for _, h := range view.Homes {
		if !isFreebuffHome(h) || h.State == HomeLeaving || h.State == HomeAway {
			continue
		}
		n.On[h.Name] = h.State != HomeOff
		if h.State == HomeReady && !hasWork(h, busy) && !a.deps.Engine.WantsSeat() {
			n.Idle = append(n.Idle, h.Name)
		}
	}
	return nil
}

func hasWork(h Home, busy map[string]bool) bool {
	for _, s := range h.Seats {
		if busy[s.backend] {
			return true
		}
	}
	return false
}

// followSwitches keeps the homes that another node works in switched here as they are there, for when they come back.
func (a *API) followSwitches(ctx context.Context, there cluster.Node) error {
	if len(there.On) == 0 {
		return nil
	}
	seats, err := a.homeSeats(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, s := range seats {
		if on, said := there.On[s.home]; said && s.away == store.SeatAway {
			errs = append(errs, a.deps.Store.SeatWasOn(ctx, s.Backend, on))
		}
	}
	return errors.Join(errs...)
}
