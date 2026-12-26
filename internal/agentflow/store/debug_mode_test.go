package store

import (
	"testing"
	"time"
)

// The owner's debug switch: off by default, validated, and while on it overrides every cleanup setting.
func TestDebugModeDefaultsOffAndSuspendsCleanup(t *testing.T) {
	s, _ := openTemp(t)
	got, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.DebugMode {
		t.Fatal("debug mode must be off by default")
	}
	wantField(t, s.UpdateSettings(ctx, "t", map[string]string{"debug_mode": "maybe"}), "debug_mode")

	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ef, err := s.CreateEffort(ctx, "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	on := "on"
	if _, err := s.UpdateEffort(ctx, "t", ef.ID, EffortPatch{CleanupAfterMerge: &on}); err != nil {
		t.Fatal(err)
	}
	if cam, err := s.ResolveCleanupAfterMerge(ctx, ef.ID); err != nil || !cam {
		t.Fatalf("cleanup should be on with the effort asking for it: %v %v", cam, err)
	}

	if err := s.UpdateSettings(ctx, "t", map[string]string{"debug_mode": "on"}); err != nil {
		t.Fatal(err)
	}
	if cam, err := s.ResolveCleanupAfterMerge(ctx, ef.ID); err != nil || cam {
		t.Fatalf("debug mode must suspend cleanup even when the effort asks for it: %v %v", cam, err)
	}
	// The stored setting itself is left alone: the settings page sends every key back on save, so showing
	// cleanup as off while debugging would switch it off for good.
	if eff, err := s.EffectiveSettings(ctx, "p"); err != nil || !eff.DebugMode || !eff.CleanupAfterMerge {
		t.Fatalf("effective settings under debug mode: debug=%v cleanup=%v err=%v", eff.DebugMode, eff.CleanupAfterMerge, err)
	}

	// what has been kept for longer than debug material is kept for is cleaned as usual
	old := time.Now().Add(-11 * 24 * time.Hour).UnixMilli()
	if _, err := s.db.ExecContext(ctx, "UPDATE efforts SET updated = ? WHERE id = ?", old, ef.ID); err != nil {
		t.Fatal(err)
	}
	if cam, err := s.ResolveCleanupAfterMerge(ctx, ef.ID); err != nil || !cam {
		t.Fatalf("an 11 day old effort is cleaned even under debug mode: %v %v", cam, err)
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{"debug_keep_days": "30"}); err != nil {
		t.Fatal(err)
	}
	if cam, err := s.ResolveCleanupAfterMerge(ctx, ef.ID); err != nil || cam {
		t.Fatalf("with 30 days of debug material it is still kept: %v %v", cam, err)
	}

	if err := s.UpdateSettings(ctx, "t", map[string]string{"debug_mode": "off"}); err != nil {
		t.Fatal(err)
	}
	if cam, err := s.ResolveCleanupAfterMerge(ctx, ef.ID); err != nil || !cam {
		t.Fatalf("cleanup comes back when debug mode is turned off: %v %v", cam, err)
	}
}
