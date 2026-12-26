package store

import (
	"context"
	"testing"
)

func TestCopiesOfOtherNodesProjectsGoUnderOptByDefault(t *testing.T) {
	s := rolePools(t)
	set, err := s.GetSettings(context.Background())
	if err != nil || set.CopiesFolder != "/opt/agentflow-projects" {
		t.Fatalf("copies folder %q err %v, want /opt/agentflow-projects", set.CopiesFolder, err)
	}
}
