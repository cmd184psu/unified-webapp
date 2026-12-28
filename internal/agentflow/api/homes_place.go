package api

import (
	"context"
	"net/http"
	"slices"
)

// Where a home is, for its card on the Seats page. Only one computer at a time works in a Freebuff home; the owner
// chooses it, or leaves that to AF. A Grok or Codex home is on every computer and has a switch on each.

// HomePlace is where a Freebuff home is and where it goes.
type HomePlace struct {
	At     string `json:"at"`     // the node that has it now, empty for none
	To     string `json:"to"`     // the node it belongs on
	Pinned bool   `json:"pinned"` // the owner chose that node; otherwise AF does
	Moving bool   `json:"moving"`
	// Silent says that the node which has it does not answer. The home is taken from it at Free, Unix ms.
	Silent bool  `json:"silent,omitempty"`
	Free   int64 `json:"free,omitempty"`
}

// Computer is a node that a home can be given to.
type Computer struct {
	Name string `json:"name"`
	Here bool   `json:"here"`
	Off  bool   `json:"off"` // it is shut down or does not answer
}

// addPlaces says of every Freebuff home where it is, and lists the computers.
func (a *API) addPlaces(ctx context.Context, view *HomesView) error {
	nodes, err := a.nodesView(ctx)
	if err != nil {
		return err
	}
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	heard := map[string]NodeView{}
	for _, n := range nodes.Nodes {
		heard[n.Name] = n
		view.Computers = append(view.Computers, Computer{Name: n.Name, Here: n.Here, Off: n.Silent || n.Closed})
	}
	for i := range view.Homes {
		h := &view.Homes[i]
		at := slices.IndexFunc(nodes.Homes, func(n NodeHome) bool { return n.Name == h.Name })
		if at < 0 || !isFreebuffHome(*h) {
			continue
		}
		place := placeOf(nodes.Homes[at])
		if from := heard[place.At]; from.Silent && !from.Closed {
			place.Silent, place.Free = true, from.Heard+set.ClusterWaits.Release.Milliseconds()
		}
		h.Place = &place
	}
	return nil
}

func placeOf(h NodeHome) HomePlace {
	return HomePlace{At: h.Holder, To: h.Node, Pinned: h.Pinned, Moving: h.Moving}
}

// homeSwitch asks another computer to switch one of its homes on or off.
type homeSwitch struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	On       bool   `json:"on"`
}

func (a *API) receiveHomeSwitch(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.clusterPeer(w, r)
	if !ok {
		return
	}
	var ask homeSwitch
	if !decodeBody(w, r, &ask, false) {
		return
	}
	home, err := a.homeNamed(r.Context(), ask.Name, ask.Provider)
	if err == nil {
		err = a.switchHome(r.Context(), "peer:"+peer, home, ask.On)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	a.emit("state.changed", nil)
	writeJSON(w, http.StatusOK, struct{}{})
}
