package engine

import (
	"slices"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestBulkCoordinatorAppendMaintainsConfiguredDispatchOrder(t *testing.T) {
	h := newDispHarness(t)
	h.project(t, "demo")
	h.addBackend("pool", 3, false, false, "beam", "first", "second", "claude-sonnet-5-5", "sonnet")
	project, err := h.st.GetProject(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	pick := func(want string) {
		t.Helper()
		p, why, err := h.eng.pickCoordinator(t.Context(), project)
		if err != nil || p.Model != want {
			t.Fatalf("dispatch picked %+v, reason %q err %v, want %q", p, why, err, want)
		}
	}
	appendTo := func(scope, model, want string) {
		t.Helper()
		r, err := h.st.AppendRoleCandidate(t.Context(), "owner", scope, store.CandidateRef{Backend: "pool", Model: model}, []string{"coordinator"}, false)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]string{"added": r.Added, "present": r.Present, "skipped": r.Skipped}
		if !slices.Equal(out[want], []string{"coordinator"}) {
			t.Fatalf("append %q scope %q got %+v, want %s", model, scope, r, want)
		}
	}
	order := func(scope string, want ...string) {
		t.Helper()
		sn, err := h.st.Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range sn.Candidates {
			if c.Role == "coordinator" && c.Scope == scope {
				if c.Position != len(got) {
					t.Fatalf("unexpected row position %+v after %v", c, got)
				}
				got = append(got, c.Model)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("stored %s %v, want %v", scope, got, want)
		}
	}
	pick("")
	appendTo("", "claude-sonnet-5-5", "skipped")
	appendTo("", "sonnet", "skipped")
	order("global")
	pick("")
	appendTo("", "first", "added")
	order("global", "first")
	pick("first")
	// A Beam explicitly configured by the operator has priority over later appends.
	h.candidates("global", "", "coordinator", "pool/beam")
	appendTo("", "first", "added")
	appendTo("", "beam", "present")
	order("global", "beam", "first")
	pick("beam")
	appendTo("demo", "beam", "present")
	order("project")
	appendTo("demo", "second", "added")
	appendTo("demo", "second", "present")
	order("global", "beam", "first")
	order("project", "beam", "first", "second")
	pick("beam")
}
