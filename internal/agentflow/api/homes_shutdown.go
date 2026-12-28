package api

import (
	"context"
	"errors"
	"log"
	"os/exec"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A computer that is shut down in order closes its homes first and says so, and the others may use them at once
// (M41). A restart of the service alone closes nothing: its seats work on.

// lastWordFor is how long a computer that is shutting down tries to reach the others.
const lastWordFor = 15 * time.Second

// computerStops says whether the whole computer is shutting down. Only systemd can tell; elsewhere it is never known.
func computerStops() bool {
	said, _ := exec.Command("systemctl", "is-system-running").Output()
	return strings.TrimSpace(string(said)) == "stopping"
}

// leaveCluster closes the homes of this node and tells the others.
func (a *API) leaveCluster() {
	ctx, cancel := context.WithTimeout(context.Background(), lastWordFor)
	defer cancel()
	if !a.clusterOn(ctx) {
		return
	}
	if err := a.closeAndTell(ctx); err != nil {
		log.Printf("agentflow: cluster: close the homes before the shutdown: %v", err)
	}
}

func (a *API) closeAndTell(ctx context.Context) error {
	a.cluster.mu.Lock()
	defer a.cluster.mu.Unlock()
	last := cluster.Node{}
	if err := a.sayHomes(ctx, &last); err != nil {
		return err
	}
	left := []string{}
	for home, on := range last.On {
		if on {
			left = append(left, home)
		}
	}
	seats, err := a.homeSeats(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, s := range seats {
		if s.away == store.SeatAway {
			continue
		}
		errs = append(errs, closeSeatHere(ctx, a.deps.Store, s.Seat), a.managedSeatManager().closeTerminal(ctx, s.Seat))
	}
	if err := errors.Join(errs...); err != nil {
		return err // a home that may still be open is not given away
	}
	homes, _, err := a.deps.Store.ClusterSelf(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	if err := a.deps.Store.SaveClusterSelf(ctx, cluster.Self{Homes: cluster.LeftBy(homes, a.nodeName(), now)}, now); err != nil {
		return err
	}
	a.cluster.left.Store(&left)
	a.tellNodes(ctx)
	return nil
}

// closeSeatHere marks a seat as away and takes its work. It keeps in mind whether the seat was switched on.
func closeSeatHere(ctx context.Context, s *store.Store, seat store.Seat) error {
	return errors.Join(s.SeatLeaves(ctx, seat.Backend), s.SeatIsAway(ctx, seat.Backend), s.RetireBackend(ctx, "system", seat.Backend))
}
