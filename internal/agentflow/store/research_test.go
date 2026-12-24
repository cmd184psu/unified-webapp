package store

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestAResearchTaskKeepsWhatItIs(t *testing.T) {
	s, effort := groupQueue(t)
	notes := t.TempDir()
	question := model.TaskDef{Key: "Q1", Title: "How do prices work?", Prompt: "p", Acceptance: []string{"a"},
		FilesTouched: []string{"notes/prices.md"}, Kind: model.KindResearch, Read: []string{notes}}
	if err := s.AddTasks(ctx, "t", effort, []model.TaskDef{question}, "x", nil); err != nil {
		t.Fatal(err)
	}
	got := taskOf(t, s, effort, "Q1")
	if !got.IsResearch() || !reflect.DeepEqual(got.Read, []string{notes}) {
		t.Errorf("Q1 = %q reads %v", got.Kind, got.Read)
	}
	if plain := taskOf(t, s, effort, "T1"); plain.IsResearch() || plain.Read != nil {
		t.Errorf("T1 = %q reads %v", plain.Kind, plain.Read)
	}
	question.Title, question.Kind, question.Read = "Prices", "", nil // a page may leave them out
	if _, err := s.EditTask(ctx, "t", effort, question); err != nil {
		t.Fatal(err)
	}
	if got := taskOf(t, s, effort, "Q1"); got.Title != "Prices" || !got.IsResearch() || len(got.Read) != 1 {
		t.Errorf("Q1 after an edit = %q %q reads %v", got.Title, got.Kind, got.Read)
	}
}

func researchSetup(t *testing.T) model.ResearchSetup {
	t.Helper()
	root := t.TempDir()
	read, barred := filepath.Join(root, "notes"), filepath.Join(root, "original")
	for _, dir := range []string{read, barred} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tool := model.ResearchTool{Name: "ghidra", Use: "Run show.sh with an address.", Show: `show.sh "$FILE" $ADDRESSES`}
	return model.ResearchSetup{Tools: []model.ResearchTool{tool}, Read: []string{read}, Barred: []string{barred}}
}

func TestAProjectKeepsItsResearchSetup(t *testing.T) {
	s, _ := openTemp(t)
	want := researchSetup(t)
	p := Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local", Research: want}
	if err := s.CreateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProject(ctx, "p")
	if err != nil || !reflect.DeepEqual(got.Research, want) {
		t.Fatalf("after creating: %+v, %v", got.Research, err)
	}
	got.Research.Tools = nil
	if err := s.UpdateProject(ctx, "t", got); err != nil {
		t.Fatal(err)
	}
	if got, err = s.GetProject(ctx, "p"); err != nil || len(got.Research.Tools) != 0 || len(got.Research.Read) != 1 {
		t.Errorf("after a change: %+v, %v", got.Research, err)
	}
}

func TestAResearchSetupThatCannotWorkIsRefused(t *testing.T) {
	good := researchSetup(t)
	tool := good.Tools[0]
	cases := []struct {
		name, field string
		setup       model.ResearchSetup
	}{
		{"tool without a name", "research.tools[0].name", model.ResearchSetup{Tools: []model.ResearchTool{{Use: "x"}}}},
		{"tool nobody can use", "research.tools[0].use", model.ResearchSetup{Tools: []model.ResearchTool{{Name: "x"}}}},
		{"same tool twice", "research.tools[1].name", model.ResearchSetup{Tools: []model.ResearchTool{tool, tool}}},
		{"part of a path", "research.read[0]", model.ResearchSetup{Read: []string{"notes"}}},
		{"no such folder", "research.read[0]", model.ResearchSetup{Read: []string{"/no/such/folder"}}},
		{"no such barred folder", "research.barred[0]", model.ResearchSetup{Barred: []string{"/no/such/folder"}}},
		{"both allowed and barred", "research.read[0]", model.ResearchSetup{Read: good.Read, Barred: good.Read}},
	}
	s, _ := openTemp(t)
	for _, c := range cases {
		err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local", Research: c.setup})
		if err == nil || !strings.Contains(err.Error(), c.field) {
			t.Errorf("%s: %v, want a complaint about %s", c.name, err, c.field)
		}
	}
}
