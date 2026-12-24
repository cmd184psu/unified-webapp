package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Who does what: each role is given to models and to the seat pool, first choice first (R2, U7).

// shownRoles are the roles the owner gives out, in the order of the work.
var shownRoles = []string{"planner", "plan_reviewer", "worker", "reviewer", "merger"}

// RoleSourceView is a model or the seat pool, and how much of it can take work now.
type RoleSourceView struct {
	Name     string   `json:"name"`
	Pool     bool     `json:"pool,omitempty"`
	Family   string   `json:"family"`
	Backends []string `json:"backends"`
	// Serving counts the backends that can take work now. The rest wait for their account.
	Serving int `json:"serving"`
	// Waits says until when nothing of it can take work, and why. Both are empty when something can.
	Waits      string `json:"waits,omitempty"`
	WaitsUntil int64  `json:"waits_until,omitempty"`
	// Barred says, by role, why this may not have it.
	Barred map[string]string `json:"barred,omitempty"`
}

type RoleView struct {
	Role    string           `json:"role"`
	Sources []RoleSourceView `json:"sources"`
}

type RolesView struct {
	Roles []RoleView `json:"roles"`
	// Models is everything a role could be given to.
	Models []RoleSourceView `json:"models"`
}

func (a *API) registerRoles(mux muxer) {
	mux.HandleFunc("GET /api/roles", a.getRoles)
	mux.HandleFunc("PUT /api/roles/{role}", a.putRole)
}

func (a *API) getRoles(w http.ResponseWriter, r *http.Request) {
	view, err := a.roles(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *API) putRole(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Sources []string `json:"sources"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	role := r.PathValue("role")
	snap, err := a.deps.Store.Snapshot(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	for _, source := range body.Sources {
		if why := barredFrom(snap, role, familyOf(snap, source)); why != "" {
			badRequest(w, "sources", source+": "+why)
			return
		}
	}
	if err := a.deps.Store.SetRoleSources(r.Context(), actorOf(r), role, body.Sources); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("candidates.update", map[string]any{"role": role})
	a.getRoles(w, r)
}

func (a *API) roles(ctx context.Context) (RolesView, error) {
	snap, err := a.deps.Store.Snapshot(ctx)
	if err != nil {
		return RolesView{}, err
	}
	view := RolesView{Models: []RoleSourceView{}}
	for _, name := range everySource(snap) {
		view.Models = append(view.Models, a.sourceView(snap, name))
	}
	for _, role := range shownRoles {
		rv := RoleView{Role: role, Sources: []RoleSourceView{}}
		for _, name := range snap.RoleSources(role) {
			rv.Sources = append(rv.Sources, a.sourceView(snap, name))
		}
		view.Roles = append(view.Roles, rv)
	}
	return view, nil
}

// everySource is the pool, when there is one, and every model that some provider serves.
func everySource(snap store.Snapshot) []string {
	var out []string
	if len(snap.Serving(store.SeatPool)) > 0 {
		out = append(out, store.SeatPool)
	}
	for _, b := range snap.Backends {
		for _, m := range b.Models {
			if !slices.Contains(out, m.Model) && len(snap.Serving(m.Model)) > 0 {
				out = append(out, m.Model)
			}
		}
	}
	return out
}

func (a *API) sourceView(snap store.Snapshot, name string) RoleSourceView {
	v := RoleSourceView{Name: name, Pool: name == store.SeatPool, Family: familyOf(snap, name), Backends: []string{}, Barred: map[string]string{}}
	for _, ref := range snap.Serving(name) {
		v.Backends = append(v.Backends, ref.Backend)
		until, why := a.backendRest(snap, ref.Backend)
		if why == "" {
			v.Serving++
		} else if v.WaitsUntil == 0 || until < v.WaitsUntil {
			v.Waits, v.WaitsUntil = why, until
		}
	}
	if v.Serving > 0 {
		v.Waits, v.WaitsUntil = "", 0
	}
	for _, role := range shownRoles {
		if why := barredFrom(snap, role, v.Family); why != "" {
			v.Barred[role] = why
		}
	}
	return v
}

// backendRest is until when a backend takes no work, and why; the reason is empty when it takes some.
func (a *API) backendRest(snap store.Snapshot, name string) (int64, string) {
	if since, ok := a.deps.Engine.SuspendedBackends()[name]; ok {
		return since.UnixMilli(), "it does not answer"
	}
	for _, b := range snap.Backends {
		if b.Name != name {
			continue
		}
		if until, why := a.deps.Engine.BackendCooldown(b); until.After(time.Now()) {
			return until.UnixMilli(), why
		}
	}
	return 0, ""
}

func familyOf(snap store.Snapshot, source string) string {
	refs := snap.Serving(source)
	if len(refs) == 0 {
		return source
	}
	for _, b := range snap.Backends {
		if b.Name != refs[0].Backend {
			continue
		}
		for _, m := range b.Models {
			if m.Model == refs[0].Model && m.Family != "" {
				return m.Family
			}
		}
	}
	return source
}

// barredFrom says why a family may not have a role: Claude reviews no work (R14), and nobody reviews plans
// of their own family (R1, R3).
func barredFrom(snap store.Snapshot, role, family string) string {
	switch role {
	case "reviewer":
		if strings.Contains(strings.ToLower(family), "claude") {
			return "Claude does not review work"
		}
	case "plan_reviewer":
		if givenTo(snap, "planner", family) {
			return "it makes the plans"
		}
	case "planner":
		if givenTo(snap, "plan_reviewer", family) {
			return "it reviews the plans"
		}
	}
	return ""
}

func givenTo(snap store.Snapshot, role, family string) bool {
	for _, source := range snap.RoleSources(role) {
		if familyOf(snap, source) == family {
			return true
		}
	}
	return false
}
