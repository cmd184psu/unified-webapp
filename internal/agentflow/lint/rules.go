// Package lint holds agentflow's deterministic, multi-language diff lint.
package lint

import (
	"fmt"
	"strings"
	"unicode"
)

// Violation is one lint failure. It names the file, line and rule that
// produced it, as required by FR1.
type Violation struct {
	// Path is the repository-relative path of the offending file.
	Path string `json:"path"`
	// File is an alias for Path (some callers/tests use File).
	File string `json:"file"`
	// Line is the 1-based line number of the offending construct.
	Line int `json:"line"`
	// Rule is the stable name of the rule that failed.
	Rule string `json:"rule"`
	// Message is a human-readable description of the failure.
	Message string `json:"message"`
}

// Rule is a function that turns one FileFacts into zero or more violations.
type Rule func(FileFacts) []Violation

// Thresholds for the D1 rules.
const (
	MaxFunctionLines       = 60
	MaxFunctionParameters  = 6
	MaxClosureLines        = 3
	MaxStringLiteralLen    = 200
	MaxFunctionCalls       = 20
	MaxFunctionAssignments = 15
	MaxFileLines           = 1000
)

// ruleLongFunction flags functions whose body spans more than MaxFunctionLines.
func ruleLongFunction(f FileFacts) []Violation {
	var out []Violation
	for _, fn := range f.Functions {
		lines := fn.EndLine - fn.StartLine + 1
		if lines > MaxFunctionLines {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    fn.StartLine,
				Rule:    "long-function",
				Message: fmt.Sprintf("the function has %d lines, %d are allowed; split it by job", lines, MaxFunctionLines),
			})
		}
	}
	return out
}

// ruleTooManyParameters flags functions with more than MaxFunctionParameters
// parameters.
func ruleTooManyParameters(f FileFacts) []Violation {
	var out []Violation
	for _, fn := range f.Functions {
		if len(fn.Parameters) > MaxFunctionParameters {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    fn.StartLine,
				Rule:    "too-many-parameters",
				Message: "function has too many parameters",
			})
		}
	}
	return out
}

// ruleLongClosure flags closures whose span exceeds MaxClosureLines, except
// the event-handler, sort and stdlib callbacks D1 permits.
func ruleLongClosure(f FileFacts) []Violation {
	var out []Violation
	for _, c := range f.Closures {
		lines := c.EndLine - c.StartLine + 1
		if lines <= MaxClosureLines {
			continue
		}
		if allowedClosureCallee(c) {
			continue
		}
		out = append(out, Violation{
			Path:    f.Path,
			File:    f.Path,
			Line:    c.StartLine,
			Rule:    "long-closure",
			Message: "closure spans too many lines",
		})
	}
	return out
}

// ruleLongStringLiteral flags string literals longer than MaxStringLiteralLen.
func ruleLongStringLiteral(f FileFacts) []Violation {
	var out []Violation
	for _, s := range f.StringLiterals {
		if s.Length > MaxStringLiteralLen {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    s.Line,
				Rule:    "long-string-literal",
				Message: "string literal is too long",
			})
		}
	}
	return out
}

// ruleTooManyCalls flags functions that make more than MaxFunctionCalls calls.
func ruleTooManyCalls(f FileFacts) []Violation {
	var out []Violation
	for _, fn := range f.Functions {
		if len(fn.Calls) > MaxFunctionCalls {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    fn.StartLine,
				Rule:    "too-many-calls",
				Message: "function makes too many calls",
			})
		}
	}
	return out
}

// ruleTooManyAssignments flags functions that assign to more than
// MaxFunctionAssignments variables.
func ruleTooManyAssignments(f FileFacts) []Violation {
	var out []Violation
	for _, fn := range f.Functions {
		if len(fn.Assigned) > MaxFunctionAssignments {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    fn.StartLine,
				Rule:    "too-many-assignments",
				Message: "function assigns to too many variables",
			})
		}
	}
	return out
}

func firstLine(f FileFacts) int {
	for _, fn := range f.Functions {
		if fn.StartLine > 0 {
			return fn.StartLine
		}
	}
	for _, c := range f.Closures {
		if c.StartLine > 0 {
			return c.StartLine
		}
	}
	for _, s := range f.StringLiterals {
		if s.Line > 0 {
			return s.Line
		}
	}
	for _, c := range f.CallExpressions {
		if c.Line > 0 {
			return c.Line
		}
	}
	for _, c := range f.Controls {
		if c.Line > 0 {
			return c.Line
		}
	}
	return 1
}

