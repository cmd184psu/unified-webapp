package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

func rawEffort(t *testing.T, s *Store, project, status, peer string) int64 {
	t.Helper()
	res, err := s.db.ExecContext(context.Background(), `INSERT INTO efforts (project, title, status, execution_peer, created, updated)
		VALUES (?, 'e', ?, ?, 0, 0)`, project, status, peer)
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestActiveEffortsReturnsOpenNonWaitingEffortsInIDOrder(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")
	newProject(t, s, "other")

	for _, status := range []string{"complete", "abandoned", "ready"} {
		rawEffort(t, s, "p", status, "")
	}
	rawEffort(t, s, "other", "running", "")
	first := rawEffort(t, s, "p", "running", "peer")
	out := rawEffort(t, s, "p", "paused", "peer")
	if _, err := s.db.ExecContext(context.Background(), `INSERT INTO delegations(id,peer,project,effort,source_effort,direction,status,request,created)
		VALUES ('d-out','peer','p',? ,?,'out','draining','r',1)`, out, out); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"draft", "planning", "queue_draft", "queue_approved"} {
		rawEffort(t, s, "p", status, "peer")
	}

	got, err := s.ActiveEfforts(ctx, "p")
	if err != nil {
		t.Fatalf("ActiveEfforts: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("got %d efforts, want 5: %+v", len(got), got)
	}
	if got[0].ID != first {
		t.Fatalf("first effort = %d, want %d", got[0].ID, first)
	}
	for i := 1; i < len(got); i++ {
		if got[i].ID <= got[i-1].ID {
			t.Fatalf("efforts not in id order: %d then %d", got[i-1].ID, got[i].ID)
		}
	}
	for _, e := range got {
		if e.Project != "p" {
			t.Fatalf("effort %d belongs to project %q, want p", e.ID, e.Project)
		}
		if e.ID == out {
			t.Fatalf("delegated-out effort %d returned", out)
		}
	}
}

func TestActiveEffortsEmptyProjectReturnsNone(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")
	got, err := s.ActiveEfforts(ctx, "p")
	if err != nil {
		t.Fatalf("ActiveEfforts: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d efforts, want 0", len(got))
	}
}

func ptr(s string) *string { return &s }

func TestCleanupAfterMergeEffortOverrideSetsValue(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")

	if err := s.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "live"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local",
		Limits: map[string]string{"cleanup_after_merge": "off", "cleaner_mode": "live"}}); err != nil {
		t.Fatal(err)
	}

	ef := newEffort(t, s, "p")
	if _, err := s.UpdateEffort(ctx, "t", ef.ID, EffortPatch{CleanupAfterMerge: ptr("on")}); err != nil {
		t.Fatalf("UpdateEffort(on): %v", err)
	}

	var stored string
	if err := s.db.QueryRowContext(ctx, `SELECT cleanup_after_merge FROM efforts WHERE id = ?`, ef.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "on" {
		t.Fatalf("stored cleanup_after_merge = %q, want on", stored)
	}

	resolved, err := s.ResolveCleanupSettings(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !resolved.CleanupAfterMerge {
		t.Fatalf("effort on did not override project off: %+v", resolved)
	}
}

func TestCleanupAfterMergeEffortClearInheritsProject(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")

	if err := s.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "live"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local",
		Limits: map[string]string{"cleanup_after_merge": "off", "cleaner_mode": "live"}}); err != nil {
		t.Fatal(err)
	}

	ef := newEffort(t, s, "p")
	if _, err := s.db.ExecContext(ctx, `UPDATE efforts SET cleanup_after_merge = 'on' WHERE id = ?`, ef.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := s.UpdateEffort(ctx, "t", ef.ID, EffortPatch{CleanupAfterMerge: ptr("")}); err != nil {
		t.Fatalf("UpdateEffort(clear): %v", err)
	}

	var stored string
	if err := s.db.QueryRowContext(ctx, `SELECT cleanup_after_merge FROM efforts WHERE id = ?`, ef.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "" {
		t.Fatalf("stored cleanup_after_merge = %q, want empty", stored)
	}

	resolved, err := s.ResolveCleanupSettings(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.CleanupAfterMerge {
		t.Fatalf("cleared effort did not inherit project off: %+v", resolved)
	}
	if resolved.CleanerMode != "live" {
		t.Fatalf("cleaner_mode = %q, want live", resolved.CleanerMode)
	}
}

func TestCleanupAfterMergeEffortClearInheritsGlobal(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")

	if err := s.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "live"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}

	ef := newEffort(t, s, "p")
	if _, err := s.db.ExecContext(ctx, `UPDATE efforts SET cleanup_after_merge = 'off' WHERE id = ?`, ef.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := s.UpdateEffort(ctx, "t", ef.ID, EffortPatch{CleanupAfterMerge: ptr("")}); err != nil {
		t.Fatalf("UpdateEffort(clear): %v", err)
	}

	var stored string
	if err := s.db.QueryRowContext(ctx, `SELECT cleanup_after_merge FROM efforts WHERE id = ?`, ef.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "" {
		t.Fatalf("stored cleanup_after_merge = %q, want empty", stored)
	}

	resolved, err := s.ResolveCleanupSettings(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !resolved.CleanupAfterMerge {
		t.Fatalf("cleared effort did not inherit global on: %+v", resolved)
	}
	if resolved.CleanerMode != "live" {
		t.Fatalf("cleaner_mode did not inherit global: %q", resolved.CleanerMode)
	}
}

func TestCleanupAfterMergeInvalidPatchValueRejected(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")
	ef := newEffort(t, s, "p")

	if _, err := s.UpdateEffort(ctx, "t", ef.ID, EffortPatch{CleanupAfterMerge: ptr("maybe")}); err == nil {
		t.Fatal("invalid cleanup_after_merge accepted")
	} else if !isFieldError(err) {
		t.Fatalf("expected invalid field error, got %v", err)
	}

	if _, err := s.UpdateEffort(ctx, "t", ef.ID, EffortPatch{CleanupAfterMerge: ptr("")}); err != nil {
		t.Fatalf("clearing back to inherit must still work: %v", err)
	}
}

func isFieldError(err error) bool {
	var fe *FieldError
	return errors.As(err, &fe)
}

func autoStartField(t *testing.T, v any) bool {
	t.Helper()
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	fv := rv.FieldByName("AutoStart")
	if !fv.IsValid() {
		t.Fatalf("missing required AutoStart field")
		return false
	}
	if fv.Kind() != reflect.Bool {
		t.Fatalf("AutoStart has wrong type %v, want bool", fv.Type())
		return false
	}
	return fv.Bool()
}

func setAutoStartPatch(t *testing.T, p *EffortPatch, v bool) {
	t.Helper()
	fv := reflect.ValueOf(p).Elem().FieldByName("AutoStart")
	if !fv.IsValid() {
		t.Fatalf("missing required AutoStart field on EffortPatch")
		return
	}
	if fv.Type() != reflect.TypeOf((*bool)(nil)) {
		t.Fatalf("AutoStart has wrong type %v, want *bool", fv.Type())
		return
	}
	if !fv.CanSet() {
		t.Fatalf("AutoStart field is not settable")
		return
	}
	b := v
	fv.Set(reflect.ValueOf(&b))
}

func TestEffortAutoStartDefaultsOff(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")
	ef := newEffort(t, s, "p")
	if autoStartField(t, ef) {
		t.Fatalf("new effort auto_start = true, want false")
	}
	got, err := s.GetEffort(ctx, ef.ID)
	if err != nil {
		t.Fatalf("GetEffort: %v", err)
	}
	if autoStartField(t, got) {
		t.Fatalf("GetEffort auto_start = true, want false")
	}
	var stored int
	if err := s.db.QueryRowContext(ctx, `SELECT auto_start FROM efforts WHERE id = ?`, ef.ID).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("stored auto_start = %d (%v), want 0", stored, err)
	}
}

func TestEffortAutoStartSetAndClearThroughUpdateEffort(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")
	ef := newEffort(t, s, "p")

	on := true
	patch := EffortPatch{}
	setAutoStartPatch(t, &patch, on)
	u, err := s.UpdateEffort(ctx, "t", ef.ID, patch)
	if err != nil {
		t.Fatalf("set on: %v", err)
	}
	if !autoStartField(t, u) {
		t.Fatalf("set on: got %+v, want auto_start true", u)
	}

	off := false
	patch = EffortPatch{}
	setAutoStartPatch(t, &patch, off)
	u, err = s.UpdateEffort(ctx, "t", ef.ID, patch)
	if err != nil {
		t.Fatalf("set off: %v", err)
	}
	if autoStartField(t, u) {
		t.Fatalf("set off: got %+v, want auto_start false", u)
	}
}

func TestEffortAutoStartMigration75AddsColumnWithDefaultZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agentflow.db")
	s1, err := openWith(path, migrations[:74])
	if err != nil {
		t.Fatal(err)
	}
	if v := schemaVersion(t, s1.db); v != 74 {
		t.Fatalf("base database at version %d, want 74", v)
	}
	s1.Close()

	for i := 0; i < 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatalf("apply 75 (pass %d): %v", i+1, err)
		}
		if v := schemaVersion(t, s.db); v != migrations[len(migrations)-1].version {
			t.Fatalf("version after pass %d = %d, want %d", i+1, v, migrations[len(migrations)-1].version)
		}
		var autoStart int
		if err := s.db.QueryRow(`SELECT auto_start FROM efforts WHERE 0`).Scan(&autoStart); err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("read the new column: %v", err)
		}
		// a freshly created effort inherits the column default of 0 (off).
		newProject(t, s, "p"+fmt.Sprint(i))
		ef := newEffort(t, s, "p"+fmt.Sprint(i))
		if autoStartField(t, ef) {
			t.Fatalf("new effort auto_start = true, want false")
		}
		s.Close()
	}
}

