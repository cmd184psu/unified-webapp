package store

import (
	"path/filepath"
	"testing"
)

// TestTheCodeRulesAreBindingAfterAnUpgrade checks that migration 84 seeds the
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
	if value != "enforce" { // step 106 made the rules binding
		t.Fatalf("lint_mode = %q, want enforce", value)
	}
}

const migration85Assertion = "migration 85 on a pre-critique database accepts critique role_candidate and critique stage inserts and is idempotent"

// TestMigration85RebuildsRoleAndStageCheckConstraints checks that migration 85
// rebuilds role_candidates and stages with 'critique' in both CHECK lists while
// preserving stages.input_hash, and is idempotent.
func TestMigration85RebuildsRoleAndStageCheckConstraints(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agentflow.db")

	s1, err := openWith(path, migrations[:84])
	if err != nil {
		t.Fatal(err)
	}
	// Seed a backend+model so the pre-migration CHECK (not an FK) decides.
	// Raw rows: CreateBackend writes columns a later migration adds (account).
	if _, err := s1.db.Exec(`INSERT INTO backends (name, host, api_type, slots, created, updated) VALUES ('b', 'http://localhost:11434', 'ollama', 2, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s1.db.Exec(`INSERT INTO backend_models (backend, model) VALUES ('b', 'free-model')`); err != nil {
		t.Fatal(err)
	}
	// On the pre-critique schema, critique is not yet a valid role.
	if _, err := s1.db.Exec(`INSERT INTO role_candidates (scope, project_id, role, position, backend, model) VALUES ('global', '', 'critique', 0, 'b', 'free-model')`); err == nil {
		t.Fatal(migration85Assertion)
	}
	if _, err := s1.db.Exec(`INSERT INTO projects (slug, repo_path, model_scope, created, updated) VALUES ('p', '/r', 'local', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	e := newEffort(t, s1, "p")
	s1.Close()

	s2, err := openWith(path, migrations[:85])
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer s2.Close()

	if v := schemaVersion(t, s2.db); v != 85 {
		t.Fatal(migration85Assertion)
	}

	// critique role_candidate insert succeeds
	if _, err := s2.db.Exec(`INSERT INTO role_candidates (scope, project_id, role, position, backend, model) VALUES ('global', '', 'critique', 0, 'b', 'free-model')`); err != nil {
		t.Fatalf("insert critique role_candidate: %v", err)
	}

	// critique stage insert succeeds and preserves input_hash
	if _, err := s2.db.Exec(`INSERT INTO stages (effort, role, backend, model, state, input_hash) VALUES (?, 'critique', 'b', 'free-model', 'queued', 'h1')`, e.ID); err != nil {
		t.Fatalf("insert critique stage: %v", err)
	}
	var h string
	if err := s2.db.QueryRow(`SELECT input_hash FROM stages WHERE role = 'critique'`).Scan(&h); err != nil || h != "h1" {
		t.Fatalf("input_hash = %q, err = %v", h, err)
	}

	var idxCount int
	if err := s2.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name IN ('idx_peer_result_stage','idx_peer_result_open_stage')`).Scan(&idxCount); err != nil || idxCount != 2 {
		t.Fatalf("peer result indexes = %d, err = %v", idxCount, err)
	}

	var trigCount int
	if err := s2.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name='peer_stage_owner'`).Scan(&trigCount); err != nil || trigCount != 1 {
		t.Fatalf("peer_stage_owner trigger = %d, err = %v", trigCount, err)
	}

	// A non-done stage insert for a peer-owned effort is aborted by the
	// recreated trigger.
	if _, err := s2.db.Exec(`INSERT INTO delegations (id, peer, project, effort, source_effort, direction, status, request, created) VALUES ('d1','peer','p',?,?, 'out','draining','req',1)`, e.ID, e.ID); err != nil {
		t.Fatalf("insert delegation: %v", err)
	}
	if _, err := s2.db.Exec(`INSERT INTO stages (effort, role, backend, model, state) VALUES (?, 'worker', 'b', 'free-model', 'queued')`, e.ID); err == nil {
		t.Fatal("expected peer_stage_owner to abort non-done stage insert")
	}

	// idempotent: reopen does not change version
	s2.Close()
	s3, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s3.Close()
	if v := schemaVersion(t, s3.db); v != len(migrations) {
		t.Fatalf("version after reopen = %d, want %d", v, len(migrations))
	}
}

// TestMigration89SeedsSeatInUseRest checks that migration 89 seeds the
// seat_in_use_rest setting with its default value of "10m" when upgrading a
// database that predates it.
func TestMigration89SeedsSeatInUseRest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agentflow.db")

	s1, err := openWith(path, migrations[:88])
	if err != nil {
		t.Fatal(err)
	}
	if v := schemaVersion(t, s1.db); v != 88 {
		t.Fatalf("base database at version %d, want 88", v)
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
	if err := s2.db.QueryRow(`SELECT value FROM settings WHERE key = 'seat_in_use_rest'`).Scan(&value); err != nil {
		t.Fatalf("read seat_in_use_rest: %v", err)
	}
	if value != "10m" {
		t.Fatalf("seat_in_use_rest = %q, want 10m", value)
	}
}
