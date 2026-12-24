package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// familiesSeededWant is the set of family names seeded by migration 77.
var familiesSeededWant = []string{
	"claude", "cohere", "deepseek", "gemma", "glm", "gpt-oss", "granite",
	"kimi", "llama", "minimax", "mistral", "nemotron", "openai", "phi", "qwen",
}

// TestMigration77CreatesFamiliesTableAndSeedsNames migrates a copy of an
// existing (version 76) database file and checks the new families table, the
// backend_models.family column with its empty default, and that migration 83
// removed the names migration 77 seeded: the prefix table is gone, so no family
// exists until a model references it or the owner adds it.
func TestMigration77CreatesFamiliesTableAndSeedsNames(t *testing.T) {
	srcDir := t.TempDir()
	base := filepath.Join(srcDir, "agentflow.db")
	s1, err := openWith(base, migrations[:76])
	if err != nil {
		t.Fatal(err)
	}
	if v := schemaVersion(t, s1.db); v != 76 {
		t.Fatalf("base database at version %d, want 76", v)
	}

	repo := mkRepo(t)
	for _, q := range []string{
		`INSERT INTO backends (name, host, api_type, hosted, paid, slots, retired, created, updated) VALUES ('b', 'http://localhost:11434', 'ollama', 0, 0, 1, 0, 1, 1)`,
		`INSERT INTO backend_models (backend, model, paid) VALUES ('b', 'm', 0)`,
		`INSERT INTO projects (slug, repo_path, model_scope, created, updated) VALUES ('p', '` + repo + `', 'local', 1, 1)`,
	} {
		if _, err := s1.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s1.Close()

	// Copy the existing database file (and any sidecar files) before migrating.
	dstDir := t.TempDir()
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		body, err := os.ReadFile(filepath.Join(srcDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dstDir, e.Name()), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dst := filepath.Join(dstDir, "agentflow.db")

	s2, err := Open(dst)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer s2.Close()

	if v := schemaVersion(t, s2.db); v != len(migrations) {
		t.Fatalf("version = %d, want %d", v, len(migrations))
	}

	// backend_models.family column exists with an empty default; the migrated
	// row keeps the empty default.
	var family string
	if err := s2.db.QueryRow(`SELECT family FROM backend_models WHERE backend = 'b' AND model = 'm'`).Scan(&family); err != nil {
		t.Fatalf("read family column: %v", err)
	}
	if family != "" {
		t.Fatalf("family default = %q, want empty", family)
	}

	// Check the column default via table_info.
	var found bool
	var dflt sql.NullString
	r2, err := s2.db.Query(`PRAGMA table_info(backend_models)`)
	if err != nil {
		t.Fatal(err)
	}
	for r2.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var d sql.NullString
		var pk int
		if err := r2.Scan(&cid, &name, &ctype, &notnull, &d, &pk); err != nil {
			t.Fatal(err)
		}
		if name == "family" {
			found = true
			dflt = d
		}
	}
	r2.Close()
	if !found {
		t.Fatal("backend_models.family column missing")
	}
	if !dflt.Valid || dflt.String != "''" {
		t.Fatalf("family column default = %v, want ''", dflt)
	}

	// migration 83 removed every seeded name no model references.
	rows, err := s2.db.Query(`SELECT name FROM families ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		for _, seeded := range familiesSeededWant {
			if n == seeded {
				t.Fatalf("seeded family %q survived migration 83", n)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s2.db.QueryRow(`SELECT COUNT(*) FROM families`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("families count = %d, want 0", n)
	}
}

// TestMigration77PreservesExistingFamilyRow checks migration 83 removes a
// pre-existing seeded row too: no model references it, so the old name is gone.
func TestMigration77PreservesExistingFamilyRow(t *testing.T) {
	srcDir := t.TempDir()
	base := filepath.Join(srcDir, "agentflow.db")
	s1, err := openWith(base, migrations[:76])
	if err != nil {
		t.Fatal(err)
	}
	if v := schemaVersion(t, s1.db); v != 76 {
		t.Fatalf("base database at version %d, want 76", v)
	}
	// pre-create families table with one row before migration 77
	if _, err := s1.db.Exec(`CREATE TABLE families (name TEXT PRIMARY KEY, created INTEGER NOT NULL, updated INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s1.db.Exec(`INSERT INTO families (name, created, updated) VALUES ('claude', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	s1.Close()

	dstDir := t.TempDir()
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		body, err := os.ReadFile(filepath.Join(srcDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dstDir, e.Name()), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dst := filepath.Join(dstDir, "agentflow.db")

	s2, err := Open(dst)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer s2.Close()

	var created, updated int64
	err = s2.db.QueryRow(`SELECT created, updated FROM families WHERE name = 'claude'`).Scan(&created, &updated)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("claude row = %v, want gone", err)
	}

	var n int
	if err := s2.db.QueryRow(`SELECT COUNT(*) FROM families`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("families count = %d, want 0", n)
	}
}

// TestStoreFamiliesResolverBehavior checks store labels resolve through the
// model resolver: a label wins, otherwise the model name; Beam on two
// backends is one family.
func TestStoreFamiliesResolverBehavior(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateBackend(ctx, "t", goodBackend("b")); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateBackend(ctx, "t", goodBackend("b2")); err != nil {
		t.Fatal(err)
	}
	// a model with no label resolves to its own name
	labels, err := s.LoadFamilies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := model.NewFamilies(labels).Of("b", "free-model"); got != "free-model" {
		t.Fatalf("Of unlabeled = %q, want free-model", got)
	}
	// setting a label changes the resolver result
	if _, err := s.db.Exec(`UPDATE backend_models SET family = 'beam' WHERE backend = 'b' AND model = 'free-model'`); err != nil {
		t.Fatal(err)
	}
	labels2, err := s.LoadFamilies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := model.NewFamilies(labels2).Of("b", "free-model"); got != "beam" {
		t.Fatalf("Of labeled = %q, want beam", got)
	}
	// Beam on two backends is one family
	for _, b := range []string{"b", "b2"} {
		if _, err := s.db.Exec(`UPDATE backend_models SET family = 'beam' WHERE backend = ? AND model = 'free-model'`, b); err != nil {
			t.Fatal(err)
		}
	}
	labels3, err := s.LoadFamilies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f := model.NewFamilies(labels3)
	if f.Of("b", "free-model") != f.Of("b2", "free-model") {
		t.Error("Beam on two backends should be one family")
	}
}
