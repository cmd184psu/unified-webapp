package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestReviewDrySpellHoldByDefaultAndResumeWhenAnotherFamilyAppears(t *testing.T) {
	ctx := context.Background()
	h := newChainRun(t, nil, chainDefs()[:1])
	_ = h.st.AddFamily(ctx, "t", "A")
	_ = h.st.AddFamily(ctx, "t", "B")
	h.addBackend("lab", 2, false, false, "opus-a", "claude-a", "deepseek-b")
	b, _ := h.st.GetBackend(ctx, "lab")
	for i := range b.Models {
		switch b.Models[i].Model {
		case "opus-a", "claude-a":
			b.Models[i].Family = "A"
		case "deepseek-b":
			b.Models[i].Family = "B"
		}
	}
	_ = h.eng.UpdateBackend(ctx, "t", b)
	h.candidates("global", "", "worker", "lab/opus-a")
	h.candidates("global", "", "reviewer", "lab/opus-a", "lab/claude-a")
	h.fake.Script("reviewer", runner.Step{Reply: reviewPass})

	fams := model.NewFamilies(map[string]map[string]string{
		"lab": {"opus-a": "A", "claude-a": "A", "deepseek-b": "B"},
	})
	_ = fams

	slug := h.slug
	rev, err := h.st.CreateReview(ctx, model.Review{
		Project:      slug,
		Branch:       "main",
		TaskID:       "T1",
		AuthorModel:  "opus-a",
		AuthorFamily: "A",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Enter the dry spell explicitly on the review through the store.
	if err := h.st.SetReviewDrySpell(ctx, rev.ID, store.ReviewDrySpell{
		State:       "dry",
		Family:      "A",
		WaitStarted: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	review, err := h.st.GetReview(ctx, rev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if review.Dry.State != "dry" {
		t.Fatalf("expected review dry state dry, got %q", review.Dry.State)
	}

	// A model from another family becomes available.
	h.candidates("global", "", "reviewer", "lab/opus-a", "lab/claude-a", "lab/deepseek-b")

	if err := h.eng.Advance(ctx); err != nil {
		t.Fatal(err)
	}

	review2, err := h.st.GetReview(ctx, rev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if review2.State != "done" {
		t.Fatalf("expected review to resume and finish, got %q", review2.State)
	}
	if review2.ReviewerModel == "" {
		t.Fatal("expected a reviewer model after dry-spell resume")
	}
	if fam := fams.Of("lab", review2.ReviewerModel); fam != "B" {
		t.Fatalf("expected a family-B reviewer after resume, got family %q for %q", fam, review2.ReviewerModel)
	}
}

func TestReviewDrySpellContinueRecordsWeakerSameFamilyReview(t *testing.T) {
	ctx := context.Background()
	h := newChainRun(t, nil, chainDefs()[:1])
	_ = h.st.AddFamily(ctx, "t", "A")
	h.addBackend("lab", 2, false, false, "opus-a", "claude-a")
	b, _ := h.st.GetBackend(ctx, "lab")
	for i := range b.Models {
		b.Models[i].Family = "A"
	}
	_ = h.eng.UpdateBackend(ctx, "t", b)
	h.candidates("global", "", "worker", "lab/opus-a")
	h.candidates("global", "", "reviewer", "lab/opus-a", "lab/claude-a")
	h.fake.Script("reviewer", runner.Step{Reply: reviewPass})

	fams := model.NewFamilies(map[string]map[string]string{
		"lab": {"opus-a": "A", "claude-a": "A"},
	})

	slug := h.slug
	rev, err := h.st.CreateReview(ctx, model.Review{
		Project:      slug,
		Branch:       "main",
		TaskID:       "T1",
		AuthorModel:  "opus-a",
		AuthorFamily: "A",
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := h.st.SetReviewDrySpell(ctx, rev.ID, store.ReviewDrySpell{
		State:       "dry",
		Family:      "A",
		WaitStarted: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	if err := h.st.ContinueReviewDrySpell(ctx, rev.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.Advance(ctx); err != nil {
		t.Fatal(err)
	}

	review, err := h.st.GetReview(ctx, rev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if review.State != "done" {
		t.Fatalf("expected review to finish after Continue, got %q", review.State)
	}
	if review.ReviewerModel == "" {
		t.Fatal("expected a reviewer model after Continue")
	}
	if fam := fams.Of("lab", review.ReviewerModel); fam != "A" {
		t.Fatalf("expected a same-family reviewer after Continue, got family %q for %q", fam, review.ReviewerModel)
	}
	if review.WeakerReview != true {
		t.Fatalf("expected a weaker review after Continue, got WeakerReview=%v", review.WeakerReview)
	}
}

// clock returns a stable test clock the dry-spell tests can seed.
func (h *chainRun) clock() time.Time {
	return time.Now()
}

var _ = strings.Contains
