package api

import "net/http"

// The requests behind the Projects page and the build screen. Each page needs one request, which reads
// every table once (U3).

func (a *API) registerWork(mux muxer) {
	mux.HandleFunc("GET /api/work", a.getWork)
	mux.HandleFunc("PUT /api/work/order", a.putWorkOrder)
	mux.HandleFunc("GET /api/projects/{slug}/efforts/{id}/build", a.getBuild)
}

// getWork is the Projects page: what needs the owner, and a card for each set of requirements.
func (a *API) getWork(w http.ResponseWriter, r *http.Request) {
	board, err := a.deps.Engine.WorkBoard(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, board)
}

// putWorkOrder saves the owner's Up next order (U13).
func (a *API) putWorkOrder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Efforts []int64 `json:"efforts"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if err := a.deps.Engine.SetUpNext(r.Context(), actorOf(r), body.Efforts); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("state.changed", nil)
	a.getWork(w, r)
}

// getBuild is the build screen of one effort.
func (a *API) getBuild(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	view, err := a.deps.Engine.BuildView(r.Context(), ef.Project, ef.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
