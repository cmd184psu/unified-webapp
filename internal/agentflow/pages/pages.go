// Package pages finds out from the code whether a page works with its server. A model that was asked said yes to a page
// that was only a mockup (UNIFIED-294, 28 December 2026), so this is not left to a model.
package pages

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// Fault is one thing wrong with a file of a page.
type Fault struct {
	Line int
	Text string
}

var (
	routeLine = regexp.MustCompile(`\.Handle(?:Func)?\(\s*"((?:GET|POST|PUT|PATCH|DELETE) /[^"]*)"`)
	// mockupWords are what only a page says that does not do its work yet.
	mockupWords = regexp.MustCompile(`(?i)draft mockup|names and numbers are made up|in the real app|(static|ships?|shipped) .{0,40}\bmockup|\bmockup (already )?ships|part of a later (slice|step|task)|lorem ipsum`)
	readsSource = regexp.MustCompile(`readFileSync\([^)]*\.(html|css|tsx?|jsx?|mjs)["'` + "`" + `]`)
	runsCode    = regexp.MustCompile(`(from|import|import\(|require\()\s*["'` + "`" + `]\.\.?/`)
	parameter   = regexp.MustCompile(`\\\{[^}]*\\\}`)
	pageEndings = []string{".html", ".ts", ".tsx", ".js", ".jsx", ".mjs"}
)

const (
	leftMockup = "this is still the mockup: the page has to do its work with the server, with real data"
	neverRuns  = "these tests only look for words in the source and never run the page; import it, use its controls, and check the requests it sends and the answers it shows"
)

// Routes are the addresses a Go file serves, each with its method.
func Routes(src string) []string {
	var out []string
	for _, m := range routeLine.FindAllStringSubmatch(src, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// Uncalled are the routes whose address is in none of the sources of a page.
func Uncalled(routes, sources []string) []string {
	all := strings.Join(sources, "\n")
	var out []string
	for _, r := range routes {
		if !isCalled(r, all) {
			out = append(out, r)
		}
	}
	return out
}

// isCalled looks for a route's address in a text that is a script: whole, or put together from pieces.
func isCalled(route, source string) bool {
	_, address, _ := strings.Cut(route, " ")
	pattern := regexp.QuoteMeta(address)
	ends := `["'` + "`" + `?]`
	if strings.HasSuffix(pattern, `\}`) {
		last := strings.LastIndex(pattern, `\{`)
		pattern, ends = pattern[:last], `(\$\{[^/\s]+\}|["'`+"`"+`]\s*\+)`
	}
	between := `(?:[^/\s]+|["'` + "`" + `]\s*\+[^+]+\+\s*["'` + "`" + `])`
	pattern = parameter.ReplaceAllLiteralString(pattern, between)
	return regexp.MustCompile(pattern + ends).MatchString(source)
}

// MockupLeft are the lines in which a page says that it is a mockup or that something else does the work.
func MockupLeft(src string) []int {
	var out []int
	for i, line := range strings.Split(src, "\n") {
		if mockupWords.MatchString(line) {
			out = append(out, i+1)
		}
	}
	return out
}

// OnlyReadsSource says whether a test reads the page's files as text and runs none of its code.
func OnlyReadsSource(test string) bool {
	return readsSource.MatchString(test) && !runsCode.MatchString(test)
}

// IsPage says whether a file is part of a page that people use. Mockups, tests and built files are not.
func IsPage(file string) bool {
	return slices.Contains(pageEndings, path.Ext(file)) && !model.IsTestFile(file) && !strings.HasPrefix(file, "docs/") &&
		!strings.Contains(file, "mockup") && !strings.Contains(file, "/dist/")
}

// Faults are what a change brings into one file of a page or its tests.
func Faults(file, before, after string) []Fault {
	if model.IsTestFile(file) {
		if OnlyReadsSource(after) && !OnlyReadsSource(before) {
			return []Fault{{Line: 1, Text: neverRuns}}
		}
		return nil
	}
	if !IsPage(file) || len(MockupLeft(after)) <= len(MockupLeft(before)) {
		return nil
	}
	var out []Fault
	for _, line := range MockupLeft(after) {
		out = append(out, Fault{Line: line, Text: leftMockup})
	}
	return out
}
