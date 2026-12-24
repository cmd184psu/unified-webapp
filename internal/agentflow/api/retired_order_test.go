package api

import (
	"reflect"
	"testing"
)

func TestProjectCandidateReorderPreservesRetiredFallback(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("science")
	e.addProject("other")
	for _, b := range []string{"old", "codex"} {
		e.ok("POST", "/api/backends", backendReq(b), 201)
	}
	role := "/api/projects/science/candidates/worker"
	old := map[string]string{"backend": "old", "model": "m1"}
	sol := map[string]string{"backend": "codex", "model": "m1"}
	paid := map[string]string{"backend": "codex", "model": "m2"}
	oldPaid := map[string]string{"backend": "old", "model": "m2"}
	body := func(m ...map[string]string) map[string]any { return map[string]any{"candidates": m} }
	e.ok("PUT", role, body(old, sol), 200)
	e.ok("POST", "/api/backends/old/retire", map[string]bool{"cancel_running": false}, 200)
	original := decode[[]CandidateView](t, e.ok("GET", "/api/candidates", nil, 200))
	if len(original) != 2 {
		t.Fatalf("fixture candidates: %+v", original)
	}
	e.ok("PUT", role, body(sol, old), 200)
	e.ok("PUT", role, body(sol, old), 200)
	// Neither another scope nor a membership change may reuse the exception.
	for _, path := range []string{"/api/candidates/worker", "/api/projects/other/candidates/worker", "/api/projects/science/candidates/reviewer"} {
		e.field("PUT", path, body(sol, old), "candidates[1]")
	}
	e.field("PUT", role, body(sol, old, paid), "candidates[1]")
	e.field("PUT", role, body(paid, old), "candidates[1]")
	e.field("PUT", role, body(oldPaid, sol), "candidates[0]")
	e.field("PUT", role, body(old, old), "candidates[1]")
	e.field("POST", "/api/projects/science/candidates/append", map[string]any{"backend": "codex", "model": "m2", "roles": []string{"worker"}}, "paid_opt_in")
	got := decode[[]CandidateView](t, e.ok("GET", "/api/candidates", nil, 200))
	original[0], original[1] = original[1], original[0]
	original[0].Position, original[1].Position = 0, 1
	if !reflect.DeepEqual(got, original) {
		t.Fatalf("stored candidates = %+v; want %+v", got, original)
	}
	snap, err := e.st.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if active := snap.CandidatesFor("worker", "science"); len(active) != 1 || active[0].Backend != "codex" {
		t.Fatalf("eligible candidates while old is retired: %+v", active)
	}
	// Removing a retired entry still works. It cannot subsequently be added.
	e.ok("PUT", role, body(sol), 200)
	e.field("PUT", role, body(sol, old), "candidates[1]")
}
