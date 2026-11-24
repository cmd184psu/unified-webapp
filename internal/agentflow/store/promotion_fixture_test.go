package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// Each database is synthetic and built without Open or any migration.
func fixtureSchemaTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(fixtureSchemaDDL); err != nil {
		t.Fatalf("create synthetic schema: %v", err)
	}
	return db
}

func TestValidateFixtureSourceSchema(t *testing.T) {
	cases := []struct {
		name, change, want string
	}{
		{name: "approved"},
		{name: "extra column", change: `ALTER TABLE projects ADD COLUMN secret TEXT`, want: "unexpected source column"},
		{name: "generated column", change: `ALTER TABLE projects ADD COLUMN secret TEXT GENERATED ALWAYS AS (slug) VIRTUAL`, want: "unexpected source column"},
		{name: "missing column", change: `ALTER TABLE projects DROP COLUMN worker_env_json`, want: "missing source columns"},
		{name: "extra table", change: `CREATE TABLE private_data (secret TEXT)`, want: "unexpected source table"},
		{name: "sqlite prefix lookalike", change: `CREATE TABLE sqliteXprivate (secret TEXT)`, want: "unexpected source table"},
		{name: "missing table", change: `DROP TABLE decision_inbox`, want: "missing source table"},
		{name: "extra index", change: `CREATE INDEX private_index ON projects(slug)`, want: "unexpected source index"},
		{name: "extra view", change: `CREATE VIEW private_view AS SELECT slug FROM projects`, want: "unexpected source view"},
		{name: "extra trigger", change: `CREATE TRIGGER private_trigger AFTER INSERT ON projects BEGIN SELECT 1; END`, want: "unexpected source trigger"},
		{name: "altered known index", change: `DROP INDEX idx_projects_repo_path; CREATE INDEX idx_projects_repo_path ON projects(slug)`, want: "unexpected source index"},
		{name: "index attached to wrong table", change: `DROP INDEX idx_projects_repo_path; CREATE INDEX idx_projects_repo_path ON peers(name)`, want: "unexpected source index"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := fixtureSchemaTestDB(t)
			if tc.change != "" {
				if _, err := db.Exec(tc.change); err != nil {
					t.Fatal(err)
				}
			}
			err := validateFixtureSourceSchema(context.Background(), db)
			if tc.want == "" && err != nil {
				t.Fatalf("approved schema: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want error containing %q", err, tc.want)
			}
		})
	}
}

// The smoke test discovers these identifiers to exercise parameterized routes.
func TestFixtureAllowlistCoversSmokeIdentifiers(t *testing.T) {
	for table, fields := range map[string][]string{
		"projects": {"slug"}, "efforts": {"id", "project"},
		"tasks": {"id", "queue", "task_key"}, "reviews": {"id"},
		"seat_tasks": {"id"}, "backends": {"name"}, "peers": {"name"},
		"documents": {"effort", "revision"}, "stages": {"id", "attempt"},
	} {
		for _, field := range fields {
			found := false
			for _, approved := range fixtureAllowedFields[table] {
				found = found || approved == field
			}
			if !found {
				t.Errorf("%s.%s missing from fixture allowlist", table, field)
			}
		}
	}
}
