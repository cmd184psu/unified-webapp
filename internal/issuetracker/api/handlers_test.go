package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/issuetracker/db"
	"cmd184psu/unified-webapp/internal/issuetracker/models"
	"cmd184psu/unified-webapp/internal/issuetracker/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
)

func newAPITestServer(t *testing.T) (*store.Store, *http.ServeMux) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	st := store.New(database)
	mux := http.NewServeMux()
	New(st, "Unassigned", "unassigned@localhost").Routes(mux)
	return st, mux
}

// serveAs sends one request with the given method, path and body, attributed
// to the LDAP user "alice" by the platform principal.
func serveAs(t *testing.T, mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Method: "ldap", Subject: "alice"}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestHTTPIssueEventCarriesActorID(t *testing.T) {
	st, mux := newAPITestServer(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	alice, err := st.EnsureUserByUsername("alice", "alice")
	if err != nil {
		t.Fatal(err)
	}

	rec := serveAs(t, mux, http.MethodPost, "/api/issues",
		`{"teamId":"`+team.ID+`","title":"hi"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/issues status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var issue models.Issue
	if err := json.NewDecoder(rec.Body).Decode(&issue); err != nil {
		t.Fatal(err)
	}

	events, err := st.ListIssueEvents(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatal("created issue has no events")
	}
	for _, e := range events {
		if e.Actor != alice.ID {
			t.Errorf("create event %s actor = %q, want %q", e.Kind, e.Actor, alice.ID)
		}
	}

	rec = serveAs(t, mux, http.MethodPatch, "/api/issues/"+issue.ID, `{"state":"completed"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/issues/%s status = %d, want 200: %s", issue.ID, rec.Code, rec.Body.String())
	}

	events, err = st.ListIssueEvents(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.Kind == models.EventState && e.ToValue == models.StateCompleted {
			found = true
			if e.Actor != alice.ID {
				t.Errorf("state event actor = %q, want %q", e.Actor, alice.ID)
			}
		}
	}
	if !found {
		t.Fatalf("no state event into %q: %+v", models.StateCompleted, events)
	}
}
