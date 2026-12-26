package store

import (
	"context"
	"testing"
)

func TestNoRunbookIsSetUntilTheOwnerNamesOne(t *testing.T) {
	s := rolePools(t)
	set, err := s.GetSettings(context.Background())
	if err != nil || set.CoordinatorRunbook != "" {
		t.Fatalf("runbook %q err %v, want none", set.CoordinatorRunbook, err)
	}
}
