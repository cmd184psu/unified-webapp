package engine

import (
	"slices"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func TestTheTestsOfAGroupHaveToRun(t *testing.T) {
	result := verify.CommandResult{ExitCode: 1, Output: `{"Action":"output","Test":"TestA","Output":"    a_test.go:3: got 1\n"}
{"Action":"fail","Test":"TestA"}
{"Action":"skip","Test":"TestB"}
{"Action":"pass","Test":"TestC"}
`}
	failed, silent := ownTestResults(result, []string{"TestA", "TestB", "TestC", "TestD"})
	if len(failed) != 1 || !strings.Contains(failed[0], "got 1") {
		t.Errorf("failed = %q", failed)
	}
	if slices.Contains(silent, "TestA") || slices.Contains(silent, "TestB") || !slices.Contains(silent, "TestD") {
		t.Errorf("did not run = %q", silent)
	}
}
