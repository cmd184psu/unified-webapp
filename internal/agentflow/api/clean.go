package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (a *API) registerClean(mux muxer) {
	mux.HandleFunc("POST /api/efforts/{id}/clean", a.cleanEffort)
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
		if err := a.deps.Engine.CleanEffort(ctx, id); err != nil {
			writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
			return
		}
		a.writeCleanResult(w, id)
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	_ = ef

	if err := a.deps.Engine.CleanEffort(ctx, id); err != nil {
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
		return
	}
	a.writeCleanResult(w, id)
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

func (a *API) writeCleanResult(w http.ResponseWriter, id int64) {
	res := engine.CleanPlanRunResult{}
	if raw, err := os.ReadFile(filepath.Join(a.dataDir(), "cleanplan-summary.json")); err == nil {
		_ = json.Unmarshal(raw, &res)
	}
	writeJSON(w, http.StatusOK, res)
}
