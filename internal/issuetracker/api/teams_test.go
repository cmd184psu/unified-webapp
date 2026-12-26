package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

func listTeamSkipWeekends(t *testing.T, mux *http.ServeMux, id string) bool {
	t.Helper()
	rec := serveAs(t, mux, http.MethodGet, "/api/teams", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/teams status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var teams []models.Team
	if err := json.Unmarshal(rec.Body.Bytes(), &teams); err != nil {
		t.Fatalf("decode GET /api/teams: %v", err)
	}
	for _, team := range teams {
		if team.ID == id {
			return team.SkipWeekends
		}
	}
	t.Fatalf("team %s missing from GET /api/teams", id)
	return false
}

func patchTeam(t *testing.T, mux *http.ServeMux, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	return serveAs(t, mux, http.MethodPatch, "/api/teams/"+id, body)
}

func TestTeamPatchSkipWeekends(t *testing.T) {
	st, mux := newAPITestServer(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	if listTeamSkipWeekends(t, mux, team.ID) {
		t.Fatalf("new team skipWeekends = true, want false")
	}

	rec := patchTeam(t, mux, team.ID, `{"skipWeekends":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH skipWeekends true status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var patched models.Team
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode PATCH response: %v", err)
	}
	if !patched.SkipWeekends {
		t.Fatalf("PATCH skipWeekends true response skipWeekends = false, want true")
	}
	if !listTeamSkipWeekends(t, mux, team.ID) {
		t.Fatalf("GET /api/teams skipWeekends = false, want true")
	}

	rec = patchTeam(t, mux, team.ID, `{"name":"New"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH name status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var renamed models.Team
	if err := json.Unmarshal(rec.Body.Bytes(), &renamed); err != nil {
		t.Fatalf("decode PATCH name response: %v", err)
	}
	if !renamed.SkipWeekends {
		t.Fatalf("PATCH name response skipWeekends = false, want unchanged true")
	}
	if !listTeamSkipWeekends(t, mux, team.ID) {
		t.Fatalf("GET after PATCH name skipWeekends = false, want unchanged true")
	}

	rec = patchTeam(t, mux, team.ID, `{"skipWeekends":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH skipWeekends false status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var cleared models.Team
	if err := json.Unmarshal(rec.Body.Bytes(), &cleared); err != nil {
		t.Fatalf("decode PATCH false response: %v", err)
	}
	if cleared.SkipWeekends {
		t.Fatalf("PATCH skipWeekends false response skipWeekends = true, want false")
	}
	if listTeamSkipWeekends(t, mux, team.ID) {
		t.Fatalf("GET after PATCH skipWeekends false = true, want false")
	}

	badBodies := []string{`{"skipWeekends":"true"}`, `{"skipWeekends":null}`, `{"skipWeekends":1}`}
	for _, body := range badBodies {
		rec = patchTeam(t, mux, team.ID, body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("PATCH %s status = %d, want 400: %s", body, rec.Code, rec.Body.String())
		}
		if listTeamSkipWeekends(t, mux, team.ID) {
			t.Fatalf("GET after rejected PATCH %s skipWeekends = true, want unchanged false", body)
		}
	}
}
