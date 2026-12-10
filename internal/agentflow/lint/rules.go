// Package lint holds agentflow's deterministic, multi-language diff lint.
package lint

import "strings"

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
				Message: "function spans too many lines",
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

// ruleLongClosure flags closures whose span exceeds MaxClosureLines.
func ruleLongClosure(f FileFacts) []Violation {
	var out []Violation
	for _, c := range f.Closures {
		lines := c.EndLine - c.StartLine + 1
		if lines > MaxClosureLines {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    c.StartLine,
				Rule:    "long-closure",
				Message: "closure spans too many lines",
			})
		}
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
	return []Violation{{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "exported-alias", Message: "exported alias violates one-name-per-thing"}}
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
	// heuristic: >=3 string literals sharing a common prefix/suffix of length >=3
	if len(f.StringLiterals) >= 3 {
		// common prefix
		prefix := f.StringLiterals[0].Value
		for _, s := range f.StringLiterals[1:] {
			for !strings.HasPrefix(s.Value, prefix) && len(prefix) > 0 {
				prefix = prefix[:len(prefix)-1]
			}
		}
		if len(prefix) >= 3 {
			return []Violation{{Path: f.Path, File: f.Path, Line: f.StringLiterals[0].Line, Rule: "affix-literal-lists", Message: "affix-literal list"}}
		}
		// common suffix
		suffix := f.StringLiterals[0].Value
		for _, s := range f.StringLiterals[1:] {
			for !strings.HasSuffix(s.Value, suffix) && len(suffix) > 0 {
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
		if len(fn.Calls) != 1 {
			continue
		}
		// D1 requires the body to call another function with the same
		// arguments: the forwarded argument list must equal the function's
		// parameter list. Without argument information (or a mismatch) there
		// is no violation.
		if fn.Arguments == nil {
			continue
		}
		if len(fn.Parameters) != len(fn.Arguments) {
			continue
		}
		ok := true
		for i := range fn.Parameters {
			if paramName(fn.Parameters[i]) != strings.TrimSpace(fn.Arguments[i]) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		out = append(out, Violation{Path: f.Path, File: f.Path, Line: fn.StartLine, Rule: "single-call-wrapper", Message: "single-call wrapper"})
	}
	return out
}

func ruleCallChains(f FileFacts) []Violation {
	var out []Violation
	for _, c := range f.CallExpressions {
		if strings.Count(c.Callee, ".") >= 2 {
			line := c.Line
			if line == 0 {
				line = 1
			}
			out = append(out, Violation{Path: f.Path, File: f.Path, Line: line, Rule: "call-chains", Message: "3-call chain"})
		}
	}
	for _, ch := range f.CallChains {
		if strings.TrimSpace(ch) != "" {
			out = append(out, Violation{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "call-chains", Message: "3-call chain"})
			break
		}
	}
	for _, fn := range f.Functions {
		for _, call := range fn.Calls {
			if strings.Count(call, ".") >= 2 {
				out = append(out, Violation{Path: f.Path, File: f.Path, Line: fn.StartLine, Rule: "call-chains", Message: "3-call chain"})
				break
			}
		}
	}
	return out
}

func ruleNestedTernary(f FileFacts) []Violation {
	if f.NestedTernaryCount > 0 || f.NestedTernaries > 0 {
		return []Violation{{Path: f.Path, File: f.Path, Line: firstLine(f), Rule: "nested-ternary", Message: "nested ternary"}}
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

func ruleClosureAsArgument(f FileFacts) []Violation {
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
