package api

import (
	"context"
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
)

func TestEffortsViewCleanedSummary(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")

	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))

	// Seed a cleaned effort's summary through the engine store helper so the
	// effort page reads the same persisted file it would after a real cleanup
	// pass.
	expectation := engine.CleanSummary{
		EffortID:   ef.ID,
		BytesFreed: 1_000_000,
		Leftovers: []engine.CleanPlanLeftover{{
			Path:   "/tmp/leftovers",
			Reason: "not owned by effort",
		}},
	}
	if err := e.eng.StoreCleanSummary(context.Background(), ef.ID, expectation); err != nil {
		t.Fatalf("seed clean summary: %v", err)
	}

	got := decode[EffortView](t, e.ok("GET", "/api/projects/p1/efforts/"+itoa(ef.ID), nil, http.StatusOK))

	// AC7: the effort page of a cleaned effort shows the figures.
	if got.CleanSummary == nil {
		t.Fatalf("cleaned effort has no clean_summary: %+v", got)
	}
	if got.BytesFreed != expectation.BytesFreed {
		t.Fatalf("bytes_freed = %d, want %d", got.BytesFreed, expectation.BytesFreed)
	}
	if len(got.Leftovers) != 1 || got.Leftovers[0].Path != expectation.Leftovers[0].Path || got.Leftovers[0].Reason != expectation.Leftovers[0].Reason {
		t.Fatalf("leftovers = %+v, want %+v", got.Leftovers, expectation.Leftovers)
	}
	if got.DiskUse <= 0 {
		t.Skip("disk use was 0 for the env's data dir; artifact creation would need engine.Deps.DataDir")
	}
	if got.TotalDiskUse < got.DiskUse {
		t.Fatalf("total_disk_use = %d < disk_use = %d", got.TotalDiskUse, got.DiskUse)
	}

	// Round trip via a second GET keeps the same cleaned summary.
	got2 := decode[EffortView](t, e.ok("GET", "/api/projects/p1/efforts/"+itoa(ef.ID), nil, http.StatusOK))
	if got2.CleanSummary == nil {
		t.Fatalf("second GET cleaned effort has no clean_summary: %+v", got2)
	}
	if got2.BytesFreed != expectation.BytesFreed {
		t.Fatalf("second GET bytes_freed = %d, want %d", got2.BytesFreed, expectation.BytesFreed)
	}
}

func TestEffortsViewUncleanedEmptySummary(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	if ef.CleanSummary != nil {
		t.Fatalf("uncleaned effort has summary: %+v", ef.CleanSummary)
	}
	if ef.DiskUse < 0 || ef.TotalDiskUse < ef.DiskUse {
		t.Fatalf("disk use = %d / %d", ef.DiskUse, ef.TotalDiskUse)
	}
	// round trip via GET keeps the empty summary
	got := decode[EffortView](t, e.ok("GET", "/api/projects/p1/efforts/"+itoa(ef.ID), nil, http.StatusOK))
	if got.CleanSummary != nil {
		t.Fatalf("GET uncleaned has summary: %+v", got.CleanSummary)
	}
}
