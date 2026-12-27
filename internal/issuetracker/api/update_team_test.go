package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

func TestHTTPUpdateTeamSkipWeekends(t *testing.T) {
	st, mux := newAPITestServer(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}

	rec := serveAs(t, mux, http.MethodPatch, "/api/teams/"+team.ID, `{"skipWeekends":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH skipWeekends=true status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got models.Team
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !got.SkipWeekends {
		t.Fatalf("PATCH skipWeekends=true returned SkipWeekends = false")
	}

	rec = serveAs(t, mux, http.MethodPatch, "/api/teams/"+team.ID, `{"name":"Platform"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH without skipWeekends status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !got.SkipWeekends {
		t.Fatalf("PATCH without skipWeekends changed SkipWeekends, want true")
	}

	rec = serveAs(t, mux, http.MethodPatch, "/api/teams/"+team.ID, `{"skipWeekends":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH skipWeekends=false status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.SkipWeekends {
		t.Fatalf("PATCH skipWeekends=false returned SkipWeekends = true")
	}

	for _, body := range []string{
		`{"skipWeekends":"true"}`,
		`{"skipWeekends":1}`,
		`{"skipWeekends":null}`,
	} {
		rec = serveAs(t, mux, http.MethodPatch, "/api/teams/"+team.ID, body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("PATCH %s status = %d, want 400: %s", body, rec.Code, rec.Body.String())
		}
	}
}
