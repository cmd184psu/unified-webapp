package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (a *API) registerClean(mux muxer) {
	mux.HandleFunc("POST /api/efforts/{id}/clean", a.cleanEffort)
	mux.HandleFunc("GET /api/projects/{slug}/efforts/{id}/candidate", a.candidateCheckout)
}

// cleanEffort serves POST /api/efforts/{id}/clean (FR-8): it forces the
// cleanup pass for an effort. An unknown id is 404; an effort that is not
// obsolete is 409; otherwise the pass runs and the bytes freed, leftovers
// and result are reported with 200. The pass is idempotent.
func (a *API) cleanEffort(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()

	ef, err := a.deps.Store.GetEffort(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		// Already cleaned (rows gone) but a prior summary survives: treat as
		// idempotent success rather than an unknown effort.
		if !a.effortCleaned(ctx, id) {
			writeErr(w, store.ErrNotFound)
			return
		}
		if err := a.deps.Engine.CleanEffort(ctx, id, true); err != nil {
			writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
			return
		}
		a.writeCleanResult(w, r, id)
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	_ = ef

	if err := a.deps.Engine.CleanEffort(ctx, id, true); err != nil {
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
		return
	}
	a.writeCleanResult(w, r, id)
}

// effortCleaned reports whether an effort has already been cleaned, using the
// surviving tracker outbox row as evidence.
func (a *API) effortCleaned(ctx context.Context, id int64) bool {
	var n int
	if err := a.deps.Store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM tracker_outbox WHERE effort = ?`, id).Scan(&n); err != nil {
		return false
	}
	return n > 0
}

func (a *API) writeCleanResult(w http.ResponseWriter, r *http.Request, id int64) {
	res := engine.CleanPlanRunResult{}
	// The effort's one stored summary; a pass that left no summary reports nothing freed.
	if cs, err := a.deps.Engine.CleanSummary(r.Context(), id); err == nil {
		res.BytesFreed, res.Leftovers = cs.BytesFreed, cs.Leftovers
	}
	writeJSON(w, http.StatusOK, res)
}

// candidateCheckout serves GET /api/projects/{slug}/efforts/{id}/candidate
// (FR-5): it checks out the effort's release candidate read-only (detached,
// no branch created or moved) and reports the checkout path.
func (a *API) candidateCheckout(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	if a.deps.Store == nil || a.deps.Git == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "git service unavailable"})
		return
	}
	ef, err := a.deps.Store.GetEffort(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, store.ErrNotFound)
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	if ef.Project != slug {
		writeErr(w, store.ErrNotFound)
		return
	}
	proj, err := a.deps.Store.GetProject(ctx, slug)
	if err != nil {
		writeErr(w, err)
		return
	}
	if a.deps.Engine == nil {
		writeErr(w, store.ErrNotFound)
		return
	}
	rv, err := a.deps.Engine.ReleaseStatus(ctx, id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if rv == nil || rv.Candidate == nil {
		writeErr(w, store.ErrNotFound)
		return
	}
	rc, err := a.deps.Git.CheckoutCandidate(ctx, proj.RepoPath, slug, strconv.FormatInt(id, 10), *rv.Candidate)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":            rc.Path,
		"commit":          rc.Commit,
		"read_only":       true,
		"readonly":        true,
		"read_only_state": true,
		"state":           "read-only",
		"watcher_state":   "read-only",
	})
}
