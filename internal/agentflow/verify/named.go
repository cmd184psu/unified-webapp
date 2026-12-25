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
	lines := strings.Split(r.Output, "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if m := reCompileError.FindStringSubmatch(line); m != nil {
			out = append(out, Failure{Sig: command + "|" + normalise(m[1]+": "+m[2]), Text: line})
		} else if reNamedFailure.MatchString(line) {
			out = append(out, Failure{Sig: command + "|" + normalise(reTestNumber.ReplaceAllString(line, "not ok")), Text: line, Shown: saidAfter(lines[i:])})
		}
	}
	return out
}

// saidAfter is the line that names a failure and what the test said next, up to the next failure.
func saidAfter(lines []string) string {
	const most = 20
	end := 1
	for end < min(most, len(lines)) && !reNamedFailure.MatchString(strings.TrimSpace(lines[end])) {
		end++
	}
	return strings.TrimSpace(strings.Join(lines[:end], "\n"))
}
