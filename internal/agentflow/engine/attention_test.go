package engine

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestAttentionReleaseBlockedCarriesReason(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	st := h.st
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	if err := st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := st.CreateEffort(ctx, "t", "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.eng.noteEffort(ctx, "t", eventReleasePrepared, ef.ID, ReleaseView{Branch: "release", State: "prepared"}); err != nil {
		t.Fatal(err)
	}
	reason := "blocked for a reason"
	if err := h.eng.noteEffort(ctx, "t", eventReleaseBlocked, ef.ID, ReleaseView{Branch: "release", Reason: reason}); err != nil {
		t.Fatal(err)
	}

	rs, err := h.eng.ReleaseStatus(ctx, ef.ID)
	if err != nil || rs == nil {
		t.Fatalf("release status: %+v, %v", rs, err)
	}
	if rs.State != "blocked" || rs.Reason != reason {
		t.Fatalf("release status state=%q reason=%q, want blocked/%q", rs.State, rs.Reason, reason)
	}

	items, err := h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Effort == ef.ID && it.Kind == "release_blocked" {
			found = true
			if it.Message != reason {
				t.Fatalf("attention item message=%q, want %q", it.Message, reason)
			}
		}
	}
	if !found {
		t.Fatalf("release_blocked attention item missing: %+v", items)
	}
}
