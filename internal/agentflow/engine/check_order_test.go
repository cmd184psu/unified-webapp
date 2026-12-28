package engine

import (
	"slices"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// The build passed on another node, so the checks left for this one had no built files.
func TestTheBuildGoesBeforeTheChecksThatAreLeft(t *testing.T) {
	done := verify.CommandResult{Argv: verify.Argv{"make", "build"}}
	if got := leftToCheck([]verify.CommandResult{done, {}, done, {}}, true); !slices.Equal(got, []int{0, 1, 3}) {
		t.Errorf("in a copy: %v", got)
	}
	if got := leftToCheck([]verify.CommandResult{done, {}}, false); !slices.Equal(got, []int{1}) {
		t.Errorf("without a copy: %v", got)
	}
	if got := leftToCheck([]verify.CommandResult{done, done}, true); len(got) != 0 {
		t.Errorf("nothing left: %v", got)
	}
}
