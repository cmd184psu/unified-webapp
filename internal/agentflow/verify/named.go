package verify

import (
	"regexp"
	"strings"
)

// Most test runners and scripts name each failure on a line of its own, and compilers each error with its place.
var (
	reNamedFailure = regexp.MustCompile(`^(?:FAIL(?:ED|URE)?:?\s+[^\s(]|not ok\s|[✗✖✘×]\s)`)
	reTestNumber   = regexp.MustCompile(`^not ok \d+(?: -)?`)
	reCompileError = regexp.MustCompile(`^(\S+\.\w+)(?:\(\d+,\d+\)|:\d+(?::\d+)?):\s*((?:fatal )?error\b.*)$`)
)

// namedFailures are the failures that a command's output names one by one. Numbers that move when a test or a line is
// added, such as a test's place in the list, are left out of the signature.
func namedFailures(command string, r CommandResult) []Failure {
	var out []Failure
	for _, line := range strings.Split(r.Output, "\n") {
		line = strings.TrimSpace(line)
		if m := reCompileError.FindStringSubmatch(line); m != nil {
			out = append(out, Failure{Sig: command + "|" + normalise(m[1]+": "+m[2]), Text: line})
		} else if reNamedFailure.MatchString(line) {
			out = append(out, Failure{Sig: command + "|" + normalise(reTestNumber.ReplaceAllString(line, "not ok")), Text: line})
		}
	}
	return out
}
