package store

import (
	"context"
	"testing"
)

// A tunable has its default until it is stored, and a value out of range is refused.
func TestATunableHasADefaultAndARange(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	set, err := s.GetSettings(ctx)
	if err != nil || set.Tuned(TuneFollowUps) != 3 {
		t.Fatalf("default = %d (%v), want 3", set.Tuned(TuneFollowUps), err)
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{TuneFollowUps: "5"}); err != nil {
		t.Fatal(err)
	}
	if set, _ = s.GetSettings(ctx); set.Tuned(TuneFollowUps) != 5 {
		t.Fatalf("stored = %d, want 5", set.Tuned(TuneFollowUps))
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{TuneFollowUps: "99"}); err == nil {
		t.Fatal("a value out of range was accepted")
	}
}

// Every tunable has a unique key, words for the page, and a default inside its range.
func TestTunablesAreComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, tn := range Tunables {
		if seen[tn.Key] || tn.Label == "" || tn.Help == "" || tn.Default < tn.Min || tn.Default > tn.Max {
			t.Errorf("bad row %+v", tn)
		}
		seen[tn.Key] = true
	}
}
