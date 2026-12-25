package api

import (
	"context"
	"net/http"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/botchat"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
)

// logLines is how much of the build log a page shows.
const logLines = 200

// The requests behind the Projects page and the build screen. Each page needs one request, which reads
// every table once (U3).

func (a *API) registerWork(mux muxer) {
	mux.HandleFunc("GET /api/work", a.getWork)
	mux.HandleFunc("PUT /api/work/order", a.putWorkOrder)
	mux.HandleFunc("GET /api/projects/{slug}/efforts/{id}/build", a.getBuild)
	mux.HandleFunc("PUT /api/projects/{slug}/efforts/{id}/node", a.putBuildNode)
	mux.HandleFunc("POST /api/peer/build", a.receiveBuildAsked)
	mux.HandleFunc("POST /api/peer/work", a.receiveWorkAsked)
	a.registerLentTasks(mux)
	mux.HandleFunc("GET /api/projects/{slug}/efforts/{id}/log", a.getBuildLog)
}

// getWork is the Projects page: what needs the owner, and a card for each set of requirements.
func (a *API) getWork(w http.ResponseWriter, r *http.Request) {
	board, err := a.workBoard(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	elsewhere, err := a.workElsewhere(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, WorkPage{WorkBoard: board, Elsewhere: elsewhere})
}

// workBoard is this node's part of the Projects page.
func (a *API) workBoard(ctx context.Context) (engine.WorkBoard, error) {
	board, err := a.deps.Engine.WorkBoard(ctx)
	if err != nil {
		return board, err
	}
	lent, err := a.lentCards(ctx, board.Cards)
	if err != nil {
		return board, err
	}
	homes, err := a.homeNeeds(ctx)
	if err != nil {
		return board, err
	}
	nodes, err := a.nodeNeeds(ctx)
	if err != nil {
		return board, err
	}
	// Appending keeps an empty list a list; the page cannot read a missing one.
	board.Needs = append(board.Needs, slices.Concat(lent, homes, nodes)...)
	return board, nil
}

// Needs is everything the Projects page lists as waiting for the owner.
func (a *API) Needs(ctx context.Context) ([]engine.Need, error) {
	board, err := a.workBoard(ctx)
	return board.Needs, err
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
	view, err := a.buildView(r.Context(), ef.Project, ef.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// getBuildLog is what has happened to an effort, newest first.
func (a *API) getBuildLog(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var lines []botchat.LogLine
	there, err := a.askBuilder(r.Context(), ef.ID, "build/log", taskAsked{}, &lines)
	if err == nil && !there {
		lines, err = botchat.EffortLog(r.Context(), a.deps.Store, ef.ID, logLines)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, lines)
}
