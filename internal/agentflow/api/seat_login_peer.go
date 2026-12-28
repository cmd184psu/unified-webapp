package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A home is signed in on the computer that works in it, also from the page of another one.

// seatLoginAsk starts a seat's sign-in on another computer, or with Poll asks how it stands.
type seatLoginAsk struct {
	Seat string `json:"seat"`
	Poll bool   `json:"poll"`
}

func (a *API) loginElsewhere(w http.ResponseWriter, r *http.Request, node string, ask seatLoginAsk) {
	var out SeatLogin
	if err := a.askNode(r.Context(), node, "seat-login", ask, &out); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) receiveSeatLogin(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	var ask seatLoginAsk
	if !decodeBody(w, r, &ask, false) {
		return
	}
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	out, err := sm.Login(r.Context(), ask.Seat, ask.Poll)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// askNode has another computer do what the owner chose for it here.
func (a *API) askNode(ctx context.Context, node, kind string, ask, out any) error {
	peers, err := a.peersByNode(ctx)
	if err != nil {
		return err
	}
	if peers[node] == "" {
		return fmt.Errorf("computer %s: %w", node, store.ErrNotFound)
	}
	return a.moveCall(ctx, peers[node], kind, ask, out)
}
