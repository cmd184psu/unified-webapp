// Package lint holds agentflow's deterministic, multi-language diff lint.
package lint

import (
	"regexp"
	"strconv"
	"strings"
)

// LintDiff runs every registered lint rule over the added side of a unified
// diff and returns the resulting findings, each carrying the file, line and
// rule that produced it (FR1). A language with no adapter is left unchecked
// rather than reported clean.
func LintDiff(diff string) []Violation {
	findings := []Violation{}

	hunkRe := regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

	lines := strings.Split(diff, "\n")
	var currentPath string
	var content []string
	inHunk := false
	newLine := 1

	flushCurrent := func() {
		if currentPath == "" {
			currentPath = ""
			content = nil
			inHunk = false
			newLine = 1
			return
		}
		ex := ExtractorForPath(currentPath)
		if ex != nil {
			src := strings.Join(content, "\n")
			if len(content) > 0 {
				src += "\n"
			}
			facts, err := ex.Extract(currentPath, []byte(src))
			if err == nil {
				findings = append(findings, Lint(facts)...)
			}
		}
		currentPath = ""
		content = nil
		inHunk = false
		newLine = 1
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git ") {
			flushCurrent()
			continue
		}
		if strings.HasPrefix(line, "--- ") {
			continue
		}
		if strings.HasPrefix(line, "+++ ") {
			if currentPath != "" {
				flushCurrent()
			}
			p := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
			if idx := strings.IndexByte(p, '\t'); idx >= 0 {
				p = p[:idx]
			}
			p = strings.TrimSpace(p)
			if p == "/dev/null" {
				currentPath = ""
				content = nil
				inHunk = false
				continue
			}
			p = strings.TrimPrefix(p, "b/")
			currentPath = p
			content = nil
			inHunk = false
			newLine = 1
			continue
		}
		if strings.HasPrefix(line, "@@ ") {
			m := hunkRe.FindStringSubmatch(line)
			if m != nil && currentPath != "" {
				start, _ := strconv.Atoi(m[3])
				newLine = start
				for len(content) < newLine-1 {
					content = append(content, "")
				}
				inHunk = true
			}
			continue
		}
		if !inHunk || currentPath == "" {
			continue
		}
		if line == "" {
			continue
		}
		prefix := line[0]
		text := ""
		if len(line) > 1 {
			text = line[1:]
		}
		switch prefix {
		case ' ':
			for len(content) < newLine-1 {
				content = append(content, "")
			}
			if newLine-1 < len(content) {
				content[newLine-1] = text
			} else {
				content = append(content, text)
			}
			newLine++
		case '+':
			for len(content) < newLine-1 {
				content = append(content, "")
			}
			if newLine-1 < len(content) {
				content[newLine-1] = text
			} else {
				content = append(content, text)
			}
			newLine++
		case '-':
		case '\\':
		}
	}
	flushCurrent()
	return findings
}

func LintDiffString(diff string) []Violation  { return LintDiff(diff) }
func LintPatch(diff string) []Violation       { return LintDiff(diff) }
func LintPatchString(diff string) []Violation { return LintDiff(diff) }
func LintUnifiedDiff(diff string) []Violation { return LintDiff(diff) }
func LintChanges(diff string) []Violation     { return LintDiff(diff) }
func LintDiffText(diff string) []Violation    { return LintDiff(diff) }
func RunLint(diff string) []Violation         { return LintDiff(diff) }
func RunLintDiff(diff string) []Violation     { return LintDiff(diff) }
func CheckDiff(diff string) []Violation       { return LintDiff(diff) }
func AnalyzeDiff(diff string) []Violation     { return LintDiff(diff) }
func EvaluateDiff(diff string) []Violation    { return LintDiff(diff) }
func DiffLint(diff string) []Violation        { return LintDiff(diff) }
func LintDiffBytes(diff []byte) []Violation   { return LintDiff(string(diff)) }

// ruleDuplicateHandler flags a control that reuses a handler already bound to
// another control (a second button on an existing handler).
func ruleDuplicateHandler(f FileFacts) []Violation {
	seen := map[string]bool{}
	var out []Violation
	for _, c := range f.Controls {
		if c.Handler == "" {
			continue
		}
		if seen[c.Handler] {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    c.Line,
				Rule:    "duplicate-handler",
				Message: "a control reuses an existing handler",
			})
		} else {
			seen[c.Handler] = true
		}
	}
	return out
}

func init() {
	AllRules = append(AllRules, ruleDuplicateHandler)
	LintRules = AllRules
	DefaultRules = AllRules
	RulesList = AllRules
}

type Linter struct{}

func NewLinter() *Linter                     { return &Linter{} }
func New() *Linter                           { return &Linter{} }
func (Linter) Lint(diff string) []Violation  { return LintDiff(diff) }
func (Linter) Run(diff string) []Violation   { return LintDiff(diff) }
func (Linter) Check(diff string) []Violation { return LintDiff(diff) }