// D1 fingerprints.

func ruleExportedAlias(f FileFacts) []Violation {
	if len(f.Aliases) == 0 && len(f.ExportedAliases) == 0 && len(f.TypeAliases) == 0 {
		return nil
	}
	return []Violation{{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "exported-alias", Message: "a second exported name for the same thing"}}
}

func ruleVariadicAnyParams(f FileFacts) []Violation {
	var out []Violation
	for _, fn := range f.Functions {
		for _, p := range fn.Parameters {
			low := strings.ToLower(p)
			if strings.Contains(p, "...") && (strings.Contains(low, "any") || strings.Contains(low, "interface{}")) {
				out = append(out, Violation{Path: f.Path, File: f.Path, Line: fn.StartLine, Rule: "variadic-any-params", Message: "variadic any-typed parameter"})
				break
			}
		}
	}
	return out
}

func containsGlobalTarget(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	for _, g := range []string{"global", "document", "window"} {
		if low == g || strings.HasPrefix(low, g+".") || strings.HasPrefix(low, g+"[") {
			return true
		}
	}
	return false
}

func ruleTestHarnessGlobal(f FileFacts) []Violation {
	var out []Violation
	seen := false
	for _, fn := range f.Functions {
		for _, a := range fn.Assigned {
			if containsGlobalTarget(a) {
				out = append(out, Violation{Path: f.Path, File: f.Path, Line: fn.StartLine, Rule: "test-harness-global", Message: "test-harness global/document/window assignment"})
				seen = true
				break
			}
		}
		if seen {
			break
		}
	}
	if !seen {
		for _, a := range append(append([]string{}, f.GlobalAssignments...), f.PackageGlobals...) {
			if containsGlobalTarget(a) {
				out = append(out, Violation{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "test-harness-global", Message: "test-harness global/document/window assignment"})
				break
			}
		}
	}
	// also if GlobalAssignments non-empty treated as test harness? Only if contains target; handled.
	return out
}

func ruleAffixLiteralLists(f FileFacts) []Violation {
	if len(f.AffixLiterals) > 0 {
		return []Violation{{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "affix-literal-lists", Message: "affix-literal list"}}
	}
	// heuristic: five or more string literals whose normalized forms (case and
	// separators removed) share a common prefix or suffix of length >=3, i.e.
	// literals differing only by case, separator, or affix.
	if len(f.StringLiterals) >= 5 {
		normalized := make([]string, len(f.StringLiterals))
		for i, s := range f.StringLiterals {
			normalized[i] = normalizeAffixLiteral(s.Value)
		}
		// common prefix
		prefix := normalized[0]
		for _, v := range normalized[1:] {
			for !strings.HasPrefix(v, prefix) && len(prefix) > 0 {
				prefix = prefix[:len(prefix)-1]
			}
		}
		if len(prefix) >= 3 {
			return []Violation{{Path: f.Path, File: f.Path, Line: f.StringLiterals[0].Line, Rule: "affix-literal-lists", Message: "affix-literal list"}}
		}
		// common suffix
		suffix := normalized[0]
		for _, v := range normalized[1:] {
			for !strings.HasSuffix(v, suffix) && len(suffix) > 0 {
				if len(suffix) == 0 {
					break
				}
				suffix = suffix[1:]
			}
		}
		if len(suffix) >= 3 {
			return []Violation{{Path: f.Path, File: f.Path, Line: f.StringLiterals[0].Line, Rule: "affix-literal-lists", Message: "affix-literal list"}}
		}
	}
	return nil
}

