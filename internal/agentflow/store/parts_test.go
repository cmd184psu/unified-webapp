package store

import (
	"testing"
)

func TestStartedChildEffortsStartedChild(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ef, err := s.CreateEffort(ctx, "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddFRDParts(ctx, "t", ef.ID, []FRDPart{{N: 2, Title: "part", JSON: []byte(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkFRDPartStarted(ctx, "t", ef.ID, 2, 77); err != nil {
		t.Fatal(err)
	}
	got, err := s.StartedChildEfforts(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("expected non-nil slice")
	}
	if len(got) != 1 || got[0] != 77 {
		t.Fatalf("got = %v, want [77]", got)
	}
}

func TestStartedChildEffortsZeroChild(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ef, err := s.CreateEffort(ctx, "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddFRDParts(ctx, "t", ef.ID, []FRDPart{{N: 2, Title: "part", JSON: []byte(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.StartedChildEfforts(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("expected non-nil slice")
	}
	if len(got) != 0 {
		t.Fatalf("got = %v, want empty", got)
	}
}

func TestStartedChildEffortsTwoChildren(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ef, err := s.CreateEffort(ctx, "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddFRDParts(ctx, "t", ef.ID, []FRDPart{
		{N: 2, Title: "a", JSON: []byte(`{}`)},
		{N: 3, Title: "b", JSON: []byte(`{}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkFRDPartStarted(ctx, "t", ef.ID, 2, 10); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkFRDPartStarted(ctx, "t", ef.ID, 3, 20); err != nil {
		t.Fatal(err)
	}
	got, err := s.StartedChildEfforts(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != 10 || got[1] != 20 {
		t.Fatalf("got = %v, want [10 20]", got)
	}
}

func TestStartedChildEffortsMixedZeroAndStarted(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ef, err := s.CreateEffort(ctx, "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddFRDParts(ctx, "t", ef.ID, []FRDPart{
		{N: 2, Title: "a", JSON: []byte(`{}`)},
		{N: 3, Title: "b", JSON: []byte(`{}`)},
		{N: 4, Title: "c", JSON: []byte(`{}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkFRDPartStarted(ctx, "t", ef.ID, 2, 10); err != nil {
		t.Fatal(err)
	}
	// part 3 stays zero
	if err := s.MarkFRDPartStarted(ctx, "t", ef.ID, 4, 30); err != nil {
		t.Fatal(err)
	}
	got, err := s.StartedChildEfforts(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != 10 || got[1] != 30 {
		t.Fatalf("got = %v, want [10 30]", got)
	}
}

func TestStartedChildEffortsOrderingByPartNumber(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ef, err := s.CreateEffort(ctx, "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddFRDParts(ctx, "t", ef.ID, []FRDPart{
		{N: 2, Title: "a", JSON: []byte(`{}`)},
		{N: 3, Title: "b", JSON: []byte(`{}`)},
	}); err != nil {
		t.Fatal(err)
	}
	// mark higher part first with lower id, lower part with higher id
	if err := s.MarkFRDPartStarted(ctx, "t", ef.ID, 3, 5); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkFRDPartStarted(ctx, "t", ef.ID, 2, 9); err != nil {
		t.Fatal(err)
	}
	got, err := s.StartedChildEfforts(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != 9 || got[1] != 5 {
		t.Fatalf("got = %v, want [9 5] (ordered by part number)", got)
	}
}

func TestStartedChildEffortsUnknownEffort(t *testing.T) {
	s, _ := openTemp(t)
	got, err := s.StartedChildEfforts(ctx, 999)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got = %v, want empty", got)
	}
}
