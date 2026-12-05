package store

import (
	"testing"
)

func TestCleanupSettingsGlobalDefaultsAndValidation(t *testing.T) {
	s, _ := openTemp(t)
	got, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CleanupAfterMerge {
		t.Fatalf("default CleanupAfterMerge = false, want true")
	}
	if got.CleanerMode != "script" {
		t.Fatalf("default CleanerMode = %q, want script", got.CleanerMode)
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "off", "cleaner_mode": "live"}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetSettings(ctx)
	if got.CleanupAfterMerge {
		t.Fatal("CleanupAfterMerge still true after off")
	}
	if got.CleanerMode != "live" {
		t.Fatalf("CleanerMode = %q, want live", got.CleanerMode)
	}
	// invalid values are rejected and change nothing.
	wantField(t, s.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "maybe"}), "cleanup_after_merge")
	wantField(t, s.UpdateSettings(ctx, "t", map[string]string{"cleaner_mode": "fast"}), "cleaner_mode")
}

func TestCleanupSettingsProjectOverrideAndInheritance(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "script"}); err != nil {
		t.Fatal(err)
	}
	repo := mkRepo(t)
	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: repo, ModelScope: "local",
		Limits: map[string]string{"cleanup_after_merge": "off", "cleaner_mode": "live"}}); err != nil {
		t.Fatal(err)
	}
	eff, err := s.EffectiveSettings(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if eff.CleanupAfterMerge {
		t.Fatal("project override off not applied")
	}
	if eff.CleanerMode != "live" {
		t.Fatalf("project override cleaner_mode = %q, want live", eff.CleanerMode)
	}
	// A project without an override inherits the global value.
	if err := s.CreateProject(ctx, "t", Project{Slug: "q", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	effq, _ := s.EffectiveSettings(ctx, "q")
	if !effq.CleanupAfterMerge || effq.CleanerMode != "script" {
		t.Fatalf("inheritance failed: %+v", effq)
	}
	// invalid project override is rejected.
	wantField(t, s.CreateProject(ctx, "t", Project{Slug: "r", RepoPath: mkRepo(t), ModelScope: "local",
		Limits: map[string]string{"cleanup_after_merge": "maybe"}}), "limits.cleanup_after_merge")
	wantField(t, s.CreateProject(ctx, "t", Project{Slug: "s", RepoPath: mkRepo(t), ModelScope: "local",
		Limits: map[string]string{"cleaner_mode": "fast"}}), "limits.cleaner_mode")
}

func TestCleanupSettingsEffortPrecedenceAndInheritance(t *testing.T) {
	s, _ := openTemp(t)
	// global: on / script
	if err := s.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "script"}); err != nil {
		t.Fatal(err)
	}
	repo := mkRepo(t)
	// project: off / live
	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: repo, ModelScope: "local",
		Limits: map[string]string{"cleanup_after_merge": "off", "cleaner_mode": "live"}}); err != nil {
		t.Fatal(err)
	}
	ef, err := s.CreateEffort(ctx, "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	// empty effort column inherits project (off / live)
	res, err := s.ResolveCleanupSettings(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.CleanupAfterMerge {
		t.Fatal("empty effort column did not inherit project off")
	}
	if res.CleanerMode != "live" {
		t.Fatalf("CleanerMode = %q, want live", res.CleanerMode)
	}
	// effort column on overrides project off (effort over project)
	if _, err := s.db.ExecContext(ctx, `UPDATE efforts SET cleanup_after_merge = 'on' WHERE id = ?`, ef.ID); err != nil {
		t.Fatal(err)
	}
	res, _ = s.ResolveCleanupSettings(ctx, ef.ID)
	if !res.CleanupAfterMerge {
		t.Fatal("effort on did not override project off")
	}
	if res.CleanerMode != "live" {
		t.Fatalf("CleanerMode = %q, want live (project)", res.CleanerMode)
	}
	// effort column off overrides project on
	if _, err := s.db.ExecContext(ctx, `UPDATE efforts SET cleanup_after_merge = 'off' WHERE id = ?`, ef.ID); err != nil {
		t.Fatal(err)
	}
	// project on now
	if err := s.UpdateProject(ctx, "t", Project{Slug: "p", RepoPath: repo, ModelScope: "local",
		Limits: map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "live"}}); err != nil {
		t.Fatal(err)
	}
	res, _ = s.ResolveCleanupSettings(ctx, ef.ID)
	if res.CleanupAfterMerge {
		t.Fatal("effort off did not override project on")
	}
	// empty effort column inherits project/global again
	if _, err := s.db.ExecContext(ctx, `UPDATE efforts SET cleanup_after_merge = '' WHERE id = ?`, ef.ID); err != nil {
		t.Fatal(err)
	}
	// project removed -> global on
	if err := s.UpdateProject(ctx, "t", Project{Slug: "p", RepoPath: repo, ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	res, _ = s.ResolveCleanupSettings(ctx, ef.ID)
	if !res.CleanupAfterMerge {
		t.Fatal("empty effort did not inherit global on")
	}
	if res.CleanerMode != "script" {
		t.Fatalf("CleanerMode = %q, want script (global)", res.CleanerMode)
	}
}

func TestCleanupSettingsEffortInvalidValue(t *testing.T) {
	s, _ := openTemp(t)
	repo := mkRepo(t)
	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: repo, ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ef, err := s.CreateEffort(ctx, "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE efforts SET cleanup_after_merge = 'maybe' WHERE id = ?`, ef.ID); err != nil {
		t.Fatal(err)
	}
	_, err = s.ResolveCleanupSettings(ctx, ef.ID)
	wantField(t, err, "cleanup_after_merge")
}

func TestCleanupSettingsPureResolvers(t *testing.T) {
	// global off, project on, effort off => off
	got, err := resolveCleanupAfterMerge("off", "on", "off")
	if err != nil || got {
		t.Fatalf("resolveCleanupAfterMerge = %v, %v; want false", got, err)
	}
	// inheritance: empty inherits
	got, err = resolveCleanupAfterMerge("off", "", "")
	if err != nil || got {
		t.Fatalf("inheritance = %v, %v; want false", got, err)
	}
	got, err = resolveCleanupAfterMerge("on", "", "")
	if err != nil || !got {
		t.Fatalf("inheritance = %v, %v; want true", got, err)
	}
	// invalid
	if _, err := resolveCleanupAfterMerge("on", "maybe", ""); err == nil {
		t.Fatal("invalid value accepted")
	}
	// cleaner mode
	cm, err := resolveCleanerMode("script", "live")
	if err != nil || cm != "live" {
		t.Fatalf("resolveCleanerMode = %q, %v; want live", cm, err)
	}
	cm, err = resolveCleanerMode("", "")
	if err != nil || cm != "script" {
		t.Fatalf("default cleaner mode = %q, %v; want script", cm, err)
	}
	if _, err := resolveCleanerMode("script", "fast"); err == nil {
		t.Fatal("invalid cleaner mode accepted")
	}
}
