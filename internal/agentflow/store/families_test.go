package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// familiesSeededWant is the set of family names the name table in
// internal/agentflow/model/family.go knows about, derived from its prefix table
// so the seed in migration 77 is checked against the same source.
var familiesSeededWant []string

func init() {
	seen := map[string]bool{}
	for _, f := range []struct{ prefix, family string }{
		{"qwen", "qwen"}, {"qwq", "qwen"}, {"mistral", "mistral"}, {"mixtral", "mistral"}, {"codestral", "mistral"}, {"devstral", "mistral"},
		{"gpt-oss", "gpt-oss"}, {"gpt", "openai"}, {"o1", "openai"}, {"o3", "openai"}, {"llama", "llama"}, {"deepseek", "deepseek"},
		{"gemma", "gemma"}, {"phi", "phi"}, {"kimi", "kimi"}, {"claude", "claude"}, {"glm", "glm"}, {"minimax", "minimax"},
		{"granite", "granite"}, {"command", "cohere"}, {"nemotron", "nemotron"},
	} {
		name := model.ModelFamily(f.prefix)
		if !seen[name] {
			seen[name] = true
			familiesSeededWant = append(familiesSeededWant, name)
		}
	}
	sort.Strings(familiesSeededWant)
}

// TestMigration77CreatesFamiliesTableAndSeedsNames migrates a copy of an
// existing (version 76) database file and checks the new families table, the
// backend_models.family column with its empty default, and every seeded name.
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

	// families table seeded with every known name.
	rows, err := s2.db.Query(`SELECT name FROM families ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	if len(got) != len(familiesSeededWant) {
		t.Fatalf("families = %d, want %d: %v", len(got), len(familiesSeededWant), got)
	}
	for i := range familiesSeededWant {
		if got[i] != familiesSeededWant[i] {
			t.Fatalf("families[%d] = %q, want %q", i, got[i], familiesSeededWant[i])
		}
	}
}

// TestMigration77PreservesExistingFamilyRow checks INSERT OR IGNORE leaves an
// existing row's timestamps untouched.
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
	if err := s2.db.QueryRow(`SELECT created, updated FROM families WHERE name = 'claude'`).Scan(&created, &updated); err != nil {
		t.Fatal(err)
	}
	if created != 1 || updated != 1 {
		t.Fatalf("claude timestamps = %d/%d, want 1/1", created, updated)
	}

	var n int
	if err := s2.db.QueryRow(`SELECT COUNT(*) FROM families`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != len(familiesSeededWant) {
		t.Fatalf("families count = %d, want %d", n, len(familiesSeededWant))
	}
}
