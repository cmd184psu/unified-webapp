package store

import (
	"context"
	"slices"
	"testing"
)

func TestOpeningLinesKeepAtLeastThree(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	set, err := s.GetSettings(ctx)
	if err != nil || !slices.Equal(set.OpeningLines, DefaultOpeningLines) {
		t.Fatalf("lines = %q, %v, want the built-in ones", set.OpeningLines, err)
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{"opening_lines": `["a","b"," b ",""]`}); err == nil {
		t.Error("two different lines were accepted")
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{"opening_lines": `["c"," a ","b","a"]`}); err != nil {
		t.Fatal(err)
	}
	if set, _ = s.GetSettings(ctx); !slices.Equal(set.OpeningLines, []string{"c", "a", "b"}) {
		t.Errorf("lines = %q, want them trimmed, each once, in the owner's order", set.OpeningLines)
	}
}
