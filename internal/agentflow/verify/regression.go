package verify

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// GoRegressionArgs selects one test with fixed, uncached argv. The selector
// must already have passed RegressionProof.Validate.
func GoRegressionArgs(p model.RegressionProof) Argv {
	return Argv{"go", "test", "-json", "-count=1", "-run", "^" + p.Test + "$", "./" + path.Dir(p.File)}
}

// CheckGoRegression requires the named test to fail on base for any reason
// (a compile error or any failure text) and to run and pass on the task branch.
// The optional failure text is informational and never matched.
func CheckGoRegression(r CommandResult, p model.RegressionProof, base bool) error {
	if r.TimedOut || r.Truncated {
		return fmt.Errorf("%s did not produce complete test evidence", p.Test)
	}
	if base {
		action, packageAction := "", ""
		for _, line := range strings.Split(r.Output, "\n") {
			var event struct{ Action, Test, Output string }
			if json.Unmarshal([]byte(line), &event) != nil {
				continue
			}
			switch {
			case event.Test == "" && (event.Action == "pass" || event.Action == "fail" || event.Action == "skip"):
				packageAction = event.Action
			case event.Test == p.Test && (event.Action == "pass" || event.Action == "fail" || event.Action == "skip"):
				action = event.Action
			}
		}
		if r.ExitCode == 0 || action == "pass" || action == "skip" || packageAction == "pass" || packageAction == "skip" {
			return fmt.Errorf("%s did not fail on base (exit %d, test %q, package %q): green at base", p.Test, r.ExitCode, action, packageAction)
		}
		return nil
	}
	action, packageAction := "", ""
	ran := false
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
			}
		}
	}
	if r.Failed() || !ran || action != "pass" || packageAction != "pass" {
		return fmt.Errorf("%s did not run and pass on head (exit %d, test %q, package %q): red at head", p.Test, r.ExitCode, action, packageAction)
	}
	return nil
}

func brief(s string) string {
	const maxBytes = 300
	if len(s) > maxBytes {
		return s[:maxBytes] + " ..."
	}
	return s
}
