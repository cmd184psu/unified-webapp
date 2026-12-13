// Package lint holds agentflow's deterministic, multi-language diff lint.
package lint

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// LintDiff runs every registered lint rule over the added side of a unified
// diff and returns the resulting findings, each carrying the file, line and
// rule that produced it (FR1). A language with no adapter is left unchecked
// rather than reported clean.

type lintDiffParser struct {
	findings    []Violation
	currentPath string
	content     []string
	inHunk      bool
	newLine     int
	hunkRe      *regexp.Regexp
}

func newLintDiffParser() *lintDiffParser {
	return &lintDiffParser{
		findings: []Violation{},
		hunkRe:   regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`),
	}
}

func (p *lintDiffParser) flushCurrent() {
	if p.currentPath == "" {
		p.content = nil
		p.inHunk = false
		p.newLine = 1
		return
	}
	ex := ExtractorForPath(p.currentPath)
	if ex != nil {
		src := strings.Join(p.content, "\n")
		if len(p.content) > 0 {
			src += "\n"
		}
		facts, err := ex.Extract(p.currentPath, []byte(src))
		if err == nil {
			p.findings = append(p.findings, Lint(facts)...)
		}
	} else if p.currentPath != "" && IsUncheckedPath(p.currentPath) && isLintCodePath(p.currentPath) {
		p.findings = append(p.findings, Violation{
			Path:    p.currentPath,
			File:    p.currentPath,
			Line:    1,
			Rule:    "unchecked",
			Message: "unchecked",
		})
	}
	p.currentPath = ""
	p.content = nil
	p.inHunk = false
	p.newLine = 1
}

func (p *lintDiffParser) handleNewFileHeader(line string) {
	if p.currentPath != "" {
		p.flushCurrent()
	}
	pathText := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
	if idx := strings.IndexByte(pathText, '\t'); idx >= 0 {
		pathText = pathText[:idx]
	}
	pathText = strings.TrimSpace(pathText)
	if pathText == "/dev/null" {
		p.currentPath = ""
		p.content = nil
		p.inHunk = false
		p.newLine = 1
		return
	}
	pathText = strings.TrimPrefix(pathText, "b/")
	p.currentPath = pathText
	p.content = nil
	p.inHunk = false
	p.newLine = 1
}

func (p *lintDiffParser) handleHunkHeader(line string) {
	m := p.hunkRe.FindStringSubmatch(line)
	if m == nil || p.currentPath == "" {
		return
	}
	start, _ := strconv.Atoi(m[3])
	p.newLine = start
	for len(p.content) < p.newLine-1 {
		p.content = append(p.content, "")
	}
	p.inHunk = true
}

func (p *lintDiffParser) ensureLineSlot() {
	for len(p.content) < p.newLine-1 {
		p.content = append(p.content, "")
	}
}

func (p *lintDiffParser) handleBodyLine(line string) {
	prefix := line[0]
	text := ""
	if len(line) > 1 {
		text = line[1:]
	}
	switch prefix {
	case ' ':
		p.ensureLineSlot()
		if p.newLine-1 < len(p.content) {
			p.content[p.newLine-1] = text
		} else {
			p.content = append(p.content, text)
		}
		p.newLine++
	case '+':
		p.ensureLineSlot()
		if p.newLine-1 < len(p.content) {
			p.content[p.newLine-1] = text
		} else {
			p.content = append(p.content, text)
		}
		p.newLine++
	case '-':
	case '\\':
	}
}

func (p *lintDiffParser) handleLine(line string) {
	if strings.HasPrefix(line, "diff --git ") {
		p.flushCurrent()
		return
	}
	if strings.HasPrefix(line, "--- ") {
		return
	}
	if strings.HasPrefix(line, "+++ ") {
		p.handleNewFileHeader(line)
		return
	}
	if strings.HasPrefix(line, "@@ ") {
		p.handleHunkHeader(line)
		return
	}
	if !p.inHunk || p.currentPath == "" {
		return
	}
	if line == "" {
		return
	}
	p.handleBodyLine(line)
}

func LintDiff(diff string) []Violation {
	p := newLintDiffParser()
	for _, line := range strings.Split(diff, "\n") {
		p.handleLine(line)
	}
	p.flushCurrent()
	return p.findings
}

func LintDiffBytes(diff []byte) []Violation { return LintDiff(string(diff)) }

// isLintCodePath reports whether path is a source-code file that the lint
// considers in scope for unchecked reporting: a code file with no grammar
// adapter. Non-code files (docs, config, data) are ignored, not unchecked.
func isLintCodePath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go", ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".mts",
		".py", ".cs", ".rs", ".java", ".kt", ".swift", ".rb", ".php",
		".c", ".cpp", ".cc", ".h", ".hpp":
		return true
	}
	return false
}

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
}

type Linter struct{}

func NewLinter() *Linter                     { return &Linter{} }
func New() *Linter                           { return &Linter{} }
func (Linter) Lint(diff string) []Violation  { return LintDiff(diff) }
func (Linter) Run(diff string) []Violation   { return LintDiff(diff) }
func (Linter) Check(diff string) []Violation { return LintDiff(diff) }
