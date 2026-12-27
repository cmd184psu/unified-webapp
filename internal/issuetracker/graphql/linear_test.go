package graphql

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/issuetracker/db"
	"cmd184psu/unified-webapp/internal/issuetracker/models"
	"cmd184psu/unified-webapp/internal/issuetracker/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
)

func testHandler(t *testing.T) *Handler {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	st := store.New(database)
	if err := st.Seed(); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return New(st, "Unassigned", "unassigned@localhost")
}

// The Linear-compatible endpoint authenticates at the platform gate, not here,
// so a query with no Authorization header must succeed (no token layer).
func TestIssuesQueryNoToken(t *testing.T) {
	h := testHandler(t)
	body := `{"query":"query { issues { nodes { id identifier title } } }"}`
	req := httptest.NewRequest("POST", "/graphql", strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp struct {
		Data struct {
			Issues struct {
				Nodes []map[string]any `json:"nodes"`
			} `json:"issues"`
		} `json:"data"`
		Errors []map[string]any `json:"errors"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v; body=%s", err, w.Body.String())
	}
	if len(resp.Errors) != 0 {
		t.Fatalf("unexpected errors (auth should not be enforced here): %v", resp.Errors)
	}
	if len(resp.Data.Issues.Nodes) == 0 {
		t.Errorf("expected seeded issue nodes, got none")
	}
}

func TestGraphQLEventCarriesActorID(t *testing.T) {
	h := testHandler(t)
	issues, err := h.Store.ListIssues(store.IssueFilter{})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	var issue models.Issue
	found := false
	for _, iss := range issues {
		if iss.State != models.StateCompleted {
			issue = iss
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no seeded non-completed issue")
	}
	alice, err := h.Store.EnsureUserByUsername("alice", "alice")
	if err != nil {
		t.Fatalf("EnsureUserByUsername: %v", err)
	}
	body := `{"query":"mutation($id:String!,$input:IssueUpdateInput!){issueUpdate(id:$id,input:$input){success}}","variables":{"id":"` + issue.ID + `","input":{"stateId":"completed"}}}`
	req := httptest.NewRequest("POST", "/graphql", strings.NewReader(body))
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Method: "ldap", Subject: "alice"}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp struct {
		Data struct {
			IssueUpdate struct {
				Success bool `json:"success"`
			} `json:"issueUpdate"`
		} `json:"data"`
		Errors []map[string]any `json:"errors"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v; body=%s", err, w.Body.String())
	}
	if len(resp.Errors) != 0 || !resp.Data.IssueUpdate.Success {
		t.Fatalf("unexpected errors or failure: errors=%v body=%s", resp.Errors, w.Body.String())
	}
	events, err := h.Store.ListIssueEvents(issue.ID)
	if err != nil {
		t.Fatalf("ListIssueEvents: %v", err)
	}
	var latest models.IssueEvent
	for _, e := range events {
		if e.Kind == models.EventState {
			latest = e
		}
	}
	if latest.Actor != alice.ID {
		t.Errorf("latest state event actor = %q, want %q", latest.Actor, alice.ID)
	}
}
