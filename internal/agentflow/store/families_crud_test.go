package store

import (
	"errors"
	"testing"
)

// TestFamilyRenameFollowsLabels: renaming a family moves its labels.
func TestFamilyRenameFollowsLabels(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateBackend(ctx, "t", goodBackend("b")); err != nil {
		t.Fatal(err)
	}
	// the family exists because the owner added it
	if err := s.AddFamily(ctx, "t", "claude"); err != nil {
		t.Fatal(err)
	}
	// label the model with an existing family
	if _, err := s.db.Exec(`UPDATE backend_models SET family = 'claude' WHERE backend = 'b' AND model = 'free-model'`); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameFamily(ctx, "t", "claude", "claude-renamed"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	// old name gone, new present
	names, err := s.ListFamilies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hasOld, hasNew := false, false
	for _, f := range names {
		if f.Name == "claude" {
			hasOld = true
		}
		if f.Name == "claude-renamed" {
			hasNew = true
		}
	}
	if hasOld || !hasNew {
		t.Fatalf("rename did not update list: %v", names)
	}
	var fam string
	if err := s.db.QueryRow(`SELECT family FROM backend_models WHERE backend = 'b' AND model = 'free-model'`).Scan(&fam); err != nil {
		t.Fatal(err)
	}
	if fam != "claude-renamed" {
		t.Fatalf("label = %q, want claude-renamed", fam)
	}
}

// TestFamilyDeleteRefusedUntilConfirmed: a delete in use is refused, then
// clears labels only after confirmation.
func TestFamilyDeleteRefusedUntilConfirmed(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateBackend(ctx, "t", goodBackend("b")); err != nil {
		t.Fatal(err)
	}
	// the family exists because the owner added it
	if err := s.AddFamily(ctx, "t", "mistral"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE backend_models SET family = 'mistral' WHERE backend = 'b' AND model = 'free-model'`); err != nil {
		t.Fatal(err)
	}
	err := s.DeleteFamily(ctx, "t", "mistral", false)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("refused delete = %v, want ErrConflict", err)
	}
	var fam string
	if err := s.db.QueryRow(`SELECT family FROM backend_models WHERE backend = 'b' AND model = 'free-model'`).Scan(&fam); err != nil {
		t.Fatal(err)
	}
	if fam != "mistral" {
		t.Fatalf("label changed on refused delete: %q", fam)
	}
	if err := s.DeleteFamily(ctx, "t", "mistral", true); err != nil {
		t.Fatalf("confirmed delete: %v", err)
	}
	if err := s.db.QueryRow(`SELECT family FROM backend_models WHERE backend = 'b' AND model = 'free-model'`).Scan(&fam); err != nil {
		t.Fatal(err)
	}
	if fam != "" {
		t.Fatalf("label not cleared: %q", fam)
	}
	names, _ := s.ListFamilies(ctx)
	for _, f := range names {
		if f.Name == "mistral" {
			t.Fatalf("family still listed after delete")
		}
	}
}

// TestFamilyLoaderReturnsLabelMap: the loader returns labels keyed by backend/model.
func TestFamilyLoaderReturnsLabelMap(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateBackend(ctx, "t", goodBackend("b")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE backend_models SET family = 'gemma' WHERE backend = 'b' AND model = 'free-model'`); err != nil {
		t.Fatal(err)
	}
	labels, err := s.LoadFamilies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if labels["b"]["free-model"] != "gemma" {
		t.Fatalf("loader = %v", labels)
	}
}
