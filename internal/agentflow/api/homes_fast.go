package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"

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
	return a.deps.Store.UpdateSettings(ctx, actor, map[string]string{key: text})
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
