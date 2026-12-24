package api

import (
	"net/http"
	"testing"
)

func TestBackendFamilyCreatePatchAndReject(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("POST", "/api/families", map[string]any{"name": "qwen"}, http.StatusCreated)
	e.ok("POST", "/api/families", map[string]any{"name": "mistral"}, http.StatusCreated)

	// Create: family is stored and returned.
	body := map[string]any{
		"name": "bfam", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 1,
		"models": []map[string]any{{"model": "m", "family": "qwen"}},
	}
	out := decode[backendResult](t, e.ok("POST", "/api/backends", body, http.StatusCreated))
	if len(out.Backend.Models) != 1 || out.Backend.Models[0].Family != "qwen" {
		t.Fatalf("create family = %q, want qwen: %+v", out.Backend.Models[0].Family, out.Backend)
	}

	// PATCH: change the family and return it.
	patched := decode[backendResult](t, e.ok("PATCH", "/api/backends/bfam", map[string]any{
		"models": []map[string]any{{"model": "m", "family": "mistral"}},
	}, http.StatusOK))
	if len(patched.Backend.Models) != 1 || patched.Backend.Models[0].Family != "mistral" {
		t.Fatalf("patch family = %q, want mistral: %+v", patched.Backend.Models[0].Family, patched.Backend)
	}

	// PATCH: empty family unlabels the model.
	unlabeled := decode[backendResult](t, e.ok("PATCH", "/api/backends/bfam", map[string]any{
		"models": []map[string]any{{"model": "m", "family": ""}},
	}, http.StatusOK))
	if len(unlabeled.Backend.Models) != 1 || unlabeled.Backend.Models[0].Family != "" {
		t.Fatalf("unlabel family = %q, want empty: %+v", unlabeled.Backend.Models[0].Family, unlabeled.Backend)
	}

	// Rejection on create.
	e.field("POST", "/api/backends", map[string]any{
		"name": "bfam2", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 1,
		"models": []map[string]any{{"model": "m", "family": "not-a-family"}},
	}, "family")

	// Rejection on PATCH.
	e.field("PATCH", "/api/backends/bfam", map[string]any{
		"models": []map[string]any{{"model": "m", "family": "not-a-family"}},
	}, "family")
}
