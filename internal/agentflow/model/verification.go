package model

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

// GoRegressionMarker is an acceptance qualifier persisted with the criterion
// and pinned by the existing queue hash. It names a runner capability, never a command.
const GoRegressionMarker = "[regression:go]"

var (
	baseFailure = regexp.MustCompile(`(?i)\bred[ /-]+base\b|\bfail(?:s|ed|ing)?\s+(?:(?:on|against|at)\s+(?:the\s+)?base|before\s+(?:the\s+)?(?:fix|change|patch))\b`)
	headPass    = regexp.MustCompile(`(?i)\bgreen[ /-]+head\b|\bpass(?:es|ed|ing)?\s+(?:(?:on|against|at)\s+(?:the\s+)?(?:head|candidate)|after\s+(?:the\s+)?(?:fix|change|patch))\b`)
	// Only imperative calls to named check commands are invalid. Writing a
	// test and specifying what passes are ordinary implementation requirements.
	workerCheck = regexp.MustCompile("(?im)(?:^|[.!?;]\\s+|\\bmust\\s+)(?:then\\s+)?(?:run|execute)\\s+`?(?:go\\s+(?:test|vet|build)|dotnet\\s+(?:test|build)|npm\\s+test|pytest)(?:[ \\t`.,;!?:]|$)")
	goTestName  = regexp.MustCompile(`^Test(?:[A-Z0-9_][A-Za-z0-9_]*)?$`)
)

func isGoRegressionFile(file string) bool {
	name := path.Base(file)
	return strings.HasSuffix(name, "_test.go") && name[0] != '_' && name[0] != '.' &&
		fs.ValidPath(file) && !strings.ContainsAny(file, "\\:")
}

func HasGoRegressionFile(files []string) bool {
	return slices.ContainsFunc(files, isGoRegressionFile)
}

// RequestsBeforeAfter recognises old paired evidence requests. It is a
// compatibility rule for prose saved before the explicit qualifier existed.
func RequestsBeforeAfter(text string) bool {
	return baseFailure.MatchString(text) && headPass.MatchString(text)
}

func RequiresGoRegression(prompt string, acceptance, files []string) bool {
	text := prompt + "\n" + strings.Join(acceptance, "\n")
	return strings.Contains(text, GoRegressionMarker) || (HasGoRegressionFile(files) && RequestsBeforeAfter(text))
}

func CheckCompiledVerification(prompt string, acceptance, files []string) error {
	for _, criterion := range acceptance {
		if strings.Contains(strings.ReplaceAll(criterion, GoRegressionMarker, ""), "[regression:") {
			return fmt.Errorf("unsupported regression qualifier: use %s for a named Go test", GoRegressionMarker)
		}
	}
	for _, instruction := range append([]string{prompt}, acceptance...) {
		if workerCheck.MatchString(strings.TrimSpace(reIDLabel.ReplaceAllString(instruction, ""))) {
			return fmt.Errorf("execution belongs to runner-owned verification: tell the worker what behavior and tests to write and put the expected outcomes in acceptance")
		}
	}
	if strings.Contains(prompt, GoRegressionMarker) {
		return fmt.Errorf("%s belongs in runner-owned acceptance, not in the worker prompt", GoRegressionMarker)
	}
	if strings.Contains(strings.Join(acceptance, "\n"), GoRegressionMarker) {
		if !HasGoRegressionFile(files) {
			return fmt.Errorf("%s requires a repository-relative _test.go file in files_touched", GoRegressionMarker)
		}
	} else if RequiresGoRegression(prompt, acceptance, files) {
		return fmt.Errorf("retain runner-owned red/base and green/head evidence with %s in acceptance", GoRegressionMarker)
	}
	return nil
}

// RegressionProof selects a Go test that must fail on the task's pinned base
// (for any reason) and pass on the task branch. The failure text is optional
// and informational. The runner chooses the argv, sandbox and revisions.
type RegressionProof struct {
	File    string `json:"file"`
	Test    string `json:"test"`
	Failure string `json:"failure,omitempty"`
}

func (p RegressionProof) Validate() error {
	if !isGoRegressionFile(p.File) {
		return fmt.Errorf("file must be a repository-relative _test.go path")
	}
	if !goTestName.MatchString(p.Test) || len(p.Test) > 128 {
		return fmt.Errorf("test must be an exact top-level Go test name")
	}
	if p.Failure != "" && (strings.TrimSpace(p.Failure) == "" || len(p.Failure) > 500 || strings.ContainsAny(p.Failure, "\r\n")) {
		return fmt.Errorf("failure must be a single nonempty assertion message of at most 500 bytes")
	}
	return nil
}
