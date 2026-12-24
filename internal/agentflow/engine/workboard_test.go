package engine

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestWorkBoardHasACardForEachSetOfRequirements(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, true)
	repo := t.TempDir()
	gitT(t, repo, "init", "-q")
	if err := f.st.CreateProject(ctx, "t", store.Project{Slug: "empty", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	gitT(t, other, "init", "-q")
	if err := f.st.CreateProject(ctx, "t", store.Project{Slug: "other", RepoPath: other, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	later, err := f.st.CreateEffort(ctx, "t", "other", "later", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.SetUpNext(ctx, "t", []int64{later.ID, f.effort}); err != nil {
		t.Fatal(err)
	}
	b, err := f.eng.WorkBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Cards) != 3 || b.Cards[0].Project != "empty" || b.Cards[0].Effort != 0 {
		t.Fatalf("cards = %+v, want the empty project and two efforts", b.Cards)
	}
	if b.Cards[1].Effort != later.ID || b.Cards[2].Effort != f.effort {
		t.Errorf("order = %d, %d; want the owner's: %d first", b.Cards[1].Effort, b.Cards[2].Effort, later.ID)
	}
	if len(b.Needs) != 0 {
		t.Errorf("needs = %+v, want none", b.Needs)
	}
}

func TestWorkBoardNamesTheQuestionsThatWait(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, true)
	planning := model.EffortPlanning
	if _, err := f.st.UpdateEffort(ctx, "t", f.effort, store.EffortPatch{Status: &planning}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.AddQuestions(ctx, f.effort, 1, 1, "planner", []model.FRDQuestion{{Kind: "unclear", Problem: "which?"}}); err != nil {
		t.Fatal(err)
	}
	b, err := f.eng.WorkBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Needs) != 1 || b.Needs[0].Kind != NeedAnswers || b.Needs[0].Effort != f.effort {
		t.Fatalf("needs = %+v, want the question", b.Needs)
	}
	if c := b.Cards[0]; c.Phase != PhaseQuestions || len(c.Needs) != 1 {
		t.Errorf("card = %+v, want the questions phase", c)
	}
}
