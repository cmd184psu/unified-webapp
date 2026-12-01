package api

import (
	"context"
	"errors"
	"net/http"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The node that owns a project decides what happens to work it moved to a peer.
// Cancelling a move takes the effort back and tells the peer to drop its copy.
func (a *API) registerPeerCancel(mux muxer) {
	mux.HandleFunc("POST /api/projects/{slug}/efforts/{id}/cancel-move", a.cancelMove)
	mux.HandleFunc("POST /api/peer/cancel", a.receiveCancel)
}

// cancelMove: POST /api/projects/{slug}/efforts/{id}/cancel-move {"abandon":true}
func (a *API) cancelMove(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.moveOperator(r)
	if !ok {
		http.Error(w, "operator or agent authentication required", http.StatusForbidden)
		return
	}
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		Abandon bool `json:"abandon"`
	}
	if !decodeBody(w, r, &body, true) {
		return
	}
	d, err := a.deps.Store.CancelMove(r.Context(), actor, ef.ID, body.Abandon)
	if err != nil {
		writeErr(w, err)
		return
	}
	a.sendCancelNotice(r.Context(), d)
	if body.Abandon {
		if err := a.deps.Engine.CleanAbandonedEffort(r.Context(), ef.ID); err != nil {
			writeErr(w, err)
			return
		}
	}
	a.emit("effort.update", map[string]any{"project": ef.Project, "effort": ef.ID})
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}

// sendCancelNotice tells the peer; a failure leaves the notice queued for the poller.
func (a *API) sendCancelNotice(ctx context.Context, d store.Delegation) {
	if d.Detail == "" {
		return
	}
	var ack struct{}
	if err := a.moveCall(ctx, d.Peer, "cancel", map[string]string{"delegation": d.ID}, &ack); err == nil {
		_ = a.deps.Store.CancelNoticeSent(ctx, d.ID)
	}
}

// retryCancelNotices re-sends notices to peers that were offline.
func (a *API) retryCancelNotices(ctx context.Context) {
	if a.deps.Store == nil {
		return
	}
	pending, err := a.deps.Store.CancelNotices(ctx)
	if err != nil {
		return
	}
	for _, d := range pending {
		a.sendCancelNotice(ctx, d)
	}
}

// receiveCancel is the peer side: the owner cancelled a move this node holds, so the
// effort here is abandoned (nothing is merged: the owner is redoing or dropping it).
func (a *API) receiveCancel(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerMoveIdentity(r)
	if !ok {
		http.Error(w, "denied", http.StatusForbidden)
		return
	}
	var in struct {
		Delegation string `json:"delegation"`
	}
	if !moveJSON(w, r, 4096, &in) {
		return
	}
	if !moveID.MatchString(in.Delegation) {
		http.Error(w, "invalid delegation", http.StatusBadRequest)
		return
	}
	effort, err := a.deps.Store.CancelIncoming(r.Context(), peer, in.Delegation)
	if err != nil {
		writeErr(w, err)
		return
	}
	if effort != 0 {
		ef, err := a.deps.Store.GetEffort(r.Context(), effort)
		if err == nil && ef.Status != model.EffortComplete && ef.Status != model.EffortAbandoned {
			if err := a.deps.Engine.AbandonEffort(r.Context(), "peer:"+peer, effort); err != nil && !errors.Is(err, store.ErrConflict) {
				writeErr(w, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
