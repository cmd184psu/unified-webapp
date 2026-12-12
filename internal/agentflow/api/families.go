package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// familyAddBody is the POST /api/families body: the name to add.
type familyAddBody struct {
	Name string `json:"name"`
}

// familyRenameBody is the PATCH /api/families body: the current name and the
// new one.
type familyRenameBody struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// familyDeleteBody is the DELETE /api/families body: the name to delete and
// whether a family still in use may be unlabeled.
type familyDeleteBody struct {
	Name    string `json:"name"`
	Confirm bool   `json:"confirm"`
}

func (a *API) registerFamilies(mux muxer) {
	mux.HandleFunc("GET /api/families", a.listFamilies)
	mux.HandleFunc("POST /api/families", a.createFamily)
	mux.HandleFunc("PATCH /api/families", a.patchFamily)
	mux.HandleFunc("DELETE /api/families", a.deleteFamily)
}

func (a *API) listFamilies(w http.ResponseWriter, r *http.Request) {
	fs, err := a.deps.Store.ListFamilies(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if fs == nil {
		fs = []store.Family{}
	}
	writeJSON(w, http.StatusOK, fs)
}

// familyRow returns the stored family row named name.
func (a *API) familyRow(ctx context.Context, name string) (store.Family, error) {
	fs, err := a.deps.Store.ListFamilies(ctx)
	if err != nil {
		return store.Family{}, err
	}
	for _, f := range fs {
		if f.Name == name {
			return f, nil
		}
	}
	return store.Family{}, fmt.Errorf("family %q: %w", name, store.ErrNotFound)
}

func (a *API) createFamily(w http.ResponseWriter, r *http.Request) {
	var body familyAddBody
	if !decodeBody(w, r, &body, false) {
		return
	}
	if err := a.deps.Store.AddFamily(r.Context(), actorOf(r), body.Name); err != nil {
		writeErr(w, err)
		return
	}
	f, err := a.familyRow(r.Context(), strings.TrimSpace(body.Name))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, f)
}

func (a *API) patchFamily(w http.ResponseWriter, r *http.Request) {
	var body familyRenameBody
	if !decodeBody(w, r, &body, false) {
		return
	}
	if err := a.deps.Store.RenameFamily(r.Context(), actorOf(r), body.Old, body.New); err != nil {
		writeErr(w, err)
		return
	}
	f, err := a.familyRow(r.Context(), strings.TrimSpace(body.New))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (a *API) deleteFamily(w http.ResponseWriter, r *http.Request) {
	var body familyDeleteBody
	if !decodeBody(w, r, &body, false) {
		return
	}
	if err := a.deps.Store.DeleteFamily(r.Context(), actorOf(r), body.Name, body.Confirm); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
