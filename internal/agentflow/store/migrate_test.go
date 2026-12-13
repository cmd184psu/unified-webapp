package store

import (
	"path/filepath"
	"testing"
)

// TestMigration84InsertsLintModeWarn checks that migration 84 seeds the
// lint_mode setting with its default value of "warn" when upgrading a
// database that predates it.
func TestMigration84InsertsLintModeWarn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agentflow.db")

	s1, err := openWith(path, migrations[:83])
	if err != nil {
		t.Fatal(err)
	}
	if v := schemaVersion(t, s1.db); v != 83 {
		t.Fatalf("base database at version %d, want 83", v)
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

	var value string
	if err := s2.db.QueryRow(`SELECT value FROM settings WHERE key = 'lint_mode'`).Scan(&value); err != nil {
		t.Fatalf("read lint_mode: %v", err)
	}
	if value != "warn" {
		t.Fatalf("lint_mode = %q, want warn", value)
	}
}
