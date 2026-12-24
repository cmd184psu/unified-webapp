package store

import (
	"errors"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// A question keeps its lines and its proposed wording, is answered once, and can come back with new wording.
func TestQuestions(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")
	e := newEffort(t, s, "p")
	in := []model.FRDQuestion{{
		Kind: "conflict", Problem: "p1",
		Lines:   []model.QuotedLine{{Requirement: "3.1", Text: "7 days"}},
		Changes: []model.LineChange{{Requirement: "3.1", Text: "14 days"}},
	}, {Kind: "missing", Problem: "p2"}}
	if err := s.AddQuestions(ctx, e.ID, 4, 2, "planner", in); err != nil {
		t.Fatal(err)
	}
	qs, err := s.ListQuestions(ctx, e.ID)
	if err != nil || len(qs) != 2 {
		t.Fatalf("questions = %+v (%v)", qs, err)
	}
	q := qs[0]
	if q.State != QuestionOpen || q.Stage != 4 || q.FRDRevision != 2 || q.Lines[0].Text != "7 days" || q.Changes[0].Text != "14 days" || qs[1].Lines == nil {
		t.Errorf("first question = %+v, second lines %v", q, qs[1].Lines)
	}
	if err := s.AnswerQuestion(ctx, "alice", q.ID, QuestionRewording, "two weeks", 9); err != nil {
		t.Fatal(err)
	}
	if err := s.AnswerQuestion(ctx, "alice", q.ID, QuestionAgreed, "", 0); !errors.Is(err, ErrConflict) {
		t.Errorf("a second answer = %v, want a conflict", err)
	}
	if err := s.ReproposeQuestion(ctx, q.ID, 3, []model.LineChange{{Requirement: "3.1", Text: "two weeks"}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetQuestion(ctx, q.ID)
	if err != nil || got.State != QuestionOpen || got.FRDRevision != 3 || got.Changes[0].Text != "two weeks" || got.Answer != "two weeks" {
		t.Errorf("after new wording = %+v (%v)", got, err)
	}
	if err := s.AnswerQuestion(ctx, "alice", q.ID, QuestionAgreed, "", 0); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.GetQuestion(ctx, q.ID); got.State != QuestionAgreed || got.AnsweredBy != "alice" || got.Answered == 0 {
		t.Errorf("agreed question = %+v", got)
	}
	if _, err := s.GetQuestion(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing question = %v", err)
	}
}
