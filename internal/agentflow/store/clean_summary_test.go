package store

import (
	"context"
	"errors"
	"testing"
)

func TestCleanSummaryStorePutGet(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)

	if _, err := s.GetEffortCleanSummary(ctx, 7); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing summary err = %v, want ErrNotFound", err)
	}
	if err := s.SaveEffortCleanSummary(ctx, 7, []byte(`{"effort_id":7,"bytes_freed":1}`), 100); err != nil {
		t.Fatalf("save: %v", err)
	}
	body, err := s.GetEffortCleanSummary(ctx, 7)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if string(body) != `{"effort_id":7,"bytes_freed":1}` {
		t.Fatalf("body = %q", body)
	}
	// Saving again replaces the row.
	if err := s.SaveEffortCleanSummary(ctx, 7, []byte(`{"effort_id":7,"bytes_freed":2}`), 200); err != nil {
		t.Fatalf("replace: %v", err)
	}
	body, err = s.GetEffortCleanSummary(ctx, 7)
	if err != nil || string(body) != `{"effort_id":7,"bytes_freed":2}` {
		t.Fatalf("replaced body = %q, err = %v", body, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM effort_clean_summaries WHERE effort = 7`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows for effort 7 = %d, err = %v", n, err)
	}
}

// TestMigration89CreatesCleanSummaryTable upgrades a pre-migration build and
// checks the new table is usable.
func TestMigration89CreatesCleanSummaryTable(t *testing.T) {
	path := t.TempDir() + "/agentflow.db"
	s1, err := openWith(path, migrations[:88])
	if err != nil {
		t.Fatal(err)
	}
	s1.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer s2.Close()
	if v := schemaVersion(t, s2.db); v != len(migrations) {
		t.Fatalf("version = %d, want %d", v, len(migrations))
	}
	if err := s2.SaveEffortCleanSummary(context.Background(), 1, []byte(`{}`), 1); err != nil {
		t.Fatalf("save after migration: %v", err)
	}
}