func TestEffortsMigrationsLadderGapless(t *testing.T) {
	if len(migrations) == 0 {
		t.Fatal("migrations ladder is empty")
	}
	prev := 0
	for i, m := range migrations {
		if i == 0 {
			if m.version != 1 {
				t.Fatalf("migrations[0].version = %d, want 1", m.version)
			}
		} else if m.version != prev+1 {
			t.Fatalf("gap in migrations ladder: version %d follows %d", m.version, prev)
		}
		prev = m.version
	}
	if migrations[len(migrations)-1].version < 78 {
		t.Fatalf("last migration version = %d, want at least 78", migrations[len(migrations)-1].version)
	}
}

func TestReviewDrySpellSetReadAndClear(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")
	ef := newEffort(t, s, "p")

	want := "claude"
	if _, err := s.UpdateEffort(ctx, "t", ef.ID, EffortPatch{ReviewDrySpell: ptr(want)}); err != nil {
		t.Fatalf("set dry-spell: %v", err)
	}

	got, err := s.GetEffort(ctx, ef.ID)
	if err != nil {
		t.Fatalf("GetEffort: %v", err)
	}
	if got.ReviewDrySpell != want {
		t.Fatalf("stored review_dry_spell = %q, want %q", got.ReviewDrySpell, want)
	}

	if _, err := s.UpdateEffort(ctx, "t", ef.ID, EffortPatch{ReviewDrySpell: ptr("")}); err != nil {
		t.Fatalf("clear dry-spell: %v", err)
	}
	got, err = s.GetEffort(ctx, ef.ID)
	if err != nil {
		t.Fatalf("GetEffort after clear: %v", err)
	}
	if got.ReviewDrySpell != "" {
		t.Fatalf("cleared review_dry_spell = %q, want empty", got.ReviewDrySpell)
	}

	// whitespace-only patch clears too
	if _, err := s.UpdateEffort(ctx, "t", ef.ID, EffortPatch{ReviewDrySpell: ptr("   ")}); err != nil {
		t.Fatalf("whitespace clear dry-spell: %v", err)
	}
	got, err = s.GetEffort(ctx, ef.ID)
	if err != nil {
		t.Fatalf("GetEffort after whitespace clear: %v", err)
	}
	if got.ReviewDrySpell != "" {
		t.Fatalf("whitespace-cleared review_dry_spell = %q, want empty", got.ReviewDrySpell)
	}
}

func TestReviewDrySpellMigrations77AddsColumnWithEmptyDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agentflow.db")
	s1, err := openWith(path, migrations[:77])
	if err != nil {
		t.Fatal(err)
	}
	if v := schemaVersion(t, s1.db); v != 77 {
		t.Fatalf("base database at version %d, want 77", v)
	}
	s1.Close()

	for i := 0; i < 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatalf("apply 78 (pass %d): %v", i+1, err)
		}
		if v := schemaVersion(t, s.db); v != migrations[len(migrations)-1].version {
			t.Fatalf("version after pass %d = %d, want %d", i+1, v, migrations[len(migrations)-1].version)
		}
		var drySpelling string
		if err := s.db.QueryRow(`SELECT review_dry_spell FROM efforts WHERE 0`).Scan(&drySpelling); err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("read the new column: %v", err)
		}
		newProject(t, s, "p"+fmt.Sprint(i))
		ef := newEffort(t, s, "p"+fmt.Sprint(i))
		if got := ef.ReviewDrySpell; got != "" {
			t.Fatalf("new effort review_dry_spell = %q, want empty", got)
		}
		s.Close()
	}
}