// normalizeAffixLiteral lowercases a literal and drops separator characters so
// that values differing only by case or separator compare equal.
func normalizeAffixLiteral(s string) string {
	low := strings.ToLower(s)
	var b strings.Builder
	for _, r := range low {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func ruleMultiShapeRetry(f FileFacts) []Violation {
	if len(f.Retries) > 0 || len(f.RetryShapes) > 0 {
		return []Violation{{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "multi-shape-retry", Message: "multi-shape retry"}}
	}
	// heuristic: >=2 call expressions whose callee contains "retry"
	var lines []int
	for _, c := range f.CallExpressions {
		if strings.Contains(strings.ToLower(c.Callee), "retry") {
			lines = append(lines, c.Line)
		}
	}
	if len(lines) >= 2 {
		line := lines[0]
		if line == 0 {
			line = 1
		}
		return []Violation{{Path: f.Path, File: f.Path, Line: line, Rule: "multi-shape-retry", Message: "multi-shape retry"}}
	}
	return nil
}

func ruleAlertConfirmPrompt(f FileFacts) []Violation {
	var out []Violation
	for _, c := range f.CallExpressions {
		low := strings.ToLower(c.Callee)
		if low == "alert" || low == "confirm" || low == "prompt" {
			line := c.Line
			if line == 0 {
				line = 1
			}
			out = append(out, Violation{Path: f.Path, File: f.Path, Line: line, Rule: "alert-confirm-prompt", Message: "alert/confirm/prompt usage"})
		}
	}
	// also function calls
	for _, fn := range f.Functions {
		for _, call := range fn.Calls {
			low := strings.ToLower(call)
			if low == "alert" || low == "confirm" || low == "prompt" {
				out = append(out, Violation{Path: f.Path, File: f.Path, Line: fn.StartLine, Rule: "alert-confirm-prompt", Message: "alert/confirm/prompt usage"})
				break
			}
		}
	}
	return out
}

func ruleCheckbox(f FileFacts) []Violation {
	var out []Violation
	for _, c := range f.Controls {
		if strings.EqualFold(c.Kind, "checkbox") {
			line := c.Line
			if line == 0 {
				line = 1
			}
			out = append(out, Violation{Path: f.Path, File: f.Path, Line: line, Rule: "checkbox", Message: "checkbox control"})
		}
	}
	return out
}

func wordCount(s string) int {
	fields := strings.Fields(s)
	return len(fields)
}

func ruleTwoWordButtonLabel(f FileFacts) []Violation {
	var out []Violation
	for _, c := range f.Controls {
		if strings.EqualFold(c.Kind, "button") && wordCount(c.Label) > 2 {
			line := c.Line
			if line == 0 {
				line = 1
			}
			out = append(out, Violation{Path: f.Path, File: f.Path, Line: line, Rule: "two-word-button-label", Message: "button label exceeds two words"})
		}
	}
	return out
}

func ruleLongFile(f FileFacts) []Violation {
	n := f.Lines
	if f.LineCount > n {
		n = f.LineCount
	}
	if f.TotalLines > n {
		n = f.TotalLines
	}
	if f.FileLines > n {
		n = f.FileLines
	}
	if f.NLines > n {
		n = f.NLines
	}
	// derive from function spans
	for _, fn := range f.Functions {
		if fn.EndLine > n {
			n = fn.EndLine
		}
	}
	for _, c := range f.Closures {
		if c.EndLine > n {
			n = c.EndLine
		}
	}
	if n > MaxFileLines {
		return []Violation{{Path: f.Path, File: f.Path, Line: 1, Rule: "1000-line-file", Message: "file exceeds 1000 lines"}}
	}
	return nil
}

func ruleStyleAttribute(f FileFacts) []Violation {
	if len(f.StyleAttributes) > 0 {
		return []Violation{{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "style-attribute", Message: "style attribute usage"}}
	}
	for _, c := range f.Controls {
		if strings.TrimSpace(c.Style) != "" {
			line := c.Line
			if line == 0 {
				line = 1
			}
			return []Violation{{Path: f.Path, File: f.Path, Line: line, Rule: "style-attribute", Message: "style attribute usage"}}
		}
	}
	return nil
}

func paramName(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	// Take the leading identifier, dropping type information and
	// punctuation so "x int", "x: number" and "x" all yield "x".
	fields := strings.FieldsFunc(p, func(r rune) bool {
		return r == ' ' || r == ':' || r == ',' || r == '(' || r == ')' || r == '[' || r == ']' || r == '*' || r == '.' || r == '{' || r == '}'
	})
	if len(fields) == 0 {
		return ""
	}
	return strings.TrimSpace(fields[0])
}

func ruleSingleCallWrapper(f FileFacts) []Violation {
	var out []Violation
	for _, fn := range f.Functions {
		if forwardsParametersUnchanged(fn) {
			out = append(out, Violation{Path: f.Path, File: f.Path, Line: fn.StartLine, Rule: "single-call-wrapper", Message: "single-call wrapper"})
		}
	}
	return out
}

// forwardsParametersUnchanged reports whether fn's body is a single call that
// passes the function's own parameters through unchanged. A body that converts
// an argument, wraps an error or fixes arguments is not a wrapper.
func forwardsParametersUnchanged(fn Function) bool {
	if len(fn.Calls) != 1 || len(fn.Assigned) > 0 {
		return false
	}
	if len(fn.Parameters) != len(fn.Arguments) {
		return false
	}
	for i := range fn.Parameters {
		if paramName(fn.Parameters[i]) != strings.TrimSpace(fn.Arguments[i]) {
			return false
		}
	}
	return true
}

// functionalChainMethods are the higher-order methods whose chaining D1
// forbids (map, filter, reduce and equivalents). Ordinary method chains and
// builders do not count.
var functionalChainMethods = map[string]bool{
	"map": true, "filter": true, "reduce": true, "reduceright": true,
	"flatmap": true, "foreach": true, "find": true, "some": true,
	"every": true, "fold": true, "foldleft": true, "foldright": true,
	"scan": true, "collect": true, "transform": true, "select": true,
	"where": true, "aggregate": true, "filtermap": true,
}

// functionalChainCount counts the functional calls in a dotted chain. A chain
// is only a call chain when it holds three or more of them.
func functionalChainCount(chain string) int {
	count := 0
	for _, part := range strings.Split(strings.ToLower(chain), ".") {
		name := strings.TrimSpace(part)
		if idx := strings.IndexAny(name, "(< "); idx >= 0 {
			name = strings.TrimSpace(name[:idx])
		}
		if functionalChainMethods[name] {
			count++
		}
	}
	return count
}

// functionMakesFunctionalChain reports whether fn calls a chain of three or
// more functional calls.
func functionMakesFunctionalChain(fn Function) bool {
	for _, call := range fn.Calls {
		if functionalChainCount(call) >= 3 {
			return true
		}
	}
	return false
}

func ruleCallChains(f FileFacts) []Violation {
	var out []Violation
	for _, c := range f.CallExpressions {
		if functionalChainCount(c.Callee) >= 3 {
			line := c.Line
			if line == 0 {
				line = 1
			}
			out = append(out, chainViolation(f, line))
		}
	}
	for _, ch := range f.CallChains {
		if functionalChainCount(ch) >= 3 {
			out = append(out, chainViolation(f, firstLine(f)))
			break
		}
	}
	for _, fn := range f.Functions {
		if functionMakesFunctionalChain(fn) {
			out = append(out, chainViolation(f, fn.StartLine))
		}
	}
	return out
}

// chainViolation is the call-chains finding for one line.
func chainViolation(f FileFacts, line int) Violation {
	return Violation{Path: f.Path, File: f.Path, Line: line, Rule: "call-chains", Message: "3-call chain"}
}

func ruleNestedTernary(f FileFacts) []Violation {
	line := firstLine(f)
	if f.NestedTernaryCount > 0 || f.NestedTernaries > 0 {
		return []Violation{{Path: f.Path, File: f.Path, Line: line, Rule: "nested-ternary", Message: "nested ternary"}}
	}
	return nil
}

func ruleReduce(f FileFacts) []Violation {
	var out []Violation
	for _, c := range f.CallExpressions {
		if strings.Contains(strings.ToLower(c.Callee), "reduce") {
			line := c.Line
			if line == 0 {
				line = 1
			}
			out = append(out, Violation{Path: f.Path, File: f.Path, Line: line, Rule: "reduce", Message: "reduce usage"})
		}
	}
	for _, fn := range f.Functions {
		for _, call := range fn.Calls {
			if strings.Contains(strings.ToLower(call), "reduce") {
				out = append(out, Violation{Path: f.Path, File: f.Path, Line: fn.StartLine, Rule: "reduce", Message: "reduce usage"})
				break
			}
		}
	}
	return out
}

// allowedClosureCallee reports whether a closure passed to the named callee (or
// call-site kind) is one of the cases D1 explicitly allows: event-handler
// registrations and sort/stdlib calls.
func allowedClosureCallee(c Closure) bool {
	if c.Allowed || c.IsEventHandler || c.IsSort || c.IsStdlib {
		return true
	}
	callee := closureSiteCallee(c)
	kind := closureSiteKind(c)
	handler := c.Handler
	if closureSiteAllowedByKind(kind, callee, handler) {
		return true
	}
	lowCallee := strings.ToLower(strings.TrimSpace(callee))
	if lowCallee == "" {
		lowCallee = strings.ToLower(strings.TrimSpace(handler))
	}
	return closureCalleeAllowedByName(lowCallee)
}

func closureSiteAllowedByKind(kind, callee, handler string) bool {
	for _, s := range []string{kind, callee, handler} {
		low := strings.ToLower(strings.TrimSpace(s))
		if low == "" {
			continue
		}
		if strings.Contains(low, "event") || strings.Contains(low, "handler") {
			return true
		}
		if strings.Contains(low, "sort") {
			return true
		}
		if strings.Contains(low, "stdlib") || strings.Contains(low, "standard") {
			return true
		}
		if strings.HasPrefix(low, "on") {
			return true
		}
	}
	return false
}

func closureCalleeAllowedByName(lowCallee string) bool {
	switch lowCallee {
	case "addeventlistener", "removeeventlistener", "on", "sort", "slices.sort",
		"slices.sortfunc", "sort.slice", "sort.slicestable", "sort.sort",
		"http.handlefunc", "handlefunc", "handlerfunc":
		return true
	}
	if strings.Contains(lowCallee, "sort") {
		return true
	}
	if strings.Contains(lowCallee, "handlefunc") || strings.Contains(lowCallee, "handlerfunc") {
		return true
	}
	if strings.Contains(lowCallee, "addeventlistener") || strings.Contains(lowCallee, "removeeventlistener") {
		return true
	}
	if strings.HasPrefix(lowCallee, "on") && len(lowCallee) > 2 {
		return true
	}
	if strings.HasSuffix(lowCallee, "func") {
		return true
	}
	return false
}

func closureSiteCallee(c Closure) string {
	for _, s := range []string{c.Callee, c.CalleeName, c.Function} {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func closureSiteKind(c Closure) string {
	for _, s := range []string{c.CallSite, c.CallSiteKind, c.Kind} {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func closureHasSiteInfo(c Closure) bool {
	if closureSiteCallee(c) != "" {
		return true
	}
	if closureSiteKind(c) != "" {
		return true
	}
	if c.Handler != "" {
		return true
	}
	if c.Allowed || c.IsEventHandler || c.IsSort || c.IsStdlib {
		return true
	}
	return false
}

func closureLevelDetailedSites(f FileFacts) []Closure {
	closureLevel := []Closure{}
	closureLevel = append(closureLevel, f.Closures...)
	closureLevel = append(closureLevel, f.ClosureAsArgumentList...)
	closureLevel = append(closureLevel, f.ClosureArgumentList...)
	closureLevel = append(closureLevel, f.ClosureCalls...)
	closureLevel = append(closureLevel, f.ClosureArguments...)

	var out []Closure
	for _, c := range closureLevel {
		if closureHasSiteInfo(c) {
			out = append(out, c)
		}
	}
	return out
}

func stringClosureSites(f FileFacts) []Closure {
	lists := [][]string{
		f.ClosureAsArgumentCallees,
		f.ClosureAsArgumentCalls,
		f.ClosureAsArgumentSites,
		f.ClosureAsArgumentKinds,
		f.ClosureAsArgumentCallSites,
		f.ClosureArgumentCallees,
		f.ClosureCallSites,
	}
	var out []Closure
	for _, list := range lists {
		for _, s := range list {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			out = append(out, Closure{Callee: s})
		}
	}
	return out
}

func closureCallExprHasClosure(ce CallExpression) bool {
	if ce.HasClosure || ce.HasClosureArg || ce.HasClosureArgument {
		return true
	}
	if ce.ClosureArg || ce.ClosureArgument || ce.ClosureAsArg {
		return true
	}
	if ce.ClosureAsArgument {
		return true
	}
	return false
}

func callExprClosureSites(f FileFacts) []Closure {
	var out []Closure
	for _, ce := range f.CallExpressions {
		if !closureCallExprHasClosure(ce) {
			continue
		}
		out = append(out, Closure{
			StartLine: ce.Line,
			EndLine:   ce.Line,
			Callee:    ce.Callee,
		})
	}
	return out
}

func detailedClosureSites(f FileFacts) []Closure {
	out := []Closure{}
	cl := closureLevelDetailedSites(f)
	str := stringClosureSites(f)
	if len(cl) > 0 || len(str) > 0 {
		out = append(out, cl...)
		out = append(out, str...)
		return out
	}
	return callExprClosureSites(f)
}

func ruleClosureAsArgument(f FileFacts) []Violation {
	detailed := detailedClosureSites(f)
	if len(detailed) > 0 {
		line := firstLine(f)
		for _, c := range detailed {
			if c.StartLine > 0 {
				line = c.StartLine
				break
			}
		}
		for _, c := range detailed {
			if !allowedClosureCallee(c) {
				return []Violation{{Path: f.Path, File: f.Path, Line: line, Rule: "closure-as-argument", Message: "closure as argument"}}
			}
		}
		return nil
	}
	if f.ClosureAsArguments > 0 || f.ClosureAsArgumentCount > 0 {
		return []Violation{{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "closure-as-argument", Message: "closure as argument"}}
	}
	return nil
}

func isCapitalized(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	r := rune(s[0])
	return r >= 'A' && r <= 'Z'
}

func rulePackageGlobalAssignment(f FileFacts) []Violation {
	var out []Violation
	if len(f.PackageGlobals) > 0 || len(f.GlobalAssignments) > 0 {
		return []Violation{{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "package-global-assignment", Message: "package-global assignment"}}
	}
	for _, fn := range f.Functions {
		for _, a := range fn.Assigned {
			if isCapitalized(a) {
				out = append(out, Violation{Path: f.Path, File: f.Path, Line: fn.StartLine, Rule: "package-global-assignment", Message: "package-global assignment"})
				break
			}
		}
	}
	return out
}

func ruleLockDiscipline(f FileFacts) []Violation {
	if len(f.LockIssues) > 0 {
		return []Violation{{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "lock-discipline", Message: "lock discipline violation"}}
	}
	var out []Violation
	for _, fn := range f.Functions {
		hasLock := false
		hasUnlock := false
		for _, c := range fn.Calls {
			low := strings.ToLower(c)
			if strings.Contains(low, "lock") {
				hasLock = true
			}
			if strings.Contains(low, "unlock") {
				hasUnlock = true
			}
		}
		if hasLock && !hasUnlock {
			out = append(out, Violation{Path: f.Path, File: f.Path, Line: fn.StartLine, Rule: "lock-discipline", Message: "lock discipline violation"})
		}
	}
	return out
}

// AllRules is the ordered list of D1 rules.
var AllRules = []Rule{
	ruleLongFunction,
	ruleTooManyParameters,
	ruleLongClosure,
	ruleLongStringLiteral,
	ruleTooManyCalls,
	ruleTooManyAssignments,
	ruleExportedAlias,
	ruleVariadicAnyParams,
	ruleTestHarnessGlobal,
	ruleAffixLiteralLists,
	ruleMultiShapeRetry,
	ruleAlertConfirmPrompt,
	ruleCheckbox,
	ruleTwoWordButtonLabel,
	ruleLongFile,
	ruleStyleAttribute,
	ruleSingleCallWrapper,
	ruleCallChains,
	ruleNestedTernary,
	ruleReduce,
	ruleClosureAsArgument,
	rulePackageGlobalAssignment,
	ruleLockDiscipline,
	ruleDuplicateHandler,
}

func init() {
	// duplicate-handler is registered in lint.go init; keep AllRules as is.
}

// Lint runs every D1 rule over a single FileFacts.
func Lint(facts FileFacts) []Violation {
	return LintWithRules(facts, AllRules)
}

// LintWithRules runs the given rules over a single FileFacts.
func LintWithRules(facts FileFacts, rules []Rule) []Violation {
	var out []Violation
	for _, r := range rules {
		out = append(out, r(facts)...)
	}
	return out
}

// LintFiles runs every D1 rule over a slice of FileFacts.
func LintFiles(facts []FileFacts) []Violation {
	var out []Violation
	for _, f := range facts {
		out = append(out, Lint(f)...)
	}
	return out
}
