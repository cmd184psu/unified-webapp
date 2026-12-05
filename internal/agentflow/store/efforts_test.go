package store

import (
	"errors"
	"testing"
)

func ptr(s string) *string { return &s }

func TestCleanupAfterMergeEffortOverrideSetsValue(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p")

	if err := s.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "script"}); err != nil {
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

	if err := s.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "script"}); err != nil {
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

	if err := s.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "script"}); err != nil {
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
	if resolved.CleanerMode != "script" {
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
