package api

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The Seats page shows the accounts without terminals too: what each works with, its running jobs, and when a used-up one is back.
func TestTheSeatsPageShowsProvidersWithoutTerminals(t *testing.T) {
	f := homesFlow(t)
	ctx := t.Context()
	idle := backendReq("idle")
	idle["models"] = []map[string]any{{"model": "m9"}}
	f.ok("POST", "/api/backends", idle, http.StatusCreated)
	f.ok("POST", "/api/backends", backendReq("off"), http.StatusCreated)
	f.ok("POST", "/api/backends/off/retire", map[string]any{}, http.StatusOK)
	st, err := f.st.CreateStage(ctx, store.StageSpec{Effort: f.effort, Role: "planner", Backend: "gpu", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.StartStage(ctx, st.ID, "job"); err != nil {
		t.Fatal(err)
	}
	back := time.Now().Add(time.Hour)
	if err := f.st.RestModelUntil(ctx, "idle", "m9", store.RestUsedUp, back, time.Now()); err != nil {
		t.Fatal(err)
	}

	view := decode[HomesView](t, f.ok("GET", "/api/homes", nil, http.StatusOK))
	byName := map[string]Provider{}
	for _, p := range view.Providers {
		byName[p.Name] = p
	}
	if _, shown := byName["off"]; shown || len(view.Providers) != 2 {
		t.Fatalf("providers = %+v, want gpu and idle", view.Providers)
	}
	gpu := byName["gpu"]
	slices.Sort(gpu.Models)
	if !slices.Equal(gpu.Models, []string{"m1", "m2", "m3"}) || len(gpu.Jobs) != 1 || gpu.Jobs[0].Stage != st.ID || gpu.Jobs[0].Project != "p1" {
		t.Errorf("the working provider = %+v", gpu)
	}
	if got := byName["idle"]; len(got.Models) != 0 || got.Until != back.UnixMilli() || got.Jobs == nil {
		t.Errorf("the provider that no role is given to = %+v", got)
	}
}
