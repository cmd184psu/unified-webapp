package api

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
	"cmd184psu/unified-webapp/internal/platform/config"
)

func TestUnconfinedVerificationOwnerGrant(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateBackend(ctx, "test", store.Backend{
		Name: "grok", APIType: "grok", Slots: 1,
		Models: []store.BackendModel{{Model: "grok-4.7"}},
	}); err != nil {
		t.Fatal(err)
	}
	a := New(Deps{Store: s, UnconfinedVerificationOwner: "owner"})
	mux := http.NewServeMux()
	a.registerBackends(mux)
	call := func(method, subject, body string) int {
		req := httptest.NewRequest(http.MethodPut, "/api/backends/grok/unconfined-verification", strings.NewReader(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Method: method, Subject: subject}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}
	get := func() store.Backend {
		t.Helper()
		b, err := s.GetBackend(ctx, "grok")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if get().UnconfinedVerification {
		t.Fatal("new backend has an unconfined grant")
	}
	for _, p := range []auth.Principal{{Method: "ldap", Subject: "other"}, {Method: "apikey", Subject: "owner"}} {
		if got := call(p.Method, p.Subject, `{"enabled":true}`); got != http.StatusForbidden {
			t.Fatalf("%s %s: got status %d, want 403", p.Method, p.Subject, got)
		}
	}
	if code := call("passkey", "owner", `{"enabled":true}`); code != http.StatusOK || !get().UnconfinedVerification {
		t.Fatalf("owner enable failed: HTTP %d", code)
	}
	if err := s.UpdateSettings(ctx, "other", map[string]string{"unconfined_verification:grok": "off"}); err == nil {
		t.Fatal("the generic settings path could change a backend grant")
	}
	if code := call("passkey", "owner", `{"enabled":false}`); code != http.StatusOK || get().UnconfinedVerification {
		t.Fatalf("owner disable failed: HTTP %d", code)
	}
	events, err := s.ListEvents(ctx, "backend", "grok", 10)
	if err != nil {
		t.Fatal(err)
	}
	var grants int
	for _, event := range events {
		if event.Action == "backend.unconfined_verification" && event.Actor == "owner" {
			grants++
		}
	}
	if grants != 2 {
		t.Fatalf("got %d owner-attributed grant events, want 2", grants)
	}
}

func TestUnconfinedVerificationOwnerKey(t *testing.T) {
	const scope = "agentflow:host-grant"
	entry := func(name, secret, scope string) config.NamedHash {
		return config.NamedHash{Name: name, Hash: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(secret))), Modules: []string{scope}}
	}
	keys := []config.NamedHash{
		entry("host-owner", "fixture-grant-key", scope),
		entry("other", "fixture-other-grant-key", scope),
		entry("host-owner", "fixture-peer-key", "agentflow"),
		entry("host-owner", "fixture-wildcard-key", "*"),
	}
	gate, err := auth.FromConfig(config.AuthConfig{APIKeys: keys}, []string{"agentflow"}, false)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateBackend(t.Context(), "test", store.Backend{
		Name: "grok", APIType: "grok", Slots: 1,
		Models: []store.BackendModel{{Model: "grok-4.7"}},
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	New(Deps{Store: s, UnconfinedVerificationOwner: "host-owner"}).registerBackends(mux)
	mux.HandleFunc("GET /api/project-probe", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.PrincipalFromContext(r.Context()); ok {
			t.Error("grant key authenticated an ordinary request")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	call := func(method, path, key, body string, want int) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		gate.Gate("agentflow", mux).ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: status %d, want %d", method, path, w.Code, want)
		}
	}
	const endpoint = "/api/backends/grok/unconfined-verification"
	for _, key := range []string{"fixture-other-grant-key", "fixture-peer-key", "fixture-wildcard-key"} {
		call(http.MethodPut, endpoint, key, `{"enabled":true}`, http.StatusForbidden)
	}
	call(http.MethodGet, "/api/project-probe", "fixture-grant-key", "", http.StatusNoContent)
	call(http.MethodPut, endpoint, "fixture-grant-key", `{"enabled":true}`, http.StatusOK)
	call(http.MethodPut, endpoint, "fixture-grant-key", `{"enabled":false}`, http.StatusOK)

	gate, err = auth.FromConfig(config.AuthConfig{
		APIKeys: keys,
		DataDir: t.TempDir(),
		Modules: map[string]config.ModuleAuthConfig{"agentflow": {}},
		LDAP:    config.LDAPConfig{URL: "ldap://fixture.invalid"},
	}, []string{"agentflow"}, false)
	if err != nil {
		t.Fatal(err)
	}
	call(http.MethodGet, "/api/project-probe", "fixture-grant-key", "", http.StatusUnauthorized)
	call(http.MethodPut, endpoint, "fixture-peer-key", `{"enabled":true}`, http.StatusForbidden)
	call(http.MethodPut, endpoint, "fixture-wildcard-key", `{"enabled":true}`, http.StatusForbidden)
	call(http.MethodPut, endpoint, "fixture-grant-key", `{"enabled":true}`, http.StatusOK)
	call(http.MethodPut, endpoint, "fixture-grant-key", `{"enabled":false}`, http.StatusOK)
	events, err := s.ListEvents(t.Context(), "backend", "grok", 10)
	if err != nil {
		t.Fatal(err)
	}
	grants := 0
	for _, event := range events {
		if event.Action == "backend.unconfined_verification" && event.Actor == "host-owner" {
			grants++
		}
	}
	if grants != 4 {
		t.Fatalf("got %d owner grant audit rows, want 4", grants)
	}
}
