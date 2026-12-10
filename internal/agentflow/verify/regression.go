package verify

import (
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// GoRegressionArgs selects one test with fixed, uncached argv. The selector
// must already have passed RegressionProof.Validate.
func GoRegressionArgs(p model.RegressionProof) Argv {
	return Argv{"go", "test", "-json", "-count=1", "-run", "^" + p.Test + "$", "./" + path.Dir(p.File)}
}

// CheckGoRegression requires an actual terminal event for the named test.
// A compiler error, skip, timeout or unrelated failure is never red evidence.
func CheckGoRegression(r CommandResult, p model.RegressionProof, base bool) error {
	if r.TimedOut || r.Truncated {
		return fmt.Errorf("%s did not produce complete test evidence", p.Test)
	}
	action, packageAction := "", ""
	ran, assertion := false, false
	failures := 0
	for _, line := range strings.Split(r.Output, "\n") {
		var event struct{ Action, Test, Output string }
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			if strings.TrimSpace(line) != "" {
				return fmt.Errorf("%s: Go did not produce a complete test event stream: %s", p.Test, brief(line))
			}
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(event.Output), "panic:") || strings.HasPrefix(strings.TrimSpace(event.Output), "fatal error:") {
			return fmt.Errorf("%s crashed before supplying regression evidence", p.Test)
		}
		switch {
		case event.Test == "" && (event.Action == "pass" || event.Action == "fail" || event.Action == "skip"):
			packageAction = event.Action
		case event.Test == p.Test:
			switch event.Action {
			case "run":
				ran = true
			case "pass", "fail", "skip":
				action = event.Action
			case "output":
				assertion = assertion || reportsAssertion(event.Output, p)
			}
		}
		if event.Test != "" && event.Action == "fail" {
			failures++
		}
	}
	if base {
		if r.ExitCode != 1 || !ran || action != "fail" || packageAction != "fail" || failures != 1 || !assertion {
			return fmt.Errorf("%s did not fail on base with the expected assertion %q (exit %d, test %q, package %q): green at base", p.Test, p.Failure, r.ExitCode, action, packageAction)
		}
	} else if r.Failed() || !ran || action != "pass" || packageAction != "pass" {
		return fmt.Errorf("%s did not run and pass on head (exit %d, test %q, package %q): red at head", p.Test, r.ExitCode, action, packageAction)
	}
	return nil
}

// reportsAssertion matches the testing package's file:line diagnostic for
// this source, rather than a test banner or an unrelated line of output.
func reportsAssertion(output string, p model.RegressionProof) bool {
	rest, found := strings.CutPrefix(strings.TrimLeft(output, " \t"), path.Base(p.File)+":")
	if !found {
		return false
	}
	line, text, found := strings.Cut(rest, ": ")
	n, err := strconv.Atoi(line)
	return found && err == nil && n > 0 && strings.TrimSuffix(text, "\n") == p.Failure
}

func brief(s string) string {
	const maxBytes = 300
	if len(s) > maxBytes {
		return s[:maxBytes] + " ..."
	}
	return s
}
