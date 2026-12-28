package verify

import (
	"slices"
	"testing"
)

// UNIFIED-263: make failed before the work and hid why. Its next error text was new, and a task was called stuck for it.
func TestACommandThatFailedBeforeCannotBlameTheWork(t *testing.T) {
	result := func(output string) CommandResult {
		r := CommandResult{Argv: Argv{"make", "build"}, ExitCode: 2, Output: output}
		r.Failures = fingerprint(r, "")
		return r
	}
	base := BaselineFrom("c1", []CommandResult{result("npm error code EPERM")})
	if got := base.FailedVaguely(); !slices.Equal(got, []string{"make build"}) {
		t.Errorf("cannot judge the work: %v", got)
	}
	var rep VerifyReport
	Compare(&rep, []CommandResult{result("make: *** [web-gen] Error 1")}, base, []string{"a.go"})
	if !rep.Pass || len(rep.Warnings) != 1 {
		t.Errorf("a failure with other words: %+v", rep)
	}
	rep = VerifyReport{}
	Compare(&rep, []CommandResult{result("make: *** [web-gen] Error 1")}, Baseline{Commit: "c1"}, []string{"a.go"})
	if rep.Pass {
		t.Error("a command that passed before the work and fails after it was let through")
	}
}
