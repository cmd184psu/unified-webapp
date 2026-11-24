package api

import (
	"net/http"

	"cmd184psu/unified-webapp/internal/platform/auth"
)

func (a *API) setUnconfinedVerification(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	owner := a.deps.UnconfinedVerificationOwner
	if !ok || owner == "" || principal.Subject != owner || (principal.Method != "ldap" && principal.Method != "passkey") {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "unconfined verification requires the owner identity"})
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if body.Enabled == nil {
		badRequest(w, "enabled", "required")
		return
	}
	name := r.PathValue("name")
	if err := a.deps.Store.SetUnconfinedVerification(r.Context(), principal.Subject, name, *body.Enabled); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("backend.update", map[string]any{"backend": name})
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": *body.Enabled})
}
