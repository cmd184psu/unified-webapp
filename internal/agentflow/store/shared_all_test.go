package store

import (
	"slices"
	"testing"
)

// The owner, 28 December: sync covers all settings. What is left is what a computer is: its name, its rank, its seats
// and the place where its terminals are.
func TestAllSettingsAreShared(t *testing.T) {
	if want := []string{"node_name", "node_rank", "seat_mux", "seat_profiles"}; !slices.Equal(ownSettings, want) {
		t.Errorf("%d settings stay on one node, want only %q: %q", len(ownSettings), want, ownSettings)
	}
}
