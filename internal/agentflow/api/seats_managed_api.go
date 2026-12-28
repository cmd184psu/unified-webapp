package api

import (
	"errors"
	"net/http"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (a *API) registerSeatsManaged(mux muxer) {
	mux.HandleFunc("GET /api/seats/managed", a.listManagedSeats)
	mux.HandleFunc("POST /api/seats/managed", a.createManagedSeat)
	mux.HandleFunc("POST /api/seats/managed/{callsign}/start", a.startManagedSeat)
	mux.HandleFunc("POST /api/seats/managed/{callsign}/stop", a.stopManagedSeat)
	mux.HandleFunc("POST /api/seats/managed/{callsign}/restart", a.restartManagedSeat)
	mux.HandleFunc("POST /api/seats/managed/{callsign}/rename", a.renameManagedSeat)
	mux.HandleFunc("POST /api/seats/managed/{callsign}/login", a.loginManagedSeat)
	mux.HandleFunc("POST /api/peer/seat-login", a.receiveSeatLogin)
	// GET /api/seats/managed/{callsign} conflicts with the terminal route
	// /api/seats/{callsign}/terminal on Go's ServeMux (both match
	// /api/seats/managed/terminal). Serve it through the subtree dispatcher
	// below, which coexists with the terminal route.
	mux.HandleFunc("GET /api/seats/", a.managedSubtree)
	// PATCH and DELETE do not conflict with the terminal route once the
	// subtree above is registered, so they can be registered exactly.
	mux.HandleFunc("PATCH /api/seats/managed/{callsign}", a.updateManagedSeat)
	mux.HandleFunc("DELETE /api/seats/managed/{callsign}", a.deleteManagedSeat)
}

func (a *API) managedSubtree(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/api/seats/")
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) < 2 || parts[0] != "managed" {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "not found"})
		return
	}
	callsign := parts[1]
	r.SetPathValue("callsign", callsign)
	switch r.Method {
	case http.MethodGet:
		if len(parts) == 2 {
			a.getManagedSeat(w, r)
			return
		}
	case http.MethodPatch:
		if len(parts) == 2 {
			a.updateManagedSeat(w, r)
			return
		}
	case http.MethodDelete:
		if len(parts) == 2 {
			a.deleteManagedSeat(w, r)
			return
		}
	}
	writeJSON(w, http.StatusNotFound, errorBody{Error: "not found"})
}

func (a *API) managedSeatManager() *SeatManager {
	return a.deps.SeatManager
}

func (a *API) listManagedSeats(w http.ResponseWriter, r *http.Request) {
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	node := strings.TrimSpace(r.URL.Query().Get("node"))
	if node == "" {
		node = "local"
	}
	out, err := sm.List(r.Context(), node)
	if err != nil {
		writeErr(w, err)
		return
	}
	if out == nil {
		out = []ManagedSeat{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) createManagedSeat(w http.ResponseWriter, r *http.Request) {
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	var body struct {
		store.Seat
		Node string `json:"node"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	seat := body.Seat
	node := strings.TrimSpace(body.Node)
	if node == "" {
		node = strings.TrimSpace(seat.Node)
	}
	if node == "" {
		node = strings.TrimSpace(r.URL.Query().Get("node"))
	}
	if node == "" {
		node = "local"
	}
	seat.Node = node
	ms, err := sm.Create(r.Context(), node, seat)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ms)
}

func (a *API) getManagedSeat(w http.ResponseWriter, r *http.Request) {
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	callsign := r.PathValue("callsign")
	node := strings.TrimSpace(r.URL.Query().Get("node"))
	if node == "" {
		node = "local"
	}
	ms, err := sm.Get(r.Context(), node, callsign)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ms)
}

func (a *API) updateManagedSeat(w http.ResponseWriter, r *http.Request) {
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	callsign := r.PathValue("callsign")
	var body struct {
		store.Seat
		Node string `json:"node"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	seat := body.Seat
	if strings.TrimSpace(seat.Callsign) == "" {
		seat.Callsign = callsign
	}
	node := strings.TrimSpace(body.Node)
	if node == "" {
		node = strings.TrimSpace(seat.Node)
	}
	if node == "" {
		node = strings.TrimSpace(r.URL.Query().Get("node"))
	}
	if node == "" {
		node = "local"
	}
	seat.Node = node
	ms, err := sm.Update(r.Context(), node, seat)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ms)
}

func (a *API) deleteManagedSeat(w http.ResponseWriter, r *http.Request) {
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	callsign := r.PathValue("callsign")
	node := strings.TrimSpace(r.URL.Query().Get("node"))
	if node == "" {
		node = "local"
	}
	if err := sm.Delete(r.Context(), node, callsign); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) startManagedSeat(w http.ResponseWriter, r *http.Request) {
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	callsign := r.PathValue("callsign")
	node := strings.TrimSpace(r.URL.Query().Get("node"))
	if node == "" {
		node = "local"
	}
	force := false
	if vals, ok := r.URL.Query()["force"]; ok {
		if len(vals) == 0 {
			force = true
		} else {
			v := strings.ToLower(strings.TrimSpace(vals[0]))
			switch v {
			case "", "true", "1", "yes", "force", "on":
				force = true
			}
		}
	}
	ms, err := sm.Start(r.Context(), node, callsign, force)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ms)
}

// loginManagedSeat is POST /api/seats/managed/{callsign}/login: start the seat's Freebuff login and
// return the URL to open, or with {"poll":true} report on the login already in progress.
func (a *API) loginManagedSeat(w http.ResponseWriter, r *http.Request) {
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	var body struct {
		Poll bool   `json:"poll"`
		Node string `json:"node"` // the computer to sign in on, empty for this one
	}
	if !decodeBody(w, r, &body, true) {
		return
	}
	if body.Node != "" && body.Node != a.nodeName() {
		a.loginElsewhere(w, r, body.Node, seatLoginAsk{Seat: r.PathValue("callsign"), Poll: body.Poll})
		return
	}
	out, err := sm.Login(r.Context(), r.PathValue("callsign"), body.Poll)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) stopManagedSeat(w http.ResponseWriter, r *http.Request) {
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	callsign := r.PathValue("callsign")
	node := strings.TrimSpace(r.URL.Query().Get("node"))
	if node == "" {
		node = "local"
	}
	ms, err := sm.Stop(r.Context(), node, callsign)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ms)
}

func (a *API) restartManagedSeat(w http.ResponseWriter, r *http.Request) {
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	callsign := r.PathValue("callsign")
	node := strings.TrimSpace(r.URL.Query().Get("node"))
	if node == "" {
		node = "local"
	}
	ms, err := sm.Restart(r.Context(), node, callsign)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ms)
}
