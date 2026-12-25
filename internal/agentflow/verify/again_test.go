package verify

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// failsOnce is a check that fails the first time and passes after that, with a line that names what failed.
func failsOnce(name string) Argv {
	return Argv{"/bin/sh", "-c", `test -e "$TMPDIR/ran" || { touch "$TMPDIR/ran"; echo "FAIL ` + name + `"; exit 1; }`}
}

func againReport(t *testing.T, cmd Argv, base Baseline, touched ...string) VerifyReport {
	t.Helper()
	cfg := newFB(t).worktree(t, time.Minute)
	ctx := context.Background()
	results, err := RunFeedback(ctx, cfg, []Argv{cmd})
	if err != nil {
		t.Fatal(err)
	}
	if err := RunAgain(ctx, cfg, results, base, touched, 1); err != nil {
		t.Fatal(err)
	}
	var rep VerifyReport
	Compare(&rep, results, base, touched)
	return rep
}

func TestACheckThatFailsByChanceIsOnlyNoted(t *testing.T) {
	rep := againReport(t, failsOnce("web/page_test.js"), Baseline{}, "a/a.go")
	if !rep.Pass || len(rep.NewFailures) != 0 {
		t.Errorf("a chance failure counts: %+v", rep)
	}
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], notSteady) || !strings.Contains(rep.Warnings[0], "web/page_test.js") {
		t.Errorf("it is not noted: %q", rep.Warnings)
	}
}

// The work has to leave tests that pass every time.
func TestAnUnsteadyTestOfTheWorkItselfIsAFailure(t *testing.T) {
	rep := againReport(t, failsOnce("web/page_test.js"), Baseline{}, "web/page_test.js")
	if rep.Pass || len(rep.Evidence) != 1 || !strings.Contains(rep.Evidence[0].Text, notSteady) {
		t.Errorf("an unsteady test of the work passes, or nobody says why: %+v", rep)
	}
}

func TestACheckThatFailsAgainIsAFailure(t *testing.T) {
	rep := againReport(t, Argv{"/bin/sh", "-c", "echo FAIL always; exit 1"}, Baseline{})
	if rep.Pass || len(rep.NewFailures) != 1 {
		t.Errorf("a real failure is lost: %+v", rep)
	}
}

func TestAGoTestStandsInTheFileThatHoldsIt(t *testing.T) {
	f := newFB(t)
	failure := Failure{Sig: "go test|example.com/m/a|TestOld/with_a_name", Dir: "a"}
	if !failure.standsIn(f.repo, []string{filepath.Join("a", "a_test.go")}) {
		t.Error("the test's own file was not recognized")
	}
	if failure.standsIn(f.repo, []string{"a/a.go", "b/b_test.go", "gone.go"}) {
		t.Error("a file without the test was taken for its own")
	}
}
