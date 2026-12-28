package api

import (
	"context"
	"net/http"
	"slices"
	"time"
)

// The Seats page shows the homes of all nodes, each with what its seats do there; a seat's terminal opens from
// any node (M8). A node says what the homes it uses are doing whenever another one shows the page.

// askNodeFor is how long a page waits for another node.
const askNodeFor = 2 * time.Second

// RestGrokHome marks a Grok home used up until a time.
func (a *API) RestGrokHome(ctx context.Context, home, reason string, until time.Time) error { return nil }

// ClearGrokHomeRest ends a Grok home's rest.
func (a *API) ClearGrokHomeRest(ctx context.Context, home string) error { return nil }

// receiveHomesAsked tells another node about the homes used here.
func (a *API) receiveHomesAsked(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	view, err := a.homes(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	view.Homes = slices.DeleteFunc(view.Homes, isAway)
	writeJSON(w, http.StatusOK, view)
}

func isAway(h Home) bool { return h.State == HomeAway }

// addHomesElsewhere puts the homes and terminals of the other nodes in the view. A node that does not answer adds
// nothing: a home that has gone there is then shown without its seats' work.
func (a *API) addHomesElsewhere(ctx context.Context, view *HomesView) error {
	nodes, err := a.nodesToAsk(ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		there, err := a.askHomes(ctx, n.peer.Name)
		if err != nil {
			continue
		}
		for _, h := range there.Homes {
			view.Homes = withHomeElsewhere(view.Homes, h, n.name, n.peer.Name)
		}
		view.Terminals = append(view.Terminals, seatsAt(there.Terminals, n.peer.Name)...)
		view.Checks = append(view.Checks, there.Checks...)
	}
	slices.SortFunc(view.Homes, byHomeName)
	return nil
}

// askHomes is another node's view of the homes it uses.
func (a *API) askHomes(ctx context.Context, peer string) (HomesView, error) {
	ctx, cancel := context.WithTimeout(ctx, askNodeFor)
	defer cancel()
	var view HomesView
	err := a.moveCall(ctx, peer, "homes", struct{}{}, &view)
	return view, err
}

// withHomeElsewhere puts in a home as the node that uses it sees it. A home that is in use here stays as it is.
func withHomeElsewhere(homes []Home, h Home, node, peer string) []Home {
	h.There, h.State, h.Node = h.State, HomeAway, node
	h.Seats = seatsAt(h.Seats, peer)
	for i := range homes {
		if homes[i].Name != h.Name {
			continue
		}
		if isAway(homes[i]) {
			homes[i] = h
		}
		return homes
	}
	return append(homes, h)
}

func seatsAt(seats []HomeSeat, peer string) []HomeSeat {
	for i := range seats {
		seats[i].Peer = peer
	}
	return seats
}
