package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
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

func TestPromotionFixtureScrub(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "source.db"), filepath.Join(dir, "fixture.db")
	db, err := sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(fixtureSchemaDDL); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
 INSERT INTO projects(slug,repo_path,model_scope,created,updated,worker_env_json) VALUES ('private-project','canary-secret-path','any',1,1,'canary-secret-env');
 INSERT INTO settings(key,value) VALUES ('canary-secret-key','canary-secret-value');
 INSERT INTO efforts(id,project,title,status,created,updated) VALUES (7,'private-project','private title','running',1,1);
 INSERT INTO documents(effort,kind,revision,json,created_by,created) VALUES (7,'plan',1,'{}','private',1);
 INSERT INTO approvals(effort,kind,revision,approved_by,at) VALUES (7,'plan',1,'private',1);
 INSERT INTO queues(id,effort,revision,hash,status) VALUES (8,7,1,'private','approved');
 INSERT INTO tasks(id,queue,task_key,title,prompt,acceptance_json,files_touched_json) VALUES (9,8,'private','private','private','[]','[]'),(10,8,'other','private','private','[]','[]');
 INSERT INTO task_deps(task,depends_on) VALUES (10,9);
 INSERT INTO attempts(id,task,n,kind,started) VALUES (11,9,1,'normal',1);
 INSERT INTO stages(id,attempt,role,state) VALUES (12,11,'worker','done');`)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = ExportPromotionFixture(context.Background(), source, destination); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "canary-secret") {
		t.Fatal("source canary present in fixture bytes")
	}
	fixture, err := sql.Open("sqlite", destination)
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	var count int
	if err = fixture.QueryRow(`SELECT count(*) FROM projects p JOIN efforts e ON e.project=p.slug JOIN queues q ON q.effort=e.id JOIN tasks t ON t.queue=q.id JOIN attempts a ON a.task=t.id JOIN stages s ON s.attempt=a.id JOIN documents d ON d.effort=e.id JOIN approvals ap ON ap.effort=d.effort AND ap.kind=d.kind AND ap.revision=d.revision`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("linked rows = %d, error %v", count, err)
	}
	for table, want := range map[string]int{"projects": 1, "efforts": 1, "queues": 1, "tasks": 2, "task_deps": 1, "attempts": 1, "stages": 1, "documents": 1, "approvals": 1, "settings": 0} {
		if err = fixture.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != want {
			t.Fatalf("%s count = %d, error %v", table, count, err)
		}
	}
	rows, err := fixture.Query("PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("foreign key violation")
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	fixture.Close()
	db, err = sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("ALTER TABLE projects ADD COLUMN secret TEXT"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = ExportPromotionFixture(context.Background(), source, destination); err == nil {
		t.Fatal("expected schema rejection")
	}
	after, err := os.ReadFile(destination)
	if err != nil || string(after) != string(data) {
		t.Fatalf("prior output changed after rejected export: %v", err)
	}
}

func TestExportPromotionFixtureSensitiveCanaries(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "source.db"), filepath.Join(dir, "fixture.db")
	db, err := sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(fixtureSchemaDDL); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
 INSERT INTO projects(slug,repo_path,model_scope,created,updated,worker_env_json) VALUES ('canary-project','canary-path','any',1,1,'canary-env');
 INSERT INTO backends(name,host,api_type,slots,created,updated,api_key) VALUES ('canary-backend','canary-host','ollama',1,1,1,'canary-credential');
 INSERT INTO peers(name,base_url,paired_at) VALUES ('canary-peer','canary-url',1);
 INSERT INTO settings(key,value) VALUES ('canary-setting','canary-value');
 INSERT INTO botchat_state(key,value) VALUES ('canary-service','canary-content');
 INSERT INTO peer_inbound(peer_name,key_hash) VALUES ('canary-peer','canary-key');`)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = ExportPromotionFixture(context.Background(), source, destination); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "canary-") {
		t.Fatal("source canary present in fixture bytes")
	}
	fixture, err := sql.Open("sqlite", destination)
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	for table, want := range map[string]int{"projects": 1, "backends": 1, "peers": 1, "settings": 0, "botchat_state": 0, "peer_inbound": 0} {
		var count int
		if err = fixture.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != want {
			t.Fatalf("%s count = %d, error %v", table, count, err)
		}
	}
	// A rejected source must not replace an existing fixture.
	db, err = sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("ALTER TABLE projects ADD COLUMN secret TEXT"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err = ExportPromotionFixture(context.Background(), source, destination); err == nil {
		t.Fatal("expected schema rejection")
	}
	after, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(after) {
		t.Fatal("existing fixture changed after failed export")
	}
	if err = ExportPromotionFixture(context.Background(), source, source); err == nil {
		t.Fatal("accepted identical paths")
	}
}

func TestExportPromotionFixturePaths(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.db")
	if err := os.WriteFile(source, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	hard := filepath.Join(dir, "hard.db")
	if err := os.Link(source, hard); err != nil {
		t.Fatal(err)
	}
	sym := filepath.Join(dir, "sym.db")
	if err := os.Symlink(source, sym); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, src, dst string }{
		{"missing source", "", filepath.Join(dir, "out.db")},
		{"missing destination", source, ""},
		{"nonexistent source", filepath.Join(dir, "missing.db"), filepath.Join(dir, "out.db")},
		{"identical", source, source},
		{"hard link", source, hard},
		{"symbolic link", source, sym},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ExportPromotionFixture(context.Background(), tc.src, tc.dst); err == nil {
				t.Fatal("expected path rejection")
			}
		})
	}
	data, err := os.ReadFile(source)
	if err != nil || string(data) != "source" {
		t.Fatalf("source changed: %v", err)
	}
}

func TestExportPromotionFixtureFailurePreservesOutput(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "source.db"), filepath.Join(dir, "fixture.db")
	db, err := sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(fixtureSchemaDDL); err != nil {
		t.Fatal(err)
	}
	// SQLite foreign keys are disabled on this source connection, allowing a
	// dangling relationship that the completed fixture must reject.
	if _, err = db.Exec(`INSERT INTO task_deps(task,depends_on) VALUES (1,2)`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(destination, []byte("prior output"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = ExportPromotionFixture(context.Background(), source, destination); err == nil {
		t.Fatal("expected export failure")
	}
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != "prior output" {
		t.Fatalf("prior output changed: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(dir, ".promotion-fixture-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("temporary files remain: %v, %v", matches, err)
	}
}
