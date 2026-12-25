package verify

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Some checks fail now and then for no reason in the code, such as a page test on a busy computer. Nobody can repair
// that, so a check that failed runs again on the same code. When it passes then, what failed is only noted.

// notSteady is said about a failure that did not come back.
const notSteady = "failed once and passed when it ran again on the same code"

// RunAgain runs the failed checks again, at most so many times, and marks the failures that did not come back. A test
// that one of the touched files holds stays a failure: the work has to leave steady tests.
func RunAgain(ctx context.Context, cfg FeedbackConfig, results []CommandResult, base Baseline, touched []string, times int) error {
	for range times {
		cmds, places := failedChecks(results, base)
		if len(cmds) == 0 {
			return nil
		}
		again, err := RunFeedback(ctx, cfg, cmds)
		if err != nil {
			return err
		}
		for i, result := range again {
			if len(base.newFailures(result)) == 0 {
				results[places[i]].forgive(base, cfg.Spec.Worktree, touched)
			}
		}
	}
	return nil
}

// failedChecks are the checks with new failures, and where they stand. One that ran out of time does not run again.
func failedChecks(results []CommandResult, base Baseline) ([]Argv, []int) {
	var cmds []Argv
	var places []int
	for i, r := range results {
		if !r.TimedOut && !r.again && len(base.newFailures(r)) > 0 {
			cmds, places = append(cmds, r.Argv), append(places, i)
		}
	}
	return cmds, places
}

// Accepts says whether a check passed, apart from failures that were there before.
func (b Baseline) Accepts(r CommandResult) bool {
	return !r.TimedOut && len(b.newFailures(r)) == 0
}

// newFailures are the failures of a check that were not there before.
func (b Baseline) newFailures(r CommandResult) []Failure {
	var out []Failure
	for _, f := range r.Failures {
		if !b.Has(f.Sig) {
			out = append(out, f)
		}
	}
	return out
}

// forgive takes the new failures out of a result that passed when it ran again.
func (r *CommandResult) forgive(base Baseline, worktree string, touched []string) {
	r.again = true
	var kept []Failure
	for _, f := range r.Failures {
		switch {
		case base.Has(f.Sig):
			kept = append(kept, f)
		case f.standsIn(worktree, touched):
			f.Shown = strings.TrimSpace("It " + notSteady + ". " + f.evidence())
			kept = append(kept, f)
		default:
			r.Unsteady = append(r.Unsteady, f)
		}
	}
	r.Failures = kept
}

// standsIn says whether the failing test is in one of the files: a Go test by its function, anything else by its path.
func (f Failure) standsIn(worktree string, files []string) bool {
	name := f.Sig[strings.LastIndex(f.Sig, "|")+1:]
	test, _, _ := strings.Cut(name, "/")
	return slices.ContainsFunc(files, holder{worktree: worktree, name: name, function: []byte("func " + test + "(")}.holds)
}

type holder struct {
	worktree, name string
	function       []byte
}

func (h holder) holds(file string) bool {
	if strings.Contains(h.name, file) {
		return true
	}
	b, err := os.ReadFile(filepath.Join(h.worktree, file))
	return err == nil && bytes.Contains(b, h.function)
}
