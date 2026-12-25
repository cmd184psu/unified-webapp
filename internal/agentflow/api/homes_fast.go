package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A home works on the fast form of its model or on the one that costs its account less. Every node knows which,
// so a home that another node uses can be set from here too.

// putHomeFast sets it for a home, wherever its seats are. A seat changes with its next job.
func (a *API) putHomeFast(w http.ResponseWriter, r *http.Request, fast bool) {
	if err := a.setHomeFast(r.Context(), actorOf(r), r.PathValue("name"), fast); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("state.changed", nil)
	a.getHomes(w, r)
}

func (a *API) setHomeFast(ctx context.Context, actor, home string, fast bool) error {
	view, err := a.homes(ctx)
	if err == nil {
		err = a.addHomesElsewhere(ctx, &view)
	}
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(view.Homes, homeCalled(home).is) {
		return fmt.Errorf("home %s: %w", home, store.ErrNotFound)
	}
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	key, text := set.WithFastHome(home, fast)
	if err := a.deps.Store.UpdateSettings(ctx, actor, map[string]string{key: text}); err != nil {
		return err
	}
	return a.wakeSlowedHomes(ctx, set.FastHomes)
}

// wakeSlowedHomes lets the used-up seats of homes that were fast and are not any more work again: an account with too
// few hours for the fast model may have enough for the other.
func (a *API) wakeSlowedHomes(ctx context.Context, wereFast []string) error {
	view, err := a.homes(ctx)
	if err == nil {
		err = a.markFastHomes(ctx, &view)
	}
	if err != nil {
		return err
	}
	for _, h := range view.Homes {
		if h.Fast || !slices.Contains(wereFast, h.Name) {
			continue
		}
		for _, seat := range h.Seats {
			if _, err := a.deps.Store.EndUsageLimit(ctx, seat.backend, time.Now()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *API) markFastHomes(ctx context.Context, view *HomesView) error {
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	for i := range view.Homes {
		view.Homes[i].Fast = slices.Contains(set.FastHomes, view.Homes[i].Name)
	}
	return nil
}

// homeCalled names a home, to find it in a list.
type homeCalled string

func (n homeCalled) is(h Home) bool { return h.Name == string(n) }
