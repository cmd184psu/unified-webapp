package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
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
