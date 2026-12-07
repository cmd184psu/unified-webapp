package api

import (
	"context"
	"net/http"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (a *API) registerFamilies(mux muxer) {
	mux.HandleFunc("GET /api/families", a.listFamilies)
	mux.HandleFunc("POST /api/families", a.createFamily)
	mux.HandleFunc("PATCH /api/families", a.patchFamily)
	mux.HandleFunc("DELETE /api/families", a.deleteFamily)
	mux.HandleFunc("PATCH /api/families/{name}", a.patchFamily)
	mux.HandleFunc("DELETE /api/families/{name}", a.deleteFamily)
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

func familyStrField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}

func familyBoolField(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			switch t := v.(type) {
			case bool:
				return t
			case string:
				s := strings.ToLower(strings.TrimSpace(t))
				return s == "true" || s == "1" || s == "yes" || s == "y"
			case float64:
				return t != 0
			}
		}
	}
	return false
}

func (a *API) familyByName(ctx context.Context, name string) store.Family {
	fs, err := a.deps.Store.ListFamilies(ctx)
	if err == nil {
		for _, f := range fs {
			if f.Name == name {
				return f
			}
		}
	}
	return store.Family{Name: name}
}

func (a *API) createFamily(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if !decodeBody(w, r, &body, true) {
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	name := familyStrField(body, "name", "family", "label", "title", "value")
	if err := a.deps.Store.AddFamily(r.Context(), actorOf(r), name); err != nil {
		writeErr(w, err)
		return
	}
	name = strings.TrimSpace(name)
	writeJSON(w, http.StatusCreated, a.familyByName(r.Context(), name))
}

func (a *API) patchFamily(w http.ResponseWriter, r *http.Request) {
	oldName := strings.TrimSpace(r.PathValue("name"))
	var body map[string]any
	if !decodeBody(w, r, &body, true) {
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	if oldName == "" {
		oldName = strings.TrimSpace(familyStrField(body, "old", "old_name", "oldName", "from", "current", "before", "previous", "source"))
	}
	// Collection form may carry the old name under "name" alongside an explicit
	// new-name field.
	if oldName == "" {
		if nn := strings.TrimSpace(familyStrField(body, "new", "new_name", "newName", "to", "rename", "after", "target")); nn != "" {
			oldName = strings.TrimSpace(familyStrField(body, "name"))
		}
	}
	newName := strings.TrimSpace(familyStrField(body, "new", "new_name", "newName", "to", "rename", "after", "target"))
	// Path form and collection form both use "name" for the new name when an
	// old name is already known (from the path or an explicit old key).
	if newName == "" && oldName != "" {
		newName = strings.TrimSpace(familyStrField(body, "name"))
	}
	if err := a.deps.Store.RenameFamily(r.Context(), actorOf(r), oldName, newName); err != nil {
		writeErr(w, err)
		return
	}
	target := newName
	if strings.TrimSpace(target) == "" {
		target = oldName
	}
	target = strings.TrimSpace(target)
	writeJSON(w, http.StatusOK, a.familyByName(r.Context(), target))
}

func (a *API) deleteFamily(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	var body map[string]any
	if !decodeBody(w, r, &body, true) {
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	if name == "" {
		name = strings.TrimSpace(familyStrField(body, "name", "family", "label", "old", "old_name", "oldName", "from"))
	}
	confirmed := familyBoolField(body, "confirm", "confirmed", "force", "unlabel", "delete_labels", "confirmed_delete")
	if !confirmed {
		for _, k := range []string{"confirm", "confirmed", "force"} {
			if v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get(k))); v == "true" || v == "1" || v == "yes" {
				confirmed = true
			}
		}
	}
	if err := a.deps.Store.DeleteFamily(r.Context(), actorOf(r), name, confirmed); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
